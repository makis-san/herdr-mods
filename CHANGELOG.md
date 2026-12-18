# Changelog

## 0.1.0 · 2026-12-17

First release for Linux, tested on Herdr App 0.1.21 and Core 0.1.23.

- Find agent shells, listening ports, and colorized app logs under each space.
- Open Docker with **Alt+Shift+O**. The panel starts in the active folder and its subfolders. **All spaces** shows the rest.
- Clone, track, start, and stop projects with the [dev CLI](tools/dev/README.md). Reopen a running app’s logs with `dev show`.
- Add [account routing](tools/acct/README.md) explicitly with `--with-accounts`. The default profile omits the custom account panels and menus.
- Build into a fresh folder from a pinned Power Tools revision. Both profile variants and Git history are checked in GitHub Actions.

See the [setup guide](README.md#quick-start) and [third-party notices](NOTICE).
