package usage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"example.org/herdr/acct/internal/acct"
)

func sandbox(t *testing.T) string {
	t.Helper()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("ACCT_DATA_DIR", filepath.Join(home, "data"))
	t.Setenv("ACCT_CONFIG_DIR", filepath.Join(home, "cfg"))
	os.MkdirAll(filepath.Join(home, ".claude", "projects"), 0o700)
	os.MkdirAll(filepath.Join(home, ".codex", "sessions"), 0o700)
	return home
}

func writeLines(t *testing.T, path string, lines ...any) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o700)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		b, _ := json.Marshal(l)
		f.Write(append(b, '\n'))
	}
}

func claudeMsg(session, cwd, id string, ts time.Time, in, out int64) map[string]any {
	return map[string]any{"type": "assistant", "sessionId": session, "cwd": cwd, "requestId": "r" + id,
		"timestamp": ts.UTC().Format(time.RFC3339Nano),
		"message": map[string]any{"id": id, "model": "claude-opus-5-5",
			"usage": map[string]any{"input_tokens": in, "output_tokens": out, "cache_read_input_tokens": 100, "cache_creation_input_tokens": 10}}}
}

func codexCount(ts time.Time, in, cached, out int64, used5h, usedWk float64) map[string]any {
	now := time.Now()
	return map[string]any{"type": "event_msg", "timestamp": ts.UTC().Format(time.RFC3339Nano),
		"payload": map[string]any{"type": "token_count",
			"info": map[string]any{"total_token_usage": map[string]any{"input_tokens": in, "cached_input_tokens": cached, "output_tokens": out}},
			"rate_limits": map[string]any{"plan_type": "plus",
				"primary":   map[string]any{"used_percent": used5h, "window_minutes": 300, "resets_at": now.Add(2 * time.Hour).Unix()},
				"secondary": map[string]any{"used_percent": usedWk, "window_minutes": 10080, "resets_at": now.Add(72 * time.Hour).Unix()}}}}
}

