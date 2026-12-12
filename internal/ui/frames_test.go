package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"clashdog/internal/clashparse"
	"clashdog/internal/config"
	"clashdog/internal/store"
)

// TestWriteFrames renders every view at a realistic size to
// %TEMP%\cd-frames\NN-name.txt for visual inspection (dev aid, no asserts).
//
//	$env:CLASHDOG_FRAMES="1"; go test ./internal/ui/ -run TestWriteFrames
func TestWriteFrames(t *testing.T) {
	if os.Getenv("CLASHDOG_FRAMES") == "" {
		t.Skip("set CLASHDOG_FRAMES=1 to write frames")
	}
	dir := filepath.Join(os.TempDir(), "cd-frames")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { fmt.Println("frames →", dir) })

	m := demoModel(t)

	// 01 home, cursor 0, idle
	write("01-home-120", m.View())

	// 02 home, cursor 2, fetching status message
	mm := cloneModel(m)
	mm.cursor = 2
	mm.status, mm.statusK = "刷新 机场B · 已下载 3/12 个节点…", statusInfo
	write("02-home-mid-120", mm.View())

	// 03 home narrow 100×26
	mn := cloneModel(m)
	mn.width, mn.height = 100, 26
	write("03-home-narrow-100", mn.View())

	// 04 detail of 机场A, cursor 3
	md := cloneModel(m)
	md.view, md.detailSub, md.detailCur = viewDetail, 0, 3
	write("04-detail-120", md.View())

	// 05 detail with filter
	mf := cloneModel(md)
	mf.filtering, mf.filter = true, "港"
	mf.filterIn.SetValue("港")
	write("05-detail-filter-120", mf.View())

	// 06 help overlay
	mh := cloneModel(m)
	mh.view = viewHelp
	write("06-help-120", mh.View())

	// 07 confirm delete overlay
	mc := cloneModel(m)
	mc.cursor, mc.pendingDel, mc.view = 2, 2, viewConfirmDelete
	write("07-confirm-120", mc.View())

	// 08 proxy settings overlay
	mp := cloneModel(m)
	mp.view = viewProxy
	mp.proxyIn.SetValue("http://127.0.0.1:7890")
	write("08-proxy-120", mp.View())

	// 09 add-subscription form overlay
	ma := cloneModel(m)
	press(ma, 'a')
	write("09-form-add-120", ma.View())

	// 10 edit-subscription form overlay
	me := cloneModel(m)
	me.cursor = 1
	press(me, 'e')
	write("10-form-edit-120", me.View())

	// 11 onboarding
	mo := cloneModel(m)
	mo.view = viewOnboarding
	mo.subs = nil
	mo.version = "0.2.0"
	write("11-onboarding-120", mo.View())

	// 12 home with error status message
	merr := cloneModel(m)
	merr.cursor = 3
	merr.status, merr.statusK = "刷新失败 老机场D: HTTP 500", statusErr
	write("12-home-err-120", merr.View())
}

// ---------------------------------------------------------------- demo data

func cloneModel(m *Model) *Model {
	c := *m
	return &c
}

var demoCities = []string{"港", "新", "日", "美", "台", "韩"}
var demoTypes = []string{"ss", "vmess", "trojan", "vless", "hysteria2", "ss"}
var demoLats = []int64{45, 87, 123, 210, 380, 650, -1, 156}

func demoProxies(n int) []clashparse.Proxy {
	out := make([]clashparse.Proxy, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, clashparse.Proxy{
			Name:      fmt.Sprintf("%s %02d · %.1f×", demoCities[i%len(demoCities)], i%6+1, 1+float64(i%5)/2),
			Type:      demoTypes[i%len(demoTypes)],
			Server:    fmt.Sprintf("node%02d.airport-demo.com", i+1),
			Port:      8388 + i%3*100,
			LatencyMs: demoLats[i%len(demoLats)],
			Alive:     demoLats[i%len(demoLats)] > 0,
		})
	}
	return out
}

