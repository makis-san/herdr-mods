package acct

import (
	"fmt"
	"strings"
	"time"
)

// Reserve leases an account for a job before its agent starts: it picks from
// a pool (or takes the named account), pins dir to it and holds the account
// until the first launch in dir adopts the lease or ttl passes. This is how
// an orchestrator splits jobs across accounts: lease per worktree, then start
// plain `claude` there (herdr, a script, anything).
func Reserve(provider, spec, job, dir string, ttl time.Duration) (Lease, string, error) {
	cfg, err := LoadConfig()
	if err != nil {
		return Lease{}, "", err
	}
	ps := Providers(cfg)
	p := ps[provider]
	if p == nil {
		return Lease{}, "", fmt.Errorf("unknown provider %q", provider)
	}
	if job == "" {
		return Lease{}, "", fmt.Errorf("a lease needs --job")
	}
	var out Lease
	var reason string
	err = Mutate(func(st *State) error {
		st.GC()
		// Re-leasing a job replaces its earlier lease.
		st.RemoveLeases(func(l Lease) bool { return l.Job == job && l.Provider == provider })
		id, pool := spec, ""
		if name, ok := strings.CutPrefix(spec, "pool:"); ok {
			pool = name
			var err error
			id, reason, err = PickFromPool(cfg, st, provider, pool, LiveLoad(st))
			if err != nil {
				return err
			}
		} else if _, ok := st.Account(provider, id); !ok {
			return fmt.Errorf("%s account %q is not registered", provider, id)
		}
		out = Lease{Job: job, Provider: provider, Account: id, Pool: pool, Created: nowRFC(),
			Expires: time.Now().Add(ttl).UTC().Format(time.RFC3339)}
		if dir != "" {
			out.Dir = CanonPath(dir)
			st.SetPin(Pin{Path: out.Dir, Provider: provider, Account: id, Job: job, Created: nowRFC()})
		}
		st.Leases = append(st.Leases, out)
		return nil
	})
	return out, reason, err
}

// Release ends a job's leases and, unless keepPin, its folder pins.
func Release(job string, keepPin bool) (leases []Lease, pins int, err error) {
	err = Mutate(func(st *State) error {
		leases = st.RemoveLeases(func(l Lease) bool { return l.Job == job })
		if !keepPin {
			pins = st.RemovePins(func(p Pin) bool { return p.Job == job })
		}
		if len(leases) == 0 && pins == 0 {
			return fmt.Errorf("no lease or pin for job %q", job)
		}
		return nil
	})
	return
}
