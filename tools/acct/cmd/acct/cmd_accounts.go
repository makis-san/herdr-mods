package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"example.org/herdr/acct/internal/acct"
	"example.org/herdr/acct/internal/usage"
)

type accountView struct {
	Provider string        `json:"provider"`
	ID       string        `json:"id"`
	Label    string        `json:"label,omitempty"`
	Home     string        `json:"home"`
	Identity acct.Identity `json:"identity"`
	Limits   *usage.Limits `json:"limits,omitempty"`
	Running  int           `json:"running"`
	Problems []string      `json:"problems,omitempty"`
}

func accountViews(ps map[string]*acct.Provider, st *acct.State) []accountView {
	load := acct.LiveLoad(st)
	lim := usage.LoadLimits()
	var out []accountView
	for _, name := range acct.ProviderNames(ps) {
		p := ps[name]
		for _, a := range st.AccountsOf(name) {
			home := a.HomeDir(p)
			if a.ID == "main" && !a.IsDefault(p) {
				home = a.Home
			}
			v := accountView{Provider: name, ID: a.ID, Label: a.Label, Home: home, Identity: p.Identity(home),
				Running: int(load[name+"/"+a.ID]), Problems: p.SharedProblems(home)}
			if l, ok := lim[name+"/"+a.ID]; ok {
				v.Limits = &l
			}
			// Hide providers that were never used here.
			if a.ID == "main" && !v.Identity.LoggedIn && len(st.AccountsOf(name)) == 1 {
				if _, err := os.Stat(home); err != nil {
					continue
				}
			}
			out = append(out, v)
		}
	}
	return out
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "")
	if _, _, err := parse(fs, args); err != nil {
		return err
	}
	_, ps, st, err := loadAll()
	if err != nil {
		return err
	}
	views := accountViews(ps, st)
	if *asJSON {
		return printJSON(views)
	}
	w := table()
	fmt.Fprintln(w, "PROVIDER\tACCOUNT\tSIGNED IN AS\tPLAN\tLIMITS\tRUNNING\tHOME")
	for _, v := range views {
		who := v.Identity.Email
		if !v.Identity.LoggedIn {
			who = "(not signed in)"
		} else if who == "" {
			who = v.Identity.Method
		}
		id := v.ID
		if v.Label != "" {
			id += " (" + v.Label + ")"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", v.Provider, id, who, dash(v.Identity.Plan), v.Limits.Short(), v.Running, acct.ShortPath(v.Home))
	}
	w.Flush()
	for _, v := range views {
		for _, p := range v.Problems {
			fmt.Printf("warning: %s/%s: %s\n", v.Provider, v.ID, p)
		}
	}
	return nil
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func cmdAdd(args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	home := fs.String("home", "", "")
	label := fs.String("label", "", "")
	noLogin := fs.Bool("no-login", false, "")
	pos, _, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usagef("usage: acct add <provider> <id> [--home DIR] [--label L] [--no-login]")
	}
	cfg, err := acct.LoadConfig()
	if err != nil {
		return err
	}
	p, err := provider(acct.Providers(cfg), pos[0])
	if err != nil {
		return err
	}
	id := pos[1]
	if err := acct.ValidID(id); err != nil {
		return err
	}
	if id == "main" {
		return fmt.Errorf("%s/main is the default home (%s) and always exists", p.Name, acct.ShortPath(p.Default()))
	}
	adopt := *home != ""
	dir := acct.NewHome(p.Name, id)
	if adopt {
		dir = acct.CanonPath(*home)
		if _, err := os.Stat(dir); err != nil {
			return fmt.Errorf("--home %s: %w", *home, err)
		}
		if dir == p.Default() {
			return fmt.Errorf("%s is %s's default home, which is the account main", acct.ShortPath(dir), p.Name)
		}
	}
	err = acct.Mutate(func(st *acct.State) error {
		if _, ok := st.Account(p.Name, id); ok {
			return fmt.Errorf("%s/%s already exists", p.Name, id)
		}
		if a, ok := st.AccountByHome(p, dir); ok {
			return fmt.Errorf("%s is already the home of %s/%s", acct.ShortPath(dir), p.Name, a.ID)
		}
		if !adopt {
			if err := p.PrepareHome(dir); err != nil {
				return err
			}
		}
		st.Accounts = append(st.Accounts, acct.Account{Provider: p.Name, ID: id, Home: dir, Label: *label, Added: time.Now().UTC().Format(time.RFC3339)})
		return nil
	})
	if err != nil {
		return err
	}
	if adopt {
		fmt.Printf("Added %s/%s using its existing home %s (nothing was copied or moved).\n", p.Name, id, acct.ShortPath(dir))
	} else {
		fmt.Printf("Added %s/%s with its own home %s; history, skills and settings are shared with main.\n", p.Name, id, acct.ShortPath(dir))
	}
	if *noLogin || adopt || len(p.LoginArgs) == 0 {
		if !adopt && len(p.LoginArgs) > 0 {
			fmt.Printf("Sign it in with: acct login %s %s\n", p.Name, id)
		}
		return nil
	}
	return login(p, id)
}

func cmdLogin(args []string) error {
	if len(args) != 2 {
		return usagef("usage: acct login <provider> <id>")
	}
	cfg, err := acct.LoadConfig()
	if err != nil {
		return err
	}
	p, err := provider(acct.Providers(cfg), args[0])
	if err != nil {
		return err
	}
	return login(p, args[1])
}

func login(p *acct.Provider, id string) error {
	st, err := acct.LoadState()
	if err != nil {
		return err
	}
	a, ok := st.Account(p.Name, id)
	if !ok {
		return fmt.Errorf("%s/%s is not registered", p.Name, id)
	}
	if len(p.LoginArgs) == 0 {
		return fmt.Errorf("%s has no login command configured; sign in by running it with: acct exec --account %s -- %s", p.Name, id, p.Bin)
	}
	bin, err := acct.FindReal(p.Bin)
	if err != nil {
		return err
	}
	d := acct.Decision{Provider: p.Name, Account: a, ID: a.ID, Home: a.HomeDir(p), Source: "flag"}
	fmt.Printf("Signing in %s/%s (%s %s)...\n", p.Name, id, p.Bin, strings.Join(p.LoginArgs, " "))
	c := exec.Command(bin, p.LoginArgs...)
	c.Env = acct.Env(p, d, os.Environ())
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s login: %w", p.Name, err)
	}
	idn := p.Identity(a.HomeDir(p))
	if idn.LoggedIn {
		fmt.Printf("%s/%s is signed in as %s %s\n", p.Name, id, dash(idn.Email), idn.Plan)
	}
	return nil
}

func cmdRemove(args []string) error {
	if len(args) != 2 {
		return usagef("usage: acct remove <provider> <id>")
	}
	pname, id := args[0], args[1]
	if id == "main" {
		return fmt.Errorf("main is the provider's default home and can't be removed")
	}
	var home string
	err := acct.Mutate(func(st *acct.State) error {
		found := false
		kept := st.Accounts[:0]
		for _, a := range st.Accounts {
			if a.Provider == pname && a.ID == id {
				found, home = true, a.Home
				continue
			}
			kept = append(kept, a)
		}
		if !found {
			return fmt.Errorf("%s/%s is not registered", pname, id)
		}
		st.Accounts = kept
		st.RemovePins(func(p acct.Pin) bool { return p.Provider == pname && p.Account == id })
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Printf("Removed %s/%s. Its home (and login) is kept at %s; delete it yourself if you're sure.\n", pname, id, acct.ShortPath(home))
	return nil
}
