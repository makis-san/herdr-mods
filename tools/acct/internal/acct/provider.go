package acct

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Provider describes one agent CLI: how an account is selected (an env var
// naming its home), what is shared between accounts, how to log in and who a
// home is signed in as.
type Provider struct {
	Name        string
	Bin         string   // executable the shim stands in for
	HomeEnv     string   // env var that points the CLI at an account home
	DefaultHome string   // where the CLI keeps its login when HomeEnv is unset (may use ~)
	SharedDirs  []string // linked from every added account to the default home
	SharedFiles []string
	LoginArgs   []string // run with the account's env to sign in
	// OmarchyPin is the env var Omarchy's dispatcher reads to leave a launch alone.
	OmarchyPin string

	identity func(home string, isDefault bool) Identity
	setup    func(newHome string) error
}

// Identity is display-safe information about who a home is signed in as.
// Tokens never leave the provider's files.
type Identity struct {
	LoggedIn bool   `json:"logged_in"`
	Email    string `json:"email,omitempty"`
	Org      string `json:"org,omitempty"`
	Plan     string `json:"plan,omitempty"`
	Method   string `json:"method,omitempty"` // oauth, api-key
	Expires  int64  `json:"token_expires,omitempty"`
}

func (p *Provider) Default() string { return CanonPath(p.DefaultHome) }

func (p *Provider) Identity(home string) Identity {
	isDefault := home == "" || CanonPath(home) == p.Default()
	if home == "" {
		home = p.Default()
	}
	if p.identity == nil {
		return Identity{LoggedIn: dirHasFiles(home)}
	}
	return p.identity(home, isDefault)
}

// EnvKey is the provider name as it appears in env var names (ACCT_CLAUDE_ACCOUNT).
func (p *Provider) EnvKey() string {
	return strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(p.Name))
}

var builtin = map[string]*Provider{
	"claude": {
		Name:        "claude",
		Bin:         "claude",
		HomeEnv:     "CLAUDE_CONFIG_DIR",
		DefaultHome: "~/.claude",
		// Everything a session reads or writes that isn't tied to the login, so
		// history, /resume, skills and settings are one set across accounts.
		SharedDirs:  []string{"projects", "skills", "agents", "commands", "plugins", "hooks", "themes", "output-styles", "file-history", "todos", "plans", "session-env"},
		SharedFiles: []string{"settings.json", "CLAUDE.md", "history.jsonl", "keybindings.json", "statusline.sh"},
		LoginArgs:   []string{"auth", "login"},
		OmarchyPin:  "OMARCHY_AGENT_CLAUDE_HOME",
		identity:    claudeIdentity,
		setup:       claudeSetup,
	},
	"codex": {
		Name:        "codex",
		Bin:         "codex",
		HomeEnv:     "CODEX_HOME",
		DefaultHome: "~/.codex",
		SharedDirs:  []string{"sessions", "archived_sessions", "prompts", "skills", "rules", "plugins", "memories"},
		SharedFiles: []string{"config.toml", "AGENTS.md", "history.jsonl", "hooks.json"},
		LoginArgs:   []string{"login"},
		OmarchyPin:  "OMARCHY_AGENT_CODEX_HOME",
		identity:    codexIdentity,
	},
}

// Providers returns built-in providers merged with ones defined in config.
func Providers(cfg *Config) map[string]*Provider {
	out := map[string]*Provider{}
	for k, v := range builtin {
		cp := *v
		out[k] = &cp
	}
	if cfg == nil {
		return out
	}
	for name, d := range cfg.Providers {
		p := out[name]
		if p == nil {
			p = &Provider{Name: name, Bin: name}
			out[name] = p
		}
		if d.Bin != "" {
			p.Bin = d.Bin
		}
		if d.HomeEnv != "" {
			p.HomeEnv = d.HomeEnv
		}
		if d.DefaultHome != "" {
			p.DefaultHome = d.DefaultHome
		}
		if d.Login != nil {
			p.LoginArgs = d.Login
		}
		if d.SharedDirs != nil {
			p.SharedDirs = d.SharedDirs
		}
		if d.SharedFiles != nil {
			p.SharedFiles = d.SharedFiles
		}
		if p.DefaultHome == "" {
			p.DefaultHome = "~/." + name
		}
	}
	return out
}

