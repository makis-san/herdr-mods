# acct

Run Claude Code, Codex and other agent CLIs as the right account for the
folder they start in, split parallel jobs across accounts, and see token use
and plan limits per account.

Each account uses a separate home directory. The provider CLI handles login and token refresh.

## Install

```sh
make install            # builds to ~/.local/bin/acct
acct init               # sample config + shims for claude and codex
```

Then add this line to `~/.bashrc`, after anything that sets PATH. On Omarchy,
put it right after the `env-bootstrap` line at the top, so it also applies
before the interactive-only part:

```sh
eval "$(acct shell-init)"
```

`acct doctor` checks the setup. To undo, run `acct shims remove` and delete
that line; plain `claude` then runs unchanged.

## See and drive it

**`acct tui`** opens a full-screen dashboard. The line under the tabs shows
what `claude` and `codex` run as in the current folder, and why.

| View | Shows | Keys |
|---|---|---|
| 1 Accounts | A card per account: who is signed in, plan, 5-hour and weekly limit gauges with reset times, running sessions, tokens over 7 days, pools. Below: pools with each member's headroom, and pinned folders. | arrows select, `enter` starts the CLI here as that account, `p` pins the folder to it, `u` unpins, `l` logs in |
| 2 Sessions | Running sessions (account, job, pool, folder, herdr terminal) and reservations waiting for their agent | `x` releases the selected job |
| 3 Usage | Totals, a tokens-per-day chart and a breakdown | `g` groups by account, model, folder, job or day; `t` picks 1d, 7d, 30d or 90d |

Everywhere: `a` adds an account, `L` fetches plan limits, `c` looks at another
folder, `r` refreshes, `?` shows help. Colors come from the terminal's palette,
so it follows your theme.

**herdr-app panel**: `make install-herdr`, then open the command palette and
pick **Accounts**. It shows the same information for the focused terminal's
folder and maps every herdr agent to its account. From the panel you can:

- Start an agent in a new tab on a chosen account.
- Pin the folder to an account.
- Log in, or add an account.
- Start a **job**: a git worktree at `<repo>/.claude/worktrees/<job>`, its own
  space, and the agent started on an account or pool, with an optional first
  prompt.

Agents started from the panel run through `acct exec`, so they get the chosen
account even before the shims are on your PATH.

## Accounts

```sh
acct list                          # who each account is signed in as, limits, running
acct add claude work               # own home, signs in; history/skills/settings shared
acct add claude old --home DIR     # adopt an existing home as-is (nothing moved)
acct login claude work             # sign in again
acct remove claude work            # forget it (its home stays on disk)
```

Every provider has an implicit account `main`: its normal home (`~/.claude`,
`~/.codex`), left where it is.

An added account's home holds only its own login. `projects/`, `skills/`,
`settings.json`, `CLAUDE.md`, history and the rest are links back to `main`'s,
so `/resume`, skills and settings are one set across accounts. `acct doctor`
warns if a CLI replaced one of those links with its own copy.

## Which account a launch gets

First match wins:

| | Source | Example |
|---|---|---|
| 1 | flag | `acct exec --account work -- claude` |
| 2 | env | `ACCT_CLAUDE=work claude`, `ACCT=work claude` |
| 3 | inherited | a `claude -p` started inside a session stays on that session's account |
| 4 | external | `CLAUDE_CONFIG_DIR` already set by something else is respected |
| 5 | pin | `acct bind ~/client claude=client`, or a job lease |
| 6 | `.acct` | `claude = "work"` in a file in the folder or above |
| 7 | rule | `[[rule]] path = "~/sample-app/**"` in config |
| 8 | default | `[default] claude = "work"` |
| 9 | main | |

`acct which` shows the answer and the reason. `ACCT_VERBOSE=1 claude` prints
it on launch, and `ACCT_DISABLE=1 claude` bypasses acct.

Config is in `~/.config/acct/config.toml`:

```toml
[pools.team]
claude = ["team-1", "team-2"]
codex  = ["main"]

[[rule]]
path   = "~/sample-app/**"
claude = "pool:team"
codex  = "main"

[[rule]]
path   = "~/personal/**"
claude = "main"
```

## Parallel jobs and pools

