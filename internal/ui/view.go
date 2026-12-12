package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"clashdog/internal/clashparse"
)

// View renders the whole screen.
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
	b.WriteString(m.renderHeader(w))
	b.WriteString("\n")
	bodyH := h - 3
	if bodyH < 3 {
		bodyH = 3
	}
	switch m.view {
	case viewDetail:
		b.WriteString(m.renderDetail(w, bodyH))
	default:
		b.WriteString(m.renderHome(w, bodyH))
	}
	b.WriteString("\n")
	b.WriteString(m.renderStatus(w))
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
	return left + strings.Repeat(" ", gap) + right
}

// ---------------------------------------------------------------- home

func (m Model) renderHome(w, _ int) string {
	wide := w >= 104
	nameW := w - 90
	if !wide {
		nameW = w - 59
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
	if len(m.subs) == 0 {
		b.WriteString("\n  " + dimStyle.Render("还没有订阅 — 按 ") + boldStyle.Render("a") + dimStyle.Render(" 添加"))
		return b.String()
	}
	for i := range m.subs {
		b.WriteString(m.homeRow(i, wide, nameW))
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func homeHeader(wide bool, nameW int) string {
	cells := []string{
		dimStyle.Render(padRight("名称", nameW)),
		dimStyle.Render(padLeft("节点", 5)),
		dimStyle.Render(padRight("配额", 22)),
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

func (m Model) homeRow(i int, wide bool, nameW int) string {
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
	prefix := "  "
	if sel {
		prefix = "▸ "
	}
	cells := []string{
		padRight(prefix+truncate(sv.Sub.Name, nameW-2), nameW),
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
		row = selStyle.Render(row)
	}
	return row
}

func quotaBar(q clashparse.Quota) string {
	const barW = 22
	if !q.Has || q.Total == 0 {
		return dimStyle.Render(padRight("–", barW))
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
	return st.Render(bar)
}

func expiresCell(q clashparse.Quota) string {
	t := q.ExpireTime()
	if t.IsZero() {
		return dimStyle.Render(padRight("–", 18))
	}
	days := int(time.Until(t).Hours() / 24)
	s := t.Format("2006-01-02")
	st := dimStyle
	if days < 0 {
		s += " 已到期"
		st = redStyle
	} else {
		s += fmt.Sprintf(" %d天", days)
		if days <= 15 {
			st = yellowStyle
		}
	}
	return st.Render(padRight(s, 18))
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

func (m Model) renderDetail(w, _ int) string {
	if m.detailSub >= len(m.subs) {
		return ""
	}
	sv := m.subs[m.detailSub]
	wide := w >= 104
	const nameW, typeW, serverW, latW = 32, 9, 26, 9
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
	for ri, idx := range vis {
		p := sv.Profile.Proxies[idx]
		sel := ri == cur
		prefix := "  "
		if sel {
			prefix = "▸ "
		}
		cells := []string{
			padRight(prefix+truncate(p.Name, nameW-2), nameW),
			dimStyle.Render(padRight(truncate(p.Type, typeW), typeW)),
			padRight(truncate(p.Server, serverW-1)+fmt.Sprintf(":%d", p.Port), serverW),
		}
		if wide {
			g := groupsOf(sv.Profile, p.Name)
			cells = append(cells, dimStyle.Render(padRight(truncate(g, groupsW), groupsW)))
		}
		cells = append(cells, latCell(p, latW))
		row := strings.Join(cells, " ")
		if sel {
			row = selStyle.Render(row)
		}
		b.WriteString(row)
		b.WriteString("\n")
	}
	if len(vis) == 0 {
		b.WriteString("  " + dimStyle.Render("没有匹配的节点") + "\n")
	}
	b.WriteString("  " + dimStyle.Render("/ 过滤 · t 测速 · r 刷新 · e 编辑 · d 删除 · esc 返回"))
	return b.String()
}

func groupsOf(p *clashparse.Profile, name string) string {
	var out []string
	for _, g := range p.Groups {
		for _, x := range g.Proxies {
			if x == name {
				out = append(out, g.Name)
				break
			}
		}
	}
	return strings.Join(out, ", ")
}

func latCell(p clashparse.Proxy, w int) string {
	if p.LatencyMs < 0 {
		return dimStyle.Render(padLeft("—", w))
	}
	s := padLeft(fmt.Sprintf("%d ms", p.LatencyMs), w)
	st := latGreen
	switch {
	case p.LatencyMs >= 400:
		st = latRed
	case p.LatencyMs >= 150:
		st = latYellow
	}
	return st.Render(s)
}

// ---------------------------------------------------------------- status bar

func (m Model) renderStatus(w int) string {
	left := ""
	if time.Since(m.statusAt) < 8*time.Second {
		left = m.status
	} else {
		switch m.view {
		case viewDetail:
			left = "↑↓ 移动 · / 过滤 · t 测速 · r 刷新 · esc 返回"
		default:
			left = "↑↓ 选择 · enter 节点 · r 刷新 · a 添加 · e 编辑 · d 删除 · s 代理 · ? 帮助 · q 退出"
		}
	}
	proxy := "direct"
	if m.app.Cfg.Proxy != "" {
		proxy = m.app.Cfg.Proxy
	}
	right := "⛁ " + truncate(proxy, 30) + " · " + truncate(m.app.Path, 44)
	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(right)
	gap := w - leftW - rightW
	if gap < 1 {
		return truncate(left, w)
	}
	return dimStyle.Render(left) + strings.Repeat(" ", gap) + dimStyle.Render(right)
}

// ---------------------------------------------------------------- overlays

func (m Model) renderHelp() string {
	content := []string{
		titleStyle.Render("🐕 ClashDog — 按键说明"),
		"",
		boldStyle.Render("主页"),
		"  ↑/↓ j/k         选择订阅",
		"  Enter           打开节点详情",
		"  r / R           刷新当前 / 全部",
		"  a / e / d       添加 / 编辑 / 删除订阅",
		"  s               代理与默认间隔",
		"  ?               本帮助        q 退出",
		"",
		boldStyle.Render("详情"),
		"  ↑/↓ PgUp/PgDn  移动",
		"  /              按名称过滤节点",
		"  t              延迟测试（TCP/TLS 探测）",
		"  r              刷新            esc/q 返回",
		"",
		boldStyle.Render("表单"),
		"  Tab / Shift+Tab  切换字段",
		"  Enter            保存        Esc 取消",
		"",
		dimStyle.Render("（任意键关闭）"),
	}
	return boxStyle.Render(strings.Join(content, "\n"))
}

func (m Model) renderConfirm() string {
	name := ""
	if m.pendingDel < len(m.subs) {
		name = m.subs[m.pendingDel].Sub.Name
	}
	content := []string{
		boldStyle.Render("删除订阅？"),
		"",
		"  ▸ " + boldStyle.Render(name),
		"",
		dimStyle.Render("y  删除        n / Esc  取消"),
	}
	return boxStyle.Render(strings.Join(content, "\n"))
}

func (m Model) renderProxySettings() string {
	proxyPrompt, intervalPrompt := "  ", "  "
	if m.proxyFocus == 0 {
		proxyPrompt = "› "
	} else {
		intervalPrompt = "› "
	}
	m.proxyIn.Prompt = proxyPrompt
	m.intervalIn.Prompt = intervalPrompt
	content := []string{
		titleStyle.Render("代理与默认设置"),
		"",
		padRight("代理", 16) + m.proxyIn.View(),
		padRight("默认间隔", 16) + m.intervalIn.View(),
		"",
		dimStyle.Render("http://主机:端口 · socks5://主机:端口 · 留空 = 直连"),
		dimStyle.Render("Tab 切换 · Enter 保存 · Esc 取消"),
	}
	return boxStyle.Render(strings.Join(content, "\n"))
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
		label := padRight(labels[i], 11)
		if m.form.editing && i == 0 {
			label = dimStyle.Render(label)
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
