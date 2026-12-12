package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"clashdog/internal/app"
	"clashdog/internal/clashparse"
	"clashdog/internal/config"
	"clashdog/internal/router"
	"clashdog/internal/store"
)

// compile-time check: Model satisfies tea.Model.
var _ tea.Model = Model{}

func newAppModel(t *testing.T, cfg *config.Config) (*app.App, *Model) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(path, "v0.1.0-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	m := New(a)
	m.width, m.height = 120, 30
	return a, m
}

func newTestModel(t *testing.T) *Model {
	t.Helper()
	_, m := newAppModel(t, &config.Config{
		Subs: []config.Subscription{
			{Name: "机场A", URL: "http://127.0.0.1:1/sub", Interval: "12h"},
		},
	})
	q := clashparse.Quota{
		Has: true, Upload: 1 << 30, Download: 5 << 30, Total: 100 << 30,
		Expire: time.Now().Add(30 * 24 * time.Hour).Unix(),
	}
	m.subs[0].Profile = &clashparse.Profile{
		Proxies: []clashparse.Proxy{
			{Name: "HK 01", Type: "ss", Server: "hk1.example.com", Port: 8388, LatencyMs: 123, Alive: true},
			{Name: "TKY 02", Type: "vmess", Server: "tk.example.com", Port: 443, LatencyMs: -1},
		},
		Groups: []clashparse.Group{{Name: "PROXY", Type: "select", Proxies: []string{"HK 01", "TKY 02"}}},
		Quota:  q,
	}
	m.subs[0].State = store.SubState{LastRefresh: time.Now(), NodeCount: 2, Quota: q}
	return m
}

func newEmptyModel(t *testing.T) *Model {
	t.Helper()
	_, m := newAppModel(t, &config.Config{})
	m.width, m.height = 100, 24
	if m.view != viewOnboarding {
		t.Fatalf("view = %v, want viewOnboarding", m.view)
	}
	return m
}

func assertContains(t *testing.T, v string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(v, w) {
			t.Errorf("missing %q in view:\n%s", w, v)
		}
	}
}

func TestHomeView(t *testing.T) {
	m := newTestModel(t)
	v := m.View()
	assertContains(t, v,
		"ClashDog", "个订阅", "个节点",
		"名称", "节点", "配额", "已用", "到期", "上次刷新", "下次", "状态",
		"机场A", "6.0/100.0 GB", "●",
		// action bar
		"选择", "刷新", "添加", "代理", "帮助", "退出",
		// status bar
		"直连", "就绪",
	)
	if n := strings.Count(v, "\n") + 1; n != 30 {
		t.Errorf("view lines = %d, want 30 (full screen)", n)
	}
}

func TestHomeViewNarrow(t *testing.T) {
	m := newTestModel(t)
	m.width = 80
	v := m.View()
	assertContains(t, v, "名称", "机场A")
	if strings.Contains(v, "已用") {
		t.Error("narrow layout should drop the 已用 column")
	}
	if n := strings.Count(v, "\n") + 1; n != 30 {
		t.Errorf("view lines = %d, want 30", n)
	}
}

func TestDetailView(t *testing.T) {
	m := newTestModel(t)
	m.view = viewDetail
	m.detailSub = 0
	m.detailCur = 0
	assertContains(t, m.View(),
		"类型", "服务器", "分组", "延迟",
		"HK 01", "123", " ms", "PROXY", "tk.example.com",
		"个节点", "已用", "到期",
		// detail action bar
		"测速", "过滤", "返回",
	)
}

func TestHelpView(t *testing.T) {
	m := newTestModel(t)
	m.view = viewHelp
	assertContains(t, m.View(), "按键说明", "主页", "详情", "表单", "延迟测试", "任意键关闭")
}

func TestConfirmView(t *testing.T) {
	m := newTestModel(t)
	m.view = viewConfirmDelete
	m.pendingDel = 0
	assertContains(t, m.View(), "删除订阅", "机场A", " 删除", " 取消")
}

func TestProxyView(t *testing.T) {
	m := newTestModel(t)
	m.view = viewProxy
	assertContains(t, m.View(), "代理设置", "代理服务", "○ 关闭", "模式", "直连", "规则", "全局", "出口节点", "默认 127.0.0.1:7890", "按 a 打开高级设置")

	// advanced rows appear only after pressing a
	mm := *m
	ret, _ := mm.handleKey(keyRune('a'))
	mm = ret.(Model)
	if !mm.advanced {
		t.Fatal("advanced not toggled")
	}
	assertContains(t, mm.View(), "抓取代理", "监听地址")
	_ = mm
}