A value `pool:NAME` picks, at launch, the pool's account with the most quota
left after what's already running on it. A running job counts as 15 points of
headroom, and an account at its limit is skipped. Picks happen under a lock,
so parallel launches spread out instead of piling onto one account.

Only separate processes can use different accounts. Subagents inside one
`claude` process share that process's account, so an orchestrator has to start
one process per job.

**Claude Code worktrees** (`claude -w`):

```sh
acct exec --pool team --job TASK-380 \
  --pin ~/sample-app/.claude/worktrees/TASK-380 -- claude -w TASK-380
```

**herdr**: `contrib/acct-herdr-job` leases an account, creates the herdr
worktree workspace at the leased path and starts the agent there:

```sh
acct-herdr-job TASK-380 --pool team --prompt "Review the example changes"
# {"job":"TASK-380","account":"team-2","worktree":"…","pane":"w4:p1","agent":"task-380"}
```

**Anything else**: lease first, then start plain `claude` in the folder by any
means. The first launch there adopts the lease.

```sh
acct lease --provider claude --pool team --job J1 --dir /path/to/worktree --json
acct leases                        # leases and every session running through acct
acct release J1                    # end the lease and unpin the folder
```

A lease ends by itself when its process exits. A reservation nobody adopts
expires after `--ttl` (default 15m).

## Usage and limits

```sh
acct usage                         # tokens per account, last 7 days
acct usage --by job --since 30d    # also: folder, day, model, session, provider
acct usage --json
acct limits                        # 5-hour / weekly use per account
```

**Token history** comes from the CLIs' own session logs. The first run reads
the available logs. Later runs read new entries. Logs
are shared between accounts, so acct attributes each message in this order:

1. The Claude session id the statusline tap saw.
2. The acct launch in the same folder.
3. The only account, if the provider has just one.
4. Otherwise `unattributed`.

**Limits** come from where the CLIs already report them, so acct makes no
extra calls to rate-limited endpoints:

- **Codex** writes `rate_limits` into its session logs.
- **Claude** gives every statusline render its session's `rate_limits`. To
  record them per account, wrap your statusline in `~/.claude/settings.json`:

  ```json
  "statusLine": { "type": "command", "command": "acct statusline -- bash ~/.claude/statusline.sh" }
  ```

- `acct limits --refresh` (or `[usage] fetch_claude_limits = true`) also asks
  Anthropic's OAuth usage endpoint about idle Claude accounts. It reads the
  access token from the account's own file and never refreshes it, and it
  backs off on HTTP 429.

Pool picks use these limits.

## For harnesses

Every command has `--json`. The building blocks:

| Command | What it does |
|---|---|
| `acct status --json [--cwd DIR] [--usage]` | Everything a UI needs in one call: here, accounts, limits, sessions (with herdr terminal ids), leases, pools. |
| `acct env [provider] --cwd DIR [--json]` | The env to set and unset for a launch. Changes nothing. |
| `acct exec … -- <cli>` | Resolves, leases (with `--job`), logs and execs. The pid stays the agent's. |
| `acct lease` / `acct release` / `acct leases --json` | Job control. |
| `acct usage --json` / `acct limits --json` / `acct list --json` | Reporting. |

## Other providers

Any CLI that keeps its login in a folder named by an env var:

```toml
[providers.gemini]
home_env     = "GEMINI_CLI_HOME"
default_home = "~/.gemini"
login        = []
shared_dirs  = ["history"]
```

Rerun `acct shims install` after adding one.

## Status

| Area | Status |
|---|---|
| Linux, Claude and Codex | Works and is tested (`make test`: unit tests plus an end-to-end run with fake CLIs). |
| macOS | Builds. Claude keeps its logins in the Keychain there, and per-home Keychain entries haven't been verified yet. The endpoint fallback is Linux-only; the statusline tap works on both. |
| OpenCode | Not an adapter yet. Its logins live in its data dir together with its sessions DB, which needs its own handling. |
| herdr-app panel | Works. Agents started outside acct show as "not via acct", because their account can't be known. |

## Files

| Path | Contents |
|---|---|
| `~/.config/acct/config.toml` | Rules, pools, providers. Written by hand. |
| `~/.local/share/acct/` (macOS: `~/Library/Application Support/acct/`) | `state.json` (accounts, pins, leases), `ledger.jsonl` (every launch), `homes/<provider>/<id>/`, `shims/`, `usage/` |
