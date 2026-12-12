// Package app wires config + store + fetcher + scheduler together and
// owns the core RefreshSub flow used by both the TUI and headless mode.
package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"clashdog/internal/clashparse"
	"clashdog/internal/config"
	"clashdog/internal/proxyd"
	"clashdog/internal/router"
	"clashdog/internal/scheduler"
	"clashdog/internal/store"
	"clashdog/internal/subfetch"
	"clashdog/internal/tunnel"
)

// App is the assembled application.
type App struct {
	Cfg     *config.Config
	Path    string
	Store   *store.Store
	Fetcher *subfetch.Fetcher
	Sched   *scheduler.Manager
	Version string

	proxyMu  sync.Mutex
	proxySrv *proxyd.Server
	proxyErr string

	rulesMu sync.Mutex
	rules   []router.Rule

	connMu sync.Mutex
	conns  []ConnEntry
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
		err := fmt.Errorf("未找到订阅 %q", name)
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
	a.refreshRules()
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

// ConnEntry is one proxied-connection record for the TUI log view.
type ConnEntry struct {
	At      time.Time
	Target  string
	Verdict router.Verdict
	Err     string
}

const maxConnLog = 200

func (a *App) logConn(target string, verdict router.Verdict, err error) {
	e := ConnEntry{At: time.Now(), Target: target, Verdict: verdict}
	if err != nil {
		e.Err = err.Error()
	}
	a.connMu.Lock()
	defer a.connMu.Unlock()
	a.conns = append(a.conns, e)
	if len(a.conns) > maxConnLog {
		a.conns = append([]ConnEntry(nil), a.conns[len(a.conns)-maxConnLog:]...)
	}
}

// RecentConns returns up to n most recent connection records (newest last).
func (a *App) RecentConns(n int) []ConnEntry {
	a.connMu.Lock()
	defer a.connMu.Unlock()
	if n <= 0 || n > len(a.conns) {
		n = len(a.conns)
	}
	out := make([]ConnEntry, n)
	copy(out, a.conns[len(a.conns)-n:])
	return out
}

// ProxyStatus is the TUI-facing view of the mixed-port server.
type ProxyStatus struct {
	Running bool
	Listen  string
	Egress  string
	Err     string
	Conns   int64
}

// StartProxyD starts the mixed-port server from the current config, replacing
// any previous instance. An empty listen address leaves it stopped.
func (a *App) StartProxyD() error {
	a.proxyMu.Lock()
	defer a.proxyMu.Unlock()
	a.refreshRules()
	return a.startProxyLocked()
}

func (a *App) startProxyLocked() error {
	if a.proxySrv != nil {
		a.proxySrv.Close()
		a.proxySrv = nil
	}
	listen := strings.TrimSpace(a.Cfg.Proxyd.Listen)
	if listen == "" {
		a.proxyErr = ""
		return errors.New("代理监听未配置（空 = 关闭）")
	}
	srv, err := proxyd.New(listen, a.dialTarget)
	if err != nil {
		a.proxyErr = err.Error()
		return err
	}
	a.proxySrv = srv
	a.proxyErr = ""
	go func() { _ = srv.Serve() }()
	return nil
}

// dialTarget is the proxyd dial hook: routes by mode + rules, then logs the
// connection so the TUI can show it.
func (a *App) dialTarget(ctx context.Context, target string) (net.Conn, error) {
	mode := a.CurrentMode()
	a.rulesMu.Lock()
	rules := a.rules
	a.rulesMu.Unlock()
	verdict := router.New(mode, rules, nil).Decide(target)
	if verdict == router.VerdictReject {
		a.logConn(target, verdict, router.ErrRejected)
		return nil, router.ErrRejected
	}
	var egress tunnel.Dialer
	if verdict == router.VerdictProxy {
		d, err := a.egressDialer()
		if err != nil {
			a.logConn(target, verdict, err)
			return nil, err
		}
		egress = d
	}
	r := router.New(mode, rules, egress)
	conn, _, err := r.DialContext(ctx, target)
	a.logConn(target, verdict, err)
	return conn, err
}

// CurrentMode returns the configured proxyd mode.
func (a *App) CurrentMode() router.Mode { return router.ParseMode(a.Cfg.Proxyd.Mode) }

// SetMode switches direct/rule/global; it applies on the next dial.
func (a *App) SetMode(m router.Mode) { a.Cfg.Proxyd.Mode = m.Token() }

// refreshRules reloads the rule list from the subscription that provides the
// egress node (or the first cached profile when no egress is pinned).
func (a *App) refreshRules() {
	name := strings.TrimSpace(a.Cfg.Proxyd.Egress)
	var raw []string
	for _, sub := range a.Cfg.Subs {
		prof, ok := a.Store.LoadProfile(sub.Name)
		if !ok || prof == nil {
			continue
		}
		if name == "" {
			raw = prof.Rules
			break
		}
		found := false
		for _, p := range prof.Proxies {
			if p.Name == name {
				found = true
				break
			}
		}
		if found {
			raw = prof.Rules
			break
		}
	}
	a.rulesMu.Lock()
	a.rules = router.ParseRules(raw)
	a.rulesMu.Unlock()
}

// StopProxyD stops the mixed-port server.
func (a *App) StopProxyD() {
	a.proxyMu.Lock()
	defer a.proxyMu.Unlock()
	if a.proxySrv != nil {
		a.proxySrv.Close()
		a.proxySrv = nil
	}
}

func (a *App) egressDialer() (tunnel.Dialer, error) {
	p, err := a.ResolveEgress()
	if err != nil {
		return nil, err
	}
	return tunnel.New(p)
}

// ResolveEgress finds the configured egress node in the cached profiles.
// An empty egress name selects the first cached node.
func (a *App) ResolveEgress() (clashparse.Proxy, error) {
	name := strings.TrimSpace(a.Cfg.Proxyd.Egress)
	for _, sub := range a.Cfg.Subs {
		prof, ok := a.Store.LoadProfile(sub.Name)
		if !ok || prof == nil {
			continue
		}
		for _, p := range prof.Proxies {
			if name == "" || p.Name == name {
				return p, nil
			}
		}
	}
	if name == "" {
		return clashparse.Proxy{}, errors.New("没有可用的出口节点（刷新订阅后重试）")
	}
	return clashparse.Proxy{}, fmt.Errorf("出口节点 %q 不在已缓存的订阅中", name)
}

// SetEgress switches the egress node; it applies on the next dial.
func (a *App) SetEgress(name string) {
	a.Cfg.Proxyd.Egress = strings.TrimSpace(name)
	a.refreshRules()
}

// ProxyStatus reports the running state for the TUI.
func (a *App) ProxyStatus() ProxyStatus {
	a.proxyMu.Lock()
	defer a.proxyMu.Unlock()
	st := ProxyStatus{
		Listen: a.Cfg.Proxyd.Listen,
		Egress: a.Cfg.Proxyd.Egress,
		Err:    a.proxyErr,
	}
	if a.proxySrv != nil {
		st.Running = true
		st.Listen = a.proxySrv.Addr().String()
		st.Conns = a.proxySrv.Conns()
	}
	return st
}

// Close stops the scheduler and the proxy server.
func (a *App) Close() {
	a.Sched.Stop()
	a.StopProxyD()
}
