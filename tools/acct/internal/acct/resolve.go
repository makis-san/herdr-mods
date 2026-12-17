package acct

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// Request is everything resolution looks at.
type Request struct {
	Provider *Provider
	Dir      string                      // folder the CLI runs in
	Getenv   func(string) (string, bool) // the launch environment
	Account  string                      // --account / --pool (pool:<name>)
	Job      string                      // --job: lease name for pool picks
}

// Decision is which account a launch gets and why.
type Decision struct {
	Provider string  `json:"provider"`
	Account  Account `json:"-"`
	ID       string  `json:"account"`
	Home     string  `json:"home"`
	Source   string  `json:"source"` // flag, env, inherited, external, pin, dotfile, rule, default, main
	Detail   string  `json:"detail,omitempty"`
	Pool     string  `json:"pool,omitempty"`
	Job      string  `json:"job,omitempty"`
	// External: the home env var was already set to a home acct doesn't know.
	// The launch leaves the environment exactly as it is.
	External bool `json:"external,omitempty"`
	// PickReason explains a pool pick.
	PickReason string `json:"pick_reason,omitempty"`
}

// InheritVar marks a process tree as running on an account, so nested
// launches (a session starting `claude -p`) stay on it.
func InheritVar(p *Provider) string { return "ACCT_" + p.EnvKey() + "_ACCOUNT" }

// choose finds the account or pool spec for a launch, first match wins.
func choose(cfg *Config, st *State, req Request) (spec, source, detail string, pin *Pin, err error) {
	p := req.Provider
	get := req.Getenv
	if req.Account != "" {
		return req.Account, "flag", "", nil, nil
	}
	if v, ok := get("ACCT_" + p.EnvKey()); ok && v != "" {
		return v, "env", "ACCT_" + p.EnvKey(), nil, nil
	}
	if v, ok := get("ACCT"); ok && v != "" {
		// A plain id only applies to providers that have it; a pool only to
		// providers the pool lists.
		if applies(cfg, st, p.Name, v) {
			return v, "env", "ACCT", nil, nil
		}
	}
	if v, ok := get(InheritVar(p)); ok && v != "" {
		if home, set := get(p.HomeEnv); !set || home == "" || sameHome(st, p, v, home) {
			return v, "inherited", InheritVar(p), nil, nil
		}
	}
	if p.HomeEnv != "" {
		if home, ok := get(p.HomeEnv); ok && home != "" {
			if a, found := st.AccountByHome(p, home); found {
				return a.ID, "external", p.HomeEnv + "=" + ShortPath(home), nil, nil
			}
			return "", "external", p.HomeEnv + "=" + ShortPath(home), nil, nil
		}
	}
	dir := CanonPath(req.Dir)
	if pn, ok := st.PinFor(p.Name, dir); ok {
		return pn.Account, "pin", ShortPath(pn.Path), &pn, nil
	}
	if v, file := dotfile(p.Name, dir); v != "" {
		return v, "dotfile", ShortPath(file), nil, nil
	}
	if r, ok := cfg.MatchRule(p.Name, dir); ok {
		return r.Accounts[p.Name], "rule", r.Pattern, nil, nil
	}
	if v := cfg.Default[p.Name]; v != "" {
		return v, "default", "[default]", nil, nil
	}
	return "main", "main", "", nil, nil
}

func applies(cfg *Config, st *State, provider, spec string) bool {
	if pool, ok := strings.CutPrefix(spec, "pool:"); ok {
		return len(cfg.Pools[pool][provider]) > 0
	}
	_, ok := st.Account(provider, spec)
	return ok
}

func sameHome(st *State, p *Provider, id, home string) bool {
	a, ok := st.Account(p.Name, id)
	return ok && CanonPath(a.HomeDir(p)) == CanonPath(home)
}

// dotfile reads the nearest .acct at or above dir:
//
//	claude = "work"
//	codex  = "pool:team"
//	default = "work"   # any provider not named
func dotfile(provider, dir string) (string, string) {
	for d := dir; ; d = filepath.Dir(d) {
		f := filepath.Join(d, ".acct")
		if b, err := os.ReadFile(f); err == nil {
			m := map[string]string{}
			if _, err := toml.Decode(string(b), &m); err == nil {
				if v := m[provider]; v != "" {
					return v, f
				}
				if v := m["default"]; v != "" {
					return v, f
				}
			}
		}
		if d == filepath.Dir(d) || d == Home() {
			return "", ""
		}
	}
}

