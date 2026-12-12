package proxyd

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/hkdf"

	"clashdog/internal/clashparse"
	"clashdog/internal/tunnel"
)

// startEcho starts a local echo backend and returns its address.
func startEcho(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				io.Copy(c, c)
			}()
		}
	}()
	return ln.Addr().String(), func() { ln.Close() }
}

func startProxy(t *testing.T) (*Server, string) {
	t.Helper()
	s, err := New("127.0.0.1:0", func(ctx context.Context, target string) (net.Conn, error) {
		d := net.Dialer{}
		return d.DialContext(ctx, "tcp", target)
	})
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	t.Cleanup(func() { s.Close() })
	return s, s.Addr().String()
}

func dialProxy(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(10 * time.Second))
	t.Cleanup(func() { c.Close() })
	return c
}

func socksConnect(t *testing.T, c net.Conn, host string, port int) {
	t.Helper()
	if _, err := c.Write([]byte{5, 1, 0}); err != nil {
		t.Fatal(err)
	}
	var g [2]byte
	if _, err := io.ReadFull(c, g[:]); err != nil {
		t.Fatal(err)
	}
	if g != [2]byte{5, 0} {
		t.Fatalf("greeting reply = %v", g)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		ip = net.ParseIP("127.0.0.1")
	}
	var req []byte
	if ip.To4() != nil {
		req = []byte{5, 1, 0, 1, 0, 0, 0, 0, byte(port >> 8), byte(port)}
		copy(req[4:8], ip.To4())
	} else {
		req = []byte{5, 1, 0, 3, byte(len(host))}
		req = append(req, host...)
		req = append(req, byte(port>>8), byte(port))
	}
	if _, err := c.Write(req); err != nil {
		t.Fatal(err)
	}
	var r [10]byte
	if _, err := io.ReadFull(c, r[:]); err != nil {
		t.Fatal(err)
	}
	if r[0] != 5 || r[1] != 0 {
		t.Fatalf("connect reply = %v", r)
	}
}

