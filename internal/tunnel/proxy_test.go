package tunnel

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"clashdog/internal/clashparse"
)

func listenLoopback(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

func hostPort(t *testing.T, ln net.Listener) (string, int) {
	t.Helper()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return host, port
}

// serveSocks5Auth is a minimal SOCKS5 server requiring username/password auth.
func serveSocks5Auth(t *testing.T, ln net.Listener, wantUser, wantPass string) {
	t.Helper()
	serveOnce(t, ln, func(c net.Conn) error {
		br := bufio.NewReader(c)
		var g [2]byte
		if _, err := io.ReadFull(br, g[:]); err != nil {
			return err
		}
		methods := make([]byte, int(g[1]))
		if _, err := io.ReadFull(br, methods); err != nil {
			return err
		}
		if _, err := c.Write([]byte{5, 2}); err != nil {
			return err
		}
		var ah [2]byte
		if _, err := io.ReadFull(br, ah[:]); err != nil {
			return err
		}
		user := make([]byte, int(ah[1]))
		if _, err := io.ReadFull(br, user); err != nil {
			return err
		}
		var pl [1]byte
		if _, err := io.ReadFull(br, pl[:]); err != nil {
			return err
		}
		pass := make([]byte, int(pl[0]))
		if _, err := io.ReadFull(br, pass); err != nil {
			return err
		}
		if string(user) != wantUser || string(pass) != wantPass {
			c.Write([]byte{1, 1})
			return nil
		}
		if _, err := c.Write([]byte{1, 0}); err != nil {
			return err
		}
		var req [4]byte
		if _, err := io.ReadFull(br, req[:]); err != nil {
			return err
		}
		if req[0] != 5 || req[1] != 1 {
			return nil
		}
		// req[3] already holds ATYP; consume [len][domain][port].
		if req[3] == 3 {
			n, err := br.ReadByte()
			if err != nil {
				return err
			}
			name := make([]byte, int(n))
			if _, err := io.ReadFull(br, name); err != nil {
				return err
			}
		} else {
			return nil
		}
		var pb [2]byte
		if _, err := io.ReadFull(br, pb[:]); err != nil {
			return err
		}
		if _, err := c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
			return err
		}
		_, err := io.Copy(c, br)
		return err
	})
}

func TestSocks5DialerAuthEcho(t *testing.T) {
	ln := listenLoopback(t)
	serveSocks5Auth(t, ln, "user1", "pass1")
	host, port := hostPort(t, ln)
	p := clashparse.Proxy{
		Name: "s5", Type: "socks5", Server: host, Port: port,
		Extra: map[string]any{"username": "user1", "password": "pass1"},
	}
	d, err := newSocks5Dialer(p)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := d.DialContext(context.Background(), "echo.example:80")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "ping" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestSocks5DialerRejectsBadAuth(t *testing.T) {
	ln := listenLoopback(t)
	serveSocks5Auth(t, ln, "user1", "pass1")
	host, port := hostPort(t, ln)
	p := clashparse.Proxy{
		Name: "s5", Type: "socks5", Server: host, Port: port,
		Extra: map[string]any{"username": "user1", "password": "wrong"},
	}
	d, err := newSocks5Dialer(p)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := d.DialContext(context.Background(), "echo.example:80")
	if err == nil {
		conn.Close()
		t.Fatal("expected auth failure")
	}
	if !strings.Contains(err.Error(), "authentication rejected") {
		t.Fatalf("err = %v", err)
	}
}

// TestSocks5DialerTLS exercises a socks5 node with tls: true.
func TestSocks5DialerTLS(t *testing.T) {
	ln := tls.NewListener(listenLoopback(t), testTLSConfig(t))
	serveSocks5Auth(t, ln, "u", "p")
	host, port := hostPort(t, ln)
	p := clashparse.Proxy{
		Name: "s5t", Type: "socks5", Server: host, Port: port, TLS: true,
		Extra: map[string]any{"username": "u", "password": "p", "skip-cert-verify": true},
	}
	d, err := newSocks5Dialer(p)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := d.DialContext(context.Background(), "echo.example:80")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	conn.Write([]byte("tls"))
	buf := make([]byte, 3)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "tls" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestHTTPDialerAuthEcho(t *testing.T) {
	ln := listenLoopback(t)
	serveOnce(t, ln, func(c net.Conn) error {
		br := bufio.NewReader(c)
		line, err := br.ReadString('\n')
		if err != nil {
			return err
		}
		if !strings.HasPrefix(line, "CONNECT echo.example:80 HTTP/1.1") {
			return errBadRequest(line)
		}
		sawAuth := false
		for {
			h, err := br.ReadString('\n')
			if err != nil {
				return err
			}
			if h == "\r\n" {
				break
			}
			if strings.HasPrefix(h, "Proxy-Authorization: Basic dTpw") {
				sawAuth = true
			}
		}
		if !sawAuth {
			return errBadRequest("missing proxy auth")
		}
		if _, err := c.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
			return err
		}
		_, err = io.Copy(c, br)
		return err
	})
	host, port := hostPort(t, ln)
	p := clashparse.Proxy{
		Name: "h", Type: "http", Server: host, Port: port,
		Extra: map[string]any{"username": "u", "password": "p"},
	}
	d, err := newHTTPDialer(p)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := d.DialContext(context.Background(), "echo.example:80")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	conn.Write([]byte("http"))
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "http" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestHTTPDialerRejectsNon200(t *testing.T) {
	ln := listenLoopback(t)
	serveOnce(t, ln, func(c net.Conn) error {
		br := bufio.NewReader(c)
		for {
			if _, err := br.ReadString('\n'); err != nil {
				return err
			}
			if br.Buffered() == 0 {
				if _, err := c.Write([]byte("HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")); err != nil {
					return err
				}
				return nil
			}
		}
	})
	host, port := hostPort(t, ln)
	p := clashparse.Proxy{Name: "h", Type: "http", Server: host, Port: port}
	d, err := newHTTPDialer(p)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := d.DialContext(context.Background(), "echo.example:80")
	if err == nil {
		conn.Close()
		t.Fatal("expected 407 failure")
	}
	if !strings.Contains(err.Error(), "407") {
		t.Fatalf("err = %v", err)
	}
}

func errBadRequest(msg string) error {
	return &badRequest{msg: msg}
}

type badRequest struct{ msg string }

func (e *badRequest) Error() string { return "bad request: " + e.msg }
