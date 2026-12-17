package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"example.org/herdr/acct/internal/acct"
)

func execPlain(bin string, argv []string) error { return syscall.Exec(bin, argv, os.Environ()) }

func lookPath(name string) (string, error) { return exec.LookPath(name) }

func selfPath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}

func cmdInit(args []string) error {
	wrote, err := acct.EnsureConfig()
	if err != nil {
		return err
	}
	if wrote {
		fmt.Printf("Wrote a sample config to %s\n", acct.ShortPath(acct.ConfigPath()))
	} else {
		fmt.Printf("Config: %s\n", acct.ShortPath(acct.ConfigPath()))
	}
	if err := installShims(); err != nil {
		return err
	}
	fmt.Println()
	fmt.Println("Last step: put the shims on PATH ahead of the real CLIs by adding this line to your shell rc,")
	fmt.Println("after anything that sets PATH (Omarchy's dispatchers may stay in front; they hand off to the shims):")
	fmt.Println()
	fmt.Println(`    eval "$(acct shell-init)"`)
	fmt.Println()
	fmt.Println("Then `acct add claude <id>` to add an account, and `acct doctor` to check.")
	return nil
}

func cmdShims(args []string) error {
	if len(args) == 0 || args[0] == "install" {
		return installShims()
	}
	if args[0] == "remove" {
		if err := os.RemoveAll(acct.ShimDir()); err != nil {
			return err
		}
		fmt.Println("Removed shims; `claude` and `codex` run unchanged again.")
		return nil
	}
	return usagef("usage: acct shims [install|remove]")
}

func installShims() error {
	self, err := selfPath()
	if err != nil {
		return err
	}
	cfg, err := acct.LoadConfig()
	if err != nil {
		return err
	}
	dir := acct.ShimDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var made []string
	for _, name := range acct.ProviderNames(acct.Providers(cfg)) {
		p := acct.Providers(cfg)[name]
		link := filepath.Join(dir, p.Bin)
		if cur, err := os.Readlink(link); err == nil && cur == self {
			made = append(made, p.Bin)
			continue
		}
		os.Remove(link)
		if err := os.Symlink(self, link); err != nil {
			return err
		}
		made = append(made, p.Bin)
	}
	fmt.Printf("Shims for %s in %s → %s\n", strings.Join(made, ", "), acct.ShortPath(dir), acct.ShortPath(self))
	return nil
}

func cmdShellInit(args []string) error {
	shell := "bash"
	if len(args) > 0 {
		shell = args[0]
	} else if s := os.Getenv("SHELL"); strings.HasSuffix(s, "fish") {
		shell = "fish"
	}
	dir := acct.ShimDir()
	switch shell {
	case "fish":
		fmt.Printf("set -gx PATH %s (string match -v -- %s $PATH)\n", shq(dir), shq(dir))
	case "bash", "zsh", "sh":
		// Move the shim dir to the front, once, however often this runs.
		fmt.Printf(`__acct_shims=%s
case ":$PATH:" in *":$__acct_shims:"*) PATH=$(printf %%s ":$PATH:" | sed "s#:$__acct_shims:#:#g; s#^:##; s#:\$##") ;; esac
export PATH="$__acct_shims:$PATH"
unset __acct_shims
`, shq(dir))
	default:
		return usagef("usage: acct shell-init [bash|zsh|fish]")
	}
	return nil
}

// shimsFirst reports whether the shims come before every real agent CLI on
// PATH. Omarchy's dispatchers may sit in front: they hand off to the next
// `claude` on PATH, which is then acct's shim.
func shimsFirst() bool {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	shims := acct.CanonPath(acct.ShimDir())
	shimAt := -1
	for i, d := range dirs {
		if d != "" && acct.CanonPath(d) == shims {
			shimAt = i
			break
		}
	}
	if shimAt < 0 {
		return false
	}
	cfg, _ := acct.LoadConfig()
	for _, p := range acct.Providers(cfg) {
		real, err := acct.FindReal(p.Bin)
		if err != nil {
			continue
		}
		for i, d := range dirs {
			if d != "" && acct.CanonPath(d) == acct.CanonPath(filepath.Dir(real)) && i < shimAt {
				return false
			}
		}
	}
	return true
}

