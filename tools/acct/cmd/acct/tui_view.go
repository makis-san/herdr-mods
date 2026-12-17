package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	ltable "github.com/charmbracelet/lipgloss/table"
	"github.com/charmbracelet/x/ansi"

	"example.org/herdr/acct/internal/acct"
	"example.org/herdr/acct/internal/usage"
)

// ANSI colors, so the UI follows the terminal's theme (Omarchy sets it).
var (
	cAccent = lipgloss.Color("4")
	cAlt    = lipgloss.Color("5")
	cGreen  = lipgloss.Color("2")
	cYellow = lipgloss.Color("3")
	cRed    = lipgloss.Color("1")
	cDim    = lipgloss.Color("8")
	cText   = lipgloss.Color("7")
	cBright = lipgloss.Color("15")
	cOnPill = lipgloss.Color("0")

	sText   = lipgloss.NewStyle().Foreground(cText)
	sBright = lipgloss.NewStyle().Foreground(cBright).Bold(true)
	sDim    = lipgloss.NewStyle().Foreground(cDim)
	sAccent = lipgloss.NewStyle().Foreground(cAccent)
	sGreen  = lipgloss.NewStyle().Foreground(cGreen)
	sYellow = lipgloss.NewStyle().Foreground(cYellow)
	sRed    = lipgloss.NewStyle().Foreground(cRed)
	sBrand  = lipgloss.NewStyle().Background(cAccent).Foreground(cOnPill).Bold(true).Padding(0, 1)
)

func providerColor(p string) lipgloss.Color {
	switch p {
	case "claude":
		return lipgloss.Color("173")
	case "codex":
		return lipgloss.Color("6")
	}
	return cAlt
}

func providerTag(p string) string {
	return lipgloss.NewStyle().Foreground(providerColor(p)).Bold(true).Render(p)
}

func pctColor(p float64) lipgloss.Color {
	switch {
	case p >= 85:
		return cRed
	case p >= 60:
		return cYellow
	}
	return cGreen
}

func trunc(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(s, w, "…")
}

// spread puts left and right on one line of width w.
func spread(left, right string, w int) string {
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return trunc(left, w-lipgloss.Width(right)-1) + " " + right
	}
	return left + strings.Repeat(" ", gap) + right
}

func gauge(pct float64, w int) string {
	if w < 1 {
		return ""
	}
	n := int(pct/100*float64(w) + 0.5)
	if n > w {
		n = w
	}
	if pct > 0 && n == 0 {
		n = 1
	}
	return lipgloss.NewStyle().Foreground(pctColor(pct)).Render(strings.Repeat("━", n)) +
		lipgloss.NewStyle().Foreground(cDim).Render(strings.Repeat("━", w-n))
}

func windowUsed(w *usage.Window) (float64, bool) {
	if w == nil {
		return 0, false
	}
	if w.ResetsAt > 0 && time.Now().UnixMilli() >= w.ResetsAt {
		return 0, true
	}
	return w.UsedPct, true
}

func resetShort(w *usage.Window) string {
	if w == nil || w.ResetsAt == 0 || time.Now().UnixMilli() >= w.ResetsAt {
		return ""
	}
	t := time.UnixMilli(w.ResetsAt)
	if time.Until(t) < 20*time.Hour {
		return t.Format("15:04")
	}
	return t.Format("Mon")
}

// ------------------------------------------------------------------ frame

func (m *tui) View() string {
	if m.w == 0 {
		return ""
	}
	header := m.header()
	footer := m.footer()
	bodyH := m.h - lipgloss.Height(header) - lipgloss.Height(footer)
	if bodyH < 3 {
		bodyH = 3
	}
	var body string
	switch {
	case m.modal != nil:
		body = lipgloss.Place(m.w, bodyH, lipgloss.Center, lipgloss.Center, m.modalView())
	case m.help:
		body = lipgloss.Place(m.w, bodyH, lipgloss.Center, lipgloss.Center, m.helpView())
	case !m.loaded:
		body = lipgloss.Place(m.w, bodyH, lipgloss.Center, lipgloss.Center, m.spin.View()+sDim.Render(" reading accounts…"))
	default:
		var content string
		var selTop, selBot int
		switch m.view {
		case vAccounts:
			content, selTop, selBot = m.accountsView()
		case vSessions:
			content, selTop, selBot = m.sessionsView()
		case vUsage:
			content, selTop, selBot = m.usageView()
		}
		body = scrollTo(content, bodyH, selTop, selBot)
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, body, footer)
}

