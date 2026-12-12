package tunnel

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	mrand "math/rand"
	"net"
	"net/url"
	"strings"
	"time"

	"clashdog/internal/clashparse"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
	"lukechampine.com/blake3"
)

// ---------------------------------------------------------------- methods

type ssCipher int

const (
	ssAESGCM ssCipher = iota
	ssChacha20Poly1305
)

type ssClassicMethod struct {
	name    string
	keySize int
	cipher  ssCipher
}

var ssClassicMethods = []ssClassicMethod{
	{"aes-128-gcm", 16, ssAESGCM},
	{"aes-192-gcm", 24, ssAESGCM},
	{"aes-256-gcm", 32, ssAESGCM},
	{"chacha20-poly1305", 32, ssChacha20Poly1305},
	{"chacha20-ietf-poly1305", 32, ssChacha20Poly1305},
}

type ss2022Method struct {
	name    string
	pskSize int
	cipher  ssCipher
}

var ss2022Methods = []ss2022Method{
	{"2022-blake3-aes-128-gcm", 16, ssAESGCM},
	{"2022-blake3-aes-256-gcm", 32, ssAESGCM},
	{"2022-blake3-chacha20-poly1305", 32, ssChacha20Poly1305},
}

func ssAEAD(c ssCipher, key []byte) (cipher.AEAD, error) {
	if c == ssChacha20Poly1305 {
		return chacha20poly1305.New(key)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// hkdfSHA1 derives the classic subkey: HKDF-SHA1(psk, salt, "ss-subkey").
func hkdfSHA1(secret, salt []byte, info string, size int) ([]byte, error) {
	h := hkdf.New(sha1.New, secret, salt, []byte(info))
	key := make([]byte, size)
	if _, err := io.ReadFull(h, key); err != nil {
		return nil, err
	}
	return key, nil
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return b
}

// ---------------------------------------------------------------- dialer

type ssDialer struct {
	p          clashparse.Proxy
	classic    *ssClassicMethod
	method2022 *ss2022Method
}

func newSSDialer(p clashparse.Proxy) (Dialer, error) {
	name := strings.ToLower(strings.TrimSpace(extraString(p, "cipher")))
	if name == "" {
		return nil, fmt.Errorf("ss: node %q has no cipher", p.Name)
	}
	d := &ssDialer{p: p}
	for i := range ss2022Methods {
		if ss2022Methods[i].name == name {
			d.method2022 = &ss2022Methods[i]
			return d, nil
		}
	}
	for i := range ssClassicMethods {
		if ssClassicMethods[i].name == name {
			d.classic = &ssClassicMethods[i]
			return d, nil
		}
	}
	return nil, fmt.Errorf("%w: ss cipher %q", ErrUnsupported, name)
}

func (d *ssDialer) DialContext(ctx context.Context, target string) (net.Conn, error) {
	host, port, err := splitHostPort(target)
	if err != nil {
		return nil, err
	}
	conn, err := dialTCP(ctx, d.p)
	if err != nil {
		return nil, err
	}
	if d.classic != nil {
		return d.dialClassic(conn, host, port)
	}
	return d.dial2022(conn, host, port)
}

// ssConn is the record-layer view of an ss connection.
type ssConn struct {
	net.Conn
	r io.Reader
	w *recordWriter
}

func (c *ssConn) Read(p []byte) (int, error)  { return c.r.Read(p) }
func (c *ssConn) Write(p []byte) (int, error) { return c.w.Write(p) }

func (d *ssDialer) dialClassic(conn net.Conn, host string, port int) (net.Conn, error) {
	m := d.classic
	psk := []byte(extraString(d.p, "password"))
	saltSize := m.keySize
	if saltSize < 16 {
		saltSize = 16
	}
	salt := randomBytes(saltSize)
	subkey, err := hkdfSHA1(psk, salt, "ss-subkey", m.keySize)
	if err != nil {
		conn.Close()
		return nil, err
	}
	aead, err := ssAEAD(m.cipher, subkey)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if _, err := conn.Write(salt); err != nil {
		conn.Close()
		return nil, err
	}
	w := newRecordWriter(conn, aead)
	if _, err := w.Write(sockaddr(host, port)); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ss: send target: %w", err)
	}
	r := newOnceReader(conn, func(raw io.Reader) (io.Reader, error) {
		serverSalt := make([]byte, saltSize)
		if _, err := io.ReadFull(raw, serverSalt); err != nil {
			return nil, fmt.Errorf("ss: read server salt: %w", err)
		}
		sub, err := hkdfSHA1(psk, serverSalt, "ss-subkey", m.keySize)
		if err != nil {
			return nil, err
		}
		aead, err := ssAEAD(m.cipher, sub)
		if err != nil {
			return nil, err
		}
		return newRecordReader(raw, aead), nil
	})
	return &ssConn{Conn: conn, r: r, w: w}, nil
}

func (d *ssDialer) dial2022(conn net.Conn, host string, port int) (net.Conn, error) {
	m := d.method2022
	psk, err := decodeSS2022Password(extraString(d.p, "password"))
	if err != nil {
		conn.Close()
		return nil, err
	}
	if len(psk) != m.pskSize {
		conn.Close()
		return nil, fmt.Errorf("ss2022: psk length %d != %d for %s", len(psk), m.pskSize, m.name)
	}
	requestSalt := randomBytes(m.pskSize)
	writeAEAD, err := ssAEAD(m.cipher, blake3SessionKey(psk, requestSalt, m.pskSize))
	if err != nil {
		conn.Close()
		return nil, err
	}
	w := newRecordWriter(conn, writeAEAD) // nonces 0,1 for the two header chunks

	addr := sockaddr(host, port)
	padLen := 1 + mrand.Intn(900) // payload is empty, so always pad
	varLen := len(addr) + 2 + padLen
	var fixed [1 + 8 + 2]byte
	fixed[0] = 0 // HeaderTypeClient
	binary.BigEndian.PutUint64(fixed[1:9], uint64(time.Now().Unix()))
	binary.BigEndian.PutUint16(fixed[9:11], uint16(varLen))

	variable := make([]byte, 0, varLen)
	variable = append(variable, addr...)
	variable = append(variable, byte(padLen>>8), byte(padLen))
	variable = append(variable, randomBytes(padLen)...)

	req := make([]byte, 0, m.pskSize+len(fixed)+recordOverhead+varLen+recordOverhead)
	req = append(req, requestSalt...)
	req = w.sealRaw(req, fixed[:])
	req = w.sealRaw(req, variable)
	if _, err := conn.Write(req); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ss2022: send request: %w", err)
	}

	r := newOnceReader(conn, func(raw io.Reader) (io.Reader, error) {
		serverSalt := make([]byte, m.pskSize)
		if _, err := io.ReadFull(raw, serverSalt); err != nil {
			return nil, fmt.Errorf("ss2022: read server salt: %w", err)
		}
		readAEAD, err := ssAEAD(m.cipher, blake3SessionKey(psk, serverSalt, m.pskSize))
		if err != nil {
			return nil, err
		}
		nonce := make([]byte, readAEAD.NonceSize())
		// Sealed response header: type(1) + epoch(8) + request salt echo + dataLen(2).
		hl := 1 + 8 + m.pskSize + 2
		sealed := make([]byte, hl+recordOverhead)
		if _, err := io.ReadFull(raw, sealed); err != nil {
			return nil, fmt.Errorf("ss2022: read response header: %w", err)
		}
		header, err := readAEAD.Open(nil, nonce, sealed, nil)
		if err != nil {
			return nil, fmt.Errorf("ss2022: decrypt response header: %w", err)
		}
		increaseNonce(nonce)
		if header[0] != 1 {
			return nil, errors.New("ss2022: bad response header type")
		}
		epoch := int64(binary.BigEndian.Uint64(header[1:9]))
		if diff := time.Now().Unix() - epoch; diff > 30 || diff < -30 {
			return nil, errors.New("ss2022: bad response timestamp")
		}
		if !bytes.Equal(header[9:9+m.pskSize], requestSalt) {
			return nil, errors.New("ss2022: server salt echo mismatch")
		}
		dataLen := int(binary.BigEndian.Uint16(header[9+m.pskSize:]))
		sealedData := make([]byte, dataLen+recordOverhead)
		if _, err := io.ReadFull(raw, sealedData); err != nil {
			return nil, fmt.Errorf("ss2022: read response data: %w", err)
		}
		if _, err := readAEAD.Open(nil, nonce, sealedData, nil); err != nil {
			return nil, fmt.Errorf("ss2022: decrypt response data: %w", err)
		}
		increaseNonce(nonce)
		return newRecordReaderAt(raw, readAEAD, nonce), nil
	})
	return &ssConn{Conn: conn, r: r, w: w}, nil
}

// blake3SessionKey derives the 2022 per-connection session subkey.
func blake3SessionKey(psk, salt []byte, size int) []byte {
	material := make([]byte, 0, len(psk)+len(salt))
	material = append(material, psk...)
	material = append(material, salt...)
	key := make([]byte, size)
	blake3.DeriveKey(key, "shadowsocks 2022 session subkey", material)
	return key
}

// decodeSS2022Password base64-decodes the psk (links may percent-encode it).
func decodeSS2022Password(pw string) ([]byte, error) {
	pw = strings.TrimSpace(pw)
	if u, err := url.PathUnescape(pw); err == nil {
		pw = u
	}
	if strings.Contains(pw, ":") {
		return nil, fmt.Errorf("ss2022: multi-psk (EIH) passwords are not supported")
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(pw); err == nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("ss2022: password is not valid base64")
}
