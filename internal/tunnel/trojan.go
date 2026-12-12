package tunnel

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net"
	"strings"

	"clashdog/internal/clashparse"
)

// trojanDialer implements the trojan protocol: TLS + a hex SHA-224 credential
// line, then "socksaddr\r\n", then raw relayed bytes.
type trojanDialer struct {
	p clashparse.Proxy
}

func newTrojanDialer(p clashparse.Proxy) (Dialer, error) {
	if extraString(p, "password") == "" {
		return nil, fmt.Errorf("trojan: node %q has no password", p.Name)
	}
	return &trojanDialer{p: p}, nil
}

func (d *trojanDialer) DialContext(ctx context.Context, target string) (net.Conn, error) {
	host, port, err := splitHostPort(target)
	if err != nil {
		return nil, err
	}
	raw, err := dialTCP(ctx, d.p)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, tlsConfig(d.p))
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, fmt.Errorf("trojan: tls handshake: %w", err)
	}

	sum := sha256.Sum224([]byte(extraString(d.p, "password")))
	cred := hex.EncodeToString(sum[:])
	addr := sockaddr(host, port)
	payload := make([]byte, 0, len(cred)+2+len(addr)+2)
	payload = append(payload, cred...)
	payload = append(payload, '\r', '\n')
	payload = append(payload, addr...)
	payload = append(payload, '\r', '\n')
	if _, err := conn.Write(payload); err != nil {
		conn.Close()
		return nil, fmt.Errorf("trojan: write request: %w", err)
	}
	return conn, nil
}

// tlsConfig builds the TLS client settings shared by trojan / vless.
func tlsConfig(p clashparse.Proxy) *tls.Config {
	cfg := &tls.Config{InsecureSkipVerify: extraBool(p, "skip-cert-verify")}
	if sni := extraString(p, "sni"); sni != "" {
		cfg.ServerName = sni
	} else {
		cfg.ServerName = p.Server
	}
	if alpn := extraString(p, "alpn"); alpn != "" {
		cfg.NextProtos = splitList(alpn)
	}
	return cfg
}

func splitList(v string) []string {
	parts := strings.Split(v, ",")
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
