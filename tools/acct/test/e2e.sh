#!/usr/bin/env bash
# End-to-end test of the acct binary in a throwaway HOME with fake CLIs.
# Never touches real logins. Usage: test/e2e.sh [path/to/acct]
set -euo pipefail

ACCT_BIN=$(realpath "${1:-bin/acct}")
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
export HOME=$T/home XDG_CONFIG_HOME=$T/home/.config XDG_DATA_HOME=$T/home/.local/share
unset ACCT ACCT_CLAUDE ACCT_CLAUDE_ACCOUNT ACCT_CODEX_ACCOUNT CLAUDE_CONFIG_DIR CODEX_HOME ACCT_DATA_DIR ACCT_CONFIG_DIR OMARCHY_AGENT_CLAUDE_HOME
mkdir -p "$HOME/.claude" "$HOME/.codex" "$T/bin" "$T/omarchy/agent-accounts/bin"

pass=0
fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { pass=$((pass + 1)); echo "ok  $*"; }
expect() { # expect <desc> <haystack> <needle>
  [[ $2 == *"$3"* ]] || fail "$1: expected '$3' in: $2"
  ok "$1"
}

# Fake CLIs report who they run as. With FAKE_SLEEP they stay alive (load).
for cli in claude codex; do
  cat >"$T/bin/$cli" <<EOF
#!/usr/bin/env bash
up=\$(echo $cli | tr a-z A-Z)
acc=ACCT_\${up}_ACCOUNT
case $cli in claude) home=\${CLAUDE_CONFIG_DIR:-default} ;; codex) home=\${CODEX_HOME:-default} ;; esac
echo "$cli account=\${!acc:-none} home=\$home args=\$*"
if [[ -n \${FAKE_NESTED:-} ]]; then unset FAKE_NESTED; cd "\$FAKE_NESTED_DIR" && claude nested && codex nested; fi
sleep "\${FAKE_SLEEP:-0}"
EOF
  chmod +x "$T/bin/$cli"
done
# A stand-in for Omarchy's dispatcher: like the real one, it runs the next
# claude on PATH past its own dir (acct's shim, once installed).
cat >"$T/omarchy/agent-accounts/bin/claude" <<'EOF'
#!/usr/bin/env bash
own=$(dirname "$0")
next=$(type -aP claude | grep -vF "$own/" | head -1)
OMARCHY_SEEN=1 exec "$next" "$@"
EOF
chmod +x "$T/omarchy/agent-accounts/bin/claude"

mkdir -p "$T/acctbin" && cp "$ACCT_BIN" "$T/acctbin/acct"
SHIMS=$XDG_DATA_HOME/acct/shims
export PATH="$T/omarchy/agent-accounts/bin:$T/acctbin:$T/bin:/usr/bin:/bin"

acct init >/dev/null
eval "$(acct shell-init)"
[[ ${PATH%%:*} == "$SHIMS" ]] || fail "shell-init should put shims first: $PATH"
eval "$(acct shell-init)" # idempotent
[[ $(tr : '\n' <<<"$PATH" | grep -c "^$SHIMS\$") == 1 ]] || fail "shims added twice"
ok "shell-init puts shims first, once"

out=$(cd "$HOME" && claude hi)
expect "main by default, past Omarchy's dispatcher" "$out" "claude account=main home=default args=hi"

acct add claude work --no-login >/dev/null
acct add claude client --no-login >/dev/null
acct add claude spare --no-login >/dev/null
acct add codex work --no-login >/dev/null
[[ -L $XDG_DATA_HOME/acct/homes/claude/work/projects ]] || fail "projects not linked"
ok "added accounts share history"

mkdir -p "$HOME/proj/sub" "$HOME/sample-app/.claude/worktrees" "$HOME/other"
cat >"$XDG_CONFIG_HOME/acct/config.toml" <<'EOF'
[pools.team]
claude = ["work", "client"]

[[rule]]
path = "~/proj/**"
claude = "work"
codex = "work"

[[rule]]
path = "~/sample-app/**"
claude = "pool:team"
EOF

out=$(cd "$HOME/proj/sub" && claude x)
expect "rule picks the account in a subfolder" "$out" "account=work home=$XDG_DATA_HOME/acct/homes/claude/work"
out=$(cd "$HOME/proj/sub" && codex x)
expect "rules are per provider" "$out" "codex account=work home=$XDG_DATA_HOME/acct/homes/codex/work"
out=$(cd "$HOME/proj" && ACCT=client claude x)
expect "ACCT overrides the folder" "$out" "account=client"
out=$(cd "$HOME/proj" && ACCT=client codex x)
expect "ACCT for an id codex lacks falls through" "$out" "codex account=work"
out=$(cd "$HOME/proj" && ACCT_DISABLE=1 claude x)
expect "ACCT_DISABLE bypasses" "$out" "account=none home=default"

