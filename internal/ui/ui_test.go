package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"clashdog/internal/app"
	"clashdog/internal/clashparse"
	"clashdog/internal/config"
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
		"HK 01", "123 ms", "PROXY", "tk.example.com",
		"个节点", "已用", "到期",
		// detail action bar
		"测速", "过滤", "返回",
	)
}

func TestHelpView(t *testing.T) {
	m := newTestModel(t)
	m.view = viewHelp
	assertContains(t, m.View(), "按键说明", "主页", "详情", "表单", "首次启动", "任意键关闭")
}

func TestConfirmView(t *testing.T) {
	m := newTestModel(t)
	m.view = viewConfirmDelete
	m.pendingDel = 0
	assertContains(t, m.View(), "删除订阅？", "机场A", "y  删除")
}

func TestProxyView(t *testing.T) {
	m := newTestModel(t)
	m.view = viewProxy
	assertContains(t, m.View(), "代理与默认设置", "默认间隔", "留空 = 直连")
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
	assertContains(t, v, "欢迎使用 ClashDog", "订阅地址", "Clash YAML / base64")
	assertContains(t, v, "Enter", "导入", "跳过") // action bar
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

func TestImportFlow(t *testing.T) {
	m := newEmptyModel(t)
	m.onbIn.SetValue("https://www.sub.example.com/token?x=1")
	ret, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m2, ok := ret.(Model)
	if !ok {
		t.Fatalf("handleKey returned %T", ret)
	}
	if len(m2.subs) != 1 {
		t.Fatalf("subs = %d, want 1", len(m2.subs))
	}
	if got := m2.subs[0].Sub.Name; got != "sub.example.com" {
		t.Errorf("derived name = %q", got)
	}
	if got := m2.subs[0].Sub.URL; got != "https://www.sub.example.com/token?x=1" {
		t.Errorf("url = %q", got)
	}
	if m2.view != viewHome {
		t.Errorf("view = %v, want home after import", m2.view)
	}
	// persisted to config file
	reloaded, err := config.Load(m2.app.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Subs) != 1 || reloaded.Subs[0].Name != "sub.example.com" {
		t.Errorf("config not persisted: %+v", reloaded.Subs)
	}
}

func TestImportBadURL(t *testing.T) {
	m := newEmptyModel(t)
	m.onbIn.SetValue("ftp://x.example.com")
	ret, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m2 := ret.(Model)
	if len(m2.subs) != 0 {
		t.Error("bad URL should not add a sub")
	}
	if m2.view != viewOnboarding {
		t.Error("bad URL should stay on onboarding")
	}
	if m2.statusK != statusErr {
		t.Errorf("statusK = %v, want err", m2.statusK)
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