func TestSOCKS5Echo(t *testing.T) {
	echoAddr, stop := startEcho(t)
	defer stop()
	_, proxyAddr := startProxy(t)
	c := dialProxy(t, proxyAddr)

	host, portStr, _ := net.SplitHostPort(echoAddr)
	port, _ := strconv.Atoi(portStr)
	socksConnect(t, c, host, port)

	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "hello" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestSOCKS5DomainEcho(t *testing.T) {
	echoAddr, stop := startEcho(t)
	defer stop()
	_, proxyAddr := startProxy(t)
	c := dialProxy(t, proxyAddr)

	_, portStr, _ := net.SplitHostPort(echoAddr)
	port, _ := strconv.Atoi(portStr)
	socksConnect(t, c, "localhost", port)

	if _, err := c.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "hi" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestSOCKS5UnsupportedCommand(t *testing.T) {
	_, proxyAddr := startProxy(t)
	c := dialProxy(t, proxyAddr)
	if _, err := c.Write([]byte{5, 1, 0}); err != nil {
		t.Fatal(err)
	}
	var g [2]byte
	io.ReadFull(c, g[:])
	// BIND command
	c.Write([]byte{5, 2, 0, 1, 0, 0, 0, 0, 0, 0})
	var r [10]byte
	io.ReadFull(c, r[:])
	if r[1] != 7 {
		t.Fatalf("reply code = %d, want 7", r[1])
	}
}

func TestHTTPConnectEcho(t *testing.T) {
	echoAddr, stop := startEcho(t)
	defer stop()
	_, proxyAddr := startProxy(t)
	c := dialProxy(t, proxyAddr)

	req := "CONNECT " + echoAddr + " HTTP/1.1\r\nHost: " + echoAddr + "\r\n\r\n"
	if _, err := io.WriteString(c, req); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	status, err := br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(status, "HTTP/1.1 200") {
		t.Fatalf("status = %q", status)
	}
	for {
		l, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if l == "\r\n" {
			break
		}
	}
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(br, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "hello" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestHTTPAbsoluteURINotImplemented(t *testing.T) {
	_, proxyAddr := startProxy(t)
	c := dialProxy(t, proxyAddr)
	io.WriteString(c, "GET http://example.com/ HTTP/1.1\r\nHost: example.com\r\n\r\n")
	br := bufio.NewReader(c)
	status, err := br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(status, "HTTP/1.1 501") {
		t.Fatalf("status = %q", status)
	}
}

func TestDialFailure(t *testing.T) {
	s, err := New("127.0.0.1:0", func(ctx context.Context, target string) (net.Conn, error) {
		return nil, context.DeadlineExceeded
	})
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	t.Cleanup(func() { s.Close() })

	// SOCKS5 → code 5 (connection refused).
	c := dialProxy(t, s.Addr().String())
	io.WriteString(c, string([]byte{5, 1, 0}))
	var g [2]byte
	io.ReadFull(c, g[:])
	c.Write([]byte{5, 1, 0, 1, 1, 2, 3, 4, 0, 80})
	var r [10]byte
	if _, err := io.ReadFull(c, r[:]); err != nil {
		t.Fatal(err)
	}
	if r[1] != 5 {
		t.Fatalf("socks reply code = %d, want 5", r[1])
	}

	// HTTP → 502.
	c2 := dialProxy(t, s.Addr().String())
	io.WriteString(c2, "CONNECT example.com:443 HTTP/1.1\r\n\r\n")
	br := bufio.NewReader(c2)
	status, err := br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(status, "HTTP/1.1 502") {
		t.Fatalf("status = %q", status)
	}
}

func TestCloseStopsServer(t *testing.T) {
	s, err := New("127.0.0.1:0", func(ctx context.Context, target string) (net.Conn, error) {
		return nil, context.DeadlineExceeded
	})
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := net.DialTimeout("tcp", s.Addr().String(), time.Second); err == nil {
		t.Error("listener still accepting after Close")
	}
}

// ---------------------------------------------------------------- e2e via tunnel

// fakeSSKeys derives the classic AEAD subkey for a test psk.
func fakeSSKeys(psk, salt []byte) (cipher.AEAD, error) {
	key := make([]byte, 16)
	k := hkdf.New(sha1.New, psk, salt, []byte("ss-subkey"))
	if _, err := io.ReadFull(k, key); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func testIncNonce(nonce []byte) {
	for i := range nonce {
		nonce[i]++
		if nonce[i] != 0 {
			return
		}
	}
}

// writeRec writes one SIP004 record ([2B len]sealed + payload sealed).
func writeRec(w io.Writer, aead cipher.AEAD, nonce []byte, payload []byte) error {
	hdr := make([]byte, 2)
	binary.BigEndian.PutUint16(hdr, uint16(len(payload)))
	sealedLen := aead.Seal(nil, nonce, hdr, nil)
	testIncNonce(nonce)
	sealed := aead.Seal(nil, nonce, payload, nil)
	testIncNonce(nonce)
	if _, err := w.Write(sealedLen); err != nil {
		return err
	}
	_, err := w.Write(sealed)
	return err
}

func readRec(r io.Reader, aead cipher.AEAD, nonce []byte) ([]byte, error) {
	overhead := aead.Overhead()
	lenBuf := make([]byte, 2+overhead)
	if _, err := io.ReadFull(r, lenBuf); err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, nonce, lenBuf, nil)
	if err != nil {
		return nil, err
	}
	testIncNonce(nonce)
	n := int(binary.BigEndian.Uint16(plain))
	buf := make([]byte, n+overhead)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	pt, err := aead.Open(nil, nonce, buf, nil)
	if err != nil {
		return nil, err
	}
	testIncNonce(nonce)
	return pt, nil
}

// serveSSEcho handles one classic-ss client: reads target, then echoes records.
// Each direction uses its own salt: the client's salt keys client→server
// traffic, a fresh server salt keys server→client traffic.
func serveSSEcho(c net.Conn, psk []byte) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(c)
	clientSalt := make([]byte, 16)
	if _, err := io.ReadFull(br, clientSalt); err != nil {
		return
	}
	readAEAD, err := fakeSSKeys(psk, clientSalt)
	if err != nil {
		return
	}
	serverSalt := []byte("fedcba9876543210")
	if _, err := c.Write(serverSalt); err != nil {
		return
	}
	writeAEAD, err := fakeSSKeys(psk, serverSalt)
	if err != nil {
		return
	}
	readNonce := make([]byte, readAEAD.NonceSize())
	writeNonce := make([]byte, writeAEAD.NonceSize())
	if _, err := readRec(br, readAEAD, readNonce); err != nil { // target
		return
	}
	for {
		payload, err := readRec(br, readAEAD, readNonce)
		if err != nil {
			return
		}
		if err := writeRec(c, writeAEAD, writeNonce, payload); err != nil {
			return
		}
	}
}

// startFakeSS starts a local SIP004 echo server and returns its address and psk.
func startFakeSS(t *testing.T) (addr, psk string) {
	t.Helper()
	pskBytes := []byte("0123456789abcdef")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSSEcho(c, pskBytes)
		}
	}()
	return ln.Addr().String(), string(pskBytes)
}

// TestE2ESSViaTunnel drives the full path: SOCKS5 client → proxyd → tunnel ss
// dialer → fake shadowsocks echo server.
func TestE2ESSViaTunnel(t *testing.T) {
	ssAddr, psk := startFakeSS(t)
	host, portStr, _ := net.SplitHostPort(ssAddr)
	port, _ := strconv.Atoi(portStr)
	p := clashparse.Proxy{
		Name: "n1", Type: "ss", Server: host, Port: port,
		Extra: map[string]any{"cipher": "aes-128-gcm", "password": psk},
	}
	d, err := tunnel.New(p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New("127.0.0.1:0", func(ctx context.Context, target string) (net.Conn, error) {
		return d.DialContext(ctx, target)
	})
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	t.Cleanup(func() { s.Close() })

	c := dialProxy(t, s.Addr().String())
	socksConnect(t, c, "echo.example", 80)
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "hello" {
		t.Fatalf("echo = %q", buf)
	}
}
