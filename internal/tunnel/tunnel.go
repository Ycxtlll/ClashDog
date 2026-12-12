// Package tunnel dials outbound TCP connections through a subscription
// proxy node (shadowsocks, trojan, vless, …). It is the outbound side of the
// mixed-port proxy server in internal/proxyd.
package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"clashdog/internal/clashparse"
)

// Dialer routes TCP connections through one outbound proxy node.
type Dialer interface {
	// DialContext opens a connection to target ("host:port") via the proxy.
	DialContext(ctx context.Context, target string) (net.Conn, error)
}

// ErrUnsupported is returned by New for proxy types without a dialer yet.
var ErrUnsupported = errors.New("tunnel: unsupported proxy type")

// New builds a Dialer for p.
func New(p clashparse.Proxy) (Dialer, error) {
	switch strings.ToLower(p.Type) {
	case "ss", "shadowsocks":
		return newSSDialer(p)
	case "trojan":
		return newTrojanDialer(p)
	case "vless":
		return newVLessDialer(p)
	case "socks5":
		return newSocks5Dialer(p)
	case "http", "https":
		return newHTTPDialer(p)
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, p.Type)
	}
}

var tcpDialer = &net.Dialer{Timeout: 10 * time.Second}

func dialTCP(ctx context.Context, p clashparse.Proxy) (net.Conn, error) {
	return tcpDialer.DialContext(ctx, "tcp", net.JoinHostPort(p.Server, strconv.Itoa(p.Port)))
}

// extraString reads an Extra value as a string.
func extraString(p clashparse.Proxy, key string) string {
	v, ok := p.Extra[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprint(x)
	}
}

// extraBool reads an Extra value as a boolean.
func extraBool(p clashparse.Proxy, key string) bool {
	v, ok := p.Extra[key]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != "" && x != "0" && !strings.EqualFold(x, "false")
	}
	return false
}

// splitHostPort parses and validates a "host:port" target.
func splitHostPort(target string) (string, int, error) {
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return "", 0, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return "", 0, fmt.Errorf("tunnel: invalid target port %q", portStr)
	}
	return host, port, nil
}

// sockaddr encodes host+port in the SOCKS address format shared by every
// protocol here: [ATYP][addr][port 2B BE].
func sockaddr(host string, port int) []byte {
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			b := make([]byte, 1+4+2)
			b[0] = 1
			copy(b[1:5], v4)
			putPort(b[5:], port)
			return b
		}
		b := make([]byte, 1+16+2)
		b[0] = 4
		copy(b[1:17], ip.To16())
		putPort(b[17:], port)
		return b
	}
	if len(host) > 255 {
		host = host[:255]
	}
	b := make([]byte, 1+1+len(host)+2)
	b[0] = 3
	b[1] = byte(len(host))
	copy(b[2:], host)
	putPort(b[2+len(host):], port)
	return b
}

func putPort(b []byte, port int) {
	b[0] = byte(port >> 8)
	b[1] = byte(port)
}
