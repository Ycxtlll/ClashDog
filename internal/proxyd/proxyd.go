// Package proxyd is the mixed-port proxy server: it sniffs the first byte of
// each client connection (0x05 → SOCKS5, anything else → HTTP) and relays the
// connection through the selected outbound node via a DialFunc.
package proxyd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DialFunc opens a connection to target ("host:port") through the outbound
// node. app resolves the node + tunnel.Dialer and passes this function in.
type DialFunc func(ctx context.Context, target string) (net.Conn, error)

// Server is a mixed-port (HTTP CONNECT + SOCKS5) proxy listener.
type Server struct {
	ln     net.Listener
	dial   DialFunc
	ctx    context.Context
	cancel context.CancelFunc
	closed atomic.Bool
	total  atomic.Int64
	active atomic.Int64
	failed atomic.Int64

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	wg    sync.WaitGroup
}

// New starts listening on addr.
func New(addr string, dial DialFunc) (*Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("proxyd: listen %s: %w", addr, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{ln: ln, dial: dial, ctx: ctx, cancel: cancel, conns: map[net.Conn]struct{}{}}, nil
}

// Addr returns the bound address (useful when New was given ":0").
func (s *Server) Addr() net.Addr { return s.ln.Addr() }

// Conns reports the number of currently open client connections.
func (s *Server) Conns() int64 { return s.active.Load() }

// Total reports how many client connections have been accepted.
func (s *Server) Total() int64 { return s.total.Load() }

// Failed reports how many relays ended in a dial/parse error.
func (s *Server) Failed() int64 { return s.failed.Load() }

// Serve accepts connections until Close, then returns nil.
func (s *Server) Serve() error {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			if s.closed.Load() {
				s.wg.Wait()
				return nil
			}
			return err
		}
		s.track(c)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(c)
		}()
	}
}

// Close stops the listener and tears down every live connection.
func (s *Server) Close() error {
	if s.closed.Swap(true) {
		return nil
	}
	s.cancel()
	err := s.ln.Close()
	s.mu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	return err
}

func (s *Server) track(c net.Conn) {
	s.mu.Lock()
	s.conns[c] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) untrack(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}

func (s *Server) handle(c net.Conn) {
	defer func() {
		c.Close()
		s.untrack(c)
	}()
	s.total.Add(1)
	s.active.Add(1)
	defer s.active.Add(-1)

	br := bufio.NewReader(c)
	first, err := br.Peek(1)
	if err != nil {
		return
	}
	var herr error
	if first[0] == 0x05 {
		herr = s.handleSOCKS5(c, br)
	} else {
		herr = s.handleHTTP(c, br)
	}
	if herr != nil {
		s.failed.Add(1)
	}
}

// ---------------------------------------------------------------- SOCKS5

func (s *Server) handleSOCKS5(c net.Conn, br *bufio.Reader) error {
	var greeting [2]byte
	if _, err := io.ReadFull(br, greeting[:]); err != nil {
		return err
	}
	if greeting[0] != 5 {
		return errors.New("proxyd: bad socks version")
	}
	methods := make([]byte, int(greeting[1]))
	if _, err := io.ReadFull(br, methods); err != nil {
		return err
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return err
	}

	var req [4]byte
	if _, err := io.ReadFull(br, req[:]); err != nil {
		return err
	}
	if req[0] != 5 {
		return errors.New("proxyd: bad socks request version")
	}
	if req[1] != 1 { // CONNECT only
		socksReply(c, 7) // command not supported
		return fmt.Errorf("proxyd: unsupported socks command %d", req[1])
	}
	target, err := readAddrPort(br, req[3])
	if err != nil {
		socksReply(c, 8) // address type not supported
		return err
	}
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	remote, err := s.dial(ctx, target)
	cancel()
	if err != nil {
		socksReply(c, 5) // connection refused
		return err
	}
	if _, err := c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		remote.Close()
		return err
	}
	relay(c, br, remote)
	return nil
}

func socksReply(c net.Conn, code byte) {
	c.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0})
}

// readAddrPort reads a SOCKS address given its already-consumed ATYP and
// returns "host:port".
func readAddrPort(br *bufio.Reader, atyp byte) (string, error) {
	var host string
	switch atyp {
	case 1:
		ip := make([]byte, 4)
		if _, err := io.ReadFull(br, ip); err != nil {
			return "", err
		}
		host = net.IP(ip).String()
	case 3:
		n, err := br.ReadByte()
		if err != nil {
			return "", err
		}
		name := make([]byte, int(n))
		if _, err := io.ReadFull(br, name); err != nil {
			return "", err
		}
		host = string(name)
	case 4:
		ip := make([]byte, 16)
		if _, err := io.ReadFull(br, ip); err != nil {
			return "", err
		}
		host = net.IP(ip).String()
	default:
		return "", fmt.Errorf("proxyd: unsupported address type %d", atyp)
	}
	var pb [2]byte
	if _, err := io.ReadFull(br, pb[:]); err != nil {
		return "", err
	}
	return net.JoinHostPort(host, strconv.Itoa(int(pb[0])<<8|int(pb[1]))), nil
}

// ---------------------------------------------------------------- HTTP

func (s *Server) handleHTTP(c net.Conn, br *bufio.Reader) error {
	line, err := br.ReadString('\n')
	if err != nil {
		return err
	}
	fields := strings.Fields(line)
	if len(fields) < 3 {
		httpError(c, "400 Bad Request")
		return errors.New("proxyd: bad http request line")
	}
	method := strings.ToUpper(fields[0])
	target := fields[1]
	// Drain the header block.
	for {
		l, err := br.ReadString('\n')
		if err != nil {
			return err
		}
		if l == "\r\n" || l == "\n" {
			break
		}
	}
	if method != "CONNECT" {
		httpError(c, "501 Not Implemented")
		return errors.New("proxyd: only CONNECT is supported")
	}
	if !strings.Contains(target, ":") {
		target += ":80"
	}
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	remote, err := s.dial(ctx, target)
	cancel()
	if err != nil {
		httpError(c, "502 Bad Gateway")
		return err
	}
	if _, err := io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		remote.Close()
		return err
	}
	relay(c, br, remote)
	return nil
}

func httpError(c net.Conn, status string) {
	io.WriteString(c, "HTTP/1.1 "+status+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
}

// relay copies both directions until either side closes, then tears both down.
func relay(c net.Conn, client *bufio.Reader, remote net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(remote, client)
		done <- struct{}{}
	}()
	go func() {
		io.Copy(c, remote)
		done <- struct{}{}
	}()
	<-done
	c.Close()
	remote.Close()
	<-done
}
