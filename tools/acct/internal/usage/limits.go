// Package usage collects plan limits and token history per account.
//
// Limits come from where the CLIs already report them, so nothing extra hits
// the providers' rate-limited endpoints: Claude Code hands every statusline
// render its session's rate_limits (`acct statusline` taps that), and Codex
// writes rate_limits into its session logs. Anthropic's OAuth usage endpoint
// is an opt-in fallback for idle Claude accounts.
package usage

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"example.org/herdr/acct/internal/acct"
)

// Window is one limit window's reading.
type Window struct {
	UsedPct  float64 `json:"used_pct"`
	ResetsAt int64   `json:"resets_at"` // unix ms
	Minutes  int     `json:"window_minutes,omitempty"`
}

// Used is the window's use now: 0 once it has reset.
func (w *Window) Used(now time.Time) float64 {
	if w == nil {
		return 0
	}
	if w.ResetsAt > 0 && now.UnixMilli() >= w.ResetsAt {
		return 0
	}
	return w.UsedPct
}

// Limits is an account's latest plan-limit reading.
type Limits struct {
	FiveHour  *Window `json:"five_hour,omitempty"`
	Week      *Window `json:"week,omitempty"`
	Plan      string  `json:"plan,omitempty"`
	UpdatedAt int64   `json:"updated_at"` // unix ms
	Source    string  `json:"source"`     // statusline, codex-log, endpoint
}

// Remaining is what's left of the tightest window, and when that one resets.
func (l Limits) Remaining(now time.Time) (float64, int64) {
	used, resets := 0.0, int64(0)
	for _, w := range []*Window{l.FiveHour, l.Week} {
		if w == nil {
			continue
		}
		if u := w.Used(now); u >= used {
			used, resets = u, w.ResetsAt
		}
	}
	return math.Max(0, 100-used), resets
}

// Short renders limits for tables: "5h 24% · wk 31%".
func (l *Limits) Short() string {
	if l == nil {
		return "-"
	}
	now := time.Now()
	var parts []string
	if l.FiveHour != nil {
		parts = append(parts, fmt.Sprintf("5h %.0f%%", l.FiveHour.Used(now)))
	}
	if l.Week != nil {
		parts = append(parts, fmt.Sprintf("wk %.0f%%", l.Week.Used(now)))
	}
	if len(parts) == 0 {
		return "-"
	}
	s := strings.Join(parts, " · ")
	if age := now.Sub(time.UnixMilli(l.UpdatedAt)); age > time.Hour {
		s += fmt.Sprintf(" (%s ago)", roundAge(age))
	}
	return s
}

func roundAge(d time.Duration) string {
	switch {
	case d > 48*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d > time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
}

type limitsFile struct {
	Accounts map[string]Limits `json:"accounts"` // provider/account
	// Claude statusline sessions: session id -> account, for exact attribution.
	ClaudeSessions map[string]sessionTag `json:"claude_sessions"`
	Backoff        map[string]int64      `json:"backoff,omitempty"` // endpoint -> unix ms
}

type sessionTag struct {
	Account string `json:"account"`
	Seen    int64  `json:"seen"`
}

func limitsPath() string { return filepath.Join(acct.UsageDir(), "limits.json") }

func loadLimitsFile() *limitsFile {
	f := &limitsFile{}
	if b, err := os.ReadFile(limitsPath()); err == nil {
		json.Unmarshal(b, f)
	}
	if f.Accounts == nil {
		f.Accounts = map[string]Limits{}
	}
	if f.ClaudeSessions == nil {
		f.ClaudeSessions = map[string]sessionTag{}
	}
	if f.Backoff == nil {
		f.Backoff = map[string]int64{}
	}
	return f
}

func (f *limitsFile) save() error {
	// Keep the session map bounded: 60 days is plenty for attribution.
	cut := time.Now().Add(-60 * 24 * time.Hour).UnixMilli()
	for k, v := range f.ClaudeSessions {
		if v.Seen < cut {
			delete(f.ClaudeSessions, k)
		}
	}
	b, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		return err
	}
	os.MkdirAll(acct.UsageDir(), 0o700)
	tmp := limitsPath() + fmt.Sprintf(".%d.tmp", os.Getpid())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, limitsPath())
}

func mutateLimits(fn func(*limitsFile) bool) error {
	l, err := acct.AcquireLock()
	if err != nil {
		return err
	}
	defer l.Release()
	f := loadLimitsFile()
	if !fn(f) {
		return nil
	}
	return f.save()
}

