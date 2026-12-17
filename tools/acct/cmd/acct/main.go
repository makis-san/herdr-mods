// Command acct runs Claude Code, Codex and other agent CLIs as the right
// account for the folder they start in, and reports their usage.
//
// Invoked as `acct` it is the management CLI. Invoked through a shim symlink
// named after a provider's executable (claude, codex, ...) it resolves the
// account and execs the real CLI.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"example.org/herdr/acct/internal/acct"
	"example.org/herdr/acct/internal/usage"
)

var version = "0.1.0-dev"

func main() {
	usage.Install()
	name := filepath.Base(os.Args[0])
	if name != "acct" {
		if cfg, err := acct.LoadConfig(); err == nil {
			if p := acct.ProviderByBin(acct.Providers(cfg), name); p != nil {
				shim(p, os.Args[1:])
				return
			}
		} else if p := acct.ProviderByBin(acct.Providers(nil), name); p != nil {
			die(fmt.Errorf("%v\n(run with ACCT_DISABLE=1 to bypass acct)", err))
		}
	}
	if err := run(os.Args[1:]); err != nil {
		var ue usageError
		if errors.As(err, &ue) {
			fmt.Fprintln(os.Stderr, "acct:", err)
			os.Exit(2)
		}
		die(err)
	}
}

func die(err error) {
	fmt.Fprintln(os.Stderr, "acct:", err)
	os.Exit(1)
}

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(f string, a ...any) error { return usageError{fmt.Sprintf(f, a...)} }

// shim runs the real CLI as the resolved account. It prints nothing on
// success: `claude -p` output must stay clean.
func shim(p *acct.Provider, args []string) {
	if os.Getenv("ACCT_DISABLE") == "1" {
		bin, err := acct.FindReal(p.Bin)
		if err != nil {
			die(err)
		}
		die(execPlain(bin, append([]string{p.Bin}, args...)))
	}
	cwd, _ := os.Getwd()
	d, err := acct.Prepare(acct.Request{Provider: p, Dir: cwd, Getenv: acct.OSGetenv})
	if err != nil {
		die(fmt.Errorf("%v\n(run with ACCT_DISABLE=1 to bypass acct)", err))
	}
	if os.Getenv("ACCT_VERBOSE") == "1" {
		fmt.Fprintf(os.Stderr, "acct: %s as %s (%s)\n", p.Name, d.ID, describe(d))
	}
	die(acct.Exec(p, d, args))
}

const help = `acct — run agent CLIs as the right account per folder

Overview
  acct tui                                 interactive view: accounts, limits, sessions, usage
  acct status [--cwd DIR] [--json] [--usage]   everything a UI needs, in one call

Accounts
  acct list [--json]                       accounts and who they're signed in as
  acct add <provider> <id> [--home DIR] [--label L] [--no-login]
                                           add an account (own home, shared history)
  acct login <provider> <id>               sign an account in again
  acct remove <provider> <id>              forget an account (its home is kept)

Which account
  acct which [provider] [--cwd DIR] [--json]          what a launch here would get, and why
  acct env [provider] [--cwd DIR] [--account X] [--shell bash|fish|json]
                                           env vars to set (for any harness)
  acct exec [--account X | --pool P] [--job J] [--pin DIR] [--cwd DIR] -- <cli> [args]
                                           run a CLI as the resolved account
  acct bind [DIR] <provider>=<account|pool:P> ...      pin a folder
  acct unbind [DIR] [provider]
  acct pins [--json]

Jobs and pools
  acct lease --provider P (--pool X | --account Y) --job J [--dir DIR] [--ttl 15m] [--json]
                                           reserve an account for a job's folder
  acct release <job> [--keep-pin]
  acct leases [--json]                     leases and running sessions per account
  acct gc                                  drop leases of exited jobs

Usage
  acct usage [--json] [--by account|folder|day|model] [--since 7d] [--provider P]
  acct limits [--json] [--refresh]         plan limits per account
  acct statusline -- <your statusline command>   Claude statusLine tap (records limits)

Setup
  acct init                                config, shims, shell line
  acct shims [install|remove]
  acct shell-init [bash|zsh|fish]          eval "$(acct shell-init)" in your shell rc
  acct doctor                              check shims, PATH, links and logins
  acct version

Bypass acct for one launch with ACCT_DISABLE=1; see its choice with ACCT_VERBOSE=1.
`

func run(args []string) error {
	if len(args) == 0 {
		return cmdStatus()
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help":
		fmt.Print(help)
		return nil
	case "version", "--version":
		fmt.Println("acct", version)
		return nil
	case "status":
		return cmdStatusJSON(rest)
	case "tui", "ui":
		return cmdTUI(rest)
	case "list", "ls":
		return cmdList(rest)
	case "add":
		return cmdAdd(rest)
	case "login":
		return cmdLogin(rest)
	case "remove", "rm":
		return cmdRemove(rest)
	case "which":
		return cmdWhich(rest)
	case "env":
		return cmdEnv(rest)
	case "exec":
		return cmdExec(rest)
	case "bind":
		return cmdBind(rest)
	case "unbind":
		return cmdUnbind(rest)
	case "pins":
		return cmdPins(rest)
	case "lease":
		return cmdLease(rest)
	case "release":
		return cmdRelease(rest)
	case "leases", "jobs":
		return cmdLeases(rest)
	case "gc":
		return cmdGC(rest)
	case "usage":
		return cmdUsage(rest)
	case "limits":
		return cmdLimits(rest)
	case "statusline":
		return cmdStatusline(rest)
	case "init":
		return cmdInit(rest)
	case "shims":
		return cmdShims(rest)
	case "shell-init":
		return cmdShellInit(rest)
	case "doctor":
		return cmdDoctor(rest)
	}
	return usagef("unknown command %q (see `acct help`)", cmd)
}

// parse parses flags that may sit anywhere among the positional args; a
// literal "--" ends flag parsing and everything after it is returned as tail.
func parse(fs *flag.FlagSet, args []string) (pos, tail []string, err error) {
	fs.SetOutput(io.Discard)
	for i, a := range args {
		if a == "--" {
			tail = args[i+1:]
			args = args[:i]
			break
		}
	}
	for {
		if err := fs.Parse(args); err != nil {
			return nil, nil, usagef("%s: %v", fs.Name(), err)
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, tail, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func loadAll() (*acct.Config, map[string]*acct.Provider, *acct.State, error) {
	cfg, err := acct.LoadConfig()
	if err != nil {
		return nil, nil, nil, err
	}
	st, err := acct.LoadState()
	if err != nil {
		return nil, nil, nil, err
	}
	return cfg, acct.Providers(cfg), st, nil
}

func provider(ps map[string]*acct.Provider, name string) (*acct.Provider, error) {
	if p := ps[name]; p != nil {
		return p, nil
	}
	return nil, usagef("unknown provider %q (known: %s)", name, strings.Join(acct.ProviderNames(ps), ", "))
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func table() *tabwriter.Writer { return tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0) }

func describe(d acct.Decision) string {
	s := d.Source
	if d.Detail != "" {
		s += " " + d.Detail
	}
	if d.Pool != "" {
		s += ", pool " + d.Pool
		if d.PickReason != "" {
			s += ": " + d.PickReason
		}
	}
	if d.Job != "" {
		s += ", job " + d.Job
	}
	return s
}

func sortedKeys[V any](m map[string]V) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}
