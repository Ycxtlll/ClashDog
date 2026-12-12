// Package subfetch fetches subscription URLs over HTTP(S), optionally
// through a configured http/https/socks5 proxy, and parses the
// subscription-userinfo quota header.
package subfetch

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"clashdog/internal/clashparse"
)

const maxBody = 64 << 20 // 64 MiB safety cap

// Fetcher performs subscription HTTP requests.
type Fetcher struct {
	client *http.Client
}

// NewFetcher builds a fetcher. proxyURL may be empty (direct connection)
// or http://host:port, https://host:port, socks5://host:port.
func NewFetcher(proxyURL string, timeout time.Duration) (*Fetcher, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if s := strings.TrimSpace(proxyURL); s != "" {
		u, err := url.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy %q: %w", s, err)
		}
		switch u.Scheme {
		case "http", "https", "socks5":
		default:
			return nil, fmt.Errorf("unsupported proxy scheme %q (want http/https/socks5)", u.Scheme)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &Fetcher{client: &http.Client{Timeout: timeout, Transport: tr}}, nil
}

// Response is a fetched subscription body plus its headers.
type Response struct {
	Body       []byte
	Header     http.Header
	StatusCode int
	FinalURL   string
}

// Fetch performs a GET with the given UA and extra headers.
func (f *Fetcher) Fetch(ctx context.Context, rawURL, ua string, headers map[string]string) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if ua == "" {
		ua = "clashdog"
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if resp.StatusCode >= 400 {
		snip := string(body)
		if len(snip) > 200 {
			snip = snip[:200]
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(snip))
	}
	return &Response{
		Body:       body,
		Header:     resp.Header,
		StatusCode: resp.StatusCode,
		FinalURL:   resp.Request.URL.String(),
	}, nil
}

// ParseUserInfo parses a subscription-userinfo header such as
// "upload=1; download=2; total=3; expire=1735689600".
func ParseUserInfo(header http.Header) (clashparse.Quota, bool) {
	v := header.Get("subscription-userinfo")
	if strings.TrimSpace(v) == "" {
		return clashparse.Quota{}, false
	}
	var q clashparse.Quota
	found := false
	for _, part := range strings.Split(v, ";") {
		k, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(val), 10, 64)
		if err != nil {
			continue
		}
		found = true
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "upload":
			q.Upload = n
		case "down", "download":
			q.Download = n
		case "total":
			q.Total = n
		case "expire":
			e := int64(n)
			if e > 4102444800 { // year 2100 in seconds → millisecond variant
				e /= 1000
			}
			q.Expire = e
		}
	}
	q.Has = found
	return q, found
}