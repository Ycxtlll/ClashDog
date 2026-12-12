// Package ui implements the Bubble Tea TUI.
package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"clashdog/internal/app"
	"clashdog/internal/clashparse"
	"clashdog/internal/config"
	"clashdog/internal/latency"
	"clashdog/internal/scheduler"
	"clashdog/internal/store"
)

type viewKind int

const (
	viewHome viewKind = iota
	viewDetail
	viewForm
	viewHelp
	viewConfirmDelete
	viewProxy
)

// ---------------------------------------------------------------- messages

type tickMsg time.Time
type resultMsg scheduler.Result
type latencyResultMsg latency.Result
type latencyDoneMsg struct{}

// SubView is the UI-side mirror of one subscription.
type SubView struct {
	Sub      config.Subscription
	State    store.SubState
	Profile  *clashparse.Profile
	Fetching bool
}

type formModel struct {
	editing  bool
	focus    int
	fields   []textinput.Model // 0=name 1=url 2=ua 3=interval
	origName string
}

// Model is the root Bubble Tea model.
type Model struct {
	app     *app.App
	subs    []*SubView
	version string

	cursor int
	view   viewKind

	// detail
	detailSub  int
	detailCur  int
	filtering  bool
	filter     string
	filterIn   textinput.Model
	testing    bool
	testSub    int
	testDone   int
	testOK     int
	testTotal  int
	testCh     chan latency.Result
	testCancel context.CancelFunc

	// form / confirm
	form       formModel
	pendingDel int

	// proxy settings
	proxyIn    textinput.Model
	intervalIn textinput.Model
	proxyFocus int

	width, height int
	status        string
	statusAt      time.Time
	now           time.Time
	nextTimes     map[string]time.Time
}

// New builds the model from an assembled app.
func New(a *app.App) *Model {
	m := &Model{
		app:       a,
		version:   a.Version,
		now:       time.Now(),
		nextTimes: a.Sched.NextTimes(),
	}
	m.filterIn = textinput.New()
	m.filterIn.Prompt = "/ "
	m.filterIn.CharLimit = 64

	m.proxyIn = textinput.New()
	m.proxyIn.Prompt = "  "
	m.proxyIn.Placeholder = "http://127.0.0.1:7890  (empty = direct)"
	m.proxyIn.CharLimit = 256

	m.intervalIn = textinput.New()
	m.intervalIn.Prompt = "  "
	m.intervalIn.Placeholder = "6h"
	m.intervalIn.CharLimit = 16

	states, _ := a.Store.LoadState()
	for _, sub := range a.Cfg.Subs {
		sv := &SubView{Sub: sub}
		if st, ok := states[sub.Name]; ok {
			sv.State = st
		}
		if p, ok := a.Store.LoadProfile(sub.Name); ok {
			sv.Profile = p
		}
		m.subs = append(m.subs, sv)
	}
	if a.Cfg.Refresh.OnStart {
		for _, sv := range m.subs {
			if sv.Sub.IsEnabled() {
				sv.Fetching = true
				a.Sched.Trigger(sv.Sub.Name)
			}
		}
	}
	return m
}

// Init starts the clock tick and the scheduler-result listener.
func (m Model) Init() tea.Cmd {
	return tea.Batch(tick(), m.waitResult())
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *Model) waitResult() tea.Cmd {
	ch := m.app.Results()
	return func() tea.Msg {
		r, ok := <-ch
		if !ok {
			return nil
		}
		return resultMsg(r)
	}
}

func (m *Model) waitLatency() tea.Cmd {
	ch := m.testCh
	return func() tea.Msg {
		r, ok := <-ch
		if !ok {
			return latencyDoneMsg{}
		}
		return latencyResultMsg(r)
	}
}

