package tunnel

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"testing"
	"time"

	"clashdog/internal/clashparse"
)

// testTLSConfig builds a throwaway self-signed server certificate.
func testTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"example.com"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
}

// serveOnce accepts the first connection and runs handle on it.
func serveOnce(t *testing.T, ln net.Listener, handle func(net.Conn) error) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(10 * time.Second))
		done <- handle(c)
	}()
	return done
}

func readFull(t *testing.T, r io.Reader, n int) []byte {
	t.Helper()
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		t.Fatalf("read %d: %v", n, err)
	}
	return buf
}

// ---------------------------------------------------------------- tests

func TestSockaddr(t *testing.T) {
	if b := sockaddr("1.2.3.4", 80); !bytes.Equal(b, []byte{1, 1, 2, 3, 4, 0, 80}) {
		t.Errorf("v4 sockaddr = %x", b)
	}
	if b := sockaddr("2001:db8::1", 443); b[0] != 4 || len(b) != 19 {
		t.Errorf("v6 sockaddr = %x", b)
	}
	b := sockaddr("example.com", 443)
	if b[0] != 3 || b[1] != 11 || string(b[2:13]) != "example.com" || binary.BigEndian.Uint16(b[13:]) != 443 {
		t.Errorf("domain sockaddr = %x", b)
	}
}

func TestSSClassicRoundTrip(t *testing.T) {
	for _, name := range []string{"aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305"} {
		t.Run(name, func(t *testing.T) {
			var method ssClassicMethod
			for _, m := range ssClassicMethods {
				if m.name == name {
					method = m
				}
			}
			psk := []byte("test-password")
			target := "example.com:443"
			wantAddr := sockaddr("example.com", 443)
			ln, _ := net.Listen("tcp", "127.0.0.1:0")
			defer ln.Close()
			port := ln.Addr().(*net.TCPAddr).Port
			done := serveOnce(t, ln, func(c net.Conn) error {
				salt := readFull(t, c, method.keySize)
				sub, err := hkdfSHA1(psk, salt, "ss-subkey", method.keySize)
				if err != nil {
					return err
				}
				aead, err := ssAEAD(method.cipher, sub)
				if err != nil {
					return err
				}
				rr := newRecordReader(c, aead)
				buf := make([]byte, 256)
				n, err := rr.Read(buf)
				if err != nil {
					return err
				}
				if !bytes.Equal(buf[:n], wantAddr) {
					return fmt.Errorf("target addr = %x, want %x", buf[:n], wantAddr)
				}
				n, err = rr.Read(buf)
				if err != nil {
					return err
				}
				if string(buf[:n]) != "ping" {
					return fmt.Errorf("got %q, want ping", buf[:n])
				}
				serverSalt := randomBytes(method.keySize)
				sub2, err := hkdfSHA1(psk, serverSalt, "ss-subkey", method.keySize)
				if err != nil {
					return err
				}
				aead2, err := ssAEAD(method.cipher, sub2)
				if err != nil {
					return err
				}
				if _, err := c.Write(serverSalt); err != nil {
					return err
				}
				_, err = newRecordWriter(c, aead2).Write([]byte("pong"))
				return err
			})

			d, err := New(clashparse.Proxy{
				Type: "ss", Server: "127.0.0.1", Port: port,
				Extra: map[string]any{"cipher": name, "password": string(psk)},
			})
			if err != nil {
				t.Fatal(err)
			}
			conn, err := d.DialContext(context.Background(), target)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(10 * time.Second))
			if _, err := conn.Write([]byte("ping")); err != nil {
				t.Fatal(err)
			}
			if got := readFull(t, conn, 4); string(got) != "pong" {
				t.Fatalf("got %q", got)
			}
			if err := <-done; err != nil {
				t.Fatalf("server: %v", err)
			}
		})
	}
}