// LoadLimits returns every account's latest reading, keyed provider/account.
func LoadLimits() map[string]Limits { return loadLimitsFile().Accounts }

// Install wires usage into pool picking.
func Install() {
	// Called while acct holds its lock (pool picks), so nothing here may take
	// it again: Codex readings come straight from the logs, in memory.
	var codexOnce sync.Once
	var codex map[string]Limits
	acct.Headroom = func(provider, account string) (float64, int64, bool) {
		key := provider + "/" + account
		l, ok := LoadLimits()[key]
		if provider == "codex" {
			codexOnce.Do(func() { codex = CodexLimits() })
			if cl, found := codex[key]; found && (!ok || cl.UpdatedAt > l.UpdatedAt) {
				l, ok = cl, true
			}
		}
		if !ok || time.Since(time.UnixMilli(l.UpdatedAt)) > 7*24*time.Hour {
			return 0, 0, false
		}
		// Windows that reset since the reading count as unused.
		rem, resets := l.Remaining(time.Now())
		return rem, resets, true
	}
}

// newer keeps the reading with the later timestamp.
func setIfNewer(f *limitsFile, key string, l Limits) bool {
	if old, ok := f.Accounts[key]; ok && old.UpdatedAt > l.UpdatedAt {
		return false
	}
	if old, ok := f.Accounts[key]; ok && l.Plan == "" {
		l.Plan = old.Plan
	}
	f.Accounts[key] = l
	return true
}

// ---------------------------------------------------- claude statusline tap

type statusPayload struct {
	SessionID  string `json:"session_id"`
	RateLimits struct {
		FiveHour *struct {
			Used   *float64 `json:"used_percentage"`
			Resets int64    `json:"resets_at"`
		} `json:"five_hour"`
		SevenDay *struct {
			Used   *float64 `json:"used_percentage"`
			Resets int64    `json:"resets_at"`
		} `json:"seven_day"`
	} `json:"rate_limits"`
}

// claudeAccountFromEnv is the account a Claude process runs as, from the env
// acct gave it, or its home when it was started some other way.
func claudeAccountFromEnv() string {
	if v := os.Getenv("ACCT_CLAUDE_ACCOUNT"); v != "" {
		return v
	}
	home := os.Getenv("CLAUDE_CONFIG_DIR")
	if home == "" {
		return "main"
	}
	cfg, _ := acct.LoadConfig()
	st, err := acct.LoadState()
	if err != nil {
		return "main"
	}
	if a, ok := st.AccountByHome(acct.Providers(cfg)["claude"], home); ok {
		return a.ID
	}
	return "external:" + acct.ShortPath(home)
}

// RecordStatusline stores what a Claude statusline render reports. It never
// fails loudly: the statusline must keep drawing.
func RecordStatusline(input []byte) {
	var p statusPayload
	if json.Unmarshal(input, &p) != nil {
		return
	}
	account := claudeAccountFromEnv()
	now := time.Now()
	var l Limits
	if w := p.RateLimits.FiveHour; w != nil && w.Used != nil && w.Resets > 0 {
		l.FiveHour = &Window{UsedPct: *w.Used, ResetsAt: w.Resets * 1000, Minutes: 300}
	}
	if w := p.RateLimits.SevenDay; w != nil && w.Used != nil && w.Resets > 0 {
		l.Week = &Window{UsedPct: *w.Used, ResetsAt: w.Resets * 1000, Minutes: 10080}
	}
	haveLimits := l.FiveHour != nil || l.Week != nil
	cur := loadLimitsFile()
	tag, known := cur.ClaudeSessions[p.SessionID]
	old, hadOld := cur.Accounts["claude/"+account]
	// Most renders change nothing: skip the lock and the write.
	sameSession := p.SessionID == "" || (known && tag.Account == account && now.UnixMilli()-tag.Seen < int64(time.Hour/time.Millisecond))
	sameLimits := !haveLimits || (hadOld && sameWindow(old.FiveHour, l.FiveHour) && sameWindow(old.Week, l.Week) && now.UnixMilli()-old.UpdatedAt < 60_000)
	if sameSession && sameLimits {
		return
	}
	mutateLimits(func(f *limitsFile) bool {
		if p.SessionID != "" {
			f.ClaudeSessions[p.SessionID] = sessionTag{Account: account, Seen: now.UnixMilli()}
		}
		if haveLimits {
			l.UpdatedAt, l.Source = now.UnixMilli(), "statusline"
			setIfNewer(f, "claude/"+account, l)
		}
		return true
	})
}

