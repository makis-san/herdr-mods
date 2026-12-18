<h1 align="center"><img src="docs/banner.svg" alt="Herdr Mods — See what’s running in your space." width="100%"></h1>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#follow-an-agent">Agent shells</a> ·
  <a href="#docker-by-folder">Docker</a> ·
  <a href="tools/dev/README.md">CLI guide</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

Ask an agent to start your app, then open **Logs** under the project in [Herdr](https://herdr.dev). See which port it picked, follow the output in color, and inspect the containers that belong to the same checkout.

![Herdr showing Orbit's shell and log shortcuts, live terminal output, and six containers grouped under Orbit and its nested search project.](docs/workspace.png)

*The Orbit demo runs in a separate Herdr session with sample logs and Docker data. The search worker is stopped. Five other containers are running.*

## Quick start

You’ll need Linux, Herdr Desktop with `herdr-app` and `hc` on your PATH, Git, and Python 3.11+. These instructions were tested with Herdr App 0.1.21 and Core 0.1.23.

```bash
git clone https://github.com/makis-san/herdr-mods.git
cd herdr-mods
python3 build.py --check build/profile
export HERDR_APP_HOME="$PWD/build/profile"
herdr-app
```

Cycle to **Power Tools** with <kbd>Ctrl</kbd> + <kbd>Shift</kbd> + <kbd>L</kbd>. Keep `HERDR_APP_HOME` set in shells where you use the CLI to target this window.

The build fetches a [pinned version of Herdr Power Tools](https://github.com/stefanoginella/herdr-powertools/tree/5b698f57a68e86d279f06847f166fff4ce347603) and refuses to overwrite an existing folder. Use a fresh path for each build. The profile has its own [keymap](layout/keys.json) and settings. Herdr Core can still share your existing terminals and spaces. To return to the usual profile, close the preview window and run `unset HERDR_APP_HOME` before launching Herdr again.

<details>
<summary>Prefer the prebuilt profile?</summary>

Download the profile archive and <code>SHA256SUMS</code> from the [releases page](https://github.com/makis-san/herdr-mods/releases). In a fresh directory containing both files, run the following commands.

```bash
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf herdr-mods-0.1.0-linux.tar.gz
cd herdr-mods-0.1.0
export HERDR_APP_HOME="$PWD/build/profile"
herdr-app
```

The archive includes the dev CLI under <code>tools/dev</code>. The optional account helper is available as source. To build the integrated account profile, use the full repository and the instructions below.

</details>

## Follow an agent

Expand a space in the left sidebar. The shortcut tells you what Herdr can open.

| Shortcut | What opens |
| --- | --- |
| **AI shell** | A preview of the agent’s child terminal, or its pane if already attached. |
| **Logs** | Colorized output from a managed app or a readable log file. Closing the viewer leaves the app running. |
| **Info** | The process ID and listening ports when output stays in a private pipe or terminal. |
| **Shell** | An interactive terminal opened by `dev shell`. |

Background jobs appear after at least four seconds and the next sidebar refresh. Detection uses Linux procfs, `ps`, `ss`, and `hc`. The viewer follows regular output files owned by your user.

### Run it yourself

In a second shell at the repository root, point the [dev CLI](tools/dev/README.md) at the same profile. It uses a systemd user session and mise at `/usr/bin/mise`. Install the project’s dependencies before starting it.

```bash
export HERDR_APP_HOME="$PWD/build/profile"
export PATH="$PWD/tools/dev:$PATH"
dev doctor
dev start ~/Projects/orbit       # use an existing project folder
dev list                         # show tracked projects and ports
dev show orbit                   # reopen logs without starting another server
dev stop orbit
```

Install the [interactive dashboard](tools/dev/README.md#interactive-dashboard) to browse projects, search by port, follow live output and manage services with `dev`. The CLI also works without the dashboard.

Use `dev clone <git-url>` to clone and track a project, or `dev init ~/Projects/orbit` to create an empty folder. Registrations live in `~/.local/share/dev/projects.json` by default. Add `--space NAME` to target a specific space when starting an app.

## Docker by folder

Press <kbd>Alt</kbd> + <kbd>Shift</kbd> + <kbd>O</kbd> to open Docker. Hover over a row for actions such as **Logs**, **Shell**, **Start**, and **Stop**.

- **This space** starts at the active local project folder and includes its subfolders, even when a nested project has a space of its own.
- **All spaces** includes other checkouts and unassigned containers. A separate toggle reveals Kubernetes containers. Herdr remembers the selected view.

The panel checks Compose working directories, Dev Container labels, and Compose file paths first. Host bind mounts can identify other containers. Named volumes alone give no project path. Use a local Docker context for accurate matching. Actions run against the active Docker daemon, and port links use `xdg-open`.

## Optional accounts

The default build skips the custom account panels and folder menu. To add them, review the [account guide](tools/acct/README.md), then build a separate profile with Go 1.27.4+ and Make.

```bash
make -C tools/acct build
python3 build.py --check --with-accounts build/accounts
export PATH="$PWD/tools/acct/bin:$PATH"
HERDR_APP_HOME="$PWD/build/accounts" herdr-app
```

Open **Accounts** with <kbd>Ctrl</kbd> + <kbd>Shift</kbd> + <kbd>P</kbd>, or right-click a folder and choose **AI account…**. The helper can read local authentication metadata, show email addresses, and request usage limits from providers. Account homes may share history and settings. Shell routing is a separate opt-in step in the guide.

## Trust and verification

Mods run local commands with your permissions. Only launch projects you trust. The upstream **Agent Usage** widget has its own collection settings and can read local agent sessions independently of `acct`. Keep live profiles, registries, credentials, and logs private.

<details>
<summary>Run the checks locally</summary>

```bash
node --test tests/*.test.mjs
python3 -B tests/agent_shells.py
python3 -B tests/profiles.py
(cd tools/dev && python3 -B -m unittest)
make -C tools/acct test
gitleaks git . --redact --log-opts="--all"
```

[GitHub Actions](https://github.com/makis-san/herdr-mods/actions/workflows/checks.yml) exercises both profile builds, the Docker panel, sidebar detection, portable CLI tests, and fake account providers. It also scans the Git history. The full local suite starts temporary loopback services and requires systemd, mise, and Node 24 with `.nvmrc` support.

</details>

## Credits

Built on [Herdr](https://herdr.dev) and [Herdr Power Tools](https://github.com/stefanoginella/herdr-powertools). Herdr Mods is licensed under [Apache 2.0](LICENSE). See [NOTICE](NOTICE) for upstream credits and modifications. Third-party packages keep their own licenses in the assembled profile.

The [legacy terminal example](legacy/config.example.toml) is available separately for the older multiplexer.