func TestSS2022RoundTrip(t *testing.T) {
	for _, name := range []string{"2022-blake3-aes-128-gcm", "2022-blake3-chacha20-poly1305"} {
		t.Run(name, func(t *testing.T) {
			var method ss2022Method
			for _, m := range ss2022Methods {
				if m.name == name {
					method = m
				}
			}
			psk := randomBytes(method.pskSize)
			password := base64.StdEncoding.EncodeToString(psk)
			target := "1.2.3.4:80"
			wantAddr := sockaddr("1.2.3.4", 80)
			ln, _ := net.Listen("tcp", "127.0.0.1:0")
			defer ln.Close()
			port := ln.Addr().(*net.TCPAddr).Port
			done := serveOnce(t, ln, func(c net.Conn) error {
				requestSalt := readFull(t, c, method.pskSize)
				aead, err := ssAEAD(method.cipher, blake3SessionKey(psk, requestSalt, method.pskSize))
				if err != nil {
					return err
				}
				nonce := make([]byte, aead.NonceSize())
				header, err := readSealed(t, c, aead, nonce, 1+8+2)
				increaseNonce(nonce)
				if err != nil {
					return err
				}
				if header[0] != 0 {
					return fmt.Errorf("header type = %d, want 0", header[0])
				}
				varLen := int(binary.BigEndian.Uint16(header[9:]))
				vplain, err := readSealed(t, c, aead, nonce, varLen)
				increaseNonce(nonce)
				if err != nil {
					return err
				}
				if !bytes.Equal(vplain[:len(wantAddr)], wantAddr) {
					return fmt.Errorf("addr = %x, want %x", vplain[:len(wantAddr)], wantAddr)
				}
				rr := newRecordReaderAt(c, aead, nonce)
				buf := make([]byte, 256)
				n, err := rr.Read(buf)
				if err != nil {
					return err
				}
				if string(buf[:n]) != "ping" {
					return fmt.Errorf("got %q, want ping", buf[:n])
				}
				serverSalt := randomBytes(method.pskSize)
				readAEAD, err := ssAEAD(method.cipher, blake3SessionKey(psk, serverSalt, method.pskSize))
				if err != nil {
					return err
				}
				nonce2 := make([]byte, readAEAD.NonceSize())
				hdr := make([]byte, 1+8+method.pskSize+2)
				hdr[0] = 1
				binary.BigEndian.PutUint64(hdr[1:9], uint64(time.Now().Unix()))
				copy(hdr[9:9+method.pskSize], requestSalt)
				out := make([]byte, 0, method.pskSize+64)
				out = append(out, serverSalt...)
				out = readAEAD.Seal(out, nonce2, hdr, nil)
				increaseNonce(nonce2)
				out = readAEAD.Seal(out, nonce2, nil, nil) // empty first data chunk
				increaseNonce(nonce2)
				if _, err := c.Write(out); err != nil {
					return err
				}
				_, err = (&recordWriter{w: c, aead: readAEAD, nonce: nonce2}).Write([]byte("pong"))
				return err
			})

			d, err := New(clashparse.Proxy{
				Type: "ss", Server: "127.0.0.1", Port: port,
				Extra: map[string]any{"cipher": name, "password": password},
			})
			if err != nil {
				t.Fatal(err)
			}
			conn, err := d.DialContext(context.Background(), target)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(10 * time.Second))
			if _, err := conn.Write([]byte("ping")); err != nil {
				t.Fatal(err)
			}
			if got := readFull(t, conn, 4); string(got) != "pong" {
				t.Fatalf("got %q", got)
			}
			if err := <-done; err != nil {
				t.Fatalf("server: %v", err)
			}
		})
	}
}

// readSealed reads and opens one fixed-size sealed chunk (not framed).
func readSealed(t *testing.T, c net.Conn, aead cipher.AEAD, nonce []byte, n int) ([]byte, error) {
	t.Helper()
	sealed := readFull(t, c, n+recordOverhead)
	return aead.Open(nil, nonce, sealed, nil)
}

