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

func newTestModel(t *testing.T) *Model {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(path, &config.Config{
		Subs: []config.Subscription{
			{Name: "机场A", URL: "http://127.0.0.1:1/sub", Interval: "12h"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(path, "v0.1.0-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)

	m := New(a)
	m.width, m.height = 120, 30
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
	assertContains(t, m.View(),
		"ClashDog", "个订阅", "个节点",
		"名称", "节点", "配额", "已用", "到期", "上次刷新", "下次", "状态",
		"机场A", "6.0/100.0 GB", "●", "选择",
	)
}

func TestHomeViewNarrow(t *testing.T) {
	m := newTestModel(t)
	m.width = 80
	v := m.View()
	assertContains(t, m2str(m), "名称", "机场A")
	if strings.Contains(v, "已用") {
		t.Error("narrow layout should drop the 已用 column")
	}
}

func m2str(m *Model) string { return m.View() }

func TestDetailView(t *testing.T) {
	m := newTestModel(t)
	m.view = viewDetail
	m.detailSub = 0
	m.detailCur = 0
	assertContains(t, m.View(),
		"类型", "服务器", "分组", "延迟",
		"HK 01", "123 ms", "PROXY", "tk.example.com",
		"个节点", "已用", "到期",
	)
}

func TestHelpView(t *testing.T) {
	m := newTestModel(t)
	m.view = viewHelp
	assertContains(t, m.View(), "按键说明", "主页", "详情", "表单", "任意键关闭")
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
}

func TestEmptyHome(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(path, &config.Config{}); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(path, "t")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	m := New(a)
	m.width, m.height = 100, 24
	assertContains(t, m.View(), "还没有订阅")
}
