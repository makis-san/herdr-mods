package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"example.org/herdr/acct/internal/acct"
	"example.org/herdr/acct/internal/usage"
)

const (
	vAccounts = iota
	vSessions
	vUsage
)

var viewNames = []string{"Accounts", "Sessions", "Usage"}
var usageBys = []string{"account", "model", "folder", "job", "day"}
var usageSinces = []string{"1d", "7d", "30d", "90d"}

// modal is a centered box asking for input.
type modal struct {
	title     string
	hint      string
	input     textinput.Model
	providers []string // when set, a provider picker above the input
	provider  int
	submit    func(m *tui, value, provider string) tea.Cmd
}

type tui struct {
	view   int
	w, h   int
	cwd    string
	st     Status
	loaded bool

	card    int // selected account card
	cols    int // cards per row, from the last render
	session int
	urow    int

	usageBy, usageSince int
	usageRows           []usage.Row
	usageTotal          usage.Row
	dayRows             []usage.Row
	usageLoading        bool
	usageErr            string
	tok7d               map[string]int64

	spin    spinner.Model
	busy    string
	modal   *modal
	help    bool
	message string
	msgBad  bool
	msgAt   time.Time
}

type statusMsg Status
type usageMsg struct {
	rows, days []usage.Row
	total      usage.Row
	err        error
	by, since  int
}
type tok7dMsg map[string]int64
type tickMsg time.Time
type doneMsg struct {
	what string
	err  error
}

func cmdTUI(args []string) error {
	sp := spinner.New()
	sp.Spinner = spinner.MiniDot
	sp.Style = sAccent
	m := &tui{cwd: cwdOr(""), usageSince: 1, spin: sp, cols: 1}
	_, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

func (m *tui) Init() tea.Cmd {
	m.busy = "loading"
	return tea.Batch(m.loadStatus(), m.loadTok7d(), m.spin.Tick, tick())
}

func tick() tea.Cmd {
	return tea.Tick(5*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *tui) loadStatus() tea.Cmd {
	cwd := m.cwd
	return func() tea.Msg { return statusMsg(buildStatus(cwd, false)) }
}

func (m *tui) loadTok7d() tea.Cmd {
	return func() tea.Msg {
		rows, _, err := usage.Report(usage.ReportOpts{Since: time.Now().AddDate(0, 0, -7), By: "account"})
		if err != nil {
			return tok7dMsg(nil)
		}
		out := map[string]int64{}
		for _, r := range rows {
			out[r.Key] = r.Total
		}
		return tok7dMsg(out)
	}
}

func (m *tui) loadUsage() tea.Cmd {
	m.usageLoading = true
	by, since := m.usageBy, m.usageSince
	return func() tea.Msg {
		t, _ := parseSince(usageSinces[since])
		rows, total, err := usage.Report(usage.ReportOpts{Since: t, By: usageBys[by]})
		days, _, _ := usage.Report(usage.ReportOpts{Since: t, By: "day"})
		return usageMsg{rows: rows, days: days, total: total, err: err, by: by, since: since}
	}
}

// run hands the terminal to acct itself (a CLI session, a login) and comes back.
func (m *tui) run(what string, argv ...string) tea.Cmd {
	self, err := selfPath()
	if err != nil {
		return m.flash(err.Error(), true)
	}
	c := exec.Command(self, argv...)
	c.Dir = m.cwd
	c.Env = os.Environ()
	return tea.ExecProcess(c, func(err error) tea.Msg { return doneMsg{what, err} })
}

// quick runs acct in the background and reports its first line.
func (m *tui) quick(what string, argv ...string) tea.Cmd {
	m.busy = what
	return func() tea.Msg {
		out, err := exec.Command(mustSelf(), argv...).CombinedOutput()
		msg := strings.TrimSpace(string(out))
		if i := strings.IndexByte(msg, '\n'); i > 0 {
			msg = msg[:i]
		}
		if err != nil {
			return doneMsg{what, fmt.Errorf("%s", strings.TrimPrefix(msg, "acct: "))}
		}
		if msg == "" {
			msg = what
		}
		return doneMsg{msg, nil}
	}
}

func (m *tui) flash(s string, bad bool) tea.Cmd {
	m.message, m.msgBad, m.msgAt = s, bad, time.Now()
	return nil
}

func (m *tui) openModal(md *modal, placeholder string) tea.Cmd {
	ti := textinput.New()
	ti.Placeholder = placeholder
	ti.Prompt = ""
	ti.CharLimit = 200
	ti.Width = 44
	ti.TextStyle = sText
	ti.PlaceholderStyle = sDim
	ti.Cursor.Style = sAccent
	ti.Focus()
	md.input = ti
	m.modal = md
	return textinput.Blink
}

func (m *tui) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case spinner.TickMsg:
		var c tea.Cmd
		m.spin, c = m.spin.Update(msg)
		return m, c
	case statusMsg:
		m.st, m.loaded = Status(msg), true
		if m.busy == "loading" {
			m.busy = ""
		}
		m.clamp()
	case tok7dMsg:
		if msg != nil {
			m.tok7d = msg
		}
	case usageMsg:
		if msg.by == m.usageBy && msg.since == m.usageSince {
			m.usageLoading = false
			m.usageRows, m.dayRows, m.usageTotal = msg.rows, msg.days, msg.total
			m.usageErr = ""
			if msg.err != nil {
				m.usageErr = msg.err.Error()
			}
			m.clamp()
		}
	case tickMsg:
		return m, tea.Batch(m.loadStatus(), tick())
	case doneMsg:
		m.busy = ""
		if msg.err != nil {
			m.flash(msg.what+": "+msg.err.Error(), true)
		} else {
			m.flash(msg.what, false)
		}
		return m, tea.Batch(m.loadStatus(), m.loadTok7d())
	case tea.MouseMsg:
		return m, m.mouse(msg)
	case tea.KeyMsg:
		if m.modal != nil {
			return m, m.modalKey(msg)
		}
		if m.help {
			m.help = false
			return m, nil
		}
		return m, m.key(msg)
	}
	if m.modal != nil {
		var c tea.Cmd
		m.modal.input, c = m.modal.input.Update(msg)
		return m, c
	}
	return m, nil
}