func TestFormView(t *testing.T) {
	m := newTestModel(t)
	ret, _ := m.openForm(-1)
	m2, ok := ret.(Model)
	if !ok {
		t.Fatalf("openForm returned %T", ret)
	}
	assertContains(t, m2.View(), "添加订阅", "名称", "URL", "间隔", "https://example.com")
	if m2.form.focus != 1 {
		t.Errorf("add form should start focused on URL, focus = %d", m2.form.focus)
	}
}

// ---------------------------------------------------------------- onboarding

func TestOnboarding(t *testing.T) {
	m := newEmptyModel(t)
	v := m.View()
	assertContains(t, v,
		"欢迎使用 ClashDog", "添加第一个订阅地址", "Clash YAML / base64",
		"按 a 添加第一个订阅地址", // status line hint
		"添加订阅", "跳过",    // action bar
	)
	if strings.Contains(v, "https://example.com/sub?token") {
		t.Error("onboarding should no longer show a URL input")
	}
}

func TestOnboardingSkip(t *testing.T) {
	m := newEmptyModel(t)
	ret, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	m2 := ret.(Model)
	if m2.view != viewHome {
		t.Errorf("view = %v, want home after skip", m2.view)
	}
	assertContains(t, m2.View(), "还没有订阅")
}

func TestOnboardingAdd(t *testing.T) {
	m := newEmptyModel(t)
	ret, _ := m.handleKey(keyRune('a'))
	m2, ok := ret.(Model)
	if !ok {
		t.Fatalf("handleKey returned %T", ret)
	}
	if m2.view != viewForm {
		t.Fatalf("view = %v, want form after a", m2.view)
	}
	m2.form.fields[1].SetValue("https://www.sub.example.com/token?x=1")
	ret, _ = m2.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m3, ok := ret.(Model)
	if !ok {
		t.Fatalf("handleKey returned %T", ret)
	}
	if len(m3.subs) != 1 {
		t.Fatalf("subs = %d, want 1", len(m3.subs))
	}
	if got := m3.subs[0].Sub.Name; got != "sub.example.com" {
		t.Errorf("derived name = %q", got)
	}
	if got := m3.subs[0].Sub.URL; got != "https://www.sub.example.com/token?x=1" {
		t.Errorf("url = %q", got)
	}
	if m3.view != viewHome {
		t.Errorf("view = %v, want home after submit", m3.view)
	}
	// persisted to config file
	reloaded, err := config.Load(m3.app.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Subs) != 1 || reloaded.Subs[0].Name != "sub.example.com" {
		t.Errorf("config not persisted: %+v", reloaded.Subs)
	}
}

func TestFormBadURL(t *testing.T) {
	m := newEmptyModel(t)
	ret, _ := m.handleKey(keyRune('a'))
	m2 := ret.(Model)
	m2.form.fields[1].SetValue("ftp://x.example.com")
	ret, _ = m2.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m3 := ret.(Model)
	if len(m3.subs) != 0 {
		t.Error("bad URL should not add a sub")
	}
	if m3.view != viewForm {
		t.Error("bad URL should stay in the form")
	}
	if m3.statusK != statusErr {
		t.Errorf("statusK = %v, want err", m3.statusK)
	}
}

// ---------------------------------------------------------------- key paths