// ---------------------------------------------------------------- Update

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		m.now = time.Time(msg)
		m.nextTimes = m.app.Sched.NextTimes()
		return m, tick()
	case resultMsg:
		return m.handleResult(msg)
	case latencyResultMsg:
		return m.handleLatencyResult(msg)
	case latencyDoneMsg:
		return m.handleLatencyDone()
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) handleResult(msg resultMsg) (tea.Model, tea.Cmd) {
	m.nextTimes = m.app.Sched.NextTimes()
	for _, sv := range m.subs {
		if sv.Sub.Name != msg.Sub {
			continue
		}
		if i, s := m.app.Cfg.FindSub(msg.Sub); i >= 0 {
			sv.Sub = *s
		}
		sv.Fetching = false
		sv.State = msg.State
		if msg.Err == nil && msg.Profile != nil {
			sv.Profile = msg.Profile
			q := msg.Profile.Quota
			extra := fmt.Sprintf("%d nodes", len(msg.Profile.Proxies))
			if q.Has && q.Total > 0 {
				extra += fmt.Sprintf(", used %s/%s (%.0f%%)",
					clashparse.FormatBytes(q.Used()), clashparse.FormatBytes(q.Total), q.Percent())
			}
			m.setStatus(fmt.Sprintf("%s refreshed · %s", msg.Sub, extra))
		} else {
			m.setStatus(fmt.Sprintf("%s failed: %v", msg.Sub, msg.Err))
		}
		break
	}
	m.clampDetail()
	return m, m.waitResult()
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	switch m.view {
	case viewHelp:
		m.view = viewHome
		return m, nil
	case viewConfirmDelete:
		switch msg.String() {
		case "y", "Y", "enter":
			return m.doDelete()
		default:
			m.view = viewHome
			return m, nil
		}
	case viewProxy:
		return m.updateProxy(msg)
	case viewForm:
		return m.updateForm(msg)
	case viewDetail:
		return m.updateDetail(msg)
	default:
		return m.updateHome(msg)
	}
}

// ---------------------------------------------------------------- home

