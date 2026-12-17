package main

import (
	"flag"
	"os"
	"sort"
	"time"

	"example.org/herdr/acct/internal/acct"
	"example.org/herdr/acct/internal/usage"
)

// Status is everything a UI (acct tui, the herdr mod) shows, in one call.
type Status struct {
	Cwd       string                         `json:"cwd"`
	Here      []hereView                     `json:"here"`
	Accounts  []statusAccount                `json:"accounts"`
	Running   []sessionView                  `json:"running"`
	Leases    []acct.Lease                   `json:"leases"`
	Pins      []acct.Pin                     `json:"pins"`
	Pools     map[string]map[string][]string `json:"pools"`
	Providers []string                       `json:"providers"`
	Shims     shimState                      `json:"shims"`
	Bin       string                         `json:"bin"`
	Config    string                         `json:"config"`
	Usage     *usageSummary                  `json:"usage,omitempty"`
	Errors    []string                       `json:"errors,omitempty"`
}

type hereView struct {
	acct.Decision
	Email string `json:"email,omitempty"`
	Error string `json:"error,omitempty"`
}

type statusAccount struct {
	accountView
	Remaining *float64 `json:"remaining_pct,omitempty"`
	Pools     []string `json:"pools,omitempty"`
	Tokens7d  *int64   `json:"tokens_7d,omitempty"`
}

type shimState struct {
	Installed bool   `json:"installed"`
	Active    bool   `json:"active"`
	Dir       string `json:"dir"`
}

type usageSummary struct {
	Since string      `json:"since"`
	Rows  []usage.Row `json:"rows"`
	Total usage.Row   `json:"total"`
}

func buildStatus(cwd string, withUsage bool) Status {
	cfg, ps, st, err := loadAll()
	s := Status{Cwd: cwdOr(cwd), Pools: map[string]map[string][]string{}, Config: acct.ConfigPath()}
	if err != nil {
		s.Errors = append(s.Errors, err.Error())
		cfg, ps, st = &acct.Config{}, acct.Providers(nil), &acct.State{}
	}
	s.Bin, _ = selfPath()
	s.Providers = acct.ProviderNames(ps)
	if cfg.Pools != nil {
		s.Pools = cfg.Pools
	}
	_, statErr := os.Stat(acct.ShimDir())
	s.Shims = shimState{Installed: statErr == nil, Active: statErr == nil && shimsFirst(), Dir: acct.ShimDir()}

	for _, name := range s.Providers {
		p := ps[name]
		d, err := acct.Resolve(cfg, st, acct.Request{Provider: p, Dir: s.Cwd, Getenv: cleanEnv})
		h := hereView{Decision: d}
		if err != nil {
			h.Provider, h.Error = name, err.Error()
		} else if !d.External {
			h.Email = p.Identity(d.Home).Email
		}
		s.Here = append(s.Here, h)
	}

	var tokens map[string]int64
	if withUsage {
		// Codex limits come from its logs; storing them here keeps UIs current.
		usage.RefreshLimits(cfg.Usage.FetchClaudeLimits)
		since := time.Now().AddDate(0, 0, -7)
		if rows, total, err := usage.Report(usage.ReportOpts{Since: since, By: "account"}); err == nil {
			s.Usage = &usageSummary{Since: since.Format(time.RFC3339), Rows: rows, Total: total}
			tokens = map[string]int64{}
			for _, r := range rows {
				tokens[r.Key] = r.Total
			}
		} else {
			s.Errors = append(s.Errors, "usage: "+err.Error())
		}
	}
	now := time.Now()
	for _, v := range accountViews(ps, st) {
		a := statusAccount{accountView: v}
		if v.Limits != nil {
			rem, _ := v.Limits.Remaining(now)
			a.Remaining = &rem
		}
		for _, pool := range sortedKeys(cfg.Pools) {
			for _, id := range cfg.Pools[pool][v.Provider] {
				if id == v.ID {
					a.Pools = append(a.Pools, pool)
				}
			}
		}
		if tokens != nil {
			t := tokens[v.Provider+"/"+v.ID]
			a.Tokens7d = &t
		}
		s.Accounts = append(s.Accounts, a)
	}

	for _, r := range acct.LiveLaunches() {
		s.Running = append(s.Running, sessionView{Provider: r.Provider, Account: r.Account, PID: r.PID, Job: r.Job,
			Pool: r.Pool, Dir: r.Dir, Since: r.TS, Source: r.Source, Terminal: r.Terminal})
	}
	sort.Slice(s.Running, func(i, j int) bool { return s.Running[i].Since < s.Running[j].Since })
	if s.Running == nil {
		s.Running = []sessionView{}
	}
	s.Leases, s.Pins = st.Leases, st.Pins
	if s.Leases == nil {
		s.Leases = []acct.Lease{}
	}
	if s.Pins == nil {
		s.Pins = []acct.Pin{}
	}
	return s
}

// cleanEnv resolves as a fresh terminal would: without this process's own
// account variables (a UI may itself run inside an agent session).
func cleanEnv(k string) (string, bool) {
	switch k {
	case "ACCT_CLAUDE_ACCOUNT", "ACCT_CODEX_ACCOUNT", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "ACCT_JOB":
		return "", false
	}
	return os.LookupEnv(k)
}

func cmdStatusJSON(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	cwd := fs.String("cwd", "", "")
	withUsage := fs.Bool("usage", false, "")
	asJSON := fs.Bool("json", false, "")
	if _, _, err := parse(fs, args); err != nil {
		return err
	}
	if !*asJSON {
		if *cwd != "" {
			if err := os.Chdir(*cwd); err != nil {
				return err
			}
		}
		return cmdStatus()
	}
	return printJSON(buildStatus(*cwd, *withUsage))
}
