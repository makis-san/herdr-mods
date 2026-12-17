package main

import (
	"flag"
	"fmt"
	"sort"
	"time"

	"example.org/herdr/acct/internal/acct"
)

func nowRFC() string { return time.Now().UTC().Format(time.RFC3339) }

func cmdLease(args []string) error {
	fs := flag.NewFlagSet("lease", flag.ContinueOnError)
	prov := fs.String("provider", "claude", "")
	pool := fs.String("pool", "", "")
	account := fs.String("account", "", "")
	job := fs.String("job", "", "")
	dir := fs.String("dir", "", "")
	ttl := fs.Duration("ttl", 15*time.Minute, "")
	asJSON := fs.Bool("json", false, "")
	if _, _, err := parse(fs, args); err != nil {
		return err
	}
	if (*pool == "") == (*account == "") {
		return usagef("usage: acct lease --provider P (--pool X | --account Y) --job J [--dir DIR] [--ttl 15m]")
	}
	spec := *account
	if *pool != "" {
		spec = "pool:" + *pool
	}
	l, reason, err := acct.Reserve(*prov, spec, *job, *dir, *ttl)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(struct {
			acct.Lease
			Reason string `json:"reason,omitempty"`
		}{l, reason})
	}
	fmt.Printf("%s job %s → %s", l.Provider, l.Job, l.Account)
	if reason != "" {
		fmt.Printf(" (%s)", reason)
	}
	fmt.Println()
	if l.Dir != "" {
		fmt.Printf("Pinned %s; the first %s started there takes over the lease (waits %s).\n", acct.ShortPath(l.Dir), l.Provider, *ttl)
	}
	return nil
}

func cmdRelease(args []string) error {
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	keep := fs.Bool("keep-pin", false, "")
	pos, _, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("usage: acct release <job> [--keep-pin]")
	}
	leases, pins, err := acct.Release(pos[0], *keep)
	if err != nil {
		return err
	}
	fmt.Printf("Released job %s: %d lease(s), %d pin(s)\n", pos[0], len(leases), pins)
	return nil
}

type sessionView struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
	PID      int    `json:"pid"`
	Job      string `json:"job,omitempty"`
	Pool     string `json:"pool,omitempty"`
	Dir      string `json:"dir"`
	Since    string `json:"since"`
	Source   string `json:"source"`
	Terminal string `json:"terminal,omitempty"`
}

func cmdLeases(args []string) error {
	fs := flag.NewFlagSet("leases", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "")
	if _, _, err := parse(fs, args); err != nil {
		return err
	}
	// Drop leases of exited jobs first, so the list is what's really held.
	var st *acct.State
	if err := acct.Mutate(func(s *acct.State) error { s.GC(); st = s; return nil }); err != nil {
		return err
	}
	var running []sessionView
	for _, r := range acct.LiveLaunches() {
		running = append(running, sessionView{Provider: r.Provider, Account: r.Account, PID: r.PID, Job: r.Job,
			Pool: r.Pool, Dir: r.Dir, Since: r.TS, Source: r.Source, Terminal: r.Terminal})
	}
	sort.Slice(running, func(i, j int) bool { return running[i].Since < running[j].Since })
	if *asJSON {
		return printJSON(map[string]any{"leases": st.Leases, "running": running})
	}
	if len(st.Leases) > 0 {
		w := table()
		fmt.Fprintln(w, "JOB\tPROVIDER\tACCOUNT\tPOOL\tSTATE\tFOLDER")
		for _, l := range st.Leases {
			state := fmt.Sprintf("pid %d", l.PID)
			if l.PID == 0 {
				state = "waiting until " + l.Expires
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", l.Job, l.Provider, l.Account, dash(l.Pool), state, acct.ShortPath(l.Dir))
		}
		w.Flush()
		fmt.Println()
	}
	if len(running) == 0 {
		fmt.Println("Nothing running through acct.")
		return nil
	}
	w := table()
	fmt.Fprintln(w, "PID\tPROVIDER\tACCOUNT\tJOB\tSINCE\tFOLDER")
	for _, r := range running {
		since := r.Since
		if t, err := time.Parse(time.RFC3339Nano, r.Since); err == nil {
			since = t.Local().Format("Jan 2 15:04")
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", r.PID, r.Provider, r.Account, dash(r.Job), since, acct.ShortPath(r.Dir))
	}
	return w.Flush()
}

func cmdGC(args []string) error {
	var leases []acct.Lease
	var pins int
	err := acct.Mutate(func(st *acct.State) error {
		leases, pins = st.GC()
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Printf("Dropped %d lease(s) and %d pin(s) of removed folders\n", len(leases), pins)
	return nil
}