// scrollTo shows h lines of s, keeping lines selTop..selBot in view.
func scrollTo(s string, h, selTop, selBot int) string {
	lines := strings.Split(s, "\n")
	off := 0
	if selBot >= h {
		off = selBot - h + 1
	}
	if selTop < off {
		off = selTop
	}
	if off > len(lines)-h {
		off = max(len(lines)-h, 0)
	}
	lines = lines[off:]
	if len(lines) > h {
		lines = lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

func (m *tui) header() string {
	// Tabs with an underline that marks the active one.
	brand := sBrand.Render("acct")
	var tabs, under strings.Builder
	tabs.WriteString(" " + brand + "  ")
	under.WriteString(sDim.Render(strings.Repeat("─", lipgloss.Width(brand)+3)))
	for i, n := range viewNames {
		label := fmt.Sprintf(" %d %s ", i+1, n)
		w := lipgloss.Width(label)
		if i == m.view {
			tabs.WriteString(lipgloss.NewStyle().Foreground(cBright).Bold(true).Render(label))
			under.WriteString(sAccent.Render(strings.Repeat("━", w)))
		} else {
			tabs.WriteString(sDim.Render(label))
			under.WriteString(sDim.Render(strings.Repeat("─", w)))
		}
		tabs.WriteString(" ")
		under.WriteString(sDim.Render("─"))
	}
	right := sDim.Render(acct.ShortPath(m.cwd)) + " "
	if m.busy != "" {
		right = m.spin.View() + " " + sDim.Render(m.busy) + "  " + right
	}
	line1 := spread(tabs.String(), right, m.w)
	rest := m.w - lipgloss.Width(under.String())
	line2 := under.String() + sDim.Render(strings.Repeat("─", max(rest, 0)))
	return lipgloss.JoinVertical(lipgloss.Left, line1, line2, m.context(), "")
}

// context: what each CLI runs as in the current folder.
func (m *tui) context() string {
	if !m.loaded {
		return ""
	}
	parts := []string{sDim.Render(" here ")}
	for _, h := range m.st.Here {
		if h.Error != "" {
			parts = append(parts, providerTag(h.Provider)+" "+sRed.Render(h.Error))
			continue
		}
		why := h.Source
		switch h.Source {
		case "main":
			why = "default"
		case "rule", "pin", "file":
			if h.Detail != "" {
				why += " " + acct.ShortPath(h.Detail)
			}
		}
		if h.Pool != "" {
			why += " · pool " + h.Pool
		}
		parts = append(parts, providerTag(h.Provider)+sDim.Render(" → ")+sBright.Render(h.ID)+" "+sDim.Render(why))
	}
	line := strings.Join(parts, "   ")
	if !m.st.Shims.Active {
		line = spread(line, sYellow.Render("⚠ shims not on PATH")+" ", m.w)
	}
	return trunc(line, m.w)
}

func (m *tui) footer() string {
	if m.message != "" && time.Since(m.msgAt) < 6*time.Second {
		icon, st := "✓", sGreen
		if m.msgBad {
			icon, st = "✗", sRed
		}
		return trunc(" "+st.Render(icon+" "+m.message), m.w)
	}
	var keys [][2]string
	switch {
	case m.modal != nil:
		keys = [][2]string{{"enter", "confirm"}, {"esc", "cancel"}}
		if len(m.modal.providers) > 0 {
			keys = append(keys, [2]string{"tab", "provider"})
		}
	case m.view == vAccounts:
		keys = [][2]string{{"↑↓←→", "select"}, {"enter", "start here"}, {"p", "pin folder"}, {"u", "unpin"}, {"l", "log in"}, {"a", "add"}, {"L", "limits"}}
	case m.view == vSessions:
		keys = [][2]string{{"↑↓", "select"}, {"x", "release lease"}}
	case m.view == vUsage:
		keys = [][2]string{{"g", "by " + usageBys[m.usageBy]}, {"t", usageSinces[m.usageSince]}, {"↑↓", "select"}}
	}
	if m.modal == nil {
		keys = append(keys, [2]string{"tab", "view"}, [2]string{"c", "folder"}, [2]string{"r", "refresh"})
	}
	var b strings.Builder
	b.WriteString(" ")
	for _, k := range keys {
		b.WriteString(sText.Bold(true).Render(k[0]) + " " + sDim.Render(k[1]) + "   ")
	}
	return spread(trunc(b.String(), m.w-12), sDim.Render("? help  q quit "), m.w)
}

// --------------------------------------------------------------- accounts

const cardW = 42

func (m *tui) isHere(a statusAccount) bool {
	for _, h := range m.st.Here {
		if h.Provider == a.Provider && h.ID == a.ID && h.Error == "" {
			return true
		}
	}
	return false
}

func (m *tui) accountsView() (string, int, int) {
	if len(m.st.Accounts) == 0 {
		return lipgloss.Place(m.w, 6, lipgloss.Center, lipgloss.Center, sDim.Render("No accounts. Press a to add one.")), 0, 0
	}
	w := cardW
	if m.w-2 < w {
		w = m.w - 2
	}
	m.cols = max(1, (m.w-1)/(w+1))
	// Spread spare width across the cards.
	if m.cols > 1 || m.w-2 > w {
		w = min((m.w-1)/m.cols-1, 56)
	}
	var rows []string
	var row []string
	selTop, selBot, lineAt := 0, 0, 0
	for i, a := range m.st.Accounts {
		row = append(row, m.cardView(a, i == m.card, w))
		if len(row) == m.cols || i == len(m.st.Accounts)-1 {
			r := indent(lipgloss.JoinHorizontal(lipgloss.Top, intersperse(row, " ")...))
			h := lipgloss.Height(r)
			if m.card/m.cols == len(rows) {
				selTop, selBot = lineAt, lineAt+h-1
			}
			rows = append(rows, r)
			lineAt += h
			row = nil
		}
	}
	out := strings.Join(rows, "\n")
	if a := m.selected(); a != nil && len(a.Problems) > 0 {
		out += "\n" + sYellow.Render(" ! "+strings.Join(a.Problems, "\n ! "))
	}
	half := max((m.w-4)/2, 30)
	panels := lipgloss.JoinHorizontal(lipgloss.Top,
		lipgloss.NewStyle().Width(half).Render(m.poolsPanel(half-2)), "  ",
		lipgloss.NewStyle().Width(half).Render(m.pinsPanel(half-2)))
	if m.w < 90 {
		panels = m.poolsPanel(m.w-2) + "\n\n" + m.pinsPanel(m.w-2)
	}
	return out + "\n\n" + indent(panels), selTop, selBot
}

func indent(s string) string { return lipgloss.NewStyle().MarginLeft(1).Render(s) }

func intersperse(xs []string, sep string) []string {
	out := make([]string, 0, len(xs)*2)
	for i, x := range xs {
		if i > 0 {
			out = append(out, sep)
		}
		out = append(out, x)
	}
	return out
}

func (m *tui) remaining(provider, id string) string {
	for _, a := range m.st.Accounts {
		if a.Provider == provider && a.ID == id && a.Remaining != nil {
			r := *a.Remaining
			return lipgloss.NewStyle().Foreground(pctColor(100 - r)).Render(fmt.Sprintf("%.0f%% left", r))
		}
	}
	return sDim.Render("? left")
}

func (m *tui) poolsPanel(w int) string {
	lines := []string{sBright.Render("Pools") + sDim.Render("  a job on a pool gets the member with most headroom")}
	names := make([]string, 0, len(m.st.Pools))
	for n := range m.st.Pools {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		for _, p := range sortedKeys(m.st.Pools[n]) {
			var ms []string
			for _, id := range m.st.Pools[n][p] {
				ms = append(ms, sText.Render(id)+" "+m.remaining(p, id))
			}
			lines = append(lines, trunc(lipgloss.NewStyle().Foreground(cAlt).Render("◇ "+n)+"  "+providerTag(p)+"  "+strings.Join(ms, sDim.Render(" · ")), w))
		}
	}
	if len(names) == 0 {
		lines = append(lines, sDim.Render("None yet. In ~/.config/acct/config.toml:"),
			sText.Render("  [pools.team]"), sText.Render(`  claude = ["main", "work"]`))
	}
	return strings.Join(lines, "\n")
}

func (m *tui) pinsPanel(w int) string {
	lines := []string{sBright.Render("Pinned folders") + sDim.Render("  p pins the current folder")}
	for _, p := range m.st.Pins {
		job := ""
		if p.Job != "" {
			job = sDim.Render("  job " + p.Job)
		}
		lines = append(lines, trunc(sText.Render(acct.ShortPath(p.Path))+"  "+providerTag(p.Provider)+sDim.Render(" → ")+sBright.Render(p.Account)+job, w))
	}
	if len(m.st.Pins) == 0 {
		lines = append(lines, sDim.Render("None. Folder rules in config.toml work too:"),
			sText.Render(`  [[rule]] path = "~/sample-app/**"`), sText.Render(`           claude = "work"`))
	}
	return strings.Join(lines, "\n")
}

func (m *tui) cardView(a statusAccount, sel bool, w int) string {
	in := w - 4
	border := cDim
	if sel {
		border = cAccent
	}
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).Padding(0, 1).Width(w - 2)

	name := sBright.Render(a.ID)
	if sel {
		name = lipgloss.NewStyle().Foreground(cAccent).Bold(true).Render(a.ID)
	}
	left := providerTag(a.Provider) + " " + name
	if m.isHere(a) {
		left += " " + sGreen.Render("● here")
	}
	plan := a.Identity.Plan
	if plan == "" && a.Limits != nil {
		plan = a.Limits.Plan
	}
	lines := []string{spread(left, sDim.Render(plan), in)}

	switch {
	case !a.Identity.LoggedIn:
		lines = append(lines, sRed.Render("not signed in · press l"))
	case a.Identity.Email != "":
		lines = append(lines, sText.Render(trunc(a.Identity.Email, in)))
	default:
		lines = append(lines, sDim.Render(a.Identity.Method))
	}
	lines = append(lines, "")

	l := a.Limits
	if l == nil || (l.FiveHour == nil && l.Week == nil) {
		lines = append(lines, sDim.Render("5h   ")+sDim.Render(strings.Repeat("╌", in-5)),
			sDim.Render("week ")+sDim.Render(strings.Repeat("╌", in-5)),
			sDim.Render("no limit reading yet · L fetches"))
	} else {
		for _, x := range []struct {
			label string
			w     *usage.Window
		}{{"5h", l.FiveHour}, {"week", l.Week}} {
			p, ok := windowUsed(x.w)
			lab := sDim.Render(fmt.Sprintf("%-5s", x.label))
			if !ok {
				lines = append(lines, lab+sDim.Render(strings.Repeat("╌", in-5)))
				continue
			}
			pct := lipgloss.NewStyle().Foreground(pctColor(p)).Bold(true).Render(fmt.Sprintf("%3.0f%%", p))
			rs := sDim.Render(fmt.Sprintf("%6s", resetShort(x.w)))
			lines = append(lines, lab+gauge(p, in-5-5-7)+" "+pct+" "+rs)
		}
		lines = append(lines, sDim.Render(fmt.Sprintf("updated %s ago · %s", ago(time.UnixMilli(l.UpdatedAt)), l.Source)))
	}
	lines = append(lines, "")

	var foot []string
	if a.Running > 0 {
		foot = append(foot, sGreen.Render(fmt.Sprintf("▶ %d running", a.Running)))
	} else {
		foot = append(foot, sDim.Render("idle"))
	}
	if n, ok := m.tok7d[a.Provider+"/"+a.ID]; ok {
		foot = append(foot, sText.Render(human(n))+sDim.Render(" / 7d"))
	}
	for _, p := range a.Pools {
		foot = append(foot, lipgloss.NewStyle().Foreground(cAlt).Render("◇ "+p))
	}
	if len(a.Problems) > 0 {
		foot = append(foot, sYellow.Render("! "+fmt.Sprint(len(a.Problems))))
	}
	lines = append(lines, trunc(strings.Join(foot, sDim.Render(" · ")), in))
	return box.Render(strings.Join(lines, "\n"))
}

// --------------------------------------------------------------- sessions

// sessionRows: reservations still waiting for their agent, then running
// sessions (a running job's lease is the session itself).
func (m *tui) sessionRows() (waiting []acct.Lease, running []sessionView) {
	for _, l := range m.st.Leases {
		if l.PID == 0 {
			waiting = append(waiting, l)
		}
	}
	return waiting, m.st.Running
}

// selectedJob is the job under the cursor on Sessions, if any.
func (m *tui) selectedJob() string {
	waiting, running := m.sessionRows()
	if m.session < len(waiting) {
		return waiting[m.session].Job
	}
	if i := m.session - len(waiting); i < len(running) {
		return running[i].Job
	}
	return ""
}

func tailPath(p string, w int) string {
	p = acct.ShortPath(p)
	if lipgloss.Width(p) <= w || w < 4 {
		return p
	}
	r := []rune(p)
	return "…" + string(r[len(r)-w+1:])
}

func (m *tui) sessionsView() (string, int, int) {
	waiting, running := m.sessionRows()
	if len(waiting)+len(running) == 0 {
		msg := sDim.Render("Nothing running through acct.") + "\n\n" +
			sDim.Render("Start one from Accounts with ") + sText.Render("enter") + sDim.Render(", or run ") + sText.Render("acct exec --pool <name> --job <id> -- claude")
		return lipgloss.Place(m.w, 8, lipgloss.Center, lipgloss.Center, lipgloss.NewStyle().Align(lipgloss.Center).Render(msg)), 0, 0
	}
	dirW := max(m.w-92, 16)
	var rows [][]string
	for _, l := range waiting {
		rows = append(rows, []string{sYellow.Render("◌ reserved"), providerTag(l.Provider) + " " + sBright.Render(l.Account), dash(l.Job), poolOr(l.Pool), tailPath(l.Dir, dirW), "—", since(l.Created)})
	}
	for _, r := range running {
		rows = append(rows, []string{sGreen.Render("▶ running"), providerTag(r.Provider) + " " + sBright.Render(r.Account), dash(r.Job), poolOr(r.Pool), tailPath(r.Dir, dirW), dash(r.Terminal), since(r.Since)})
	}
	sel := m.session
	t := ltable.New().
		Border(lipgloss.RoundedBorder()).
		BorderStyle(sDim).
		BorderRow(false).BorderColumn(false).
		Headers("STATE", "ACCOUNT", "JOB", "POOL", "FOLDER", "TERMINAL", "SINCE").
		Rows(rows...).
		StyleFunc(func(row, col int) lipgloss.Style {
			s := lipgloss.NewStyle().Padding(0, 1)
			if row == ltable.HeaderRow {
				return s.Foreground(cDim).Bold(true)
			}
			if row == sel {
				return s.Foreground(cBright).Bold(true).Background(lipgloss.Color("0"))
			}
			return s.Foreground(cText)
		})
	hint := sDim.Render("  ◌ reserved: a lease waiting for its agent (acct lease).  x releases the selected job.")
	out := indent(t.Render()) + "\n" + hint
	// Border, header and its rule take 3 lines.
	return out, 3 + sel, 3 + sel
}

func poolOr(p string) string {
	if p == "" {
		return "—"
	}
	return p
}

func since(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	return ago(t)
}

// ------------------------------------------------------------------ usage

func (m *tui) usageView() (string, int, int) {
	if m.usageErr != "" {
		return sRed.Render(" " + m.usageErr), 0, 0
	}
	if m.usageRows == nil {
		return lipgloss.Place(m.w, 8, lipgloss.Center, lipgloss.Center, m.spin.View()+sDim.Render(" reading session logs…")), 0, 0
	}
	t := m.usageTotal
	tiles := []struct{ label, value, sub string }{
		{"tokens", human(t.Total), "last " + usageSinces[m.usageSince]},
		{"input · output", human(t.In) + " · " + human(t.Out), "without cache"},
		{"cache", human(t.CR + t.CW), pct(t.CR+t.CW, t.Total) + " of all"},
		{"calls", fmt.Sprint(t.Calls), fmt.Sprintf("%d sessions", t.Sessions)},
	}
	perRow := len(tiles)
	if m.w < 100 {
		perRow = 2
	}
	tw := max((m.w-2)/perRow-1, 14)
	var ts []string
	for i, x := range tiles {
		color := cAccent
		if i == 0 {
			color = cAlt
		}
		ts = append(ts, lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cDim).Padding(0, 1).Width(tw-2).Render(
			sDim.Render(x.label)+"\n"+lipgloss.NewStyle().Foreground(color).Bold(true).Render(x.value)+"\n"+sDim.Render(x.sub)))
	}
	var tileRows []string
	for i := 0; i < len(ts); i += perRow {
		tileRows = append(tileRows, lipgloss.JoinHorizontal(lipgloss.Top, intersperse(ts[i:min(i+perRow, len(ts))], " ")...))
	}
	top := indent(strings.Join(tileRows, "\n"))
	chart := m.dailyChart()
	head := top + "\n\n" + chart + "\n\n"
	lead := lipgloss.Height(head) - 1

	// Breakdown by the chosen grouping.
	title := " " + sBright.Render("By "+usageBys[m.usageBy]) + sDim.Render(fmt.Sprintf("  %d rows", len(m.usageRows)))
	if m.usageLoading {
		title += "  " + m.spin.View()
	}
	keyW := 0
	for _, r := range m.usageRows {
		keyW = max(keyW, lipgloss.Width(r.Key))
	}
	keyW = min(max(keyW, 10), m.w/3)
	statsW := 34
	barW := max(m.w-keyW-statsW-10, 8)
	maxT := int64(1)
	for _, r := range m.usageRows {
		maxT = max(maxT, r.Total)
	}
	lines := []string{title, ""}
	for i, r := range m.usageRows {
		mark, key := "  ", sText.Render(fmt.Sprintf("%-*s", keyW, trunc(r.Key, keyW)))
		if i == m.urow {
			mark, key = sAccent.Render("▌ "), lipgloss.NewStyle().Foreground(cBright).Bold(true).Render(fmt.Sprintf("%-*s", keyW, trunc(r.Key, keyW)))
		}
		n := max(int(float64(barW)*float64(r.Total)/float64(maxT)+0.5), 1)
		bar := sAccent.Render(strings.Repeat("━", n)) + sDim.Render(strings.Repeat("━", barW-n))
		stats := fmt.Sprintf("%7s %5s  %s", human(r.Total), pct(r.Total, t.Total), sDim.Render(fmt.Sprintf("%s out · %d calls", human(r.Out), r.Calls)))
		lines = append(lines, " "+mark+key+"  "+bar+"  "+stats)
	}
	sel := lead + 3 + m.urow
	return head + strings.Join(lines, "\n"), sel, sel
}

