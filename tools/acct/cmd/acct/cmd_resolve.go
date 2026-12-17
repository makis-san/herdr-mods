package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"example.org/herdr/acct/internal/acct"
)

func cwdOr(dir string) string {
	if dir != "" {
		return acct.CanonPath(dir)
	}
	d, _ := os.Getwd()
	return acct.CanonPath(d)
}

// cmdStatus is bare `acct`: who each provider runs as here.
func cmdStatus() error {
	cfg, ps, st, err := loadAll()
	if err != nil {
		return err
	}
	dir := cwdOr("")
	fmt.Printf("In %s:\n", acct.ShortPath(dir))
	w := table()
	for _, name := range acct.ProviderNames(ps) {
		p := ps[name]
		d, err := acct.Resolve(cfg, st, acct.Request{Provider: p, Dir: dir, Getenv: acct.OSGetenv})
		if err != nil {
			fmt.Fprintf(w, "  %s\terror: %v\n", name, err)
			continue
		}
		who := p.Identity(d.Home).Email
		fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", name, d.ID, dash(who), describe(d))
	}
	w.Flush()
	if _, err := os.Stat(acct.ShimDir()); err != nil {
		fmt.Println("\nShims aren't installed, so plain `claude`/`codex` ignore this. Run `acct init`.")
	} else if !shimsFirst() {
		fmt.Println("\nThe shims don't come before the real CLIs on PATH here. Add `eval \"$(acct shell-init)\"` to your shell rc.")
	}
	fmt.Println("\n`acct list` for accounts, `acct help` for everything.")
	return nil
}

func cmdWhich(args []string) error {
	fs := flag.NewFlagSet("which", flag.ContinueOnError)
	dir := fs.String("cwd", "", "")
	asJSON := fs.Bool("json", false, "")
	pos, _, err := parse(fs, args)
	if err != nil {
		return err
	}
	cfg, ps, st, err := loadAll()
	if err != nil {
		return err
	}
	names := acct.ProviderNames(ps)
	if len(pos) > 0 {
		names = pos
	}
	var out []acct.Decision
	for _, n := range names {
		p, err := provider(ps, n)
		if err != nil {
			return err
		}
		d, err := acct.Resolve(cfg, st, acct.Request{Provider: p, Dir: cwdOr(*dir), Getenv: acct.OSGetenv})
		if err != nil {
			return err
		}
		out = append(out, d)
	}
	if *asJSON {
		if len(pos) == 1 {
			return printJSON(out[0])
		}
		return printJSON(out)
	}
	for _, d := range out {
		fmt.Printf("%s: %s  (%s)  %s\n", d.Provider, d.ID, describe(d), acct.ShortPath(d.Home))
	}
	return nil
}

