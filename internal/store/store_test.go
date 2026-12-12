package store

import (
	"path/filepath"
	"testing"
	"time"

	"clashdog/internal/clashparse"
)

func TestStateRoundTrip(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "config.yaml"))
	now := time.Now().Truncate(time.Second)
	in := map[string]SubState{
		"机场A": {LastRefresh: now, NodeCount: 42, Quota: clashparse.Quota{Has: true, Total: 100, Download: 30}},
		"机场B": {LastRefresh: now, LastErr: "boom", NodeCount: 0},
	}
	if err := s.SaveState(in); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	out, err := s.LoadState()
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("len = %d", len(out))
	}
	a := out["机场A"]
	if !a.LastRefresh.Equal(now) || a.NodeCount != 42 || a.Quota.Total != 100 || a.Quota.Download != 30 {
		t.Errorf("机场A = %+v", a)
	}
	if out["机场B"].LastErr != "boom" {
		t.Errorf("机场B = %+v", out["机场B"])
	}
}

func TestLoadStateMissing(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "config.yaml"))
	out, err := s.LoadState()
	if err != nil || len(out) != 0 {
		t.Errorf("want empty, got %v err %v", out, err)
	}
}

func TestProfileRoundTrip(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "config.yaml"))
	p := &clashparse.Profile{
		Proxies: []clashparse.Proxy{
			{Name: "🇭🇰 HK 01", Type: "ss", Server: "h.example.com", Port: 8388, LatencyMs: 123, Alive: true},
			{Name: "TKY 02", Type: "vmess", Server: "t.example.com", Port: 443, LatencyMs: -1},
		},
		Groups: []clashparse.Group{{Name: "PROXY", Type: "select", Proxies: []string{"🇭🇰 HK 01", "TKY 02"}}},
		Quota:  clashparse.Quota{Has: true, Total: 999},
	}
	if err := s.SaveProfile("机场 A/b", p); err != nil { // messy name → slug
		t.Fatalf("SaveProfile: %v", err)
	}
	got, ok := s.LoadProfile("机场 A/b")
	if !ok {
		t.Fatal("LoadProfile miss")
	}
	if len(got.Proxies) != 2 || got.Proxies[0].Name != "🇭🇰 HK 01" || got.Proxies[0].LatencyMs != 123 {
		t.Errorf("got = %+v", got)
	}
	if len(got.Groups) != 1 || len(got.Groups[0].Proxies) != 2 {
		t.Errorf("groups = %+v", got.Groups)
	}
	if _, ok := s.LoadProfile("nope"); ok {
		t.Error("missing profile should miss")
	}
}
