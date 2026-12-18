# Herdr Mods

A Herdr Power Tools layout for Linux. See a dev server's ports beside its space, open the logs an agent is writing, group Docker containers by checkout, and choose which account runs in a folder.

| Feature | Where to find it |
| --- | --- |
| Server output | Expand a space and click **Logs** under the project. **Info** shows PID and ports when there is no readable output file. |
| Agent terminals | Click **AI shell** to peek at a Herdr child terminal. A shell with a pane opens in that pane. |
| Docker | Press **Alt+Shift+O** to open the panel. **This space** shows the project folder and its subfolders by default. **All spaces** includes other projects and unassigned containers. |
| Account selection | Open **Accounts** from the palette or the sidebar strip. Right-click a local space or folder for **AI account…**. |
| Project management | Use [dev](tools/dev/README.md) to clone, track and run projects. The [acct helper](tools/acct/README.md) handles account selection, worktrees and usage. |

## Docker folder matching

The panel follows the active local space. Its header shows the folder and the running count for the selected view. A nested project's containers appear in the parent view even if the nested project has its own space. An unrelated shell tab does not expand a project's scope.

Docker Compose working directories, Dev Container folders and Compose file paths identify projects. For a container without those labels, the panel checks host bind mounts and groups matches separately. Named volumes alone cannot identify a project. **All spaces** includes unmatched containers and has a separate Kubernetes toggle. The panel remembers your selected view.

## Build a separate profile

The build needs Git, Python 3.11 or later, internet access to GitHub and, for validation, the Herdr desktop CLI. The tested versions are Herdr App 0.1.21 and herdr-core 0.1.23.

```bash
python3 build.py --check build/profile
```

The build fetches [Herdr Power Tools at the pinned commit](https://github.com/stefanoginella/herdr-powertools/tree/5b698f57a68e86d279f06847f166fff4ce347603), applies the sidebar and toolbar patch, and adds the custom panels, helper scripts, layout and keymap. It refuses to overwrite an existing directory. Choose a fresh output path for another build.

To try the layout, run the following from the repository root and select **Power Tools** in the layout picker.

```bash
HERDR_APP_HOME="$PWD/build/profile" herdr-app
```

The separate profile isolates window configuration. Herdr Core can still share live terminals and spaces between windows. The keymap uses Alt shortcuts and includes a complete set of bindings. Review [keys.json](layout/keys.json) before merging with an existing setup. The [legacy terminal profile](legacy/config.example.toml) is a separate optional example for the older multiplexer.

## Helpers

- **Sidebar** uses Python, Linux procfs, `ps`, `ss` and `hc`. The build bundles the log viewer inside the sidebar. A local background shell appears after it has run for at least four seconds and the next refresh completes.
- **Docker** uses the Docker CLI and the active Docker context. Container actions affect the selected daemon. Use a local context for accurate folder matching. Opening a published port uses `xdg-open`.
- **Accounts** needs the included Go helper. Build it with `make -C tools/acct build`. Put the resulting `tools/acct/bin/acct` on Herdr's PATH. See the account guide before enabling optional account routing or login commands.
- **dev** needs a Linux systemd user session, mise, Git and the relevant project tools. Keep the scripts together. To test in the current shell, run `export PATH="$PWD/tools/dev:$PATH"` and `dev doctor`. Bash completion is in `tools/dev/completion.bash`.

## Local data and access

Herdr mods execute local programs as the signed-in user. Review the pinned upstream code and helper sources before running them. Only launch projects you trust.

The sidebar matches local processes to Herdr agents. It inspects process names, working directories, listening ports and output destinations. Opening **Logs** follows a user-owned regular output file. Pipes and private terminals remain under the originating agent's control. A log can contain private details. Closing the viewer leaves the app running.

Account selection uses local CLI homes. The helper reads account metadata and usage from local files and can display email addresses. Its optional limit refresh uses the provider's authenticated usage endpoint. Separate account homes can share settings and history. Avoid publishing live screenshots, profile state, registry files or logs.

## Checks

```bash
node --test tests/docker.test.mjs
python3 -B tests/agent_shells.py
(cd tools/dev && python3 -B -m unittest)
make -C tools/acct test
gitleaks git --redact
```

The Docker tests use synthetic data. The account tests use a temporary home and fake CLIs. The dev tests start temporary loopback services and require mise with Node 24 installed and Node version file support enabled.

## Attribution

[Upstream notices](upstream/NOTICE) and the [Apache 2.0 license](upstream/LICENSE) accompany the Power Tools changes. The custom layout adds an account strip and Docker panel. The patch adds account menus, live terminal rows and a Docker toolbar action. The keymap combines desktop defaults with the upstream Alt bindings and the Docker shortcut. Additional upstream package licenses stay with their files in the assembled profile.
