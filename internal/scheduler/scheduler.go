// Package scheduler runs one ticker per subscription and pushes refresh
// results to a channel consumed by the TUI.
package scheduler

import (
	"context"
	"sync"
	"time"

	"clashdog/internal/clashparse"
	"clashdog/internal/config"
	"clashdog/internal/store"
)

// Result is one subscription refresh outcome.
type Result struct {
	Sub     string
	At      time.Time
	Profile *clashparse.Profile
	State   store.SubState
	Err     error
}

// Manager owns per-subscription refresh jobs.
type Manager struct {
	mu      sync.Mutex
	jobs    map[string]*job
	do      func(ctx context.Context, name string) (*clashparse.Profile, store.SubState, error)
	results chan Result
}

type job struct {
	name     string
	interval time.Duration
	next     time.Time
	ctx      context.Context
	cancel   context.CancelFunc
}

// New creates a manager. do performs the actual fetch+parse+persist for a
// subscription name; results is the buffered output channel.
func New(results chan Result, do func(ctx context.Context, name string) (*clashparse.Profile, store.SubState, error)) *Manager {
	return &Manager{jobs: map[string]*job{}, do: do, results: results}
}

// Results exposes the result channel.
func (m *Manager) Results() <-chan Result { return m.results }

// Apply syncs jobs with the subscription list: adds new enabled subs,
// removes gone/disabled ones, restarts changed intervals.
func (m *Manager) Apply(subs []config.Subscription) {
	m.mu.Lock()
	defer m.mu.Unlock()

	want := map[string]time.Duration{}
	for _, s := range subs {
		if !s.IsEnabled() {
			continue
		}
		want[s.Name] = s.IntervalDur(config.DefaultInterval)
	}
	for name, j := range m.jobs {
		iv, ok := want[name]
		if !ok || j.interval != iv {
			j.cancel()
			delete(m.jobs, name)
		}
	}
	for name, iv := range want {
		if _, ok := m.jobs[name]; !ok {
			m.startLocked(name, iv)
		}
	}
}

func (m *Manager) startLocked(name string, iv time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{name: name, interval: iv, next: time.Now().Add(iv), ctx: ctx, cancel: cancel}
	m.jobs[name] = j
	go m.loop(j)
}

func (m *Manager) loop(j *job) {
	t := time.NewTicker(j.interval)
	defer t.Stop()
	for {
		select {
		case <-j.ctx.Done():
			return
		case now := <-t.C:
			m.mu.Lock()
			if cur, ok := m.jobs[j.name]; ok && cur == j {
				j.next = now.Add(j.interval)
			}
			m.mu.Unlock()
			m.run(j.name)
		}
	}
}

func (m *Manager) run(name string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		prof, st, err := m.do(ctx, name)
		m.push(Result{Sub: name, At: time.Now(), Profile: prof, State: st, Err: err})
	}()
}

// Trigger runs an immediate refresh for one subscription (works even for
// subs without a ticker job, e.g. disabled ones).
func (m *Manager) Trigger(name string) { m.run(name) }

func (m *Manager) push(r Result) {
	select {
	case m.results <- r:
	default: // channel full: drop rather than block a scheduler goroutine
	}
}

// NextTimes returns each job's next scheduled refresh time.
func (m *Manager) NextTimes() map[string]time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]time.Time, len(m.jobs))
	for n, j := range m.jobs {
		out[n] = j.next
	}
	return out
}

// Stop cancels all jobs.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		j.cancel()
	}
	m.jobs = map[string]*job{}
}