(cd "$HOME/other" && acct bind claude=spare >/dev/null)
out=$(cd "$HOME/other" && claude x)
expect "bind pins a folder" "$out" "account=spare"
printf 'claude = "client"\n' >"$HOME/proj/sub/.acct"
out=$(cd "$HOME/proj/sub" && claude x)
expect ".acct beats rules" "$out" "account=client"
rm "$HOME/proj/sub/.acct"

out=$(cd "$HOME/proj" && FAKE_NESTED=1 FAKE_NESTED_DIR=$HOME/other claude x)
expect "nested claude stays on its parent's account" "$out" "claude account=work home=$XDG_DATA_HOME/acct/homes/claude/work args=nested"
expect "nested codex resolves by its own folder" "$out" "codex account=main home=default args=nested"

out=$(acct which claude --cwd "$HOME/proj" --json)
expect "which explains the source" "$out" '"source": "rule"'
out=$(acct env claude --cwd "$HOME/proj")
expect "env prints exports" "$out" "export CLAUDE_CONFIG_DIR="
out=$(acct env claude --cwd "$HOME")
expect "env unsets the home for main" "$out" "unset CLAUDE_CONFIG_DIR"

# Parallel pool launches spread across the pool (each holds its account while alive).
cd "$HOME/sample-app"
for i in 1 2 3 4; do FAKE_SLEEP=3 claude "job$i" >"$T/par$i" & done
sleep 1
for i in 1 2 3 4; do cat "$T/par$i"; done | grep -o 'account=[a-z]*' | sort | uniq -c >"$T/spread"
grep -q '2 account=client' "$T/spread" && grep -q '2 account=work' "$T/spread" || fail "pool spread: $(cat "$T/spread")"
ok "4 parallel launches in a pool split 2/2"
out=$(acct leases)
expect "running sessions are listed" "$out" "sample-app"
wait

# herdr terminals are recorded, and status --json has what a UI needs.
(cd "$HOME/proj" && HC_TERMINAL_ID=t42 FAKE_SLEEP=2 claude ui) >/dev/null &
sleep 0.7
out=$(acct status --json --cwd "$HOME/proj")
expect "status shows the herdr terminal" "$out" '"terminal": "t42"'
expect "status explains here" "$out" '"source": "rule"'
expect "status lists pools" "$out" '"team"'
wait

# Orchestrator flow: lease a worktree before it exists, then a plain launch adopts it.
WT=$HOME/sample-app/.claude/worktrees/TASK-1
out=$(acct lease --provider claude --pool team --job TASK-1 --dir "$WT" --json)
leased=$(sed -n 's/.*"account": "\([a-z]*\)".*/\1/p' <<<"$out" | head -1)
[[ -n $leased ]] || fail "lease json: $out"
ok "lease reserves $leased for TASK-1"
out=$(acct lease --provider claude --pool team --job TASK-2 --dir "$HOME/sample-app/.claude/worktrees/TASK-2" --json)
other=$(sed -n 's/.*"account": "\([a-z]*\)".*/\1/p' <<<"$out" | head -1)
[[ $other != "$leased" ]] || fail "second waiting lease got the same account $other"
ok "a waiting lease counts, so the next job gets $other"
mkdir -p "$WT/src"
out=$(cd "$WT/src" && FAKE_SLEEP=2 claude work &
  sleep 1
  acct leases --json)
expect "the launch adopts the lease" "$out" '"job": "TASK-1"'
out=$(cd "$WT/src" && claude again)
expect "the worktree keeps its account" "$out" "account=$leased"
wait
acct release TASK-1 >/dev/null
acct release TASK-2 >/dev/null
out=$(acct pins)
[[ $out != *DOTTS* ]] || fail "release left pins: $out"
ok "release removes job pins"

# exec: one-step lease + launch, with the job recorded.
out=$(cd "$HOME/sample-app" && acct exec --pool team --job TASK-3 -- claude -w TASK-3)
expect "exec leases from a pool" "$out" "args=-w TASK-3"
grep -q '"job":"TASK-3"' "$XDG_DATA_HOME/acct/ledger.jsonl" || fail "ledger lacks job"
ok "ledger records the job"

# Omarchy's prompt hook puts its dispatcher back in front; launches still go through acct.
out=$(cd "$HOME/proj" && PATH="$T/omarchy/agent-accounts/bin:$PATH" claude x)
expect "Omarchy's dispatcher in front hands off to acct" "$out" "account=work"
out=$(cd "$HOME/proj" && PATH="$T/omarchy/agent-accounts/bin:$PATH" acct doctor)
expect "doctor accepts the dispatcher in front" "$out" "shims come before the real CLIs on PATH"
out=$(acct doctor)
expect "doctor sees the shims ahead of the CLIs" "$out" "shims come before the real CLIs on PATH"
out=$(acct exec --account nope -- claude 2>&1 || true)
expect "unknown account is an error" "$out" 'claude account "nope"'

echo "all $pass checks passed"