func (m Model) updateHome(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := len(m.subs)
	switch msg.String() {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < n-1 {
			m.cursor++
		}
	case "enter":
		if n > 0 {
			m.detailSub = m.cursor
			m.detailCur = 0
			m.filter = ""
			m.view = viewDetail
			m.clampDetail()
		}
	case "r":
		if n > 0 {
			m.triggerRefresh(m.cursor)
		}
	case "R":
		for i, sv := range m.subs {
			if sv.Sub.IsEnabled() {
				m.triggerRefresh(i)
			}
		}
	case "a":
		return m.openForm(-1)
	case "e":
		if n > 0 {
			return m.openForm(m.cursor)
		}
	case "d":
		if n > 0 {
			m.pendingDel = m.cursor
			m.view = viewConfirmDelete
		}
	case "s":
		return m.openProxy()
	case "?", "h":
		m.view = viewHelp
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m *Model) triggerRefresh(i int) {
	if i < 0 || i >= len(m.subs) {
		return
	}
	sv := m.subs[i]
	sv.Fetching = true
	m.app.Sched.Trigger(sv.Sub.Name)
	m.setStatus("refreshing " + sv.Sub.Name + " ...")
}

// ---------------------------------------------------------------- detail

func (m Model) updateDetail(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.filtering {
		switch msg.String() {
		case "enter":
			m.filter = strings.TrimSpace(m.filterIn.Value())
			m.filtering = false
			m.detailCur = 0
			return m, nil
		case "esc":
			m.filtering = false
			m.filterIn.SetValue(m.filter)
			return m, nil
		default:
			var cmd tea.Cmd
			m.filterIn, cmd = m.filterIn.Update(msg)
			return m, cmd
		}
	}
	vis := m.visibleProxies()
	switch msg.String() {
	case "up", "k":
		if m.detailCur > 0 {
			m.detailCur--
		}
	case "down", "j":
		if m.detailCur < len(vis)-1 {
			m.detailCur++
		}
	case "pgup":
		m.detailCur -= 10
	case "pgdown":
		m.detailCur += 10
	case "home":
		m.detailCur = 0
	case "end":
		m.detailCur = len(vis) - 1
	case "/":
		m.filtering = true
		m.filterIn.SetValue(m.filter)
		return m, m.filterIn.Focus()
	case "t":
		return m.startLatency()
	case "r":
		m.triggerRefresh(m.detailSub)
	case "e":
		return m.openForm(m.detailSub)
	case "d":
		m.pendingDel = m.detailSub
		m.view = viewConfirmDelete
	case "esc", "q":
		m.cursor = m.detailSub
		m.view = viewHome
	}
	m.clampDetail()
	return m, nil
}

func (m *Model) visibleProxies() []int {
	if m.detailSub >= len(m.subs) {
		return nil
	}
	sv := m.subs[m.detailSub]
	if sv.Profile == nil {
		return nil
	}
	f := strings.ToLower(m.filter)
	var out []int
	for i, p := range sv.Profile.Proxies {
		if f == "" || strings.Contains(strings.ToLower(p.Name), f) {
			out = append(out, i)
		}
	}
	return out
}

func (m *Model) clampDetail() {
	vis := m.visibleProxies()
	if m.detailCur >= len(vis) {
		m.detailCur = len(vis) - 1
	}
	if m.detailCur < 0 {
		m.detailCur = 0
	}
}

func (m Model) startLatency() (tea.Model, tea.Cmd) {
	sv := m.subs[m.detailSub]
	if m.testing || sv.Profile == nil || len(sv.Profile.Proxies) == 0 {
		return m, nil
	}
	m.testing = true
	m.testSub = m.detailSub
	m.testDone, m.testOK = 0, 0
	m.testTotal = len(sv.Profile.Proxies)
	ctx, cancel := context.WithCancel(context.Background())
	m.testCancel = cancel
	m.testCh = make(chan latency.Result, m.testTotal+1)
	go latency.TestAll(ctx, sv.Profile.Proxies, 5*time.Second, 24, m.testCh)
	m.setStatus(fmt.Sprintf("testing latency of %d nodes ...", m.testTotal))
	return m, m.waitLatency()
}

func (m *Model) handleLatencyResult(msg latencyResultMsg) (tea.Model, tea.Cmd) {
	if m.testing && m.testSub < len(m.subs) {
		sv := m.subs[m.testSub]
		m.testDone++
		if sv.Profile != nil && msg.Index < len(sv.Profile.Proxies) {
			p := &sv.Profile.Proxies[msg.Index]
			p.LatencyMs, p.Alive = msg.Ms, msg.OK
			if msg.OK {
				m.testOK++
			}
		}
	}
	return m, m.waitLatency()
}

func (m *Model) handleLatencyDone() (tea.Model, tea.Cmd) {
	if m.testing && m.testSub < len(m.subs) {
		sv := m.subs[m.testSub]
		m.testing = false
		if m.testCancel != nil {
			m.testCancel()
			m.testCancel = nil
		}
		if sv.Profile != nil {
			_ = m.app.Store.SaveProfile(sv.Sub.Name, sv.Profile)
		}
		m.setStatus(fmt.Sprintf("latency test done: %d/%d alive", m.testOK, m.testTotal))
	}
	return m, nil
}

// ---------------------------------------------------------------- form

func (m Model) openForm(idx int) (tea.Model, tea.Cmd) {
	f := formModel{}
	placeholders := []string{"subscription name", "https://example.com/sub?token=…", "User-Agent (optional)", "interval e.g. 6h / 12h / 1d"}
	f.fields = make([]textinput.Model, 4)
	for i := range f.fields {
		f.fields[i] = textinput.New()
		f.fields[i].Prompt = "  "
		f.fields[i].CharLimit = 512
		f.fields[i].Placeholder = placeholders[i]
	}
	f.editing = idx >= 0
	if f.editing {
		sv := m.subs[idx]
		f.origName = sv.Sub.Name
		f.fields[0].SetValue(sv.Sub.Name) // shown locked: focus skips it, submit uses origName
		f.fields[1].SetValue(sv.Sub.URL)
		f.fields[2].SetValue(sv.Sub.UA)
		f.fields[3].SetValue(sv.Sub.Interval)
		f.focus = 1
	}
	m.form = f
	m.view = viewForm
	m.syncFormPrompts()
	return m, m.form.fields[m.form.focus].Focus()
}

func (m *Model) syncFormPrompts() {
	for i := range m.form.fields {
		if i == m.form.focus {
			m.form.fields[i].Prompt = "› "
		} else {
			m.form.fields[i].Prompt = "  "
		}
	}
}

func (m *Model) nextField(from, dir int) int {
	next := from
	for range 4 {
		next += dir
		if next < 0 {
			next = 3
		}
		if next > 3 {
			next = 0
		}
		if next == 0 && m.form.editing {
			continue // name locked while editing
		}
		return next
	}
	return from
}

func (m Model) updateForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := &m.form
	switch msg.String() {
	case "tab", "down":
		old := f.focus
		f.focus = m.nextField(old, +1)
		if f.focus != old {
			f.fields[old].Blur()
			m.syncFormPrompts()
			return m, f.fields[f.focus].Focus()
		}
		return m, nil
	case "shift+tab", "up":
		old := f.focus
		f.focus = m.nextField(old, -1)
		if f.focus != old {
			f.fields[old].Blur()
			m.syncFormPrompts()
			return m, f.fields[f.focus].Focus()
		}
		return m, nil
	case "enter":
		return m.submitForm()
	case "esc":
		m.view = viewHome
		return m, nil
	default:
		var cmd tea.Cmd
		f.fields[f.focus], cmd = f.fields[f.focus].Update(msg)
		return m, cmd
	}
}