func pct(a, b int64) string {
	if b == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.0f%%", 100*float64(a)/float64(b))
}

// dailyChart draws tokens per day as columns with eighth-block tops.
func (m *tui) dailyChart() string {
	days := append([]usage.Row(nil), m.dayRows...)
	sort.Slice(days, func(i, j int) bool { return days[i].Key < days[j].Key })
	const h = 6
	colW := 3
	maxCols := max((m.w-12)/colW, 1)
	if len(days) > maxCols {
		days = days[len(days)-maxCols:]
	}
	if len(days) > 0 && len(days)*4 <= m.w-12 {
		colW = min((m.w-12)/len(days), 12)
	}
	var top int64 = 1
	for _, d := range days {
		top = max(top, d.Total)
	}
	blocks := []string{" ", "▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"}
	title := " " + sBright.Render("Tokens per day") + sDim.Render("  peak "+human(top))
	if len(days) == 0 {
		return title + "\n" + sDim.Render("  no activity in this range")
	}
	rows := make([]string, 0, h+2)
	for level := h - 1; level >= 0; level-- {
		var b strings.Builder
		axis := "        "
		if level == h-1 {
			axis = fmt.Sprintf("%7s ", human(top))
		} else if level == 0 {
			axis = fmt.Sprintf("%7s ", "0")
		}
		b.WriteString(sDim.Render(axis) + sDim.Render("│"))
		for i, d := range days {
			eighths := int(float64(d.Total) / float64(top) * h * 8)
			fill := eighths - level*8
			cell := blocks[max(min(fill, 8), 0)]
			if d.Total > 0 && level == 0 && fill <= 0 {
				cell = "▁"
			}
			color := cAccent
			if i == len(days)-1 {
				color = cAlt
			}
			gap := 1
			if colW >= 8 {
				gap = 2
			}
			b.WriteString(lipgloss.NewStyle().Foreground(color).Render(strings.Repeat(cell, colW-gap)) + strings.Repeat(" ", gap))
		}
		rows = append(rows, b.String())
	}
	var lab strings.Builder
	lab.WriteString(strings.Repeat(" ", 9))
	for i, d := range days {
		label := d.Key
		if t, err := time.Parse("2006-01-02", d.Key); err == nil {
			switch {
			case colW >= 8:
				label = t.Format("Mon 2")
			case colW >= 4:
				label = t.Format("2")
			default:
				label = ""
				if i%5 == 0 {
					label = t.Format("2")
				}
			}
		}
		st := sDim
		if i == len(days)-1 {
			st = lipgloss.NewStyle().Foreground(cAlt)
		}
		lab.WriteString(st.Render(fmt.Sprintf("%-*s", colW, trunc(label, colW-1))))
	}
	rows = append(rows, sDim.Render(strings.Repeat(" ", 8)+"└"+strings.Repeat("─", len(days)*colW)), lab.String())
	return title + "\n" + strings.Join(rows, "\n")
}