func TestTrojanRoundTrip(t *testing.T) {
	password := "secret-pw"
	sum := sha256.Sum224([]byte(password))
	wantCred := hex.EncodeToString(sum[:])
	target := "example.com:443"
	wantAddr := sockaddr("example.com", 443)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", testTLSConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	done := serveOnce(t, ln, func(c net.Conn) error {
		if got := string(readFull(t, c, len(wantCred))); got != wantCred {
			return fmt.Errorf("cred = %q, want %q", got, wantCred)
		}
		if crlf := readFull(t, c, 2); crlf[0] != '\r' || crlf[1] != '\n' {
			return fmt.Errorf("missing CRLF after credential")
		}
		if got := readFull(t, c, len(wantAddr)); !bytes.Equal(got, wantAddr) {
			return fmt.Errorf("addr = %x, want %x", got, wantAddr)
		}
		if crlf := readFull(t, c, 2); crlf[0] != '\r' || crlf[1] != '\n' {
			return fmt.Errorf("missing CRLF after address")
		}
		if got := string(readFull(t, c, 4)); got != "ping" {
			return fmt.Errorf("got %q", got)
		}
		_, err := c.Write([]byte("pong"))
		return err
	})

	d, err := New(clashparse.Proxy{
		Type: "trojan", Server: "127.0.0.1", Port: port, TLS: true,
		Extra: map[string]any{"password": password, "skip-cert-verify": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := d.DialContext(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if got := readFull(t, conn, 4); string(got) != "pong" {
		t.Fatalf("got %q", got)
	}
	if err := <-done; err != nil {
		t.Fatalf("server: %v", err)
	}
}

func TestVLessRoundTrip(t *testing.T) {
	uuid := "11111111-2222-3333-4444-555555555555"
	uuidBytes, err := decodeUUID(uuid)
	if err != nil {
		t.Fatal(err)
	}
	target := "example.com:443"
	wantAddr := sockaddr("example.com", 443)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	done := serveOnce(t, ln, func(c net.Conn) error {
		hdr := readFull(t, c, 1+16+1+1+2)
		if hdr[0] != 1 {
			return fmt.Errorf("version = %d", hdr[0])
		}
		if !bytes.Equal(hdr[1:17], uuidBytes) {
			return fmt.Errorf("uuid = %x", hdr[1:17])
		}
		if hdr[17] != 0 || hdr[18] != 1 {
			return fmt.Errorf("addonLen/cmd = %d/%d", hdr[17], hdr[18])
		}
		if got := binary.BigEndian.Uint16(hdr[19:21]); got != 443 {
			return fmt.Errorf("port = %d", got)
		}
		if got := readFull(t, c, len(wantAddr)-2); !bytes.Equal(got, wantAddr[:len(wantAddr)-2]) {
			return fmt.Errorf("addr = %x, want %x", got, wantAddr)
		}
		if got := string(readFull(t, c, 4)); got != "ping" {
			return fmt.Errorf("got %q", got)
		}
		if _, err := c.Write([]byte{1, 0}); err != nil {
			return err
		}
		_, err := c.Write([]byte("pong"))
		return err
	})

	d, err := New(clashparse.Proxy{
		Type: "vless", Server: "127.0.0.1", Port: port,
		Extra: map[string]any{"uuid": uuid},
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := d.DialContext(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if got := readFull(t, conn, 4); string(got) != "pong" {
		t.Fatalf("got %q", got)
	}
	if err := <-done; err != nil {
		t.Fatalf("server: %v", err)
	}
}

func TestNewErrors(t *testing.T) {
	if _, err := New(clashparse.Proxy{Type: "hysteria2"}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("hysteria2: %v", err)
	}
	if _, err := New(clashparse.Proxy{Type: "vmess"}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("vmess: %v", err)
	}
	if _, err := New(clashparse.Proxy{Type: "ss", Extra: map[string]any{"password": "x"}}); err == nil {
		t.Error("ss without cipher should fail")
	}
	if _, err := New(clashparse.Proxy{Type: "ss", Extra: map[string]any{"cipher": "nope", "password": "x"}}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("unknown ss cipher: %v", err)
	}
	if _, err := New(clashparse.Proxy{Type: "trojan", Extra: map[string]any{}}); err == nil {
		t.Error("trojan without password should fail")
	}
	if _, err := New(clashparse.Proxy{Type: "vless", Extra: map[string]any{"uuid": "bad"}}); err == nil {
		t.Error("vless with invalid uuid should fail")
	}
}
