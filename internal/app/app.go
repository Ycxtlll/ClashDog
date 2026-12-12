// Package app wires config + store + fetcher + scheduler together and
// owns the core RefreshSub flow used by both the TUI and headless mode.
package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"clashdog/internal/clashparse"
	"clashdog/internal/config"
	"clashdog/internal/scheduler"
	"clashdog/internal/store"
	"clashdog/internal/subfetch"
)

// App is the assembled application.
type App struct {
	Cfg     *config.Config
	Path    string
	Store   *store.Store
	Fetcher *subfetch.Fetcher
	Sched   *scheduler.Manager
	Version string
}

// New loads config and builds the app.
func New(path, version string) (*App, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	a := &App{Cfg: cfg, Path: path, Store: store.New(path), Version: version}
	if err := a.rebuildFetcher(); err != nil {
		return nil, err
	}
	results := make(chan scheduler.Result, 256)
	a.Sched = scheduler.New(results, a.RefreshSub)
	a.Sched.Apply(cfg.Subs)
	return a, nil
}

// Results exposes the scheduler result channel.
func (a *App) Results() <-chan scheduler.Result { return a.Sched.Results() }

func (a *App) rebuildFetcher() error {
	f, err := subfetch.NewFetcher(a.Cfg.Proxy, 90*time.Second)
	if err != nil {
		return err
	}
	a.Fetcher = f
	return nil
}

// RefreshSub fetches one subscription, parses it, reads the quota header
// and persists profile + state. It is both the scheduler callback and the
// headless entry point.
func (a *App) RefreshSub(ctx context.Context, name string) (*clashparse.Profile, store.SubState, error) {
	_, sub := a.Cfg.FindSub(name)
	if sub == nil {
		err := fmt.Errorf("subscription %q not found", name)
		st := store.SubState{LastRefresh: time.Now(), LastErr: err.Error()}
		a.persistState(name, st)
		return nil, st, err
	}
	res, err := a.Fetcher.Fetch(ctx, sub.URL, sub.UserAgent(), sub.Headers)
	if err != nil {
		st := store.SubState{LastRefresh: time.Now(), LastErr: err.Error()}
		a.persistState(name, st)
		return nil, st, err
	}
	prof, err := clashparse.Parse(res.Body)
	if err != nil {
		st := store.SubState{LastRefresh: time.Now(), LastErr: fmt.Sprintf("parse: %v", err)}
		a.persistState(name, st)
		return nil, st, err
	}
	if q, ok := subfetch.ParseUserInfo(res.Header); ok {
		prof.Quota = q
	}
	st := store.SubState{
		LastRefresh: time.Now(),
		NodeCount:   len(prof.Proxies),
		Quota:       prof.Quota,
	}
	_ = a.Store.SaveProfile(name, prof)
	a.persistState(name, st)
	return prof, st, nil
}

func (a *App) persistState(name string, st store.SubState) {
	m, _ := a.Store.LoadState()
	if m == nil {
		m = map[string]store.SubState{}
	}
	m[name] = st
	_ = a.Store.SaveState(m)
}

// SaveConfig persists the current config.
func (a *App) SaveConfig() error { return config.Save(a.Path, a.Cfg) }

// SyncSubs re-applies scheduler jobs after config changes.
func (a *App) SyncSubs() { a.Sched.Apply(a.Cfg.Subs) }

// SetProxy updates the global proxy and rebuilds the fetcher.
func (a *App) SetProxy(p string) error {
	a.Cfg.Proxy = strings.TrimSpace(p)
	return a.rebuildFetcher()
}

// Close stops the scheduler.
func (a *App) Close() { a.Sched.Stop() }