func TestReportAttributesAndDedupes(t *testing.T) {
	home := sandbox(t)
	proj := filepath.Join(home, "proj")
	os.MkdirAll(proj, 0o755)
	// Two Claude accounts, so attribution matters.
	p := acct.Providers(nil)["claude"]
	if err := p.PrepareHome(acct.NewHome("claude", "work")); err != nil {
		t.Fatal(err)
	}
	acct.Mutate(func(s *acct.State) error {
		s.Accounts = append(s.Accounts, acct.Account{Provider: "claude", ID: "work", Home: acct.NewHome("claude", "work")})
		return nil
	})
	t0 := time.Now().Add(-2 * time.Hour)
	// A launch in proj as work, logged by acct.
	ledger, _ := os.OpenFile(acct.LedgerPath(), os.O_CREATE|os.O_WRONLY, 0o600)
	fmt.Fprintf(ledger, `{"ts":%q,"pid":1,"provider":"claude","account":"work","source":"rule","dir":%q,"job":"J1"}`+"\n", t0.UTC().Format(time.RFC3339Nano), proj)
	fmt.Fprintf(ledger, `{"ts":%q,"pid":2,"provider":"codex","account":"main","source":"main","dir":%q}`+"\n", t0.UTC().Format(time.RFC3339Nano), proj)
	ledger.Close()

	cp := filepath.Join(home, ".claude", "projects", "-proj")
	writeLines(t, filepath.Join(cp, "s1.jsonl"),
		claudeMsg("s1", proj, "m1", t0.Add(time.Minute), 1000, 200),
		claudeMsg("s1", proj, "m2", t0.Add(2*time.Minute), 500, 100))
	// A resumed session repeats m1: it must count once.
	writeLines(t, filepath.Join(cp, "s2.jsonl"),
		claudeMsg("s2", proj, "m1", t0.Add(time.Minute), 1000, 200),
		claudeMsg("s2", proj, "m3", t0.Add(3*time.Minute), 10, 1))
	// A session the statusline saw as main, in the same folder.
	writeLines(t, filepath.Join(cp, "s3.jsonl"), claudeMsg("s3", proj, "m4", t0.Add(4*time.Minute), 7, 7))
	mutateLimits(func(f *limitsFile) bool {
		f.ClaudeSessions["s3"] = sessionTag{Account: "main", Seen: time.Now().UnixMilli()}
		return true
	})

	cx := filepath.Join(home, ".codex", "sessions", "2026", "12", "17", "rollout-x.jsonl")
	writeLines(t, cx,
		map[string]any{"type": "session_meta", "payload": map[string]any{"id": "c1", "cwd": proj}},
		map[string]any{"type": "turn_context", "payload": map[string]any{"model": "gpt-5.5-codex"}},
		codexCount(t0.Add(time.Minute), 1000, 400, 50, 10, 20),
		codexCount(t0.Add(time.Minute), 1000, 400, 50, 10, 20), // repeated event: no new tokens
		codexCount(t0.Add(2*time.Minute), 3000, 1400, 80, 12, 21))

	rows, total, err := Report(ReportOpts{Since: t0.Add(-time.Hour), By: "account"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Row{}
	for _, r := range rows {
		got[r.Key] = r
	}
	if w := got["claude/work"]; w.In != 1510 || w.Out != 301 || w.Calls != 3 {
		t.Errorf("claude/work: %+v", w)
	}
	if m := got["claude/main"]; m.In != 7 || m.Calls != 1 {
		t.Errorf("claude/main (statusline-tagged): %+v", m)
	}
	// Codex: deltas of cumulative totals: input 3000-1400 non-cached, cached 1400, output 80.
	if c := got["codex/main"]; c.In != 1600 || c.CR != 1400 || c.Out != 80 || c.Calls != 2 {
		t.Errorf("codex/main: %+v", c)
	}
	if total.Calls != 6 {
		t.Errorf("total calls %d, want 6", total.Calls)
	}

	jobs, _, _ := Report(ReportOpts{Since: t0.Add(-time.Hour), By: "job", Provider: "claude"})
	if len(jobs) == 0 || jobs[0].Key != "J1" {
		t.Errorf("by job: %+v", jobs)
	}

	// Appending to a log is picked up incrementally.
	writeLines(t, filepath.Join(cp, "s1.jsonl"), claudeMsg("s1", proj, "m9", t0.Add(5*time.Minute), 1, 1))
	_, total2, _ := Report(ReportOpts{Since: t0.Add(-time.Hour)})
	if total2.Calls != 7 {
		t.Errorf("after append: %d calls, want 7", total2.Calls)
	}

	lim := CodexLimits()["codex/main"]
	if lim.FiveHour == nil || lim.FiveHour.UsedPct != 12 || lim.Week.UsedPct != 21 || lim.Plan != "plus" {
		t.Errorf("codex limits: %+v", lim)
	}
}

func TestStatuslineRecordsLimitsPerAccount(t *testing.T) {
	sandbox(t)
	t.Setenv("ACCT_CLAUDE_ACCOUNT", "work")
	reset := time.Now().Add(3 * time.Hour).Unix()
	RecordStatusline([]byte(fmt.Sprintf(`{"session_id":"abc","rate_limits":{"five_hour":{"used_percentage":42,"resets_at":%d},"seven_day":{"used_percentage":64,"resets_at":%d}}}`, reset, reset+86400)))
	l, ok := LoadLimits()["claude/work"]
	if !ok || l.FiveHour.UsedPct != 42 || l.Week.UsedPct != 64 {
		t.Fatalf("limits: %+v %v", l, ok)
	}
	if ClaudeSessionAccounts()["abc"] != "work" {
		t.Fatal("session not tagged")
	}
	if rem, _ := l.Remaining(time.Now()); rem != 36 {
		t.Errorf("remaining %v, want 36", rem)
	}
	// A reset window counts as unused.
	l.FiveHour.ResetsAt = time.Now().Add(-time.Minute).UnixMilli()
	l.Week = nil
	if rem, _ := l.Remaining(time.Now()); rem != 100 {
		t.Errorf("after reset %v", rem)
	}
}
