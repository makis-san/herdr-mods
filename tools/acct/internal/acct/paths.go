// Package acct is the core of the account switcher: where things live, the
// account registry, providers, folder resolution, pools and launching.
//
// The one rule everything here follows: a login lives in exactly one home and
// is never copied or moved. Choosing an account means pointing the CLI at that
// home (CLAUDE_CONFIG_DIR, CODEX_HOME, ...) when it starts.
package acct

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Home is the user's home directory, honoring $HOME so tests can move it.
func Home() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// ConfigDir holds config.toml, the human-edited file (rules, pools, providers).
func ConfigDir() string {
	if d := os.Getenv("ACCT_CONFIG_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "acct")
	}
	return filepath.Join(Home(), ".config", "acct")
}

// DataDir holds everything acct manages itself: account homes, the registry,
// pins, leases, the launch ledger, shims and usage caches.
func DataDir() string {
	if d := os.Getenv("ACCT_DATA_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(Home(), "Library", "Application Support", "acct")
	}
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "acct")
	}
	return filepath.Join(Home(), ".local", "share", "acct")
}

func ShimDir() string    { return filepath.Join(DataDir(), "shims") }
func HomesDir() string   { return filepath.Join(DataDir(), "homes") }
func UsageDir() string   { return filepath.Join(DataDir(), "usage") }
func LedgerPath() string { return filepath.Join(DataDir(), "ledger.jsonl") }
func lockPath() string   { return filepath.Join(DataDir(), ".lock") }
func ConfigPath() string { return filepath.Join(ConfigDir(), "config.toml") }
func stateFile(n string) string {
	return filepath.Join(DataDir(), n)
}

// ExpandHome turns a leading ~ into the home directory.
func ExpandHome(p string) string {
	if p == "~" {
		return Home()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(Home(), p[2:])
	}
	return p
}

// CanonPath makes a path absolute and resolves symlinks as far as it exists,
// so ~/x, /home/me/x and a symlinked checkout compare equal. The part that
// doesn't exist yet (a worktree about to be created) is kept as written.
func CanonPath(p string) string {
	p = ExpandHome(p)
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	p = filepath.Clean(p)
	rest := ""
	cur := p
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			if rest == "" {
				return real
			}
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// Under reports whether path is dir itself or inside it.
func Under(path, dir string) bool {
	if path == dir {
		return true
	}
	if dir == "/" {
		return strings.HasPrefix(path, "/")
	}
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}

// ShortPath shows a path with ~ for the home directory.
func ShortPath(p string) string {
	h := Home()
	if p == h {
		return "~"
	}
	if strings.HasPrefix(p, h+"/") {
		return "~" + p[len(h):]
	}
	return p
}