// press applies one key to a value-receiver handleKey and stores the result.
func press(m *Model, r rune) {
	mv, _ := m.handleKey(keyRune(r))
	*m = mv.(Model)
}

func demoGroups(all []clashparse.Proxy) []clashparse.Group {
	if len(all) == 0 {
		return nil
	}
	pick := func(lo, hi int) []string {
		var out []string
		for i := lo; i < hi && i < len(all); i++ {
			out = append(out, all[i].Name)
		}
		return out
	}
	g := []clashparse.Group{{Name: "PROXY", Type: "select", Proxies: pick(0, len(all))}}
	if len(all) >= 8 {
		g = append(g, clashparse.Group{Name: "自动选择", Type: "urltest", Proxies: pick(0, 8)})
	}
	if len(all) >= 9 {
		g = append(g, clashparse.Group{Name: "负载均衡", Type: "load-balance", Proxies: pick(3, 9)})
	}
	return g
}

func demoModel(t *testing.T) *Model {
	t.Helper()
	now := time.Date(2026, 12, 12, 14, 35, 0, 0, time.Local)
	_, m := newAppModel(t, &config.Config{
		Subs: []config.Subscription{
			{Name: "机场A", URL: "https://a.example.com/sub?token=aaa", Interval: "12h"},
			{Name: "机场B", URL: "https://b.example.com/b64", Interval: "6h"},
			{Name: "节点站C", URL: "https://c.example.com/links", Interval: "6h"},
			{Name: "老机场D", URL: "https://d.example.com/sub", Interval: "24h"},
			{Name: "测试E", URL: "https://e.example.com/sub", Interval: "1h"},
		},
	})
	m.version = "0.2.0"
	m.now = now
	m.width, m.height = 120, 30

	qA := clashparse.Quota{Has: true, Upload: 2 << 30, Download: 4 << 30, Total: 100 << 30, Expire: now.Add(31 * 24 * time.Hour).Unix()}
	qB := clashparse.Quota{Has: true, Upload: 20 << 30, Download: 25 << 30, Total: 100 << 30, Expire: now.Add(9 * 24 * time.Hour).Unix()}
	qD := clashparse.Quota{Has: true, Upload: 60 << 30, Download: 30 << 30, Total: 100 << 30, Expire: now.Add(-5 * 24 * time.Hour).Unix()}
	qE := clashparse.Quota{Has: true, Upload: 50 << 30, Download: 38 << 30, Total: 100 << 30, Expire: now.Add(200 * 24 * time.Hour).Unix()}

	proxies := [][]clashparse.Proxy{demoProxies(24), demoProxies(12), demoProxies(8), demoProxies(30), demoProxies(6)}
	groups := [][]clashparse.Group{
		demoGroups(proxies[0]),
		demoGroups(proxies[1]),
		nil,
		demoGroups(proxies[3]),
		demoGroups(proxies[4]),
	}
	quotas := []clashparse.Quota{qA, qB, {}, qD, qE}

	states := []store.SubState{
		{LastRefresh: now.Add(-2 * time.Hour), NodeCount: 24, Quota: qA},
		{LastRefresh: now.Add(-30 * time.Minute), NodeCount: 12, Quota: qB},
		{},
		{LastRefresh: now.Add(-72 * time.Hour), LastErr: "HTTP 500", NodeCount: 30, Quota: qD},
		{LastRefresh: now.Add(-5 * 24 * time.Hour), NodeCount: 6, Quota: qE},
	}
	fetching := []bool{false, false, true, false, false}
	nexts := map[string]time.Time{
		"机场A":  now.Add(11*time.Hour + 59*time.Minute),
		"机场B":  now.Add(5*time.Hour + 30*time.Minute),
		"老机场D": now.Add(23 * time.Hour),
		"测试E":  now.Add(time.Hour + 5*time.Minute),
	}

	for i := range m.subs {
		m.subs[i].Profile = &clashparse.Profile{Proxies: proxies[i], Groups: groups[i], Quota: quotas[i]}
		m.subs[i].State = states[i]
		m.subs[i].Fetching = fetching[i]
	}
	m.nextTimes = nexts
	return m
}