// ------------------------------------------------------------ overlays

func (m *tui) modalView() string {
	md := m.modal
	w := min(60, m.w-4)
	var b strings.Builder
	b.WriteString(sBright.Render(md.title) + "\n")
	b.WriteString(lipgloss.NewStyle().Foreground(cDim).Width(w - 4).Render(md.hint))
	b.WriteString("\n\n")
	if len(md.providers) > 0 {
		var ps []string
		for i, p := range md.providers {
			if i == md.provider {
				ps = append(ps, lipgloss.NewStyle().Background(providerColor(p)).Foreground(cOnPill).Bold(true).Padding(0, 1).Render(p))
			} else {
				ps = append(ps, sDim.Padding(0, 1).Render(p))
			}
		}
		b.WriteString(strings.Join(ps, " ") + sDim.Render("   tab to switch") + "\n\n")
	}
	md.input.Width = w - 10
	field := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cAccent).Padding(0, 1).Width(w - 6).Render(md.input.View())
	b.WriteString(field + "\n\n")
	b.WriteString(sText.Bold(true).Render("enter") + sDim.Render(" confirm   ") + sText.Bold(true).Render("esc") + sDim.Render(" cancel"))
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cAccent).Padding(1, 2).Width(w).Render(b.String())
}

func (m *tui) helpView() string {
	sec := func(title string, keys ...[2]string) string {
		kw := 0
		for _, k := range keys {
			kw = max(kw, lipgloss.Width(k[0]))
		}
		var b strings.Builder
		b.WriteString(lipgloss.NewStyle().Foreground(cAccent).Bold(true).Render(title) + "\n")
		for _, k := range keys {
			b.WriteString(sText.Bold(true).Render(k[0]+strings.Repeat(" ", kw-lipgloss.Width(k[0])+2)) + sDim.Render(k[1]) + "\n")
		}
		return b.String()
	}
	left := sec("Everywhere",
		[2]string{"tab 1-3", "switch view"}, [2]string{"arrows hjkl", "move"}, [2]string{"c", "other folder"},
		[2]string{"a", "add account"}, [2]string{"L", "fetch limits"}, [2]string{"r", "refresh"}, [2]string{"q", "quit"})
	right := sec("Accounts",
		[2]string{"enter", "start CLI as it"}, [2]string{"p", "pin folder to it"}, [2]string{"u", "unpin folder"},
		[2]string{"l", "log in again"}) + "\n" +
		sec("Sessions", [2]string{"x", "release lease"}) + "\n" +
		sec("Usage", [2]string{"g", "group by"}, [2]string{"t", "time range"})
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, "    ", right)
	foot := sDim.Render("rules, pools: ~/.config/acct/config.toml")
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cAccent).Padding(0, 2).Render(body + "\n" + foot)
}
