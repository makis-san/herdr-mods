package acct

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// Config is ~/.config/acct/config.toml, written by hand:
//
//	[default]
//	claude = "main"
//
//	[pools.team]
//	claude = ["team-1", "team-2"]
//	codex  = ["main"]
//
//	[[rule]]
//	path   = "~/sample-app/**"
//	claude = "pool:team"
//	codex  = "main"
//
//	[providers.gemini]
//	home_env     = "GEMINI_CLI_HOME"
//	default_home = "~/.gemini"
//	login        = []
type Config struct {
	Default   map[string]string              `toml:"default"`
	Pools     map[string]map[string][]string `toml:"pools"`
	Rules     []map[string]string            `toml:"rule"`
	Providers map[string]ProviderDef         `toml:"providers"`
	Usage     UsageConfig                    `toml:"usage"`
}

type ProviderDef struct {
	Bin         string   `toml:"bin"`
	HomeEnv     string   `toml:"home_env"`
	DefaultHome string   `toml:"default_home"`
	Login       []string `toml:"login"`
	SharedDirs  []string `toml:"shared_dirs"`
	SharedFiles []string `toml:"shared_files"`
}

type UsageConfig struct {
	// Fetch Claude limits from the OAuth usage endpoint for accounts the
	// statusline hasn't reported recently. Off by default: the endpoint is
	// rate limited and not a public API.
	FetchClaudeLimits bool `toml:"fetch_claude_limits"`
}

// Rule maps a folder pattern to an account (or pool) per provider.
type Rule struct {
	Pattern  string
	Accounts map[string]string
}

func LoadConfig() (*Config, error) {
	cfg := &Config{}
	_, err := toml.DecodeFile(ConfigPath(), cfg)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ConfigPath(), err)
	}
	for i, r := range cfg.Rules {
		if strings.TrimSpace(r["path"]) == "" {
			return nil, fmt.Errorf("%s: rule %d has no path", ConfigPath(), i+1)
		}
	}
	return cfg, nil
}

func (c *Config) RuleList() []Rule {
	var out []Rule
	for _, r := range c.Rules {
		rule := Rule{Pattern: r["path"], Accounts: map[string]string{}}
		for k, v := range r {
			if k != "path" {
				rule.Accounts[k] = v
			}
		}
		out = append(out, rule)
	}
	return out
}

// MatchRule returns the most specific rule naming provider whose pattern
// matches dir. Patterns: "~/x" and "~/x/**" match x and everything under it;
// any other glob is matched against the whole path.
func (c *Config) MatchRule(provider, dir string) (Rule, bool) {
	var best Rule
	bestLen := -1
	for _, r := range c.RuleList() {
		if _, ok := r.Accounts[provider]; !ok {
			continue
		}
		if n, ok := matchPattern(r.Pattern, dir); ok && n > bestLen {
			best, bestLen = r, n
		}
	}
	return best, bestLen >= 0
}

func matchPattern(pattern, dir string) (int, bool) {
	p := strings.TrimSuffix(pattern, "/**")
	if !strings.ContainsAny(p, "*?[") {
		base := CanonPath(p)
		return len(base), Under(dir, base)
	}
	glob := ExpandHome(p)
	// A glob matches the folder or any folder above dir.
	for d := dir; ; d = filepath.Dir(d) {
		if ok, _ := filepath.Match(glob, d); ok {
			return len(glob), true
		}
		if d == filepath.Dir(d) {
			return 0, false
		}
	}
}

// PoolMembers lists a pool's accounts for one provider.
func (c *Config) PoolMembers(pool, provider string) ([]string, error) {
	p, ok := c.Pools[pool]
	if !ok {
		var names []string
		for k := range c.Pools {
			names = append(names, k)
		}
		sort.Strings(names)
		return nil, fmt.Errorf("no pool %q in %s (pools: %s)", pool, ShortPath(ConfigPath()), strings.Join(names, ", "))
	}
	m := p[provider]
	if len(m) == 0 {
		return nil, fmt.Errorf("pool %q has no %s accounts", pool, provider)
	}
	return m, nil
}

const sampleConfig = `# acct configuration. Accounts themselves are added with ` + "`acct add`" + `.
#
# Which account a launch gets, first match wins:
#   --account/--pool flags, ACCT_<PROVIDER>= / ACCT= env, the parent's account,
#   an already-set CLAUDE_CONFIG_DIR / CODEX_HOME, pins (acct bind / lease),
#   a .acct file in the folder or above, the rules below, [default], main.
#
# A value is an account id or "pool:<name>".

# [default]
# claude = "main"
# codex  = "main"

# [pools.team]
# claude = ["team-1", "team-2"]
# codex  = ["main"]

# [[rule]]
# path   = "~/sample-app/**"
# claude = "pool:team"
# codex  = "main"

# Any other CLI that keeps its login in a folder named by an env var:
# [providers.gemini]
# home_env     = "GEMINI_CLI_HOME"
# default_home = "~/.gemini"
# login        = []

# [usage]
# fetch_claude_limits = false   # also ask Anthropic's usage endpoint for idle accounts
`

// EnsureConfig writes a commented sample config if none exists.
func EnsureConfig() (bool, error) {
	if _, err := os.Stat(ConfigPath()); err == nil {
		return false, nil
	}
	if err := os.MkdirAll(ConfigDir(), 0o755); err != nil {
		return false, err
	}
	return true, os.WriteFile(ConfigPath(), []byte(sampleConfig), 0o644)
}
