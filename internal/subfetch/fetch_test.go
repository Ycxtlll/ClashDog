package subfetch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFetchAndUserInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != "testua/1.0" {
			t.Errorf("UA = %q", got)
		}
		if got := r.Header.Get("X-Custom"); got != "yes" {
			t.Errorf("X-Custom = %q", got)
		}
		w.Header().Set("subscription-userinfo", "upload=100; download=900; total=1073741824; expire=1767225600")
		_, _ = w.Write([]byte("port: 7890\nproxies:\n  - name: n1\n    type: ss\n    server: h\n    port: 1\n"))
	}))
	defer srv.Close()

	f, err := NewFetcher("", 10*time.Second)
	if err != nil {
		t.Fatalf("NewFetcher: %v", err)
	}
	res, err := f.Fetch(context.Background(), srv.URL, "testua/1.0", map[string]string{"X-Custom": "yes"})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(res.Body) == 0 {
		t.Fatal("empty body")
	}
	q, ok := ParseUserInfo(res.Header)
	if !ok {
		t.Fatal("no quota parsed")
	}
	if q.Upload != 100 || q.Download != 900 || q.Total != 1073741824 || q.Expire != 1767225600 {
		t.Errorf("quota = %+v", q)
	}
}

func TestParseUserInfoMillisecondExpire(t *testing.T) {
	h := http.Header{}
	h.Set("subscription-userinfo", "upload=1; download=2; total=3; expire=1767225600000")
	q, ok := ParseUserInfo(h)
	if !ok {
		t.Fatal("want ok")
	}
	if q.Expire != 1767225600 {
		t.Errorf("expire = %d (want seconds)", q.Expire)
	}
}

func TestParseUserInfoEmpty(t *testing.T) {
	if _, ok := ParseUserInfo(http.Header{}); ok {
		t.Error("empty header should not yield quota")
	}
}

func TestNewFetcherProxyValidation(t *testing.T) {
	if _, err := NewFetcher("", time.Second); err != nil {
		t.Errorf("empty proxy: %v", err)
	}
	if _, err := NewFetcher("socks5://127.0.0.1:1080", time.Second); err != nil {
		t.Errorf("socks5: %v", err)
	}
	if _, err := NewFetcher("http://127.0.0.1:7890", time.Second); err != nil {
		t.Errorf("http: %v", err)
	}
	if _, err := NewFetcher("ftp://127.0.0.1", time.Second); err == nil {
		t.Error("ftp scheme should fail")
	}
}

func TestFetchThroughHTTPProxy(t *testing.T) {
	// The test server acts as both origin and proxy: it records the
	// absolute request URL the client sent and answers directly.
	var seen string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.String()
		_, _ = w.Write([]byte("ok"))
	}))
	defer proxy.Close()

	f, err := NewFetcher(proxy.URL, 10*time.Second)
	if err != nil {
		t.Fatalf("NewFetcher: %v", err)
	}
	res, err := f.Fetch(context.Background(), "http://origin.example.com/sub?x=1", "ua", nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(res.Body) != "ok" {
		t.Errorf("body = %q", res.Body)
	}
	if seen != "http://origin.example.com/sub?x=1" {
		t.Errorf("proxy saw URL = %q", seen)
	}
}

func TestFetchHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte("forbidden by panel"))
	}))
	defer srv.Close()
	f, _ := NewFetcher("", 10*time.Second)
	_, err := f.Fetch(context.Background(), srv.URL, "ua", nil)
	if err == nil {
		t.Fatal("want error")
	}
}