func cmdDoctor(args []string) error {
	cfg, ps, st, err := loadAll()
	if err != nil {
		return err
	}
	bad := 0
	ok := func(f string, a ...any) { fmt.Printf("  ok    "+f+"\n", a...) }
	warn := func(f string, a ...any) { bad++; fmt.Printf("  WARN  "+f+"\n", a...) }

	fmt.Println("Setup")
	ok("config %s (%d rules, %d pools)", acct.ShortPath(acct.ConfigPath()), len(cfg.Rules), len(cfg.Pools))
	self, _ := selfPath()
	for _, name := range acct.ProviderNames(ps) {
		p := ps[name]
		link := filepath.Join(acct.ShimDir(), p.Bin)
		cur, err := os.Readlink(link)
		switch {
		case err != nil:
			warn("no shim for %s (run `acct shims install`)", p.Bin)
		case cur != self:
			warn("shim %s points at %s, not this acct (%s); run `acct shims install`", p.Bin, cur, self)
		}
		real, err := acct.FindReal(p.Bin)
		if err != nil {
			if _, statErr := os.Stat(p.Default()); statErr == nil {
				warn("%s: real CLI not found on PATH", p.Bin)
			}
			continue
		}
		ok("%s runs %s", p.Bin, real)
	}
	if shimsFirst() {
		ok("shims come before the real CLIs on PATH")
	} else {
		warn("the real CLIs come before acct's shims on PATH in this shell; add `eval \"$(acct shell-init)\"` to your shell rc")
	}
	for _, v := range []string{"ACCT", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		if val, set := os.LookupEnv(v); set {
			warn("%s=%s is set in this shell and overrides folder rules", v, val)
		}
	}

	fmt.Println("Accounts")
	for _, v := range accountViews(ps, st) {
		name := v.Provider + "/" + v.ID
		if !v.Identity.LoggedIn {
			warn("%s is not signed in (acct login %s %s)", name, v.Provider, v.ID)
		} else {
			ok("%s signed in as %s %s", name, dash(v.Identity.Email), v.Identity.Plan)
		}
		for _, p := range v.Problems {
			warn("%s: %s", name, p)
		}
	}
	// Two homes holding the same login is exactly how cswap lost tokens.
	seen := map[string]string{}
	for _, v := range accountViews(ps, st) {
		if v.Identity.Email == "" {
			continue
		}
		key := v.Provider + "|" + v.Identity.Email
		if other, dup := seen[key]; dup {
			warn("%s and %s/%s are signed in as the same %s user: two copies of one login break each other's refresh; log one out", other, v.Provider, v.ID, v.Provider)
		}
		seen[key] = v.Provider + "/" + v.ID
	}

	fmt.Println("Pools")
	for _, pool := range sortedKeys(cfg.Pools) {
		for _, prov := range sortedKeys(cfg.Pools[pool]) {
			for _, id := range cfg.Pools[pool][prov] {
				if _, okk := st.Account(prov, id); !okk {
					warn("pool %s lists %s/%s, which isn't registered", pool, prov, id)
				}
			}
		}
		ok("pool %s", pool)
	}
	for _, r := range cfg.RuleList() {
		for prov, spec := range r.Accounts {
			if _, known := ps[prov]; !known {
				warn("rule %s names unknown provider %s", r.Pattern, prov)
				continue
			}
			if pool, isPool := strings.CutPrefix(spec, "pool:"); isPool {
				if _, okk := cfg.Pools[pool]; !okk {
					warn("rule %s uses missing pool %s", r.Pattern, pool)
				}
			} else if _, okk := st.Account(prov, spec); !okk {
				warn("rule %s uses unregistered %s/%s", r.Pattern, prov, spec)
			}
		}
	}
	if bad == 0 {
		fmt.Println("All good.")
	} else {
		fmt.Printf("%d warning(s).\n", bad)
	}
	return nil
}
