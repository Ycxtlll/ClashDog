package tunnel

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"strings"

	"clashdog/internal/clashparse"
)

// vlessDialer implements plain VLESS (no Vision/flow): TLS or raw TCP followed
// by a small request header.
type vlessDialer struct {
	p clashparse.Proxy
}

func newVLessDialer(p clashparse.Proxy) (Dialer, error) {
	uuid := strings.ReplaceAll(extraString(p, "uuid"), "-", "")
	if len(uuid) != 32 {
		return nil, fmt.Errorf("vless: node %q has invalid uuid", p.Name)
	}
	return &vlessDialer{p: p}, nil
}

func (d *vlessDialer) DialContext(ctx context.Context, target string) (net.Conn, error) {
	host, port, err := splitHostPort(target)
	if err != nil {
		return nil, err
	}
	raw, err := dialTCP(ctx, d.p)
	if err != nil {
		return nil, err
	}
	useTLS := d.p.TLS || extraString(d.p, "security") == "tls" || extraString(d.p, "security") == "reality"
	var conn net.Conn = raw
	if useTLS {
		t := tls.Client(raw, tlsConfig(d.p))
		if err := t.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, fmt.Errorf("vless: tls handshake: %w", err)
		}
		conn = t
	}

	uuid, err := decodeUUID(extraString(d.p, "uuid"))
	if err != nil {
		conn.Close()
		return nil, err
	}
	addr := sockaddr(host, port)
	req := make([]byte, 0, 1+16+1+1+2+len(addr))
	req = append(req, 1)
	req = append(req, uuid...)
	req = append(req, 0) // addon length: none
	req = append(req, 1) // command: TCP
	var pb [2]byte
	binary.BigEndian.PutUint16(pb[:], uint16(port))
	req = append(req, pb[:]...)
	req = append(req, addr[:len(addr)-2]...) // ATYP + address (port already sent)
	if _, err := conn.Write(req); err != nil {
		conn.Close()
		return nil, fmt.Errorf("vless: write request: %w", err)
	}
	return &vlessConn{Conn: conn}, nil
}

// vlessConn reads the response header lazily: VLESS only sends it with the
// first server payload, so blocking at dial time would deadlock.
type vlessConn struct {
	net.Conn
	headerRead bool
}

func (c *vlessConn) Read(p []byte) (int, error) {
	if !c.headerRead {
		if err := c.readHeader(); err != nil {
			return 0, err
		}
		c.headerRead = true
	}
	return c.Conn.Read(p)
}

func (c *vlessConn) readHeader() error {
	var hdr [2]byte
	if _, err := io.ReadFull(c.Conn, hdr[:]); err != nil {
		return fmt.Errorf("vless: read response header: %w", err)
	}
	if hdr[1] > 0 {
		if _, err := io.ReadFull(c.Conn, make([]byte, hdr[1])); err != nil {
			return fmt.Errorf("vless: read response addons: %w", err)
		}
	}
	return nil
}

func decodeUUID(s string) ([]byte, error) {
	s = strings.ReplaceAll(s, "-", "")
	if len(s) != 32 {
		return nil, fmt.Errorf("vless: invalid uuid %q", s)
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("vless: invalid uuid %q: %w", s, err)
	}
	return b, nil
}
