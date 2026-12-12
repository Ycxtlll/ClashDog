package scheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"clashdog/internal/clashparse"
	"clashdog/internal/config"
	"clashdog/internal/store"
)

func newTestManager(t *testing.T, calls *int32) (*Manager, <-chan Result) {
	results := make(chan Result, 16)
	m := New(results, func(ctx context.Context, name string) (*clashparse.Profile, store.SubState, error) {
		atomic.AddInt32(calls, 1)
		return &clashparse.Profile{Proxies: []clashparse.Proxy{{Name: name}}}, store.SubState{NodeCount: 1}, nil
	})
	return m, m.Results()
}

func TestTickerAndTrigger(t *testing.T) {
	var calls int32
	m, results := newTestManager(t, &calls)
	defer m.Stop()

	m.Apply([]config.Subscription{
		{Name: "a", URL: "u", Interval: "50ms"},
		{Name: "b", URL: "u", Interval: "1h"},
		{Name: "off", URL: "u", Interval: "50ms", Enabled: boolPtr(false)},
	})

	// the 50ms job fires on its own
	select {
	case r := <-results:
		if r.Sub != "a" {
			t.Errorf("first result = %q", r.Sub)
		}
		if r.Err != nil || r.Profile == nil || len(r.Profile.Proxies) != 1 {
			t.Errorf("result = %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ticker never fired")
	}

	// manual trigger of the hourly job works immediately
	m.Trigger("b")
	select {
	case r := <-results:
		if r.Sub != "b" {
			t.Errorf("trigger result = %q", r.Sub)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trigger never produced a result")
	}

	// next times: a and b scheduled, off excluded
	nexts := m.NextTimes()
	if _, ok := nexts["a"]; !ok {
		t.Error("a missing from next times")
	}
	if _, ok := nexts["off"]; ok {
		t.Error("disabled sub should have no job")
	}

	// apply with sub removed → job gone
	m.Apply([]config.Subscription{{Name: "b", URL: "u", Interval: "1h"}})
	nexts = m.NextTimes()
	if _, ok := nexts["a"]; ok {
		t.Error("a should have been removed")
	}
	if atomic.LoadInt32(&calls) < 2 {
		t.Errorf("calls = %d", calls)
	}
}

func boolPtr(b bool) *bool { return &b }