func (m *tui) mouse(e tea.MouseMsg) tea.Cmd {
	if e.Action != tea.MouseActionPress || m.modal != nil {
		return nil
	}
	switch e.Button {
	case tea.MouseButtonWheelUp:
		return m.move(0, -1)
	case tea.MouseButtonWheelDown:
		return m.move(0, 1)
	}
	return nil
}

func (m *tui) modalKey(k tea.KeyMsg) tea.Cmd {
	md := m.modal
	switch k.String() {
	case "esc", "ctrl+c":
		m.modal = nil
		return nil
	case "tab", "shift+tab":
		if len(md.providers) > 0 {
			d := 1
			if k.String() == "shift+tab" {
				d = len(md.providers) - 1
			}
			md.provider = (md.provider + d) % len(md.providers)
		}
		return nil
	case "enter":
		v := strings.TrimSpace(md.input.Value())
		m.modal = nil
		if v == "" {
			return nil
		}
		prov := ""
		if len(md.providers) > 0 {
			prov = md.providers[md.provider]
		}
		return md.submit(m, v, prov)
	}
	var c tea.Cmd
	md.input, c = md.input.Update(k)
	return c
}

func (m *tui) clamp() {
	clampInt(&m.card, len(m.st.Accounts))
	waiting, running := m.sessionRows()
	clampInt(&m.session, len(waiting)+len(running))
	clampInt(&m.urow, len(m.usageRows))
}

func clampInt(v *int, n int) {
	if *v >= n {
		*v = n - 1
	}
	if *v < 0 {
		*v = 0
	}
}

func (m *tui) switchView(v int) tea.Cmd {
	m.view = v
	m.clamp()
	if v == vUsage && m.usageRows == nil && !m.usageLoading {
		return m.loadUsage()
	}
	return nil
}

