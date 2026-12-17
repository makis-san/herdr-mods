package acct

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// Account is one login of one provider. Home "" means the provider's default
// home (~/.claude, ~/.codex), which is the implicit account "main".
type Account struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
	Home     string `json:"home,omitempty"`
	Label    string `json:"label,omitempty"`
	Added    string `json:"added,omitempty"`
}

// HomeDir is where this account's login lives.
func (a Account) HomeDir(p *Provider) string {
	if a.Home == "" {
		return p.Default()
	}
	return a.Home
}

// IsDefault means the account uses the provider's default home, so launches
// must leave the home env var unset (Claude only reads ~/.claude.json then).
func (a Account) IsDefault(p *Provider) bool {
	return a.Home == "" || CanonPath(a.Home) == p.Default()
}

// Pin sticks a folder (and everything under it) to an account.
type Pin struct {
	Path     string `json:"path"`
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Job      string `json:"job,omitempty"`
	Created  string `json:"created"`
}

// Lease is a job's claim on an account from a pool. A lease with PID 0 is a
// reservation waiting for its agent to start in Dir; the first launch there
// adopts it. Leases end when their process exits or they are released.
type Lease struct {
	Job      string `json:"job"`
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Pool     string `json:"pool,omitempty"`
	Dir      string `json:"dir,omitempty"`
	PID      int    `json:"pid,omitempty"`
	Created  string `json:"created"`
	Expires  string `json:"expires,omitempty"` // only while unadopted
}

type State struct {
	Accounts []Account `json:"accounts"`
	Pins     []Pin     `json:"pins"`
	Leases   []Lease   `json:"leases"`
}

func statePath() string { return stateFile("state.json") }

func LoadState() (*State, error) {
	s := &State{}
	if err := readJSON(statePath(), s); err != nil {
		return nil, fmt.Errorf("%s: %w", statePath(), err)
	}
	return s, nil
}

func (s *State) Save() error { return writeJSON(statePath(), s) }

// Mutate runs fn on the state under the global lock and saves it.
func Mutate(fn func(*State) error) error {
	l, err := AcquireLock()
	if err != nil {
		return err
	}
	defer l.Release()
	s, err := LoadState()
	if err != nil {
		return err
	}
	if err := fn(s); err != nil {
		return err
	}
	return s.Save()
}

// Account finds a registered account. "main" always exists for every
// provider: it's the default home.
func (s *State) Account(provider, id string) (Account, bool) {
	for _, a := range s.Accounts {
		if a.Provider == provider && a.ID == id {
			return a, true
		}
	}
	if id == "main" {
		return Account{Provider: provider, ID: "main"}, true
	}
	return Account{}, false
}

// AccountsOf lists a provider's accounts, main first.
func (s *State) AccountsOf(provider string) []Account {
	out := []Account{}
	hasMain := false
	for _, a := range s.Accounts {
		if a.Provider == provider {
			out = append(out, a)
			hasMain = hasMain || a.ID == "main"
		}
	}
	if !hasMain {
		out = append(out, Account{Provider: provider, ID: "main"})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].ID == "main") != (out[j].ID == "main") {
			return out[i].ID == "main"
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// AccountByHome finds the account whose home is dir (for an externally set
// CLAUDE_CONFIG_DIR).
func (s *State) AccountByHome(p *Provider, dir string) (Account, bool) {
	dir = CanonPath(dir)
	for _, a := range s.AccountsOf(p.Name) {
		if CanonPath(a.HomeDir(p)) == dir {
			return a, true
		}
	}
	return Account{}, false
}

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

func ValidID(id string) error {
	if !idRe.MatchString(id) {
		return fmt.Errorf("account id %q: use lowercase letters, digits, '.', '_' or '-' (max 40)", id)
	}
	if id == "pool" || id == "auto" {
		return fmt.Errorf("account id %q is reserved", id)
	}
	return nil
}

// NewHome is where an added account's login lives.
func NewHome(provider, id string) string { return filepath.Join(HomesDir(), provider, id) }

// PinFor returns the most specific pin covering dir.
func (s *State) PinFor(provider, dir string) (Pin, bool) {
	var best Pin
	found := false
	for _, p := range s.Pins {
		if p.Provider == provider && Under(dir, p.Path) && (!found || len(p.Path) > len(best.Path)) {
			best, found = p, true
		}
	}
	return best, found
}

// SetPin replaces any pin for the same path and provider.
func (s *State) SetPin(p Pin) {
	s.RemovePins(func(o Pin) bool { return o.Path == p.Path && o.Provider == p.Provider })
	s.Pins = append(s.Pins, p)
}

func (s *State) RemovePins(match func(Pin) bool) int {
	kept, n := s.Pins[:0], 0
	for _, p := range s.Pins {
		if match(p) {
			n++
			continue
		}
		kept = append(kept, p)
	}
	s.Pins = kept
	return n
}

func (s *State) RemoveLeases(match func(Lease) bool) []Lease {
	kept := s.Leases[:0]
	var gone []Lease
	for _, l := range s.Leases {
		if match(l) {
			gone = append(gone, l)
			continue
		}
		kept = append(kept, l)
	}
	s.Leases = kept
	return gone
}

// GC drops leases whose process is gone or whose reservation expired, and
// pins of job folders that no longer exist (a removed worktree).
func (s *State) GC() (leases []Lease, pins int) {
	now := time.Now()
	leases = s.RemoveLeases(func(l Lease) bool {
		if l.PID > 0 {
			return !processAlive(l.PID)
		}
		exp, err := time.Parse(time.RFC3339, l.Expires)
		return err == nil && now.After(exp)
	})
	pins = s.RemovePins(func(p Pin) bool {
		if p.Job == "" {
			return false
		}
		_, err := os.Stat(p.Path)
		return os.IsNotExist(err) && !s.hasLease(p.Job)
	})
	return
}

func (s *State) hasLease(job string) bool {
	for _, l := range s.Leases {
		if l.Job == job {
			return true
		}
	}
	return false
}

func nowRFC() string { return time.Now().UTC().Format(time.RFC3339) }
