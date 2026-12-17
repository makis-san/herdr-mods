package usage

import (
	"sort"
	"time"

	"example.org/herdr/acct/internal/acct"
)

// attributor decides which account a session's tokens belong to. Session
// logs are shared between accounts, so the logs alone can't say.
//
//  1. Claude sessions the statusline tap saw: exact.
//  2. The newest acct launch in the same folder before the message.
//  3. A provider with a single account: that account.
//  4. Otherwise "unattributed".
type attributor struct {
	sessions map[string]string
	launches map[string][]acct.LaunchRecord // provider|dir, oldest first
	single   map[string]string
	canon    map[string]string
}

func newAttributor() *attributor {
	a := &attributor{sessions: ClaudeSessionAccounts(), launches: map[string][]acct.LaunchRecord{},
		single: map[string]string{}, canon: map[string]string{}}
	recs, _ := acct.ReadLedger(0)
	for _, r := range recs {
		k := r.Provider + "|" + r.Dir
		a.launches[k] = append(a.launches[k], r)
	}
	if st, err := acct.LoadState(); err == nil {
		for _, prov := range []string{"claude", "codex"} {
			if as := st.AccountsOf(prov); len(as) == 1 {
				a.single[prov] = as[0].ID
			}
		}
	}
	return a
}

func (a *attributor) dir(cwd string) string {
	if c, ok := a.canon[cwd]; ok {
		return c
	}
	c := acct.CanonPath(cwd)
	a.canon[cwd] = c
	return c
}

func (a *attributor) account(provider, session, cwd string, ts int64) (string, string) {
	if provider == "claude" {
		if acc, ok := a.sessions[session]; ok {
			return acc, a.job(provider, cwd, ts)
		}
	}
	if cwd != "" {
		if l, ok := a.launch(provider, cwd, ts); ok {
			return l.Account, l.Job
		}
	}
	if s, ok := a.single[provider]; ok {
		return s, ""
	}
	return "unattributed", ""
}

func (a *attributor) job(provider, cwd string, ts int64) string {
	if l, ok := a.launch(provider, cwd, ts); ok {
		return l.Job
	}
	return ""
}

func (a *attributor) launch(provider, cwd string, ts int64) (acct.LaunchRecord, bool) {
	ls := a.launches[provider+"|"+a.dir(cwd)]
	at := time.Unix(ts+10, 0)
	i := sort.Search(len(ls), func(i int) bool { return ls[i].Time().After(at) })
	if i == 0 {
		return acct.LaunchRecord{}, false
	}
	l := ls[i-1]
	if at.Sub(l.Time()) > 7*24*time.Hour {
		return acct.LaunchRecord{}, false
	}
	return l, true
}

// Row is one line of a usage report.
type Row struct {
	Key      string `json:"key"`
	In       int64  `json:"input"`
	Out      int64  `json:"output"`
	CR       int64  `json:"cache_read"`
	CW       int64  `json:"cache_write"`
	Total    int64  `json:"total"`
	Calls    int    `json:"calls"`
	Sessions int    `json:"sessions"`
	sess     map[string]bool
}

type ReportOpts struct {
	Since    time.Time
	By       string // account, folder, day, model, job, session, provider
	Provider string
	Account  string // provider/account filter
}

// Report scans the logs and sums tokens per group.
func Report(o ReportOpts) ([]Row, Row, error) {
	c, err := Scan(time.Time{})
	if err != nil {
		return nil, Row{}, err
	}
	at := newAttributor()
	since := o.Since.Unix()
	rows := map[string]*Row{}
	total := Row{Key: "total", sess: map[string]bool{}}
	seen := map[string]bool{}
	for path, f := range c.Files {
		if o.Provider != "" && f.Provider != o.Provider {
			continue
		}
		for _, r := range f.Recs {
			if r.TS < since {
				continue
			}
			if r.ID != "" {
				if seen[r.ID] {
					continue
				}
				seen[r.ID] = true
			}
			account, job := at.account(f.Provider, f.Session, f.Cwd, r.TS)
			full := f.Provider + "/" + account
			if o.Account != "" && full != o.Account {
				continue
			}
			var key string
			switch o.By {
			case "folder":
				key = f.Provider + " " + acct.ShortPath(f.Cwd)
			case "day":
				key = time.Unix(r.TS, 0).Format("2006-01-02")
			case "model":
				key = f.Provider + " " + r.Model
			case "job":
				key = job
				if key == "" {
					key = "(no job)"
				}
			case "session":
				key = f.Provider + " " + f.Session
				if f.Session == "" {
					key = path
				}
			case "provider":
				key = f.Provider
			default:
				key = full
			}
			row := rows[key]
			if row == nil {
				row = &Row{Key: key, sess: map[string]bool{}}
				rows[key] = row
			}
			for _, x := range []*Row{row, &total} {
				x.In += r.In
				x.Out += r.Out
				x.CR += r.CR
				x.CW += r.CW
				x.Total += r.In + r.Out + r.CR + r.CW
				x.Calls++
				x.sess[f.Provider+f.Session+path] = true
			}
		}
	}
	var out []Row
	for _, r := range rows {
		r.Sessions = len(r.sess)
		out = append(out, *r)
	}
	total.Sessions = len(total.sess)
	sort.Slice(out, func(i, j int) bool {
		if o.By == "day" {
			return out[i].Key < out[j].Key
		}
		return out[i].Total > out[j].Total
	})
	return out, total, nil
}

// CodexLimits finds each Codex account's latest rate_limits in its logs.
// It doesn't store them; RefreshLimits does.
func CodexLimits() map[string]Limits {
	c, err := Scan(time.Now().Add(-8 * 24 * time.Hour))
	if err != nil {
		return nil
	}
	at := newAttributor()
	out := map[string]Limits{}
	for _, f := range c.Files {
		if f.Provider != "codex" || f.Limits == nil {
			continue
		}
		account, _ := at.account("codex", f.Session, f.Cwd, f.LimitsTS)
		key := "codex/" + account
		if old, ok := out[key]; !ok || old.UpdatedAt < f.Limits.UpdatedAt {
			out[key] = *f.Limits
		}
	}
	return out
}

// RefreshLimits stores Codex readings from the logs and, if asked, fetches
// Claude readings for idle accounts. Returns notes for the user.
func RefreshLimits(fetchClaude bool) map[string]string {
	codex := CodexLimits()
	mutateLimits(func(f *limitsFile) bool {
		changed := false
		for k, l := range codex {
			if setIfNewer(f, k, l) {
				changed = true
			}
		}
		return changed
	})
	if fetchClaude {
		return FetchClaude(10 * time.Minute)
	}
	return nil
}