// Resolve decides the account without changing anything (no lease, no
// ledger): what `acct which` and `acct env` report. A pool is resolved to the
// account a launch would pick right now.
func Resolve(cfg *Config, st *State, req Request) (Decision, error) {
	p := req.Provider
	spec, source, detail, _, err := choose(cfg, st, req)
	if err != nil {
		return Decision{}, err
	}
	d := Decision{Provider: p.Name, Source: source, Detail: detail, Job: req.Job}
	if source == "external" && spec == "" {
		home, _ := req.Getenv(p.HomeEnv)
		d.External, d.ID, d.Home = true, "external", home
		return d, nil
	}
	if pool, ok := strings.CutPrefix(spec, "pool:"); ok {
		d.Pool = pool
		id, reason, err := PickFromPool(cfg, st, p.Name, pool, LiveLoad(st))
		if err != nil {
			return d, err
		}
		spec, d.PickReason = id, reason
	}
	a, ok := st.Account(p.Name, spec)
	if !ok {
		return d, fmt.Errorf("%s account %q (from %s%s) is not registered; see `acct list`", p.Name, spec, source, ifDetail(detail))
	}
	d.Account, d.ID, d.Home = a, a.ID, a.HomeDir(p)
	return d, nil
}

func ifDetail(d string) string {
	if d == "" {
		return ""
	}
	return " " + d
}

// LiveLoad counts what's running on each account (provider/id): live ledger
// launches, adopted leases and reservations still waiting for their agent.
func LiveLoad(st *State) map[string]float64 {
	load := map[string]float64{}
	seen := map[int]bool{}
	for _, r := range LiveLaunches() {
		load[r.Provider+"/"+r.Account]++
		seen[r.PID] = true
	}
	for _, l := range st.Leases {
		if l.PID > 0 && seen[l.PID] {
			continue
		}
		if l.PID > 0 && !processAlive(l.PID) {
			continue
		}
		load[l.Provider+"/"+l.Account]++
	}
	return load
}

// Headroom reports how much of an account's tightest limit is left (0-100)
// and when it resets. Set by the usage package; nil means unknown.
var Headroom func(provider, account string) (remaining float64, resetsAt int64, known bool)

// LoadPenalty is how many points of headroom each running job is assumed to
// cost when comparing accounts.
const LoadPenalty = 15

// PickFromPool picks the account with the most headroom left after what's
// already running on it. Unknown headroom counts as half full.
func PickFromPool(cfg *Config, st *State, provider, pool string, load map[string]float64) (string, string, error) {
	members, err := cfg.PoolMembers(pool, provider)
	if err != nil {
		return "", "", err
	}
	type cand struct {
		id     string
		rem    float64
		known  bool
		resets int64
		load   float64
		score  float64
		order  int
	}
	var cs []cand
	var missing []string
	for i, id := range members {
		if _, ok := st.Account(provider, id); !ok {
			missing = append(missing, id)
			continue
		}
		c := cand{id: id, rem: 50, load: load[provider+"/"+id], order: i}
		if Headroom != nil {
			if rem, resets, ok := Headroom(provider, id); ok {
				c.rem, c.resets, c.known = rem, resets, true
			}
		}
		c.score = c.rem - LoadPenalty*c.load
		cs = append(cs, c)
	}
	if len(cs) == 0 {
		return "", "", fmt.Errorf("pool %q: none of its %s accounts are registered (%s)", pool, provider, strings.Join(missing, ", "))
	}
	usable := cs[:0:0]
	for _, c := range cs {
		if !c.known || c.rem >= 3 {
			usable = append(usable, c)
		}
	}
	if len(usable) == 0 {
		// Everything is at its limit: take the one that resets first.
		sort.SliceStable(cs, func(i, j int) bool { return cs[i].resets < cs[j].resets })
		return cs[0].id, "all at limit; resets first", nil
	}
	sort.SliceStable(usable, func(i, j int) bool {
		a, b := usable[i], usable[j]
		if math.Abs(a.score-b.score) > 0.001 {
			return a.score > b.score
		}
		if a.load != b.load {
			return a.load < b.load
		}
		return a.order < b.order
	})
	w := usable[0]
	reason := fmt.Sprintf("%d running", int(w.load))
	if w.known {
		reason = fmt.Sprintf("%.0f%% left, %s", w.rem, reason)
	} else {
		reason = "limits unknown, " + reason
	}
	return w.id, reason, nil
}