// ProviderNames lists provider names sorted, for stable output.
func ProviderNames(ps map[string]*Provider) []string {
	var n []string
	for k := range ps {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// ProviderByBin finds the provider a shim stands in for.
func ProviderByBin(ps map[string]*Provider, bin string) *Provider {
	for _, p := range ps {
		if p.Bin == bin {
			return p
		}
	}
	return nil
}

// PrepareHome creates a new account home whose login is its own and whose
// everything-else links to the provider's default home.
func (p *Provider) PrepareHome(home string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	if err := p.LinkShared(home, false); err != nil {
		return err
	}
	if p.setup != nil {
		return p.setup(home)
	}
	return nil
}

// LinkShared links each shared entry of home to the default home. With
// repair, an entry that is a real file or dir (a CLI replaced the link) is
// left alone and reported; it never deletes data.
func (p *Provider) LinkShared(home string, repair bool) error {
	def := p.Default()
	if CanonPath(home) == def {
		return nil
	}
	var problems []string
	link := func(name string, dir bool) error {
		target := filepath.Join(def, name)
		at := filepath.Join(home, name)
		if dir {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
		}
		fi, err := os.Lstat(at)
		if err == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				if cur, _ := os.Readlink(at); cur == target {
					return nil
				}
				if !repair {
					return nil
				}
				os.Remove(at)
			} else {
				problems = append(problems, fmt.Sprintf("%s is a real %s, not a link to %s", at, map[bool]string{true: "dir", false: "file"}[fi.IsDir()], ShortPath(target)))
				return nil
			}
		}
		// A missing shared file is linked anyway, so whichever account writes it
		// first writes it in the default home.
		return os.Symlink(target, at)
	}
	for _, d := range p.SharedDirs {
		if err := link(d, true); err != nil {
			return err
		}
	}
	for _, f := range p.SharedFiles {
		if err := link(f, false); err != nil {
			return err
		}
	}
	if len(problems) > 0 && repair {
		return fmt.Errorf("unlinked shared entries (merge by hand, then rerun):\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}

// SharedProblems lists shared entries that are no longer links, which means
// that account has forked its own copy of a shared file.
func (p *Provider) SharedProblems(home string) []string {
	def := p.Default()
	if CanonPath(home) == def {
		return nil
	}
	var out []string
	for _, n := range append(append([]string{}, p.SharedDirs...), p.SharedFiles...) {
		at := filepath.Join(home, n)
		fi, err := os.Lstat(at)
		if err != nil {
			out = append(out, at+" missing")
			continue
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			out = append(out, at+" is no longer a link (forked copy)")
		}
	}
	return out
}

// ---------------------------------------------------------------- claude

// Claude keeps its account file beside the config dir for the default home
// (~/.claude.json) and inside it for any other.
func claudeAccountFile(home string, isDefault bool) string {
	if isDefault {
		return filepath.Join(Home(), ".claude.json")
	}
	return filepath.Join(home, ".claude.json")
}

func claudeIdentity(home string, isDefault bool) Identity {
	var acc struct {
		OAuth struct {
			UUID  string `json:"accountUuid"`
			Email string `json:"emailAddress"`
			Org   string `json:"organizationName"`
		} `json:"oauthAccount"`
		PrimaryKey string `json:"primaryApiKey"`
	}
	readJSON(claudeAccountFile(home, isDefault), &acc)
	id := Identity{Email: acc.OAuth.Email, Org: acc.OAuth.Org}
	if acc.OAuth.UUID != "" {
		id.LoggedIn, id.Method = true, "oauth"
	} else if acc.PrimaryKey != "" {
		id.LoggedIn, id.Method = true, "api-key"
	}
	// The credentials file exists on Linux; on macOS the login is in the Keychain.
	var cred struct {
		O struct {
			Refresh string `json:"refreshToken"`
			Expires int64  `json:"expiresAt"`
			Sub     string `json:"subscriptionType"`
			Tier    string `json:"rateLimitTier"`
		} `json:"claudeAiOauth"`
	}
	readJSON(filepath.Join(home, ".credentials.json"), &cred)
	if cred.O.Refresh != "" {
		id.LoggedIn, id.Method = true, "oauth"
		id.Expires = cred.O.Expires
		id.Plan = claudePlan(cred.O.Tier, cred.O.Sub)
	}
	return id
}

func claudePlan(tier, sub string) string {
	if i := strings.Index(strings.ToLower(tier), "max_"); i >= 0 {
		rest := tier[i+4:]
		if j := strings.IndexAny(rest, "_ "); j > 0 {
			rest = rest[:j]
		}
		return "Max " + rest
	}
	if sub == "" {
		return ""
	}
	return strings.ToUpper(sub[:1]) + sub[1:]
}

// Keys carried from ~/.claude.json into a new account's, so a second login
// keeps MCP servers, folder trust and onboarding choices.
var claudeCarried = []string{"mcpServers", "projects", "theme", "hasCompletedOnboarding", "lastOnboardingVersion", "editorMode", "autoUpdates", "installMethod"}

func claudeSetup(home string) error {
	dst := filepath.Join(home, ".claude.json")
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	var src map[string]json.RawMessage
	readJSON(filepath.Join(Home(), ".claude.json"), &src)
	out := map[string]json.RawMessage{}
	for _, k := range claudeCarried {
		if v, ok := src[k]; ok {
			out[k] = v
		}
	}
	return writeJSON(dst, out)
}

// ---------------------------------------------------------------- codex

func codexIdentity(home string, _ bool) Identity {
	var auth struct {
		Mode   string `json:"auth_mode"`
		APIKey string `json:"OPENAI_API_KEY"`
		Tokens struct {
			ID      string `json:"id_token"`
			Refresh string `json:"refresh_token"`
		} `json:"tokens"`
	}
	readJSON(filepath.Join(home, "auth.json"), &auth)
	id := Identity{}
	if auth.Tokens.Refresh != "" {
		id.LoggedIn, id.Method = true, "oauth"
		c := jwtClaims(auth.Tokens.ID)
		id.Email, _ = c["email"].(string)
		if a, ok := c["https://api.openai.com/auth"].(map[string]any); ok {
			if plan, ok := a["chatgpt_plan_type"].(string); ok && plan != "" {
				id.Plan = strings.ToUpper(plan[:1]) + plan[1:]
			}
		}
		if exp, ok := c["exp"].(float64); ok {
			id.Expires = int64(exp) * 1000
		}
	} else if auth.APIKey != "" {
		id.LoggedIn, id.Method = true, "api-key"
	}
	return id
}

func jwtClaims(tok string) map[string]any {
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	return m
}

func dirHasFiles(d string) bool {
	e, err := os.ReadDir(d)
	return err == nil && len(e) > 0
}

func nowMillis() int64 { return time.Now().UnixMilli() }
