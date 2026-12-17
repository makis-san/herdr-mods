# dev

A local project registry and development server manager for Linux. Run `dev` to list projects. Bash completes commands and project names with Tab.

## Start here

```bash
dev clone <git-url>                  # Defaults to ~/Projects/<repo>
dev clone <git-url> ~/Work/app -b main --name app
dev init ~/Projects/scratch          # Create and track an empty folder
dev add ~/Work/existing              # Track without starting
dev start ~/Work/existing            # Also accepts an unregistered folder
dev list
dev logs existing -f                 # Ctrl-C stops following logs
dev restart existing
dev stop existing
cd "$(dev path existing)"
```

Replace `<git-url>` with a URL or local repository. Set `DEV_ROOT` to choose a different default clone directory. Use Git's configured authentication and keep credentials out of URLs. Clone and init only start a service when given `--start`. Install project dependencies separately before the first start.

## Choosing a command

Only launch projects you trust. Start runs repository code as your user. Each project gets a background systemd user service that starts in the registered folder. It uses mise and loads project environments through direnv when an applicable .envrc exists. Review and approve any required direnv or mise configuration yourself. A service starts from the user manager's environment, so temporary shell exports do not automatically carry over.

For package.json projects the first available script wins in this order — `dev`, `start`, `serve:local`, `serve`. The packageManager field takes precedence over lockfiles. With no manager hint, dev uses npm. A Makefile with a dev target also works. To select a different command, use one of these forms.

```bash
dev add ~/Work/api --cmd 'python3 -m http.server 8000 --bind 127.0.0.1'
dev start api
dev start ./frontend --cmd 'pnpm run dev:web'
dev restart frontend -- pnpm run dev:admin
```

`--cmd` saves the command as plain arguments for future starts. A command after `--` applies to one run. Use a script for pipes or shell expansion. Keep secrets out of both forms and use your project environment. Run a foreground server process so the service can supervise it. A running service does not guarantee application readiness. Check the logs for startup errors.

## Worktrees and maintenance

```bash
dev new fix/header --from frontend --base HEAD
dev new fix/header --from frontend --dest ~/Work/header --name header
dev list --json
dev doctor
dev doctor frontend
dev forget header
dev clean
dev clean --apply
```

The two `dev new` examples are alternatives. The default destination is a sibling `<repo>-worktrees/<branch>` with slashes in the branch converted to dashes. The source defaults to the current repo. Use `--name` on first registration to avoid duplicate folder names. If a local directory conflicts with an existing name, use an explicit path.

`dev forget` removes a stopped project's registration. `dev clean` previews missing directories and `--apply` forgets those entries. Neither deletes project files, Git branches or worktrees.

## Local state

- Link `tools/dev/dev` into a directory on your PATH and keep its sibling files together.
- The registry is `~/.local/share/dev/projects.json` under the default XDG data directory. It holds project names, absolute paths, service IDs, timestamps and optional saved commands. It does not store remote URLs.
- The service column, ports and memory cover processes launched by dev. Existing manually launched servers and external Docker containers stay independent. A stop targets the service's process group through systemd. Detached containers may need their own shutdown command.
- Logs live in the user journal and follow its retention settings. Services are transient and do not automatically restart after reboot. Registrations persist.
- Run `python3 test_dev.py -v` in the source directory for the integration tests. They use temporary directories, local Git repositories, loopback HTTP and your systemd user manager. The Node test expects mise with Node 24 installed and .nvmrc support enabled.

## Herdr

When Herdr is open, `dev start` and `dev restart` open live output in a background tab. Expand the space in the Spaces sidebar and click the project's **Logs** row. Closing the tab detaches from the logs. Stopping the server removes its log tab within a few seconds.

```bash
dev show frontend                         # Reopen the log tab
dev start ./api --space work              # Pick a local space explicitly
dev start ./api --no-herdr                # Skip the automatic log tab
dev shell frontend                        # Interactive terminal in the project
dev shell ./api --title Tests -- npm test # Run a command, then keep its shell
```

The caller's Herdr terminal determines the space when available. Otherwise the closest enclosing space folder wins, including the main checkout of a linked Git worktree. Use `--space NAME` or a space ID to override. An unmatched start still runs the service. Use `dev show PROJECT --space NAME` once you have a space for it. Set `DEV_HERDR=0` to disable automatic tabs. Interactive shells run independently of the systemd service.

The local herdr-powertools Spaces sidebar recognizes the tab prefixes `Run · ` and `Shell · `. Renaming a tab without its prefix hides that shortcut. Live Herdr child terminals started by an agent get an **AI shell** row. Click to peek or focus an attached pane. On Linux, the sidebar also detects long-running local background shells under Herdr agents, including Claude Code. It refreshes every four seconds while visible. Click Logs to peek at live output or Info to see the PID and ports if there is no readable log file. Output redirected to a private pipe or TTY stays with its owner. These external processes stay under agent control and are excluded from dev list. To make agent launches visible, ask the agent to use `dev start` for local servers.
