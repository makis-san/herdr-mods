package acct

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Prepare resolves a launch for real: under the lock it picks from a pool,
// records a lease for --job, adopts a waiting reservation and writes the
// ledger, so parallel launches never pick the same "free" account.
func Prepare(req Request) (Decision, error) {
	cfg, err := LoadConfig()
	if err != nil {
		return Decision{}, err
	}
	l, err := AcquireLock()
	if err != nil {
		return Decision{}, err
	}
	defer l.Release()
	st, err := LoadState()
	if err != nil {
		return Decision{}, err
	}
	p := req.Provider
	dirty := false
	if gone, _ := st.GC(); len(gone) > 0 {
		dirty = true
	}

	spec, source, detail, pin, err := choose(cfg, st, req)
	if err != nil {
		return Decision{}, err
	}
	d := Decision{Provider: p.Name, Source: source, Detail: detail, Job: req.Job}
	pid := os.Getpid() // exec keeps it, so it is the agent's pid

	if source == "external" && spec == "" {
		home, _ := req.Getenv(p.HomeEnv)
		d.External, d.ID, d.Home = true, "external", home
	} else {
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

		// A job's lease lives as long as this process.
		if req.Job != "" {
			st.RemoveLeases(func(x Lease) bool { return x.Job == req.Job && x.Provider == p.Name })
			st.Leases = append(st.Leases, Lease{Job: req.Job, Provider: p.Name, Account: a.ID, Pool: d.Pool, Dir: CanonPath(req.Dir), PID: pid, Created: nowRFC()})
			dirty = true
		}
		// A reservation made by `acct lease` is adopted by the first launch in its folder.
		if pin != nil && pin.Job != "" {
			for i := range st.Leases {
				x := &st.Leases[i]
				if x.Job == pin.Job && x.Provider == p.Name && (x.PID == 0 || !processAlive(x.PID)) {
					x.PID, x.Expires = pid, ""
					d.Job = pin.Job
					dirty = true
				}
			}
		}
	}

	if dirty {
		if err := st.Save(); err != nil {
			return d, err
		}
	}
	rec := LaunchRecord{TS: time.Now().UTC().Format(time.RFC3339Nano), PID: pid, Start: procStart(pid),
		Provider: p.Name, Account: d.ID, Source: d.Source, Pool: d.Pool, Job: d.Job, Dir: CanonPath(req.Dir), Terminal: TerminalID()}
	if d.External {
		rec.Account = "external:" + ShortPath(d.Home)
	}
	if err := appendLedger(rec); err != nil {
		fmt.Fprintf(os.Stderr, "acct: could not write ledger: %v\n", err)
	}
	return d, nil
}

// Env returns the environment a launch runs with: base with the account's
// home selected and the inheritance marker set.
func Env(p *Provider, d Decision, base []string) []string {
	if d.External {
		return withPath(base)
	}
	m := envMap(base)
	m.set(InheritVar(p), d.ID)
	if d.Account.IsDefault(p) {
		// Claude reads ~/.claude.json only when CLAUDE_CONFIG_DIR is unset.
		if p.HomeEnv != "" {
			m.unset(p.HomeEnv)
		}
	} else if p.HomeEnv != "" {
		m.set(p.HomeEnv, d.Home)
	}
	if p.OmarchyPin != "" {
		// Omarchy's dispatcher leaves the launch alone when its pin is set.
		if d.Account.IsDefault(p) {
			m.set(p.OmarchyPin, "")
		} else {
			m.set(p.OmarchyPin, d.Home)
		}
	}
	if d.Job != "" {
		m.set("ACCT_JOB", d.Job)
	}
	return withPath(m.list())
}

// EnvChanges lists what Env sets and unsets, for `acct env`.
func EnvChanges(p *Provider, d Decision) (set [][2]string, unset []string) {
	if d.External {
		return nil, nil
	}
	set = append(set, [2]string{InheritVar(p), d.ID})
	if p.HomeEnv != "" {
		if d.Account.IsDefault(p) {
			unset = append(unset, p.HomeEnv)
		} else {
			set = append(set, [2]string{p.HomeEnv, d.Home})
		}
	}
	if p.OmarchyPin != "" {
		v := d.Home
		if d.Account.IsDefault(p) {
			v = ""
		}
		set = append(set, [2]string{p.OmarchyPin, v})
	}
	return
}

// Exec replaces this process with the real CLI.
func Exec(p *Provider, d Decision, args []string) error {
	bin, err := FindReal(p.Bin)
	if err != nil {
		return err
	}
	return syscall.Exec(bin, append([]string{p.Bin}, args...), Env(p, d, os.Environ()))
}

// FindReal finds the CLI past acct's shims and Omarchy's dispatchers.
func FindReal(bin string) (string, error) {
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	shims := CanonPath(ShimDir())
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || CanonPath(dir) == shims || strings.Contains(dir, "/omarchy/agent-accounts/bin") {
			continue
		}
		cand := filepath.Join(dir, bin)
		fi, err := os.Stat(cand)
		if err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
			continue
		}
		if real, err := filepath.EvalSymlinks(cand); err == nil && real == self {
			continue
		}
		return cand, nil
	}
	return "", fmt.Errorf("%s: command not found (outside acct's shims)", bin)
}

// withPath keeps the shim dir first on PATH, so whatever the agent starts
// (another agent, a nested session) resolves through acct too.
func withPath(env []string) []string {
	shims := ShimDir()
	if _, err := os.Stat(shims); err != nil {
		return env
	}
	m := envMap(env)
	cur, _ := m.get("PATH")
	parts := []string{shims}
	for _, d := range filepath.SplitList(cur) {
		if d != shims && d != "" {
			parts = append(parts, d)
		}
	}
	m.set("PATH", strings.Join(parts, string(os.PathListSeparator)))
	return m.list()
}

type envList struct{ kv []string }

func envMap(base []string) *envList { return &envList{kv: append([]string{}, base...)} }

func (e *envList) get(k string) (string, bool) {
	for _, kv := range e.kv {
		if strings.HasPrefix(kv, k+"=") {
			return kv[len(k)+1:], true
		}
	}
	return "", false
}

func (e *envList) set(k, v string) {
	e.unset(k)
	e.kv = append(e.kv, k+"="+v)
}

func (e *envList) unset(k string) {
	out := e.kv[:0]
	for _, kv := range e.kv {
		if !strings.HasPrefix(kv, k+"=") {
			out = append(out, kv)
		}
	}
	e.kv = out
}

func (e *envList) list() []string { return e.kv }

// OSGetenv adapts os.LookupEnv for Request.Getenv.
func OSGetenv(k string) (string, bool) { return os.LookupEnv(k) }
