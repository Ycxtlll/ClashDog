// Package ui implements the Bubble Tea TUI.
package ui

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"clashdog/internal/app"
	"clashdog/internal/clashparse"
	"clashdog/internal/config"
	"clashdog/internal/latency"
	"clashdog/internal/router"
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
	viewOnboarding
	viewLog
)

// statusKind colors the status line message.
type statusKind int

const (
	statusInfo statusKind = iota
	statusOK
	statusErr
)

// ---------------------------------------------------------------- messages

type tickMsg time.Time
type resultMsg scheduler.Result
type latencyResultMsg latency.Result
type latencyDoneMsg struct{}
type logTickMsg struct{}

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
	listenIn   textinput.Model
	proxyFocus int
	advanced   bool

	// connection log
	logOff int

	width, height int
	status        string
	statusK       statusKind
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
	m.filterIn.Placeholder = "节点名称…"

	m.proxyIn = textinput.New()
	m.proxyIn.Prompt = "  "
	m.proxyIn.Placeholder = "http://127.0.0.1:7890（留空 = 直连）"
	m.proxyIn.CharLimit = 256

	m.listenIn = textinput.New()
	m.listenIn.Prompt = "  "
	m.listenIn.Placeholder = "空 = 关闭"
	m.listenIn.CharLimit = 64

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
	if len(m.subs) == 0 {
		m.view = viewOnboarding // first run: guide the user to import a URL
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
	case logTickMsg:
		if m.view == viewLog {
			return m, logTick()
		}
		return m, nil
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
			extra := fmt.Sprintf("%d 个节点", len(msg.Profile.Proxies))
			if q.Has && q.Total > 0 {
				extra += fmt.Sprintf("，已用 %s/%s (%.0f%%)",
					clashparse.FormatBytes(q.Used()), clashparse.FormatBytes(q.Total), q.Percent())
			}
			m.setStatusKind(fmt.Sprintf("%s 已刷新 · %s", msg.Sub, extra), statusOK)
		} else {
			m.setStatusKind(fmt.Sprintf("%s 刷新失败: %v", msg.Sub, msg.Err), statusErr)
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
	case viewLog:
		return m.updateLog(msg)
	case viewOnboarding:
		return m.updateOnboarding(msg)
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
	case "m":
		return m.cycleMode()
	case "l":
		return m.openLog()
	case "?":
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
	m.setStatus("正在刷新 " + sv.Sub.Name + " ...")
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
	case "/":
		m.filtering = true
		m.filterIn.SetValue(m.filter)
		return m, m.filterIn.Focus()
	case "enter":
		if m.detailCur < len(vis) {
			p := m.subs[m.detailSub].Profile.Proxies[vis[m.detailCur]]
			m.app.SetEgress(p.Name)
			_ = m.app.SaveConfig()
			m.setStatusKind("出口节点："+p.Name+"（下次连接生效）", statusOK)
		}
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
	m.setStatus(fmt.Sprintf("正在测速 %d 个节点 ...", m.testTotal))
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
		m.setStatusKind(fmt.Sprintf("测速完成: %d/%d 存活", m.testOK, m.testTotal), statusOK)
	}
	return m, nil
}

// ---------------------------------------------------------------- form

