package tunnel

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"strings"

	"clashdog/internal/clashparse"
)

// ---------------------------------------------------------------- shared helpers

// wrapTLS upgrades raw to a TLS client connection.
func wrapTLS(ctx context.Context, raw net.Conn, p clashparse.Proxy) (net.Conn, error) {
	conn := tls.Client(raw, tlsConfig(p))
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, fmt.Errorf("tunnel: tls handshake: %w", err)
	}
	return conn, nil
}

// readSocksAddr reads [ATYP][addr][port 2B BE] from r.
func readSocksAddr(r io.Reader) (string, error) {
	var atyp [1]byte
	if _, err := io.ReadFull(r, atyp[:]); err != nil {
		return "", err
	}
	var host string
	switch atyp[0] {
	case 1:
		b := make([]byte, 4)
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		host = net.IP(b).String()
	case 3:
		var n [1]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return "", err
		}
		b := make([]byte, int(n[0]))
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		host = string(b)
	case 4:
		b := make([]byte, 16)
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		host = net.IP(b).String()
	default:
		return "", fmt.Errorf("tunnel: bad address type %d", atyp[0])
	}
	var pb [2]byte
	if _, err := io.ReadFull(r, pb[:]); err != nil {
		return "", err
	}
	return net.JoinHostPort(host, fmt.Sprint(int(pb[0])<<8|int(pb[1]))), nil
}

// ---------------------------------------------------------------- socks5 egress

type socks5Dialer struct{ p clashparse.Proxy }

func newSocks5Dialer(p clashparse.Proxy) (*socks5Dialer, error) {
	if p.Server == "" || p.Port == 0 {
		return nil, fmt.Errorf("socks5: node %q has no server", p.Name)
	}
	return &socks5Dialer{p: p}, nil
}

func (d *socks5Dialer) DialContext(ctx context.Context, target string) (net.Conn, error) {
	host, port, err := splitHostPort(target)
	if err != nil {
		return nil, err
	}
	conn, err := dialTCP(ctx, d.p)
	if err != nil {
		return nil, err
	}
	if d.p.TLS {
		conn, err = wrapTLS(ctx, conn, d.p)
		if err != nil {
			return nil, err
		}
	}
	user := extraString(d.p, "username")
	pass := extraString(d.p, "password")
	methods := []byte{0}
	if user != "" || pass != "" {
		methods = []byte{0, 2}
	}
	greet := append([]byte{5, byte(len(methods))}, methods...)
	if _, err := conn.Write(greet); err != nil {
		conn.Close()
		return nil, fmt.Errorf("socks5: send greeting: %w", err)
	}
	var sel [2]byte
	if _, err := io.ReadFull(conn, sel[:]); err != nil {
		conn.Close()
		return nil, fmt.Errorf("socks5: read greeting reply: %w", err)
	}
	if sel[0] != 5 {
		conn.Close()
		return nil, fmt.Errorf("socks5: bad greeting version %d", sel[0])
	}
	switch sel[1] {
	case 0: // no auth
	case 2:
		if err := socks5Auth(conn, user, pass); err != nil {
			conn.Close()
			return nil, err
		}
	default:
		conn.Close()
		return nil, fmt.Errorf("socks5: server requires unsupported auth method %d", sel[1])
	}
	req := append([]byte{5, 1, 0}, sockaddr(host, port)...)
	if _, err := conn.Write(req); err != nil {
		conn.Close()
		return nil, fmt.Errorf("socks5: send connect: %w", err)
	}
	return readSocks5Reply(conn)
}

// socks5Auth performs username/password (RFC 1929) authentication.
func socks5Auth(conn net.Conn, user, pass string) error {
	if len(user) > 255 {
		user = user[:255]
	}
	if len(pass) > 255 {
		pass = pass[:255]
	}
	msg := make([]byte, 0, 3+len(user)+len(pass))
	msg = append(msg, 1, byte(len(user)))
	msg = append(msg, user...)
	msg = append(msg, byte(len(pass)))
	msg = append(msg, pass...)
	if _, err := conn.Write(msg); err != nil {
		return fmt.Errorf("socks5: send auth: %w", err)
	}
	var st [2]byte
	if _, err := io.ReadFull(conn, st[:]); err != nil {
		return fmt.Errorf("socks5: read auth reply: %w", err)
	}
	if st[1] != 0 {
		return fmt.Errorf("socks5: authentication rejected (status %d)", st[1])
	}
	return nil
}

// readSocks5Reply consumes the SOCKS5 CONNECT reply, leaving conn positioned
// at the start of the tunneled stream.
func readSocks5Reply(conn net.Conn) (net.Conn, error) {
	var hdr [3]byte // VER, REP, RSV
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		conn.Close()
		return nil, fmt.Errorf("socks5: read connect reply: %w", err)
	}
	if hdr[0] != 5 {
		conn.Close()
		return nil, fmt.Errorf("socks5: bad reply version %d", hdr[0])
	}
	if hdr[1] != 0 {
		conn.Close()
		return nil, fmt.Errorf("socks5: connect failed (code %d)", hdr[1])
	}
	if _, err := readSocksAddr(conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// ---------------------------------------------------------------- http egress

type httpDialer struct{ p clashparse.Proxy }

func newHTTPDialer(p clashparse.Proxy) (*httpDialer, error) {
	if p.Server == "" || p.Port == 0 {
		return nil, fmt.Errorf("http: node %q has no server", p.Name)
	}
	return &httpDialer{p: p}, nil
}

func (d *httpDialer) DialContext(ctx context.Context, target string) (net.Conn, error) {
	if _, _, err := splitHostPort(target); err != nil {
		return nil, err
	}
	conn, err := dialTCP(ctx, d.p)
	if err != nil {
		return nil, err
	}
	if d.p.TLS {
		conn, err = wrapTLS(ctx, conn, d.p)
		if err != nil {
			return nil, err
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", target, target)
	if user := extraString(d.p, "username"); user != "" {
		cred := base64.StdEncoding.EncodeToString([]byte(user + ":" + extraString(d.p, "password")))
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", cred)
	}
	b.WriteString("\r\n")
	if _, err := io.WriteString(conn, b.String()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("http: send CONNECT: %w", err)
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("http: read CONNECT reply: %w", err)
	}
	if !strings.HasPrefix(status, "HTTP/1.1 200") && !strings.HasPrefix(status, "HTTP/1.0 200") {
		conn.Close()
		return nil, fmt.Errorf("http: proxy CONNECT failed: %s", strings.TrimSpace(status))
	}
	for { // drain the rest of the response headers
		line, err := br.ReadString('\n')
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("http: read CONNECT headers: %w", err)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, br: br}, nil
	}
	return conn, nil
}

// bufferedConn replays bytes already buffered from conn.
type bufferedConn struct {
	net.Conn
	br *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.br.Read(p) }
