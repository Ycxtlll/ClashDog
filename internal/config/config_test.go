package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
		err  bool
	}{
		{"6h", 6 * time.Hour, false},
		{"30m", 30 * time.Minute, false},
		{"1d", 24 * time.Hour, false},
		{"2.5d", 60 * time.Hour, false},
		{"", 0, true},
		{"abc", 0, true},
	}
	for _, c := range cases {
		got, err := ParseDuration(c.in)
		if c.err && err == nil {
			t.Errorf("ParseDuration(%q): want error", c.in)
			continue
		}
		if !c.err && err != nil {
			t.Errorf("ParseDuration(%q): %v", c.in, err)
			continue
		}
		if !c.err && got != c.want {
			t.Errorf("ParseDuration(%q) = %v want %v", c.in, got, c.want)
		}
	}
}

func TestConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	enabled := true
	in := &Config{
		Proxy:   "http://127.0.0.1:7890",
		Refresh: Refresh{Interval: "4h", OnStart: true},
		Subs: []Subscription{
			{Name: "机场A", URL: "https://a.example.com/sub", Interval: "12h"},
			{Name: "机场B", URL: "https://b.example.com/sub", UA: "clash.meta/1.8", Enabled: &enabled},
		},
	}
	if err := Save(path, in); err != nil {
		t.Fatalf("Save: %v", err)
	}
	out, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if out.Proxy != in.Proxy {
		t.Errorf("proxy = %q", out.Proxy)
	}
	if out.Refresh.Interval != "4h" || !out.Refresh.OnStart {
		t.Errorf("refresh = %+v", out.Refresh)
	}
	if len(out.Subs) != 2 {
		t.Fatalf("subs = %d", len(out.Subs))
	}
	if out.Subs[0].Name != "机场A" || out.Subs[0].Interval != "12h" {
		t.Errorf("sub0 = %+v", out.Subs[0])
	}
	if out.Subs[1].UserAgent() != "clash.meta/1.8" || !out.Subs[1].IsEnabled() {
		t.Errorf("sub1 = %+v", out.Subs[1])
	}
	if out.Subs[0].UserAgent() != DefaultUA {
		t.Errorf("sub0 UA default = %q", out.Subs[0].UserAgent())
	}
}

func TestLoadMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nope.yaml")
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if c.Refresh.Interval != DefaultInterval.String() {
		t.Errorf("default interval = %q", c.Refresh.Interval)
	}
}

func TestSubOps(t *testing.T) {
	c := &Config{}
	idx := c.AddOrUpdate(Subscription{Name: "a", URL: "u1"})
	if idx != 0 {
		t.Errorf("Add idx = %d", idx)
	}
	c.AddOrUpdate(Subscription{Name: "b", URL: "u2"})
	idx = c.AddOrUpdate(Subscription{Name: "a", URL: "u1b"})
	if idx != 0 || c.Subs[0].URL != "u1b" || len(c.Subs) != 2 {
		t.Errorf("update failed: %+v", c.Subs)
	}
	if i, s := c.FindSub("b"); i != 1 || s == nil || s.URL != "u2" {
		t.Errorf("FindSub = %d", i)
	}
	c.Remove("a")
	if len(c.Subs) != 1 || c.Subs[0].Name != "b" {
		t.Errorf("Remove failed: %+v", c.Subs)
	}
	c.Remove("ghost") // no panic
}

func TestIntervalFor(t *testing.T) {
	c := &Config{Refresh: Refresh{Interval: "4h"}}
	if got := c.IntervalFor(Subscription{}); got != 4*time.Hour {
		t.Errorf("default fallback = %v", got)
	}
	if got := c.IntervalFor(Subscription{Interval: "12h"}); got != 12*time.Hour {
		t.Errorf("per-sub = %v", got)
	}
	if got := c.IntervalFor(Subscription{Interval: "garbage"}); got != 4*time.Hour {
		t.Errorf("bad interval fallback = %v", got)
	}
}