// move handles arrows: a grid on Accounts, a list elsewhere.
func (m *tui) move(dx, dy int) tea.Cmd {
	switch m.view {
	case vAccounts:
		if dy != 0 {
			m.card += dy * max(m.cols, 1)
		} else {
			m.card += dx
		}
	case vSessions:
		m.session += dy + dx
	case vUsage:
		m.urow += dy + dx
	}
	m.clamp()
	return nil
}

func (m *tui) key(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "q", "ctrl+c":
		return tea.Quit
	case "?":
		m.help = true
		return nil
	case "tab":
		return m.switchView((m.view + 1) % len(viewNames))
	case "shift+tab":
		return m.switchView((m.view + len(viewNames) - 1) % len(viewNames))
	case "1", "2", "3":
		return m.switchView(int(k.String()[0] - '1'))
	case "up", "k":
		return m.move(0, -1)
	case "down", "j":
		return m.move(0, 1)
	case "left", "h":
		return m.move(-1, 0)
	case "right":
		return m.move(1, 0)
	case "r":
		m.busy = "refreshing"
		cmds := []tea.Cmd{m.loadStatus(), m.loadTok7d()}
		if m.view == vUsage {
			cmds = append(cmds, m.loadUsage())
		}
		return tea.Batch(cmds...)
	case "L":
		m.busy = "fetching limits"
		return func() tea.Msg {
			notes := usage.RefreshLimits(true)
			var bad []string
			for k, v := range notes {
				if v != "updated" {
					bad = append(bad, k+": "+v)
				}
			}
			if len(bad) > 0 {
				return doneMsg{"limits", fmt.Errorf("%s", strings.Join(bad, "; "))}
			}
			return doneMsg{"limits updated", nil}
		}
	case "c":
		return m.openModal(&modal{title: "Look at another folder", hint: "Which account each CLI gets is decided per folder.",
			submit: func(m *tui, v, _ string) tea.Cmd {
				d := acct.CanonPath(v)
				if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
					return m.flash("not a folder: "+v, true)
				}
				m.cwd = d
				return m.loadStatus()
			}}, acct.ShortPath(m.cwd))
	case "a":
		return m.openModal(&modal{title: "Add an account", hint: "Gets its own home and signs in. History, skills and settings stay shared.",
			providers: m.st.Providers,
			submit: func(m *tui, v, prov string) tea.Cmd {
				return m.run("added "+prov+"/"+v, "add", prov, v)
			}}, "account id, e.g. team-2")
	}
	switch m.view {
	case vAccounts:
		return m.accountKey(k)
	case vSessions:
		return m.sessionKey(k)
	case vUsage:
		return m.usageKey(k)
	}
	return nil
}

func (m *tui) selected() *statusAccount {
	if len(m.st.Accounts) == 0 {
		return nil
	}
	return &m.st.Accounts[m.card]
}

func (m *tui) accountKey(k tea.KeyMsg) tea.Cmd {
	a := m.selected()
	if a == nil {
		return nil
	}
	switch k.String() {
	case "enter", "s":
		return m.run(fmt.Sprintf("%s session as %s ended", a.Provider, a.ID), "exec", "--provider", a.Provider, "--account", a.ID, "--", a.Provider)
	case "l":
		return m.run("signed in "+a.Provider+"/"+a.ID, "login", a.Provider, a.ID)
	case "p", "b":
		return m.quick("pinning", "bind", m.cwd, a.Provider+"="+a.ID)
	case "u":
		return m.quick("unpinning", "unbind", m.cwd, a.Provider)
	}
	return nil
}

func (m *tui) sessionKey(k tea.KeyMsg) tea.Cmd {
	if k.String() == "x" {
		if job := m.selectedJob(); job != "" {
			return m.quick("released "+job, "release", job)
		}
		return m.flash("this session has no job to release", true)
	}
	return nil
}

func (m *tui) usageKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "g":
		m.usageBy = (m.usageBy + 1) % len(usageBys)
		m.urow = 0
		return m.loadUsage()
	case "t":
		m.usageSince = (m.usageSince + 1) % len(usageSinces)
		m.urow = 0
		return m.loadUsage()
	}
	return nil
}

func mustSelf() string {
	s, _ := selfPath()
	return s
}