func (m Model) submitForm() (tea.Model, tea.Cmd) {
	f := &m.form
	name := strings.TrimSpace(f.fields[0].Value())
	url := strings.TrimSpace(f.fields[1].Value())
	ua := strings.TrimSpace(f.fields[2].Value())
	iv := strings.TrimSpace(f.fields[3].Value())
	if f.editing {
		name = f.origName
	}
	if name == "" {
		m.setStatus("name is required")
		return m, nil
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		m.setStatus("URL must start with http:// or https://")
		return m, nil
	}
	if iv != "" {
		if _, err := config.ParseDuration(iv); err != nil {
			m.setStatus("bad interval: " + iv)
			return m, nil
		}
	}
	if !f.editing {
		if _, dup := m.app.Cfg.FindSub(name); dup != nil {
			m.setStatus("subscription already exists: " + name)
			return m, nil
		}
	}
	sub := config.Subscription{Name: name, URL: url, UA: ua, Interval: iv}
	idx := m.app.Cfg.AddOrUpdate(sub)
	_ = m.app.SaveConfig()
	m.app.SyncSubs()
	pos := m.upsertSubView(sub, idx)
	m.view = viewHome
	m.cursor = pos
	m.triggerRefresh(pos)
	verb := "added"
	if f.editing {
		verb = "updated"
	}
	m.setStatus(fmt.Sprintf("%s %s — refreshing ...", verb, name))
	return m, nil
}

func (m *Model) upsertSubView(sub config.Subscription, cfgIdx int) int {
	for i, sv := range m.subs {
		if sv.Sub.Name == sub.Name {
			sv.Sub = sub
			return i
		}
	}
	sv := &SubView{Sub: sub}
	if states, err := m.app.Store.LoadState(); err == nil {
		if s, ok := states[sub.Name]; ok {
			sv.State = s
		}
	}
	if p, ok := m.app.Store.LoadProfile(sub.Name); ok {
		sv.Profile = p
	}
	pos := cfgIdx
	if pos > len(m.subs) {
		pos = len(m.subs)
	}
	m.subs = append(m.subs, nil)
	copy(m.subs[pos+1:], m.subs[pos:])
	m.subs[pos] = sv
	return pos
}

func (m *Model) doDelete() (tea.Model, tea.Cmd) {
	if m.pendingDel >= len(m.subs) {
		m.view = viewHome
		return m, nil
	}
	name := m.subs[m.pendingDel].Sub.Name
	m.app.Cfg.Remove(name)
	_ = m.app.SaveConfig()
	m.app.SyncSubs()
	m.subs = append(m.subs[:m.pendingDel], m.subs[m.pendingDel+1:]...)
	if m.cursor >= len(m.subs) && m.cursor > 0 {
		m.cursor = len(m.subs) - 1
	}
	if m.detailSub >= len(m.subs) {
		m.detailSub = 0
	}
	m.view = viewHome
	m.setStatus("deleted " + name)
	return m, nil
}

// ---------------------------------------------------------------- proxy settings

func (m Model) openProxy() (tea.Model, tea.Cmd) {
	m.proxyIn.SetValue(m.app.Cfg.Proxy)
	m.intervalIn.SetValue(m.app.Cfg.Refresh.Interval)
	m.proxyFocus = 0
	m.view = viewProxy
	return m, m.proxyIn.Focus()
}

func (m Model) updateProxy(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "tab", "down":
		if m.proxyFocus == 0 {
			m.proxyFocus = 1
			m.proxyIn.Blur()
			m.proxyIn.Prompt = "  "
			m.intervalIn.Prompt = "› "
			return m, m.intervalIn.Focus()
		}
	case "shift+tab", "up":
		if m.proxyFocus == 1 {
			m.proxyFocus = 0
			m.intervalIn.Blur()
			m.intervalIn.Prompt = "  "
			m.proxyIn.Prompt = "› "
			return m, m.proxyIn.Focus()
		}
	case "enter":
		p := strings.TrimSpace(m.proxyIn.Value())
		if err := m.app.SetProxy(p); err != nil {
			m.setStatus("proxy error: " + err.Error())
			return m, nil
		}
		if iv := strings.TrimSpace(m.intervalIn.Value()); iv != "" {
			if _, err := config.ParseDuration(iv); err == nil {
				m.app.Cfg.Refresh.Interval = iv
			}
		}
		_ = m.app.SaveConfig()
		m.app.SyncSubs()
		m.view = viewHome
		label := "direct"
		if m.app.Cfg.Proxy != "" {
			label = m.app.Cfg.Proxy
		}
		m.setStatus("settings saved (proxy: " + label + ")")
		return m, nil
	case "esc":
		m.view = viewHome
		return m, nil
	default:
		var cmd tea.Cmd
		if m.proxyFocus == 0 {
			m.proxyIn, cmd = m.proxyIn.Update(msg)
		} else {
			m.intervalIn, cmd = m.intervalIn.Update(msg)
		}
		return m, cmd
	}
	return m, nil
}

// ---------------------------------------------------------------- misc

func (m *Model) setStatus(s string) {
	m.status = s
	m.statusAt = time.Now()
}