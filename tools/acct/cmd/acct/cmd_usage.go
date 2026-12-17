package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"example.org/herdr/acct/internal/acct"
	"example.org/herdr/acct/internal/usage"
)

func parseSince(s string) (time.Time, error) {
	if s == "" || s == "all" {
		return time.Time{}, nil
	}
	if n, ok := strings.CutSuffix(s, "d"); ok {
		d, err := strconv.Atoi(n)
		if err != nil {
			return time.Time{}, usagef("--since %q: use 7d, 12h or 2026-12-01", s)
		}
		return time.Now().AddDate(0, 0, -d), nil
	}
	if d, err := time.ParseDuration(s); err == nil {
		return time.Now().Add(-d), nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
		return t, nil
	}
	return time.Time{}, usagef("--since %q: use 7d, 12h or 2026-12-01", s)
}

func cmdUsage(args []string) error {
	fs := flag.NewFlagSet("usage", flag.ContinueOnError)
	by := fs.String("by", "account", "")
	since := fs.String("since", "7d", "")
	prov := fs.String("provider", "", "")
	account := fs.String("account", "", "")
	asJSON := fs.Bool("json", false, "")
	if _, _, err := parse(fs, args); err != nil {
		return err
	}
	switch *by {
	case "account", "folder", "day", "model", "job", "session", "provider":
	default:
		return usagef("--by: account, folder, day, model, job, session or provider")
	}
	t, err := parseSince(*since)
	if err != nil {
		return err
	}
	start := time.Now()
	rows, total, err := usage.Report(usage.ReportOpts{Since: t, By: *by, Provider: *prov, Account: *account})
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(map[string]any{"since": t, "by": *by, "rows": rows, "total": total})
	}
	if len(rows) == 0 {
		fmt.Println("No usage in that range.")
		return nil
	}
	w := table()
	fmt.Fprintf(w, "%s\tINPUT\tOUTPUT\tCACHE READ\tCACHE WRITE\tTOTAL\tCALLS\tSESSIONS\n", strings.ToUpper(*by))
	for _, r := range append(rows, total) {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%d\n", r.Key, human(r.In), human(r.Out), human(r.CR), human(r.CW), human(r.Total), r.Calls, r.Sessions)
	}
	w.Flush()
	if el := time.Since(start); el > 3*time.Second {
		fmt.Fprintf(os.Stderr, "(read the session logs in %s; later runs only read what's new)\n", el.Round(time.Second))
	}
	return nil
}

func human(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.2fB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return strconv.FormatInt(n, 10)
}

func cmdLimits(args []string) error {
	fs := flag.NewFlagSet("limits", flag.ContinueOnError)
	refresh := fs.Bool("refresh", false, "")
	asJSON := fs.Bool("json", false, "")
	if _, _, err := parse(fs, args); err != nil {
		return err
	}
	cfg, err := acct.LoadConfig()
	if err != nil {
		return err
	}
	notes := usage.RefreshLimits(*refresh || cfg.Usage.FetchClaudeLimits)
	_, ps, st, err := loadAll()
	if err != nil {
		return err
	}
	lim := usage.LoadLimits()
	type view struct {
		Account   string        `json:"account"`
		Limits    *usage.Limits `json:"limits,omitempty"`
		Remaining *float64      `json:"remaining_pct,omitempty"`
		Note      string        `json:"note,omitempty"`
	}
	var out []view
	for _, name := range acct.ProviderNames(ps) {
		if name != "claude" && name != "codex" {
			continue
		}
		for _, a := range st.AccountsOf(name) {
			key := name + "/" + a.ID
			v := view{Account: key, Note: notes[key]}
			if l, ok := lim[key]; ok {
				v.Limits = &l
				rem, _ := l.Remaining(time.Now())
				v.Remaining = &rem
			}
			out = append(out, v)
		}
	}
	if *asJSON {
		return printJSON(out)
	}
	w := table()
	fmt.Fprintln(w, "ACCOUNT\t5-HOUR\tWEEK\tLEFT\tFROM\tNOTE")
	now := time.Now()
	for _, v := range out {
		if v.Limits == nil {
			fmt.Fprintf(w, "%s\t-\t-\t-\t-\t%s\n", v.Account, dash(v.Note))
			continue
		}
		l := v.Limits
		fmt.Fprintf(w, "%s\t%s\t%s\t%.0f%%\t%s %s ago\t%s\n", v.Account, winStr(l.FiveHour, now), winStr(l.Week, now), *v.Remaining,
			l.Source, ago(time.UnixMilli(l.UpdatedAt)), dash(v.Note))
	}
	w.Flush()
	if n := notes["*"]; n != "" {
		fmt.Println(n)
	}
	return nil
}

func winStr(w *usage.Window, now time.Time) string {
	if w == nil {
		return "-"
	}
	if w.ResetsAt > 0 && now.UnixMilli() >= w.ResetsAt {
		return "0% (reset)"
	}
	return fmt.Sprintf("%.0f%% (resets %s)", w.UsedPct, resetStr(time.UnixMilli(w.ResetsAt), now))
}

func resetStr(t, now time.Time) string {
	if t.Sub(now) < 24*time.Hour {
		return t.Local().Format("15:04")
	}
	return t.Local().Format("Mon 15:04")
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// cmdStatusline is a Claude Code statusLine command: it records the
// session's account and rate limits, then hands stdin to the user's own
// statusline command so the bar looks exactly as before.
//
//	"statusLine": {"type": "command", "command": "acct statusline -- bash ~/.claude/statusline.sh"}
func cmdStatusline(args []string) error {
	in, _ := io.ReadAll(os.Stdin)
	usage.RecordStatusline(in)
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		return nil
	}
	c := exec.Command(args[0], args[1:]...)
	c.Stdin = strings.NewReader(string(in))
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			os.Exit(ee.ExitCode())
		}
		return err
	}
	return nil
}