// cmdEnv prints what to set for a launch, for harnesses that start CLIs
// themselves. It doesn't lease or log; use `acct exec` or the shims for that.
func cmdEnv(args []string) error {
	fs := flag.NewFlagSet("env", flag.ContinueOnError)
	dir := fs.String("cwd", "", "")
	account := fs.String("account", "", "")
	shell := fs.String("shell", "bash", "")
	asJSON := fs.Bool("json", false, "")
	pos, _, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *asJSON {
		*shell = "json"
	}
	cfg, ps, st, err := loadAll()
	if err != nil {
		return err
	}
	names := acct.ProviderNames(ps)
	if len(pos) > 0 {
		names = pos
	}
	type envOut struct {
		Provider string            `json:"provider"`
		Account  string            `json:"account"`
		Source   string            `json:"source"`
		Set      map[string]string `json:"set"`
		Unset    []string          `json:"unset"`
	}
	var outs []envOut
	for _, n := range names {
		p, err := provider(ps, n)
		if err != nil {
			return err
		}
		req := acct.Request{Provider: p, Dir: cwdOr(*dir), Getenv: acct.OSGetenv, Account: *account}
		if *account != "" {
			if _, ok := st.Account(p.Name, *account); !ok && !strings.HasPrefix(*account, "pool:") {
				req.Account = ""
			}
		}
		d, err := acct.Resolve(cfg, st, req)
		if err != nil {
			return err
		}
		set, unset := acct.EnvChanges(p, d)
		o := envOut{Provider: p.Name, Account: d.ID, Source: describe(d), Set: map[string]string{}, Unset: unset}
		for _, kv := range set {
			o.Set[kv[0]] = kv[1]
		}
		outs = append(outs, o)
	}
	switch *shell {
	case "json":
		if len(pos) == 1 {
			return printJSON(outs[0])
		}
		return printJSON(outs)
	case "fish":
		for _, o := range outs {
			fmt.Printf("# %s: %s (%s)\n", o.Provider, o.Account, o.Source)
			for _, k := range sortedKeys(o.Set) {
				fmt.Printf("set -gx %s %s\n", k, shq(o.Set[k]))
			}
			for _, k := range o.Unset {
				fmt.Printf("set -e %s\n", k)
			}
		}
	default:
		for _, o := range outs {
			fmt.Printf("# %s: %s (%s)\n", o.Provider, o.Account, o.Source)
			for _, k := range sortedKeys(o.Set) {
				fmt.Printf("export %s=%s\n", k, shq(o.Set[k]))
			}
			for _, k := range o.Unset {
				fmt.Printf("unset %s\n", k)
			}
		}
	}
	return nil
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// cmdExec runs a CLI as the resolved account, leasing for --job.
func cmdExec(args []string) error {
	fs := flag.NewFlagSet("exec", flag.ContinueOnError)
	account := fs.String("account", "", "")
	pool := fs.String("pool", "", "")
	job := fs.String("job", "", "")
	pin := fs.String("pin", "", "")
	dir := fs.String("cwd", "", "")
	prov := fs.String("provider", "", "")
	verbose := fs.Bool("v", false, "")
	pos, tail, err := parse(fs, args)
	if err != nil {
		return err
	}
	cmdline := append(pos, tail...)
	if len(cmdline) == 0 {
		return usagef("usage: acct exec [--account X | --pool P] [--job J] [--pin DIR] -- <cli> [args]")
	}
	if *account != "" && *pool != "" {
		return usagef("use --account or --pool, not both")
	}
	spec := *account
	if *pool != "" {
		spec = "pool:" + *pool
	}
	cfg, err := acct.LoadConfig()
	if err != nil {
		return err
	}
	ps := acct.Providers(cfg)
	var p *acct.Provider
	if *prov != "" {
		if p, err = provider(ps, *prov); err != nil {
			return err
		}
	} else if p = acct.ProviderByBin(ps, filepath.Base(cmdline[0])); p == nil {
		return usagef("%s isn't a known agent CLI; pass --provider", cmdline[0])
	}
	if *dir != "" {
		if err := os.Chdir(*dir); err != nil {
			return err
		}
	}
	d, err := acct.Prepare(acct.Request{Provider: p, Dir: cwdOr(""), Getenv: acct.OSGetenv, Account: spec, Job: *job})
	if err != nil {
		return err
	}
	if *pin != "" && !d.External {
		err := acct.Mutate(func(st *acct.State) error {
			st.SetPin(acct.Pin{Path: acct.CanonPath(*pin), Provider: p.Name, Account: d.ID, Job: *job, Created: nowRFC()})
			return nil
		})
		if err != nil {
			return err
		}
	}
	if *verbose || os.Getenv("ACCT_VERBOSE") == "1" {
		fmt.Fprintf(os.Stderr, "acct: %s as %s (%s)\n", p.Name, d.ID, describe(d))
	}
	if filepath.Base(cmdline[0]) == p.Bin {
		return acct.Exec(p, d, cmdline[1:])
	}
	// Some other program (a wrapper script): run it with the account's env.
	bin, err := lookPath(cmdline[0])
	if err != nil {
		return err
	}
	return syscall.Exec(bin, cmdline, acct.Env(p, d, os.Environ()))
}

func cmdBind(args []string) error {
	fs := flag.NewFlagSet("bind", flag.ContinueOnError)
	pos, _, err := parse(fs, args)
	if err != nil {
		return err
	}
	dir := ""
	var pairs []string
	for _, a := range pos {
		if strings.Contains(a, "=") {
			pairs = append(pairs, a)
		} else if dir == "" {
			dir = a
		} else {
			return usagef("usage: acct bind [DIR] <provider>=<account> ...")
		}
	}
	if len(pairs) == 0 {
		return usagef("usage: acct bind [DIR] <provider>=<account> ...")
	}
	path := cwdOr(dir)
	_, ps, _, err := loadAll()
	if err != nil {
		return err
	}
	return acct.Mutate(func(st *acct.State) error {
		for _, kv := range pairs {
			k, v, _ := strings.Cut(kv, "=")
			p, err := provider(ps, k)
			if err != nil {
				return err
			}
			if strings.HasPrefix(v, "pool:") {
				return fmt.Errorf("pins name one account; for a pool use a rule in %s or `acct lease`", acct.ShortPath(acct.ConfigPath()))
			}
			if _, ok := st.Account(p.Name, v); !ok {
				return fmt.Errorf("%s/%s is not registered", p.Name, v)
			}
			st.SetPin(acct.Pin{Path: path, Provider: p.Name, Account: v, Created: nowRFC()})
			fmt.Printf("%s in %s now runs as %s\n", p.Name, acct.ShortPath(path), v)
		}
		return nil
	})
}

func cmdUnbind(args []string) error {
	dir, prov := "", ""
	switch len(args) {
	case 0:
	case 1:
		if _, err := os.Stat(args[0]); err == nil || strings.Contains(args[0], "/") {
			dir = args[0]
		} else {
			prov = args[0]
		}
	case 2:
		dir, prov = args[0], args[1]
	default:
		return usagef("usage: acct unbind [DIR] [provider]")
	}
	path := cwdOr(dir)
	var n int
	err := acct.Mutate(func(st *acct.State) error {
		n = st.RemovePins(func(p acct.Pin) bool { return p.Path == path && (prov == "" || p.Provider == prov) })
		return nil
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("no pin on %s", acct.ShortPath(path))
	}
	fmt.Printf("Removed %d pin(s) on %s\n", n, acct.ShortPath(path))
	return nil
}

func cmdPins(args []string) error {
	fs := flag.NewFlagSet("pins", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "")
	if _, _, err := parse(fs, args); err != nil {
		return err
	}
	st, err := acct.LoadState()
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(st.Pins)
	}
	if len(st.Pins) == 0 {
		fmt.Println("No pins. `acct bind [DIR] claude=<account>` adds one.")
		return nil
	}
	w := table()
	fmt.Fprintln(w, "FOLDER\tPROVIDER\tACCOUNT\tJOB")
	for _, p := range st.Pins {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", acct.ShortPath(p.Path), p.Provider, p.Account, dash(p.Job))
	}
	return w.Flush()
}
