package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"clashdog/internal/app"
	"clashdog/internal/clashparse"
	"clashdog/internal/router"
)

// View renders the whole screen:
//
//	header (title + rule) │ body (fills the window) │ status line │ action bar
func (m Model) View() string {
	w := m.width
	if w <= 0 {
		w = 80
	}
	h := m.height
	if h <= 0 {
		h = 24
	}
	var b strings.Builder
	b.WriteString(m.renderHeader(w)) // two lines: title + rule
	b.WriteString("\n")
	bodyH := h - 4
	if bodyH < 1 {
		bodyH = 1
	}
	b.WriteString(m.renderBody(w, bodyH))
	b.WriteString("\n")
	b.WriteString(m.renderStatus(w))
	b.WriteString("\n")
	b.WriteString(m.renderActionBar(w))
	s := b.String()
	switch m.view {
	case viewHelp:
		s = overlay(s, m.renderHelp(), w, h)
	case viewConfirmDelete:
		s = overlay(s, m.renderConfirm(), w, h)
	case viewProxy:
		s = overlay(s, m.renderProxySettings(), w, h)
	case viewForm:
		s = overlay(s, m.renderForm(), w, h)
	}
	return s
}

func (m Model) renderBody(w, bodyH int) string {
	var s string
	switch m.view {
	case viewDetail:
		s = m.renderDetail(w, bodyH)
	case viewOnboarding:
		s = m.renderOnboarding(w, bodyH)
	case viewLog:
		s = m.renderLog(w, bodyH)
	default:
		s = m.renderHome(w, bodyH)
	}
	lines := strings.Split(s, "\n")
	for len(lines) < bodyH {
		lines = append(lines, "")
	}
	if len(lines) > bodyH {
		lines = lines[:bodyH]
	}
	return strings.Join(lines, "\n")
}

// scrollWindow returns the row window [off, off+rows) of an n-row list that
// keeps sel visible within body lines, reserving one hint line ("↑ N 项" /
// "↓ N 项") per direction that has hidden rows. Returns the window offset,
// the row count and the hidden-row counts above/below (0 = no hint).
func scrollWindow(sel, n, body int) (off, rows, up, down int) {
	if body < 1 {
		body = 1
	}
	clampOff := func(r int) int {
		o := sel - r + 1
		if o < 0 {
			o = 0
		}
		if mo := n - r; mo > 0 && o > mo {
			o = mo
		}
		return o
	}
	rows = body
	if rows > n {
		rows = n
	}
	if rows < 1 {
		rows = 1
	}
	off = clampOff(rows)
	for i := 0; i < 5; i++ {
		reserve := 0
		if off > 0 {
			reserve++
		}
		if off+rows < n {
			reserve++
		}
		newRows := body - reserve
		if newRows > n {
			newRows = n
		}
		if newRows < 1 {
			newRows = 1
		}
		newOff := clampOff(newRows)
		if newRows == rows && newOff == off {
			break
		}
		rows, off = newRows, newOff
	}
	return off, rows, off, n - (off + rows)
}

// ---------------------------------------------------------------- header

func (m Model) renderHeader(w int) string {
	total := 0
	for _, sv := range m.subs {
		if sv.Profile != nil {
			total += len(sv.Profile.Proxies)
		}
	}
	left := titleStyle.Render("🐕 ClashDog") + "  " +
		dimStyle.Render(fmt.Sprintf("v%s · %d 个订阅 · %d 个节点",
			strings.TrimPrefix(m.version, "v"), len(m.subs), total))
	right := dimStyle.Render(m.now.Format("15:04:05"))
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	rule := strings.Repeat("─", w)
	return left + strings.Repeat(" ", gap) + right + "\n" + ruleStyle.Render(rule)
}

// ---------------------------------------------------------------- home