func sameWindow(a, b *Window) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.UsedPct == b.UsedPct && a.ResetsAt == b.ResetsAt
}

// ClaudeSessionAccounts maps Claude session ids to the account the
// statusline saw them run as.
func ClaudeSessionAccounts() map[string]string {
	out := map[string]string{}
	for k, v := range loadLimitsFile().ClaudeSessions {
		out[k] = v.Account
	}
	return out
}

// ------------------------------------------------- claude usage endpoint

// FetchClaude asks Anthropic's OAuth usage endpoint for each Claude account
// whose reading is older than maxAge. It only reads tokens from the
// account's own credentials file and never refreshes them: an expired token
// is skipped until the CLI refreshes it on next use. Returns notes per account.
func FetchClaude(maxAge time.Duration) map[string]string {
	notes := map[string]string{}
	cfg, err := acct.LoadConfig()
	if err != nil {
		return notes
	}
	st, err := acct.LoadState()
	if err != nil {
		return notes
	}
	p := acct.Providers(cfg)["claude"]
	cur := loadLimitsFile()
	if until := cur.Backoff["claude-usage"]; time.Now().UnixMilli() < until {
		notes["*"] = "endpoint rate-limited; retry after " + time.UnixMilli(until).Format("15:04")
		return notes
	}
	client := &http.Client{Timeout: 6 * time.Second}
	for _, a := range st.AccountsOf("claude") {
		key := "claude/" + a.ID
		if l, ok := cur.Accounts[key]; ok && time.Since(time.UnixMilli(l.UpdatedAt)) < maxAge {
			continue
		}
		var cred struct {
			O struct {
				Access  string `json:"accessToken"`
				Expires int64  `json:"expiresAt"`
			} `json:"claudeAiOauth"`
		}
		b, err := os.ReadFile(filepath.Join(a.HomeDir(p), ".credentials.json"))
		if err != nil || json.Unmarshal(b, &cred) != nil || cred.O.Access == "" {
			notes[key] = "no credentials file (macOS keeps them in the Keychain; use the statusline tap)"
			continue
		}
		if cred.O.Expires > 0 && time.Now().UnixMilli() > cred.O.Expires-60_000 {
			notes[key] = "access token expired; refreshes when this account is next used"
			continue
		}
		req, _ := http.NewRequest("GET", "https://api.anthropic.com/api/oauth/usage", nil)
		req.Header.Set("Authorization", "Bearer "+cred.O.Access)
		req.Header.Set("anthropic-beta", "oauth-2025-04-20")
		req.Header.Set("User-Agent", "acct/0.1")
		resp, err := client.Do(req)
		if err != nil {
			notes[key] = "request failed: " + err.Error()
			continue
		}
		var body struct {
			FiveHour *endpointWindow `json:"five_hour"`
			SevenDay *endpointWindow `json:"seven_day"`
		}
		err = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode == 429 {
			until := time.Now().Add(15 * time.Minute).UnixMilli()
			mutateLimits(func(f *limitsFile) bool { f.Backoff["claude-usage"] = until; return true })
			notes[key] = "rate-limited (HTTP 429); backing off 15m"
			return notes
		}
		if resp.StatusCode != 200 || err != nil {
			notes[key] = fmt.Sprintf("HTTP %d", resp.StatusCode)
			continue
		}
		l := Limits{UpdatedAt: time.Now().UnixMilli(), Source: "endpoint",
			FiveHour: body.FiveHour.window(300), Week: body.SevenDay.window(10080)}
		mutateLimits(func(f *limitsFile) bool { return setIfNewer(f, key, l) })
		notes[key] = "updated"
	}
	return notes
}

type endpointWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    any      `json:"resets_at"`
}

func (w *endpointWindow) window(minutes int) *Window {
	if w == nil || w.Utilization == nil {
		return nil
	}
	out := &Window{UsedPct: *w.Utilization, Minutes: minutes}
	switch v := w.ResetsAt.(type) {
	case string:
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			out.ResetsAt = t.UnixMilli()
		}
	case float64:
		out.ResetsAt = int64(v) * 1000
	}
	return out
}
