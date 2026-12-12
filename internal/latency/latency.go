// Package latency probes node reachability with concurrent TCP dials
// (plus a TLS handshake for TLS-ish nodes) — an approximation of Clash's
// URL test that needs no running clash instance.
package latency

import (
	"context"
	"crypto/tls"
	"net"
	"strconv"
	"sync"
	"time"

	"clashdog/internal/clashparse"
)

// Result is one node probe outcome.
type Result struct {
	Index int
	Name  string
	Ms    int64 // -1 = failed
	OK    bool
}

// TestAll probes every proxy concurrently and streams results to out.
// out is closed by TestAll when all probes finish.
func TestAll(ctx context.Context, proxies []clashparse.Proxy, timeout time.Duration, concurrency int, out chan<- Result) {
	if concurrency <= 0 {
		concurrency = 24
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, p := range proxies {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, p clashparse.Proxy) {
			defer wg.Done()
			defer func() { <-sem }()
			ms, ok := probe(ctx, p, timeout)
			select {
			case out <- Result{Index: i, Name: p.Name, Ms: ms, OK: ok}:
			case <-ctx.Done():
			}
		}(i, p)
	}
	go func() {
		wg.Wait()
		close(out)
	}()
}

func probe(ctx context.Context, p clashparse.Proxy, timeout time.Duration) (int64, bool) {
	if p.Server == "" || p.Port <= 0 {
		return -1, false
	}
	start := time.Now()
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(p.Server, strconv.Itoa(p.Port)))
	if err != nil {
		return -1, false
	}
	defer conn.Close()
	if wantTLS(p) {
		_ = conn.SetDeadline(time.Now().Add(timeout))
		tc := tls.Client(conn, &tls.Config{ServerName: p.Server, InsecureSkipVerify: true})
		if err := tc.Handshake(); err != nil {
			return -1, false
		}
		_ = tc.Close()
	}
	return time.Since(start).Milliseconds(), true
}

func wantTLS(p clashparse.Proxy) bool {
	if p.TLS {
		return true
	}
	switch p.Type {
	case "trojan", "hysteria2", "hy2":
		return true
	}
	return false
}