func (m Model) renderHome(w, bodyH int) string {
	wide := w >= 104
	nameW := w - 94
	if !wide {
		nameW = w - 63
	}
	if nameW < 10 {
		nameW = 10
	}
	if nameW > 40 {
		nameW = 40
	}
	var b strings.Builder
	b.WriteString(homeHeader(wide, nameW))
	b.WriteString("\n")
	n := len(m.subs)
	if n == 0 {
		b.WriteString("\n  " + dimStyle.Render("还没有订阅 — 按 ") + boldStyle.Render("a") + dimStyle.Render(" 添加"))
		return b.String()
	}
	off, rows, up, down := scrollWindow(m.cursor, n, bodyH-1)
	if up > 0 {
		b.WriteString(dimStyle.Render(fmt.Sprintf("  ↑ %d 项", up)) + "\n")
	}
	for i := off; i < off+rows && i < n; i++ {
		b.WriteString(m.homeRow(i, w, wide, nameW))
		b.WriteString("\n")
	}
	if down > 0 {
		b.WriteString(dimStyle.Render(fmt.Sprintf("  ↓ %d 项", down)))
	}
	return strings.TrimRight(b.String(), "\n")
}

func homeHeader(wide bool, nameW int) string {
	cells := []string{
		dimStyle.Render(padRight("名称", nameW)),
		dimStyle.Render(padLeft("节点", 5)),
		dimStyle.Render(padRight("配额", 23)),
	}
	if wide {
		cells = append(cells, dimStyle.Render(padLeft("已用", 15)))
	}
	cells = append(cells, dimStyle.Render(padRight("到期", 18)))
	if wide {
		cells = append(cells, dimStyle.Render(padLeft("上次刷新", 14)))
	}
	cells = append(cells,
		dimStyle.Render(padLeft("下次", 8)),
		dimStyle.Render("状态"),
	)
	return strings.Join(cells, " ")
}

func (m Model) homeRow(i, w int, wide bool, nameW int) string {
	sv := m.subs[i]
	sel := i == m.cursor
	q := sv.State.Quota

	nodes := "–"
	if sv.Profile != nil {
		nodes = fmt.Sprintf("%d", len(sv.Profile.Proxies))
	}
	used := "–"
	if q.Has && q.Total > 0 {
		used = clashparse.FormatPair(q.Used(), q.Total)
	}
	nameCell := truncate(sv.Sub.Name, nameW-2)
	if sel {
		nameCell = cyanStyle.Render("▸") + " " + nameCell
	}
	cells := []string{
		padRight(nameCell, nameW),
		padLeft(nodes, 5),
		quotaBar(q),
	}
	if wide {
		cells = append(cells, padLeft(used, 15))
	}
	cells = append(cells, padRight(expiresCell(q), 18))
	if wide {
		cells = append(cells, padLeft(m.lastCell(sv), 14))
	}
	cells = append(cells, padLeft(m.nextCell(sv), 8), m.statusCell(sv))

	row := strings.Join(cells, " ")
	if sel {
		row = selStyle.Render(padRight(row, w))
	}
	return row
}

func quotaBar(q clashparse.Quota) string {
	const barW = 18
	if !q.Has || q.Total == 0 {
		return dimStyle.Render(padRight("–", barW+5))
	}
	pct := q.Percent()
	if pct > 100 {
		pct = 100
	}
	filled := int(pct / 100 * barW)
	bar := strings.Repeat("█", filled) + strings.Repeat("░", barW-filled)
	st := barGreen
	if pct >= 85 {
		st = barRed
	} else if pct >= 60 {
		st = barYellow
	}
	return st.Render(bar) + " " + st.Render(padLeft(fmt.Sprintf("%d%%", int(pct)), 4))
}

func expiresCell(q clashparse.Quota) string {
	t := q.ExpireTime()
	if t.IsZero() {
		return dimStyle.Render(padRight("–", 18))
	}
	days := int(time.Until(t).Hours() / 24)
	date := dimStyle.Render(padRight(t.Format("2006-01-02"), 11))
	if days < 0 {
		return padRight(date+" "+redStyle.Render("已到期"), 18)
	}
	st := subtleStyle
	if days <= 15 {
		st = yellowStyle
	}
	return padRight(date+" "+st.Render(fmt.Sprintf("%d天", days)), 18)
}