func (m Model) openForm(idx int) (tea.Model, tea.Cmd) {
	f := formModel{}
	placeholders := []string{"订阅名称", "https://example.com/sub?token=…", "User-Agent（可选）", "刷新间隔，如 6h / 12h / 7d"}
	f.fields = make([]textinput.Model, 4)
	for i := range f.fields {
		f.fields[i] = textinput.New()
		f.fields[i].Prompt = "  "
		f.fields[i].CharLimit = 512
		f.fields[i].Placeholder = placeholders[i]
	}
	f.editing = idx >= 0
	f.focus = 1 // start at URL; the name is optional when adding
	if f.editing {
		sv := m.subs[idx]
		f.origName = sv.Sub.Name
		f.fields[0].SetValue(sv.Sub.Name) // shown locked: focus skips it, submit uses origName
		f.fields[1].SetValue(sv.Sub.URL)
		f.fields[2].SetValue(sv.Sub.UA)
		f.fields[3].SetValue(sv.Sub.Interval)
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
	urlStr := strings.TrimSpace(f.fields[1].Value())
	ua := strings.TrimSpace(f.fields[2].Value())
	iv := strings.TrimSpace(f.fields[3].Value())
	if !strings.HasPrefix(urlStr, "http://") && !strings.HasPrefix(urlStr, "https://") {
		m.setStatusKind("URL 必须以 http:// 或 https:// 开头", statusErr)
		return m, nil
	}
	if iv != "" {
		if _, err := config.ParseDuration(iv); err != nil {
			m.setStatusKind("间隔格式错误: "+iv, statusErr)
			return m, nil
		}
	}
	if f.editing {
		name = f.origName
	} else {
		if name == "" {
			name = uniqueName(deriveName(urlStr), m.subExists)
		} else if _, dup := m.app.Cfg.FindSub(name); dup != nil {
			m.setStatusKind("订阅已存在: "+name, statusErr)
			return m, nil
		}
	}
	sub := config.Subscription{Name: name, URL: urlStr, UA: ua, Interval: iv}
	idx := m.app.Cfg.AddOrUpdate(sub)
	_ = m.app.SaveConfig()
	m.app.SyncSubs()
	pos := m.upsertSubView(sub, idx)
	m.view = viewHome
	m.cursor = pos
	m.triggerRefresh(pos)
	verb := "已添加"
	if f.editing {
		verb = "已更新"
	}
	if msg := m.ensureProxyOn(); msg != "" {
		m.setStatusKind(fmt.Sprintf("%s %s — 正在刷新；代理未能自动开启: %s", verb, name, msg), statusErr)
		return m, nil
	}
	m.setStatusKind(fmt.Sprintf("%s %s — 正在刷新 ...", verb, name), statusOK)
	return m, nil
}

func (m *Model) subExists(name string) bool {
	_, s := m.app.Cfg.FindSub(name)
	return s != nil
}

// ensureProxyOn starts the mixed-port server, defaulting the listen address on
// first import so the app is usable out of the box. It returns an error text
// when the server could not be started.
func (m *Model) ensureProxyOn() string {
	if strings.TrimSpace(m.app.Cfg.Proxyd.Listen) != "" {
		if err := m.app.StartProxyD(); err != nil {
			return err.Error()
		}
		return ""
	}
	if len(m.subs) == 0 {
		return ""
	}
	m.app.Cfg.Proxyd.Listen = "127.0.0.1:7890"
	if err := m.app.StartProxyD(); err != nil {
		m.app.Cfg.Proxyd.Listen = ""
		return err.Error() + "（可在 s 面板修改监听地址）"
	}
	_ = m.app.SaveConfig()
	return ""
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
	m.setStatusKind("已删除 "+name, statusOK)
	return m, nil
}

// ---------------------------------------------------------------- proxy settings

// proxyRows returns the focusable rows of the simple proxy panel:
// 0 = on/off switch, 1 = mode, 3 = fetch proxy, 4 = listen (advanced only).
func (m Model) proxyRows() []int {
	rows := []int{0, 1}
	if m.advanced {
		rows = append(rows, 3, 4)
	}
	return rows
}

func nextProxyRow(rows []int, cur, delta int) int {
	idx := 0
	for i, r := range rows {
		if r == cur {
			idx = i
			break
		}
	}
	n := len(rows)
	return rows[((idx+delta)%n+n)%n]
}

func (m Model) openProxy() (tea.Model, tea.Cmd) {
	m.proxyIn.SetValue(m.app.Cfg.Proxy)
	m.listenIn.SetValue(m.app.Cfg.Proxyd.Listen)
	m.advanced = false
	m.view = viewProxy
	return m, m.setProxyFocus(0)
}

func (m *Model) setProxyFocus(i int) tea.Cmd {
	var cmd tea.Cmd
	if i == 3 {
		m.proxyIn.Prompt = "› "
		cmd = m.proxyIn.Focus()
	} else {
		m.proxyIn.Prompt = "  "
		m.proxyIn.Blur()
	}
	if i == 4 {
		m.listenIn.Prompt = "› "
		cmd = m.listenIn.Focus()
	} else {
		m.listenIn.Prompt = "  "
		m.listenIn.Blur()
	}
	m.proxyFocus = i
	return cmd
}

func (m Model) updateProxy(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := m.proxyRows()
	switch msg.String() {
	case "esc":
		m.view = viewHome
		return m, nil
	case "tab", "down":
		return m, m.setProxyFocus(nextProxyRow(rows, m.proxyFocus, +1))
	case "shift+tab", "up":
		return m, m.setProxyFocus(nextProxyRow(rows, m.proxyFocus, -1))
	case "a":
		if m.proxyFocus == 0 || m.proxyFocus == 1 {
			m.advanced = !m.advanced
			return m, nil
		}
	}
	switch m.proxyFocus {
	case 0: // on/off switch
		if s := msg.String(); s == "enter" || s == " " {
			return m.toggleProxy()
		}
	case 1: // mode
		if s := msg.String(); s == "enter" || s == " " || s == "left" || s == "right" {
			return m.cycleMode()
		}
	default: // text rows
		if msg.String() == "enter" {
			return m.saveProxyForm()
		}
	}
	var cmd tea.Cmd
	switch m.proxyFocus {
	case 3:
		m.proxyIn, cmd = m.proxyIn.Update(msg)
	case 4:
		m.listenIn, cmd = m.listenIn.Update(msg)
	}
	return m, cmd
}

// toggleProxy flips the switch: on starts the mixed-port server, off stops it
// and clears the listen address so the choice survives a restart.
func (m Model) toggleProxy() (tea.Model, tea.Cmd) {
	if m.app.ProxyStatus().Running {
		m.app.StopProxyD()
		m.app.Cfg.Proxyd.Listen = ""
		m.listenIn.SetValue("")
		_ = m.app.SaveConfig()
		m.setStatusKind("代理服务已关闭", statusOK)
		return m, nil
	}
	listen := strings.TrimSpace(m.listenIn.Value())
	if listen == "" {
		listen = "127.0.0.1:7890"
		m.listenIn.SetValue(listen)
	}
	m.app.Cfg.Proxyd.Listen = listen
	if err := m.app.StartProxyD(); err != nil {
		m.setStatusKind("代理服务启动失败: "+err.Error(), statusErr)
		return m, nil
	}
	_ = m.app.SaveConfig()
	m.setStatusKind("代理服务已开启 "+m.app.ProxyStatus().Listen+"（"+m.app.CurrentMode().String()+"模式）", statusOK)
	return m, nil
}

func (m Model) cycleMode() (tea.Model, tea.Cmd) {
	next := router.ModeDirect
	switch m.app.CurrentMode() {
	case router.ModeDirect:
		next = router.ModeRule
	case router.ModeRule:
		next = router.ModeGlobal
	}
	m.app.SetMode(next)
	_ = m.app.SaveConfig()
	m.setStatusKind("模式："+next.String(), statusOK)
	return m, nil
}

// saveProxyForm persists the text rows and (re)starts or stops the server.
func (m Model) saveProxyForm() (tea.Model, tea.Cmd) {
	if err := m.app.SetProxy(strings.TrimSpace(m.proxyIn.Value())); err != nil {
		m.setStatusKind("代理错误: "+err.Error(), statusErr)
		return m, nil
	}
	listen := strings.TrimSpace(m.listenIn.Value())
	m.app.Cfg.Proxyd.Listen = listen
	_ = m.app.SaveConfig()
	if listen != "" {
		if err := m.app.StartProxyD(); err != nil {
			m.setStatusKind("代理服务启动失败: "+err.Error(), statusErr)
			m.view = viewHome
			return m, nil
		}
		m.setStatusKind("设置已保存（代理服务 "+m.app.ProxyStatus().Listen+"）", statusOK)
	} else {
		m.app.StopProxyD()
		m.setStatusKind("设置已保存（代理服务关闭）", statusOK)
	}
	m.view = viewHome
	return m, nil
}

// ---------------------------------------------------------------- connection log

func (m Model) openLog() (tea.Model, tea.Cmd) {
	m.view = viewLog
	m.logOff = 0
	return m, logTick()
}

func logTick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return logTickMsg{} })
}

func (m Model) updateLog(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q", "l":
		m.view = viewHome
		return m, nil
	}
	return m, nil
}

// ---------------------------------------------------------------- onboarding

func (m Model) updateOnboarding(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "a":
		return m.openForm(-1)
	case "enter", "esc", "q":
		m.view = viewHome
		return m, nil
	}
	return m, nil
}

// deriveName builds a default subscription name from a URL host.
func deriveName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}

func uniqueName(base string, exists func(string) bool) string {
	if base == "" {
		base = "订阅"
	}
	if !exists(base) {
		return base
	}
	for i := 2; i < 1000; i++ {
		n := fmt.Sprintf("%s-%d", base, i)
		if !exists(n) {
			return n
		}
	}
	return fmt.Sprintf("%s-%d", base, time.Now().Unix())
}

// ---------------------------------------------------------------- misc

func (m *Model) setStatus(s string) {
	m.setStatusKind(s, statusInfo)
}

func (m *Model) setStatusKind(s string, k statusKind) {
	m.status = s
	m.statusK = k
}