func keyRune(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func TestEnterOpensDetail(t *testing.T) {
	m := newTestModel(t)
	ret, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m2, ok := ret.(Model)
	if !ok {
		t.Fatalf("handleKey returned %T", ret)
	}
	if m2.view != viewDetail {
		t.Errorf("view = %v, want detail", m2.view)
	}
	if m2.detailSub != 0 || m2.detailCur != 0 {
		t.Errorf("detailSub = %d detailCur = %d", m2.detailSub, m2.detailCur)
	}
}

func TestDetailKeys(t *testing.T) {
	m := newTestModel(t)
	m.view, m.detailSub, m.detailCur = viewDetail, 0, 0
	// j moves down
	ret, _ := m.handleKey(keyRune('j'))
	m2 := ret.(Model)
	if m2.detailCur != 1 {
		t.Errorf("detailCur = %d, want 1", m2.detailCur)
	}
	// / enters filter mode
	ret, _ = m2.handleKey(keyRune('/'))
	m3 := ret.(Model)
	if !m3.filtering {
		t.Error("/ should enter filter mode")
	}
	// esc cancels filter, again goes home
	ret, _ = m3.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	m4 := ret.(Model)
	if m4.filtering {
		t.Error("esc should cancel filter")
	}
	ret, _ = m4.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	m5 := ret.(Model)
	if m5.view != viewHome {
		t.Errorf("view = %v, want home", m5.view)
	}
}

func TestHomeRefreshKey(t *testing.T) {
	m := newTestModel(t)
	ret, _ := m.handleKey(keyRune('r'))
	m2 := ret.(Model)
	if !m2.subs[0].Fetching {
		t.Error("r should start a refresh")
	}
	if m2.statusK != statusInfo {
		t.Errorf("statusK = %v, want info", m2.statusK)
	}
}

func TestDeriveName(t *testing.T) {
	cases := map[string]string{
		"https://sub.example.com/token?x=1": "sub.example.com",
		"http://www.foo.com/":               "foo.com",
		"not a url":                         "",
	}
	for in, want := range cases {
		if got := deriveName(in); got != want {
			t.Errorf("deriveName(%q) = %q want %q", in, got, want)
		}
	}
}

func TestUniqueName(t *testing.T) {
	exists := map[string]bool{"example.com": true}
	got := uniqueName("example.com", func(n string) bool { return exists[n] })
	if got != "example.com-2" {
		t.Errorf("uniqueName = %q", got)
	}
	if uniqueName("", func(string) bool { return false }) != "订阅" {
		t.Error("empty base should fall back to 订阅")
	}
}

// ---------------------------------------------------------------- scrolling

func newManySubsModel(t *testing.T, n int) *Model {
	t.Helper()
	subs := make([]config.Subscription, 0, n)
	for i := 1; i <= n; i++ {
		subs = append(subs, config.Subscription{
			Name: fmt.Sprintf("订阅%02d", i),
			URL:  fmt.Sprintf("http://127.0.0.1:%d/sub", i),
		})
	}
	_, m := newAppModel(t, &config.Config{Subs: subs})
	return m
}

func TestHomeScrollFollowsCursor(t *testing.T) {
	m := newManySubsModel(t, 40)
	mm := *m
	for i := 0; i < 39; i++ {
		ret, _ := mm.handleKey(keyRune('j'))
		mm = ret.(Model)
	}
	if mm.cursor != 39 {
		t.Fatalf("cursor = %d, want 39", mm.cursor)
	}
	v := mm.View()
	assertContains(t, v, "订阅40", "↑ 16 项")
	if strings.Contains(v, "订阅10") {
		t.Error("订阅10 should have scrolled out of view")
	}
	if n := strings.Count(v, "\n") + 1; n != 30 {
		t.Errorf("lines = %d, want 30", n)
	}
	// walk back to the top
	for i := 0; i < 39; i++ {
		ret, _ := mm.handleKey(keyRune('k'))
		mm = ret.(Model)
	}
	v = mm.View()
	assertContains(t, v, "订阅01", "↓ 16 项")
	if strings.Contains(v, "订阅30") {
		t.Error("订阅30 should be out of view at the top")
	}
}

func TestDetailScrollFollowsCursor(t *testing.T) {
	m := newTestModel(t)
	proxies := make([]clashparse.Proxy, 0, 30)
	for i := 1; i <= 30; i++ {
		proxies = append(proxies, clashparse.Proxy{
			Name:      fmt.Sprintf("节点%02d", i),
			Type:      "ss",
			Server:    fmt.Sprintf("node-%02d.example.com", i),
			Port:      443,
			LatencyMs: int64(100 + i),
			Alive:     true,
		})
	}
	m.subs[0].Profile.Proxies = proxies
	m.view, m.detailSub, m.detailCur = viewDetail, 0, 0
	mm := *m
	for i := 0; i < 29; i++ {
		ret, _ := mm.handleKey(keyRune('j'))
		mm = ret.(Model)
	}
	if mm.detailCur != 29 {
		t.Fatalf("detailCur = %d, want 29", mm.detailCur)
	}
	v := mm.View()
	assertContains(t, v, "节点30", "↑ 7 项")
	if strings.Contains(v, "节点06") {
		t.Error("节点06 should have scrolled out of view")
	}
}

func TestDetailLongServerKeepsLatency(t *testing.T) {
	m := newTestModel(t)
	p := &m.subs[0].Profile.Proxies[0]
	p.Server = "hkg-01.previously-very-long-server-name.example.net"
	p.LatencyMs = 1234
	m.view, m.detailSub, m.detailCur = viewDetail, 0, 0
	v := m.View()
	// the latency cell must survive a long server name (column overflow fix)
	assertContains(t, v, "1234", " ms")
	for i, line := range strings.Split(v, "\n") {
		if lw := lipgloss.Width(line); lw > m.width {
			t.Errorf("line %d width %d > %d: %q", i+1, lw, m.width, line)
		}
	}
}

func TestDetailEnterSetsEgress(t *testing.T) {
	m := newTestModel(t)
	if err := m.app.Store.SaveProfile("机场A", m.subs[0].Profile); err != nil {
		t.Fatal(err)
	}
	m.view, m.detailSub, m.detailCur = viewDetail, 0, 0
	mm := *m
	ret, _ := mm.handleKey(keyRune('j'))
	mm = ret.(Model)
	ret, _ = mm.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	mm = ret.(Model)
	if got := mm.app.Cfg.Proxyd.Egress; got != "TKY 02" {
		t.Fatalf("egress = %q, want TKY 02", got)
	}
	assertContains(t, mm.View(), "出口节点：TKY 02")
	p, err := mm.app.ResolveEgress()
	if err != nil {
		t.Fatalf("ResolveEgress: %v", err)
	}
	if p.Name != "TKY 02" {
		t.Fatalf("ResolveEgress name = %q, want TKY 02", p.Name)
	}
}

func TestProxyPanelCyclesAndStarts(t *testing.T) {
	m := newTestModel(t)
	if err := m.app.Store.SaveProfile("机场A", m.subs[0].Profile); err != nil {
		t.Fatal(err)
	}
	ret, _ := m.openProxy()
	mm := ret.(Model)
	if mm.view != viewProxy || mm.proxyFocus != 0 {
		t.Fatalf("view=%v focus=%d", mm.view, mm.proxyFocus)
	}
	// focus order without advanced rows: switch(0) ↔ mode(1)
	for _, w := range []int{1, 0} {
		ret, _ = mm.handleKey(tea.KeyMsg{Type: tea.KeyTab})
		mm = ret.(Model)
		if mm.proxyFocus != w {
			t.Fatalf("tab: focus = %d, want %d", mm.proxyFocus, w)
		}
	}
	// advanced rows join the cycle after pressing a
	ret, _ = mm.handleKey(keyRune('a'))
	mm = ret.(Model)
	for i, w := range []int{1, 3, 4, 0} {
		ret, _ = mm.handleKey(tea.KeyMsg{Type: tea.KeyTab})
		mm = ret.(Model)
		if mm.proxyFocus != w {
			t.Fatalf("tab %d: focus = %d, want %d", i, mm.proxyFocus, w)
		}
	}
	// switch off (no server running yet) does nothing harmful; switch on uses
	// an explicit ephemeral listen to avoid port clashes with real instances.
	mm.listenIn.SetValue("127.0.0.1:0")
	mm.proxyFocus = 4
	mm.app.SetEgress("TKY 02")
	ret, _ = mm.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	mm = ret.(Model)
	if mm.view != viewHome {
		t.Fatalf("view = %v, want viewHome", mm.view)
	}
	ps := mm.app.ProxyStatus()
	if !ps.Running {
		t.Fatalf("proxy not running: %+v", ps)
	}
	t.Cleanup(mm.app.StopProxyD)
	if ps.Listen == "127.0.0.1:0" || ps.Listen == "" {
		t.Fatalf("listen = %q, want real ephemeral port", ps.Listen)
	}
	if ps.Egress != "TKY 02" {
		t.Fatalf("egress = %q, want TKY 02", ps.Egress)
	}
	assertContains(t, mm.View(), "⇄", "→TKY 02")

	// the switch flips the server off and clears the persisted listen address.
	ret, _ = mm.openProxy()
	mm = ret.(Model)
	mm.proxyFocus = 0
	ret, _ = mm.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	mm = ret.(Model)
	if mm.app.ProxyStatus().Running {
		t.Fatal("switch should stop the proxy")
	}
	if mm.app.Cfg.Proxyd.Listen != "" {
		t.Fatalf("listen = %q, want cleared", mm.app.Cfg.Proxyd.Listen)
	}
}

func TestModeCycle(t *testing.T) {
	m := newTestModel(t)
	if m.app.CurrentMode() != router.ModeGlobal {
		t.Fatalf("default mode = %v", m.app.CurrentMode())
	}
	mm := *m
	ret, _ := mm.handleKey(keyRune('m'))
	mm = ret.(Model)
	if mm.app.CurrentMode() != router.ModeDirect {
		t.Fatalf("after m: mode = %v", mm.app.CurrentMode())
	}
	assertContains(t, mm.View(), "模式：直连")
	ret, _ = mm.handleKey(keyRune('m'))
	mm = ret.(Model)
	if mm.app.CurrentMode() != router.ModeRule {
		t.Fatalf("second m: mode = %v", mm.app.CurrentMode())
	}
	cfg, err := config.Load(mm.app.Path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Proxyd.Mode != "rule" {
		t.Fatalf("persisted mode = %q", cfg.Proxyd.Mode)
	}
}

func TestLogViewEmptyAndEntries(t *testing.T) {
	m := newTestModel(t)
	ret, _ := m.handleKey(keyRune('l'))
	mm := ret.(Model)
	if mm.view != viewLog {
		t.Fatalf("view = %v, want viewLog", mm.view)
	}
	assertContains(t, mm.View(), "连接日志", "还没有连接记录")
	ret, _ = mm.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	mm = ret.(Model)
	if mm.view != viewHome {
		t.Fatalf("esc: view = %v", mm.view)
	}
}