func (m Model) lastCell(sv *SubView) string {
	if sv.State.LastRefresh.IsZero() {
		return dimStyle.Render("未刷新")
	}
	d := m.now.Sub(sv.State.LastRefresh)
	var s string
	switch {
	case d < 24*time.Hour:
		s = sv.State.LastRefresh.Format("15:04:05")
	case d < 30*24*time.Hour:
		s = sv.State.LastRefresh.Format("01-02 15:04")
	default:
		s = sv.State.LastRefresh.Format("2006-01-02")
	}
	return dimStyle.Render(s)
}

func (m Model) nextCell(sv *SubView) string {
	if sv.Fetching {
		return cyanStyle.Render("···")
	}
	next, ok := m.nextTimes[sv.Sub.Name]
	if !ok || next.IsZero() {
		return dimStyle.Render("–")
	}
	d := time.Until(next)
	if d < 0 {
		d = 0
	}
	if d >= time.Hour {
		return fmt.Sprintf("%d时%02d分", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d分%02d秒", int(d.Minutes()), int(d.Seconds())%60)
}

func (m Model) statusCell(sv *SubView) string {
	switch {
	case sv.Fetching:
		return cyanStyle.Render("◐")
	case sv.State.LastErr != "":
		return redStyle.Render("✗")
	case sv.State.LastRefresh.IsZero():
		return dimStyle.Render("–")
	default:
		return greenStyle.Render("●")
	}
}

// ---------------------------------------------------------------- detail

func (m Model) renderDetail(w, bodyH int) string {
	if m.detailSub >= len(m.subs) {
		return ""
	}
	sv := m.subs[m.detailSub]
	wide := w >= 104
	nameW, typeW, latW := 32, 10, 9
	serverW := 26
	if wide {
		serverW = 30
	}
	groupsW := 0
	if wide {
		groupsW = w - (nameW + typeW + serverW + latW) - 4
	}

	var b strings.Builder

	// info line
	parts := []string{boldStyle.Render(sv.Sub.Name)}
	if sv.Profile != nil {
		parts = append(parts, dimStyle.Render(fmt.Sprintf("%d 个节点", len(sv.Profile.Proxies))))
	}
	q := sv.State.Quota
	if q.Has && q.Total > 0 {
		parts = append(parts, dimStyle.Render(fmt.Sprintf("已用 %s/%s (%.0f%%)",
			clashparse.FormatBytes(q.Used()), clashparse.FormatBytes(q.Total), q.Percent())))
	}
	if t := q.ExpireTime(); !t.IsZero() {
		parts = append(parts, dimStyle.Render("到期 "+t.Format("2006-01-02")))
	}
	if m.testing {
		parts = append(parts, cyanStyle.Render(fmt.Sprintf("测速 %d/%d", m.testDone, m.testTotal)))
	}
	switch {
	case m.filtering:
		parts = append(parts, yellowStyle.Render("过滤: "+m.filterIn.Value()))
	case m.filter != "":
		parts = append(parts, yellowStyle.Render("过滤: "+m.filter))
	}
	b.WriteString("  " + strings.Join(parts, dimStyle.Render(" · ")))
	b.WriteString("\n")

	if sv.Profile == nil {
		msg := "暂无节点数据 — 按 r 刷新"
		if sv.State.LastErr != "" {
			msg = "✗ " + sv.State.LastErr
		}
		b.WriteString("\n  " + redStyle.Render(msg) + "\n")
		return b.String()
	}

	// table header
	hcells := []string{
		dimStyle.Render(padRight("名称", nameW)),
		dimStyle.Render(padRight("类型", typeW)),
		dimStyle.Render(padRight("服务器", serverW)),
	}
	if wide {
		hcells = append(hcells, dimStyle.Render(padRight("分组", groupsW)))
	}
	hcells = append(hcells, dimStyle.Render(padLeft("延迟", latW)))
	b.WriteString(strings.Join(hcells, " "))
	b.WriteString("\n")

	vis := m.visibleProxies()
	cur := m.detailCur
	if cur >= len(vis) {
		cur = len(vis) - 1
	}
	off, rows, up, down := scrollWindow(cur, len(vis), bodyH-2)
	if up > 0 {
		b.WriteString(dimStyle.Render(fmt.Sprintf("  ↑ %d 项", up)) + "\n")
	}
	for ri := off; ri < off+rows && ri < len(vis); ri++ {
		idx := vis[ri]
		p := sv.Profile.Proxies[idx]
		sel := ri == cur
		nameCell := truncate(p.Name, nameW-2)
		if sel {
			nameCell = cyanStyle.Render("▸") + " " + nameCell
		}
		cells := []string{
			padRight(nameCell, nameW),
			typeStyle(p.Type).Render(padRight(truncate(p.Type, typeW), typeW)),
			padRight(truncate(fmt.Sprintf("%s:%d", p.Server, p.Port), serverW), serverW),
		}
		if wide {
			g := formatGroups(groupsOf(sv.Profile, p.Name))
			cells = append(cells, dimStyle.Render(padRight(truncate(g, groupsW), groupsW)))
		}
		cells = append(cells, latCell(p, latW))
		row := strings.Join(cells, " ")
		if sel {
			row = selStyle.Render(padRight(row, w))
		}
		b.WriteString(row)
		b.WriteString("\n")
	}
	if down > 0 {
		b.WriteString(dimStyle.Render(fmt.Sprintf("  ↓ %d 项", down)))
	}
	if len(vis) == 0 {
		b.WriteString("  " + dimStyle.Render("没有匹配的节点") + "\n")
	}
	return b.String()
}

func groupsOf(p *clashparse.Profile, name string) []string {
	var out []string
	for _, g := range p.Groups {
		for _, x := range g.Proxies {
			if x == name {
				out = append(out, g.Name)
				break
			}
		}
	}
	return out
}

// formatGroups collapses long memberships to the first two plus "+N".
func formatGroups(gs []string) string {
	if len(gs) > 2 {
		return strings.Join(gs[:2], ", ") + fmt.Sprintf(" +%d", len(gs)-2)
	}
	return strings.Join(gs, ", ")
}

func typeStyle(t string) lipgloss.Style {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "ss", "shadowsocks":
		return typeSS
	case "vmess":
		return typeVMess
	case "trojan":
		return typeTrojan
	case "vless":
		return typeVLess
	case "hysteria", "hysteria2":
		return typeHysteria
	case "ssr", "shadowsocksr":
		return typeSSR
	default:
		return dimStyle
	}
}

func latCell(p clashparse.Proxy, w int) string {
	if p.LatencyMs < 0 {
		return dimStyle.Render(padLeft("—", w))
	}
	num := padLeft(fmt.Sprintf("%d", p.LatencyMs), w-3)
	st := latGreen
	switch {
	case p.LatencyMs >= 400:
		st = latRed
	case p.LatencyMs >= 150:
		st = latYellow
	}
	return st.Render(num) + dimStyle.Render(" ms")
}

// ---------------------------------------------------------------- onboarding

func (m Model) renderOnboarding(w, bodyH int) string {
	lines := []string{
		"",
		titleStyle.Render("🐕  欢迎使用 ClashDog"),
		"",
		"轻量级 Clash 订阅管理器 —— 导入机场订阅地址，自动解析",
		"节点列表、流量配额与到期时间，并按间隔定时刷新。",
		"",
		"按 " + boldStyle.Render("a") + " 添加第一个订阅地址。",
		"",
		dimStyle.Render("导入后自动开启本地代理 127.0.0.1:7890（SOCKS5 + HTTP），"),
		dimStyle.Render("默认全局模式走第一个节点，无需任何额外配置。"),
		dimStyle.Render("支持 Clash YAML / base64 / 节点链接格式。"),
	}
	box := boxStyle.Render(strings.Join(lines, "\n"))
	ol := strings.Split(box, "\n")
	top := (bodyH - len(ol)) / 2
	if top < 0 {
		top = 0
	}
	out := make([]string, 0, bodyH)
	for i := 0; i < top; i++ {
		out = append(out, "")
	}
	for i := 0; i < len(ol) && len(out) < bodyH; i++ {
		out = append(out, ol[i])
	}
	for len(out) < bodyH {
		out = append(out, "")
	}
	return strings.Join(out, "\n")
}

// ---------------------------------------------------------------- connection log

// renderLog lists the most recent routed connections, newest first.
func (m Model) renderLog(w, bodyH int) string {
	entries := m.app.RecentConns(200)
	head := " " + boldStyle.Render("连接日志") + "  " +
		dimStyle.Render(fmt.Sprintf("%d 条 · 每秒刷新 · Esc 返回", len(entries)))
	lines := []string{head, ""}
	rows := bodyH - 2
	if rows < 1 {
		rows = 1
	}
	if len(entries) == 0 {
		lines = append(lines, "  "+dimStyle.Render("还没有连接记录——打开代理服务后访问任意网站即可看到。"))
	}
	for i := len(entries) - 1; i >= 0 && len(lines) < 2+rows; i-- {
		e := entries[i]
		ts := dimStyle.Render(e.At.Format("15:04:05"))
		var v string
		switch e.Verdict {
		case router.VerdictDirect:
			v = dimStyle.Render("直连")
		case router.VerdictReject:
			v = redStyle.Render("拒绝")
		default:
			v = cyanStyle.Render("代理")
		}
		errPart := ""
		if e.Err != "" {
			errPart = "  " + redStyle.Render(truncate(e.Err, w/2))
		}
		target := truncate(e.Target, w-36)
		lines = append(lines, "  "+ts+"  "+v+"  "+target+errPart)
	}
	return strings.Join(lines, "\n")
}

// ---------------------------------------------------------------- status bar

// renderStatus renders the status line:
//
//	left:  last status message (coloured by kind)
//	right: ⛁ fetch proxy · ⇄ listen [mode] → egress · config path
func (m Model) renderStatus(w int) string {
	msg := m.status
	if msg == "" {
		switch m.view {
		case viewOnboarding:
			msg = "按 a 添加第一个订阅地址"
		case viewLog:
			msg = "最近的连接记录"
		default:
			msg = "就绪"
		}
	}
	st := statusMsgStyle
	switch m.statusK {
	case statusOK:
		st = greenStyle
	case statusErr:
		st = redStyle
	}
	proxyPart := dimStyle.Render("直连")
	if m.app.Cfg.Proxy != "" {
		proxyPart = yellowStyle.Render(truncate(m.app.Cfg.Proxy, 30))
	}
	right := dimStyle.Render("⛁ ") + proxyPart
	if ps := m.app.ProxyStatus(); ps.Running {
		eg := ps.Egress
		if eg == "" {
			eg = "首个"
		}
		right += dimStyle.Render(" ⇄ ") + cyanStyle.Render(truncate(ps.Listen, 21)) +
			dimStyle.Render("→"+truncate(eg, 18)) +
			dimStyle.Render(" ["+m.app.CurrentMode().String()+"]")
	} else if ps.Err != "" && m.app.Cfg.Proxyd.Listen != "" {
		right += redStyle.Render(" ⇄ 错误")
	}
	right += dimStyle.Render(" · " + truncate(m.app.Path, 30))
	msgW := w - lipgloss.Width(right) - 2
	if msgW < 8 {
		msgW = 8
	}
	left := " " + st.Render(truncate(msg, msgW))
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	line := left
	if gap >= 1 {
		line += strings.Repeat(" ", gap) + right
	}
	return statusStyle.Render(padRight(line, w))
}

// ---------------------------------------------------------------- action bar

type chip struct{ key, label string }

func (m Model) renderActionBar(w int) string {
	var chips []chip
	switch m.view {
	case viewDetail:
		chips = []chip{
			{"↑↓", "移动"}, {"/", "过滤"}, {"Enter", "出口"}, {"t", "测速"},
			{"r", "刷新"}, {"e", "编辑"}, {"d", "删除"}, {"esc", "返回"},
		}
	case viewOnboarding:
		chips = []chip{{"a", "添加订阅"}, {"Esc", "跳过"}}
	case viewConfirmDelete:
		chips = []chip{{"y", "删除"}, {"n / Esc", "取消"}}
	case viewHelp:
		chips = []chip{{"任意键", "关闭"}}
	case viewLog:
		chips = []chip{{"Esc", "返回"}}
	case viewForm:
		chips = []chip{{"Tab", "切换"}, {"Enter", "保存"}, {"Esc", "取消"}}
	case viewProxy:
		chips = []chip{{"Tab", "切换"}, {"Enter", "开关/保存"}, {"Esc", "关闭"}}
	default:
		chips = []chip{
			{"↑↓", "选择"}, {"Enter", "节点"}, {"r", "刷新"}, {"R", "全部"},
			{"a", "添加"}, {"e", "编辑"}, {"d", "删除"}, {"s", "代理"},
			{"?", "帮助"}, {"q", "退出"},
		}
	}
	// Keycap chips; drop chips that no longer fit so the bar never wraps.
	parts := make([]string, 0, len(chips))
	used := 1
	for _, c := range chips {
		chunk := barKeyStyle.Render(" "+c.key+" ") + " " + barLabelStyle.Render(c.label)
		cw := lipgloss.Width(chunk) + 1
		if used+cw > w {
			break
		}
		parts = append(parts, chunk)
		used += cw
	}
	line := " " + strings.Join(parts, " ")
	if lw := lipgloss.Width(line); lw < w {
		line += strings.Repeat(" ", w-lw)
	}
	return barStyle.Render(line)
}

// ---------------------------------------------------------------- overlays

func (m Model) renderHelp() string {
	content := []string{
		titleStyle.Render("🐕 ClashDog — 按键说明"),
		"",
		boldStyle.Render("主页"),
		helpRow("↑/↓ j/k", "选择订阅"),
		helpRow("Enter", "打开节点详情"),
		helpRow("r / R", "刷新当前 / 全部"),
		helpRow("a / e / d", "添加 / 编辑 / 删除订阅"),
		helpRow("s", "代理开关与模式"),
		helpRow("m", "模式：直连 → 规则 → 全局"),
		helpRow("l", "连接日志"),
		helpRow("?", "本帮助"),
		helpRow("q", "退出"),
		"",
		boldStyle.Render("详情"),
		helpRow("↑/↓ j/k", "移动"),
		helpRow("/", "按名称过滤节点"),
		helpRow("Enter", "设为出口节点"),
		helpRow("t", "延迟测试（TCP/TLS 探测）"),
		helpRow("r", "刷新"),
		helpRow("esc", "返回"),
		"",
		boldStyle.Render("代理设置"),
		helpRow("Tab/↑↓", "切换行"),
		helpRow("Enter", "开关 / 切换模式 / 应用"),
		helpRow("Esc", "关闭"),
		"",
		boldStyle.Render("表单"),
		helpRow("Tab", "切换字段"),
		helpRow("Enter", "保存"),
		helpRow("Esc", "取消"),
		"",
		dimStyle.Render("任意键关闭"),
	}
	return boxStyle.Render(strings.Join(content, "\n"))
}

func helpRow(k, desc string) string {
	return "  " + boldStyle.Render(padRight(k, 11)) + dimStyle.Render(desc)
}

func (m Model) renderConfirm() string {
	name := ""
	if m.pendingDel < len(m.subs) {
		name = m.subs[m.pendingDel].Sub.Name
	}
	content := []string{
		titleStyle.Render("删除订阅"),
		"",
		redStyle.Render("▸ ") + boldStyle.Render(name),
		"",
		boldStyle.Render("y") + dimStyle.Render(" 删除") +
			"        " + boldStyle.Render("n / Esc") + dimStyle.Render(" 取消"),
	}
	return boxStyle.Render(strings.Join(content, "\n"))
}

func (m Model) renderProxySettings() string {
	ps := m.app.ProxyStatus()
	mode := m.app.CurrentMode()
	on := ps.Running
	switchLabel := greenStyle.Render("● 开启")
	if !on {
		switchLabel = dimStyle.Render("○ 关闭")
	}
	label := func(row int, text string) string {
		if m.proxyFocus == row {
			return cyanStyle.Render(padRight(text, 12))
		}
		return dimStyle.Render(padRight(text, 12))
	}

	// Mode segmented control: the active mode is highlighted.
	var modeParts []string
	for _, md := range []router.Mode{router.ModeDirect, router.ModeRule, router.ModeGlobal} {
		txt := " " + md.String() + " "
		if md == mode {
			modeParts = append(modeParts, selStyle.Render(txt))
		} else {
			modeParts = append(modeParts, dimStyle.Render(txt))
		}
	}

	egress := strings.TrimSpace(ps.Egress)
	if egress == "" {
		egress = "首个节点"
	}

	content := []string{
		titleStyle.Render("代理设置"),
		"",
		label(0, "代理服务") + switchLabel + dimStyle.Render("   Enter 开关"),
		label(1, "模式") + strings.Join(modeParts, " ") + dimStyle.Render("   Enter/←→ 切换"),
		label(2, "出口节点") + cyanStyle.Render(egress) + dimStyle.Render("   详情页 Enter 选择"),
	}
	if m.advanced {
		content = append(content,
			label(3, "抓取代理")+m.proxyIn.View(),
			label(4, "监听地址")+m.listenIn.View(),
			dimStyle.Render("  监听地址留空 = 关闭；两行按 Enter 生效"),
		)
	} else {
		content = append(content,
			dimStyle.Render("  默认 127.0.0.1:7890 · 按 a 打开高级设置（监听地址/抓取代理）"),
		)
	}
	content = append(content,
		"",
		dimStyle.Render(fmt.Sprintf("  运行状态：%s · 已处理 %d 个连接", statusWord(ps), ps.Conns)),
		"",
		dimStyle.Render("  Tab/↑↓ 切换 · Enter 开关或保存 · a 高级 · Esc 关闭"),
	)
	return boxStyle.Render(strings.Join(content, "\n"))
}

func statusWord(ps app.ProxyStatus) string {
	if ps.Running {
		return "运行中 " + ps.Listen
	}
	if ps.Err != "" {
		return "错误: " + ps.Err
	}
	return "未运行"
}

func (m Model) renderForm() string {
	title := "添加订阅"
	if m.form.editing {
		title = "编辑订阅 — " + m.form.origName
	}
	labels := []string{"名称", "URL", "User-Agent", "间隔"}
	content := []string{
		titleStyle.Render(title),
		"",
	}
	for i, f := range m.form.fields {
		label := dimStyle.Render(padRight(labels[i], 12))
		if i == m.form.focus && !(m.form.editing && i == 0) {
			label = cyanStyle.Render(padRight(labels[i], 12))
		}
		content = append(content, label+f.View())
	}
	content = append(content,
		"",
		dimStyle.Render("Tab 切换 · Enter 保存 · Esc 取消"),
	)
	return boxStyle.Render(strings.Join(content, "\n"))
}

// overlay splices a centered box over base content.
func overlay(base, box string, w, h int) string {
	bl := strings.Split(base, "\n")
	ol := strings.Split(box, "\n")
	start := (h - len(ol)) / 2
	if start < 0 {
		start = 0
	}
	if start+len(ol) > h {
		start = h - len(ol)
		if start < 0 {
			start = 0
		}
	}
	for len(bl) < start+len(ol) {
		bl = append(bl, "")
	}
	for i, olLine := range ol {
		ow := lipgloss.Width(olLine)
		left := (w - ow) / 2
		if left < 0 {
			left = 0
		}
		bl[start+i] = strings.Repeat(" ", left) + olLine
	}
	return strings.Join(bl, "\n")
}
