package acct

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sandbox gives each test its own HOME, config and data dir.
func sandbox(t *testing.T, config string) string {
	t.Helper()
	home := t.TempDir()
	home, _ = filepath.EvalSymlinks(home)
	t.Setenv("HOME", home)
	t.Setenv("ACCT_DATA_DIR", filepath.Join(home, "data"))
	t.Setenv("ACCT_CONFIG_DIR", filepath.Join(home, "cfg"))
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	if config != "" {
		os.MkdirAll(filepath.Join(home, "cfg"), 0o700)
		os.WriteFile(filepath.Join(home, "cfg", "config.toml"), []byte(config), 0o600)
	}
	Headroom = nil
	return home
}

func addAccount(t *testing.T, provider, id string) {
	t.Helper()
	p := Providers(nil)[provider]
	home := NewHome(provider, id)
	if err := p.PrepareHome(home); err != nil {
		t.Fatal(err)
	}
	if err := Mutate(func(s *State) error {
		s.Accounts = append(s.Accounts, Account{Provider: provider, ID: id, Home: home})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func resolve(t *testing.T, dir string, e map[string]string) Decision {
	t.Helper()
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	st, _ := LoadState()
	d, err := Resolve(cfg, st, Request{Provider: Providers(cfg)["claude"], Dir: dir, Getenv: env(e)})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestResolutionOrder(t *testing.T) {
	home := sandbox(t, `
[default]
claude = "work"

[[rule]]
path = "~/proj/**"
claude = "client"

[[rule]]
path = "~/proj/deep"
claude = "work"
`)
	for _, id := range []string{"work", "client", "other"} {
		addAccount(t, "claude", id)
	}
	proj := filepath.Join(home, "proj")
	os.MkdirAll(filepath.Join(proj, "a", "b"), 0o755)
	os.MkdirAll(filepath.Join(proj, "dot", "x"), 0o755)
	os.MkdirAll(filepath.Join(proj, "deep", "x"), 0o755)
	os.WriteFile(filepath.Join(proj, "dot", ".acct"), []byte(`claude = "other"`), 0o644)

	cases := []struct {
		name, dir, want, source string
		env                     map[string]string
	}{
		{"default outside rules", home, "work", "default", nil},
		{"rule covers subfolders", filepath.Join(proj, "a", "b"), "client", "rule", nil},
		{"more specific rule wins", filepath.Join(proj, "deep", "x"), "work", "rule", nil},
		{"dotfile beats rule", filepath.Join(proj, "dot", "x"), "other", "dotfile", nil},
		{"ACCT env beats folder", filepath.Join(proj, "a"), "other", "env", map[string]string{"ACCT": "other"}},
		{"ACCT_CLAUDE beats ACCT", proj, "work", "env", map[string]string{"ACCT": "other", "ACCT_CLAUDE": "work"}},
		{"ACCT for an id claude lacks is ignored", proj, "client", "rule", map[string]string{"ACCT": "nope"}},
		{"inherited beats folder", proj, "other", "inherited", map[string]string{"ACCT_CLAUDE_ACCOUNT": "other", "CLAUDE_CONFIG_DIR": NewHome("claude", "other")}},
		{"external home maps to its account", proj, "work", "external", map[string]string{"CLAUDE_CONFIG_DIR": NewHome("claude", "work")}},
	}
	for _, c := range cases {
		d := resolve(t, c.dir, c.env)
		if d.ID != c.want || d.Source != c.source {
			t.Errorf("%s: got %s (%s %s), want %s (%s)", c.name, d.ID, d.Source, d.Detail, c.want, c.source)
		}
	}

	// A pin beats rules and dotfiles.
	Mutate(func(s *State) error {
		s.SetPin(Pin{Path: filepath.Join(proj, "dot"), Provider: "claude", Account: "client"})
		return nil
	})
	if d := resolve(t, filepath.Join(proj, "dot", "x"), nil); d.ID != "client" || d.Source != "pin" {
		t.Errorf("pin: got %s (%s)", d.ID, d.Source)
	}

	// An unknown external home passes through untouched.
	d := resolve(t, proj, map[string]string{"CLAUDE_CONFIG_DIR": "/somewhere/else"})
	if !d.External {
		t.Errorf("unknown CLAUDE_CONFIG_DIR should be external, got %+v", d)
	}
}

func TestMainNeedsNoRegistration(t *testing.T) {
	home := sandbox(t, "")
	d := resolve(t, home, nil)
	if d.ID != "main" || d.Home != filepath.Join(home, ".claude") {
		t.Fatalf("got %+v", d)
	}
}

func TestPoolPicksHeadroomMinusLoad(t *testing.T) {
	sandbox(t, `
[pools.p]
claude = ["a", "b", "ghost"]
`)
	addAccount(t, "claude", "a")
	addAccount(t, "claude", "b")
	cfg, _ := LoadConfig()
	st, _ := LoadState()
	left := map[string]float64{"a": 80, "b": 30}
	Headroom = func(_, id string) (float64, int64, bool) { v, ok := left[id]; return v, 0, ok }

	pick := func(load map[string]float64) string {
		id, _, err := PickFromPool(cfg, st, "claude", "p", load)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	if got := pick(nil); got != "a" {
		t.Errorf("most headroom: got %s", got)
	}
	if got := pick(map[string]float64{"claude/a": 3}); got != "a" { // 80-45=35 > 30
		t.Errorf("a with 3 jobs still ahead: got %s", got)
	}
	if got := pick(map[string]float64{"claude/a": 4}); got != "b" { // 80-60=20 < 30
		t.Errorf("a with 4 jobs: got %s", got)
	}
	left["a"] = 1 // at its limit
	if got := pick(nil); got != "b" {
		t.Errorf("exhausted account skipped: got %s", got)
	}
	Headroom = nil // unknown: spread by load, then pool order
	if got := pick(map[string]float64{"claude/a": 1}); got != "b" {
		t.Errorf("unknown limits, fewer jobs: got %s", got)
	}
	if got := pick(nil); got != "a" {
		t.Errorf("tie goes to pool order: got %s", got)
	}
}

func TestReserveThenAdopt(t *testing.T) {
	home := sandbox(t, `
[pools.p]
claude = ["a", "b"]
`)
	addAccount(t, "claude", "a")
	addAccount(t, "claude", "b")
	wt := filepath.Join(home, "repo", ".claude", "worktrees", "JOB-1") // not created yet
	l1, _, err := Reserve("claude", "pool:p", "JOB-1", wt, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// The waiting reservation counts as load, so the next job gets the other account.
	l2, _, err := Reserve("claude", "pool:p", "JOB-2", filepath.Join(home, "repo", "wt2"), 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if l1.Account == l2.Account {
		t.Fatalf("two live reservations share %s", l1.Account)
	}

	os.MkdirAll(filepath.Join(wt, "src"), 0o755)
	d, err := Prepare(Request{Provider: Providers(nil)["claude"], Dir: filepath.Join(wt, "src"), Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != l1.Account || d.Source != "pin" || d.Job != "JOB-1" {
		t.Fatalf("launch in leased worktree: %+v", d)
	}
	st, _ := LoadState()
	for _, l := range st.Leases {
		if l.Job == "JOB-1" && l.PID != os.Getpid() {
			t.Fatalf("lease not adopted: %+v", l)
		}
	}
	if _, pins, err := Release("JOB-1", false); err != nil || pins != 1 {
		t.Fatalf("release: %v pins=%d", err, pins)
	}
	if d := resolve(t, wt, nil); d.Source == "pin" {
		t.Fatal("pin survived release")
	}
}

func TestEnvForDefaultAndAddedAccounts(t *testing.T) {
	home := sandbox(t, "")
	addAccount(t, "claude", "work")
	p := Providers(nil)["claude"]
	base := []string{"PATH=/usr/bin", "CLAUDE_CONFIG_DIR=/stale"}

	st, _ := LoadState()
	mainAcc, _ := st.Account("claude", "main")
	e := strings.Join(Env(p, Decision{Account: mainAcc, ID: "main", Home: filepath.Join(home, ".claude")}, base), "\n")
	if strings.Contains(e, "CLAUDE_CONFIG_DIR=") {
		t.Errorf("main must leave CLAUDE_CONFIG_DIR unset:\n%s", e)
	}
	if !strings.Contains(e, "OMARCHY_AGENT_CLAUDE_HOME=\n") && !strings.HasSuffix(e, "OMARCHY_AGENT_CLAUDE_HOME=") {
		t.Errorf("main should pin Omarchy to its default:\n%s", e)
	}
	work, _ := st.Account("claude", "work")
	e = strings.Join(Env(p, Decision{Account: work, ID: "work", Home: work.Home}, base), "\n")
	if !strings.Contains(e, "CLAUDE_CONFIG_DIR="+work.Home) || !strings.Contains(e, "ACCT_CLAUDE_ACCOUNT=work") {
		t.Errorf("work env:\n%s", e)
	}
}

func TestPrepareHomeSharesHistoryNotLogin(t *testing.T) {
	home := sandbox(t, "")
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers":{"x":{}},"oauthAccount":{"emailAddress":"me@x"},"theme":"dark"}`), 0o600)
	addAccount(t, "claude", "work")
	h := NewHome("claude", "work")
	if target, err := os.Readlink(filepath.Join(h, "projects")); err != nil || target != filepath.Join(home, ".claude", "projects") {
		t.Errorf("projects not shared: %v %s", err, target)
	}
	if _, err := os.Lstat(filepath.Join(h, ".credentials.json")); err == nil {
		t.Error("credentials must not be linked or copied")
	}
	b, _ := os.ReadFile(filepath.Join(h, ".claude.json"))
	if !strings.Contains(string(b), "mcpServers") || strings.Contains(string(b), "oauthAccount") {
		t.Errorf("account file should carry settings but not the login: %s", b)
	}
	if p := Providers(nil)["claude"].SharedProblems(h); len(p) != 0 {
		t.Errorf("fresh home has problems: %v", p)
	}
}

func TestCanonPathKeepsMissingTail(t *testing.T) {
	home := sandbox(t, "")
	os.Symlink(filepath.Join(home, ".claude"), filepath.Join(home, "link"))
	got := CanonPath(filepath.Join(home, "link", "not", "yet"))
	if got != filepath.Join(home, ".claude", "not", "yet") {
		t.Errorf("got %s", got)
	}
	if got := CanonPath("~/x"); got != filepath.Join(home, "x") {
		t.Errorf("tilde: %s", got)
	}
}
