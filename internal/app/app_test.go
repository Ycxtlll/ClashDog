package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"clashdog/internal/config"
	"clashdog/internal/router"
)

const subYAML = `port: 7890
proxies:
  - name: HK 01
    type: ss
    server: hk1.example.com
    port: 8388
  - name: TKY 02
    type: vmess
    server: tk.example.com
    port: 443
proxy-groups:
  - name: PROXY
    type: select
    proxies: [HK 01, TKY 02]
`

func TestRefreshSubEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("subscription-userinfo", "upload=100; download=900; total=1073741824; expire=1767225600")
		_, _ = w.Write([]byte(subYAML))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "config.yaml")
	err := config.Save(path, &config.Config{
		Subs: []config.Subscription{{Name: "测试机场", URL: srv.URL, Interval: "1h"}},
	})
	if err != nil {
		t.Fatalf("Save config: %v", err)
	}

	a, err := New(path, "test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer a.Close()

	prof, st, err := a.RefreshSub(context.Background(), "测试机场")
	if err != nil {
		t.Fatalf("RefreshSub: %v", err)
	}
	if len(prof.Proxies) != 2 || len(prof.Groups) != 1 {
		t.Errorf("profile = %+v", prof)
	}
	if !prof.Quota.Has || prof.Quota.Total != 1073741824 || prof.Quota.Expire != 1767225600 {
		t.Errorf("quota = %+v", prof.Quota)
	}
	if st.NodeCount != 2 || st.LastErr != "" || st.LastRefresh.IsZero() {
		t.Errorf("state = %+v", st)
	}

	// cached profile exists
	cached, ok := a.Store.LoadProfile("测试机场")
	if !ok || len(cached.Proxies) != 2 {
		t.Error("profile cache miss")
	}

	// error path: unreachable URL
	a.Cfg.Subs[0].URL = "http://127.0.0.1:1/nope"
	_, st, err = a.RefreshSub(context.Background(), "测试机场")
	if err == nil {
		t.Fatal("want fetch error")
	}
	if st.LastErr == "" {
		t.Error("state should carry the error")
	}

	// unknown sub
	if _, _, err = a.RefreshSub(context.Background(), "ghost"); err == nil {
		t.Error("want not-found error")
	}
}

func TestSetProxyRebuilds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(path, &config.Config{}); err != nil {
		t.Fatal(err)
	}
	a, err := New(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.SetProxy("socks5://127.0.0.1:1080"); err != nil {
		t.Fatalf("SetProxy: %v", err)
	}
	if a.Cfg.Proxy != "socks5://127.0.0.1:1080" {
		t.Errorf("proxy = %q", a.Cfg.Proxy)
	}
	if err := a.SetProxy("bogus://x"); err == nil {
		t.Error("bad scheme should fail")
	}
}

func TestDialTargetModesAndConnLog(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(path, &config.Config{}); err != nil {
		t.Fatal(err)
	}
	a, err := New(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	a.SetMode(router.ModeDirect)
	conn, err := a.dialTarget(context.Background(), ln.Addr().String())
	if err != nil {
		t.Fatalf("direct dial: %v", err)
	}
	conn.Close()

	entries := a.RecentConns(10)
	if len(entries) != 1 || entries[0].Verdict != router.VerdictDirect || entries[0].Target != ln.Addr().String() {
		t.Fatalf("entries = %+v", entries)
	}

	a.SetMode(router.ModeRule)
	a.rulesMu.Lock()
	a.rules = router.ParseRules([]string{"MATCH,REJECT"})
	a.rulesMu.Unlock()
	if _, err := a.dialTarget(context.Background(), "example.com:443"); !errors.Is(err, router.ErrRejected) {
		t.Fatalf("reject dial err = %v", err)
	}
	entries = a.RecentConns(10)
	if len(entries) != 2 || entries[1].Verdict != router.VerdictReject {
		t.Fatalf("entries = %+v", entries)
	}

	// global mode with no cached egress: the dial fails and is logged.
	a.SetMode(router.ModeGlobal)
	if _, err := a.dialTarget(context.Background(), "example.com:443"); err == nil {
		t.Fatal("global mode without egress should fail")
	}
	entries = a.RecentConns(10)
	if len(entries) != 3 || entries[2].Err == "" {
		t.Fatalf("egress error not logged: %+v", entries)
	}
}
