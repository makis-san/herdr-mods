// AI account for a folder: which Claude / Codex account agents started in these folders run as.
// Opened as a dialog by the Spaces sidebar's folder and space menus, with props
// { title, dirs: [absolute folders] }. Everything goes through the `acct` CLI:
//   acct status --json            the accounts and every pin
//   acct which --cwd DIR --json   what a launch in DIR gets now, and why
//   acct bind DIR provider=acct   pin (covers the folder and everything under it)
//   acct unbind DIR provider      back to whatever holds above it
// A choice applies at once. Agents already running keep their account; new ones get the new one.

import { View, div, svg, image } from "gpui-kit";
import { v_flex, h_flex } from "gpui-base";
import { exec, props, closeOverlay, theme, home, checking, shared, notify, spaces } from "herdr";

// Recheck when the command finishes, even if names were visible at launch.
function notifyAccount(message) {
  if (shared("names.hidden") !== true) notify(message);
}

const NAMES = { claude: "Claude", codex: "Codex", opencode: "OpenCode" };
const ICONS = { claude: "icons/claude.svg", codex: "icons/codex.svg" };
const trim = (p) => (p.length > 1 ? p.replace(/\/+$/, "") : p);

function tilde(p) {
  const h = trim(home());
  return p === h ? "~" : p.startsWith(`${h}/`) ? `~${p.slice(h.length)}` : p;
}

async function json(args) {
  const r = await exec("acct", args, { timeout: 20000 });
  if (r.code !== 0) throw new Error((r.stderr || r.stdout || `acct ${args[0]} failed`).trim());
  return JSON.parse(r.stdout || "null");
}

export default class FolderAccount extends View {
  init(_props, cx) {
    const p = props() ?? {};
    // Opened from the palette (no props): the shown space's folder.
    const shown = !p.dirs ? spaces().find((s) => s.active && !s.machine) : null;
    this.dirs = [...new Set((p.dirs ?? (shown?.folder ? [shown.folder] : [])).filter(Boolean).map(trim))];
    this.title = p.title ?? shown?.name ?? (this.dirs[0] ? tilde(this.dirs[0]) : "Folder");
    this.status = null;
    this.which = {};
    this.error = null;
    this.busy = null;
    if (checking()) return;
    this.load(cx);
  }

  load(cx) {
    cx.spawn(async (cx) => {
      try {
        const [status, which] = await Promise.all([
          json(["status", "--json"]),
          this.dirs[0] ? json(["which", "--cwd", this.dirs[0], "--json"]) : Promise.resolve([]),
        ]);
        this.status = status;
        this.which = Object.fromEntries((which ?? []).map((w) => [w.provider, w]));
        this.error = null;
      } catch (e) {
        this.error = String(e?.message ?? e);
      }
      cx.notify();
    });
  }

  // The account pinned on exactly these folders for a provider: an id, null (none pinned), or
  // "mixed" when the folders differ.
  pinned(provider) {
    const pins = this.status?.pins ?? [];
    const each = this.dirs.map((d) => pins.find((p) => trim(p.path) === d && p.provider === provider)?.account ?? null);
    return each.every((a) => a === each[0]) ? each[0] : "mixed";
  }

  choose(provider, account, cx) {
    if (this.busy) return;
    this.busy = provider;
    cx.notify();
    cx.spawn(async (cx) => {
      const failed = [];
      for (const d of this.dirs) {
        const args = account ? ["bind", d, `${provider}=${account}`] : ["unbind", d, provider];
        const r = await exec("acct", args, { timeout: 20000 });
        // Unbinding a folder with no pin is already the wanted state.
        if (r.code !== 0 && !(account === null && /no pin/i.test(r.stderr))) failed.push(`${tilde(d)}: ${(r.stderr || r.stdout).trim()}`);
      }
      if (failed.length) notifyAccount({ title: "Couldn't set the account", body: failed.join("\n").slice(0, 400), level: "error" });
      else notifyAccount({
        title: `${NAMES[provider] ?? provider}: ${account ?? "inherited"}`,
        body: `New agents in ${this.title} ${account ? `run as ${account}` : "use the account from above"}.`,
        level: "success", timeout: 3000,
      });
      this.busy = null;
      this.load(cx);
    });
  }

  render() {
    const t = theme();
    if (shared("names.hidden") === true) {
      return v_flex().size_full().items_center().justify_center().bg(t.popover)
        .text_color(t.muted).child("Turn off Hide Names to view accounts.");
    }
    const p = props() ?? {};
    const s = this.status;
    const providers = s?.providers?.length ? s.providers : [...new Set((s?.accounts ?? []).map((a) => a.provider))];

    const chip = (id, label, sub, on, action, dim = false) => h_flex().id(id).h(30).px(10).gap(6).items_center().rounded(7)
      .border(1).border_color(on ? t.accent : t.border).when(on, (el) => el.bg(t.selected))
      .text_color(on ? t.foreground : dim ? t.muted : t.foreground)
      .cursor_pointer().hover((st) => st.bg(t.hover))
      .on_click((_e, cx) => { action(cx); cx.notify(); })
      .child(div().text_size(12.5).font_medium().child(label))
      .when(Boolean(sub), (el) => el.child(div().text_size(11).text_color(t.dim).max_w(170).truncate().child(sub)));

    const section = (prov) => {
      const accounts = (s.accounts ?? []).filter((a) => a.provider === prov);
      const pin = this.pinned(prov);
      const now = this.which[prov];
      const why = !now ? "" : now.source === "pin" && trim(now.detail ?? "") !== "" && this.dirs[0] && trim(now.detail.replace(/^~/, trim(home()))) === this.dirs[0]
        ? "pinned here" : now.source === "pin" ? `from ${now.detail}` : now.source;
      return v_flex().gap(8)
        .child(h_flex().items_center().gap(8)
          .when(Boolean(ICONS[prov]), (el) => el.child(image(ICONS[prov]).size(16).flex_none().rounded(4)))
          .child(div().font_semibold().text_size(13).child(NAMES[prov] ?? prov))
          .child(div().flex_1())
          .when(this.busy === prov, (el) => el.child(div().text_size(11).text_color(t.working).child("saving…")))
          .when(this.busy !== prov && Boolean(now), (el) => el.child(div().text_size(11).text_color(t.dim)
            .child(`now: ${now.account}${why ? ` · ${why}` : ""}`))))
        .child(h_flex().flex_wrap().gap(6)
          .child(chip(`${prov}-inherit`, "Inherit", pin === null && now ? `→ ${now.account}` : "", pin === null, (cx) => this.choose(prov, null, cx), true))
          .children(accounts.map((a) => chip(`${prov}-${a.id}`, a.id, a.identity?.email ?? a.label ?? "", pin === a.id, (cx) => this.choose(prov, a.id, cx)))))
        .when(pin === "mixed", (el) => el.child(div().text_size(11).text_color(t.ansi3).child("These folders are pinned to different accounts.")));
    };

    return v_flex().id("folder-account").size_full().p(18).gap(14).bg(t.popover).text_color(t.foreground)
      .child(h_flex().items_center().gap(8)
        .child(div().font_semibold().text_size(15).child(`AI account · ${this.title}`))
        .child(div().flex_1())
        .child(div().id("close").size(24).flex().items_center().justify_center().rounded(6).text_color(t.muted)
          .cursor_pointer().hover((st) => st.bg(t.hover).text_color(t.foreground))
          .on_click(() => closeOverlay(p.overlay))
          .child(svg("mods/workspace-chrome/x.svg").size(13))))
      .child(div().text_size(11.5).text_color(t.dim)
        .child(this.dirs.length ? `Agents started in ${this.dirs.map(tilde).join(", ")} (and folders under ${this.dirs.length > 1 ? "them" : "it"}).` : "This folder has no spaces yet: open a space in it first."))
      .children(
        this.error ? [div().text_size(12).text_color(t.blocked).child(this.error)]
        : !s ? [div().text_size(12).text_color(t.muted).child("Reading accounts…")]
        : !this.dirs.length ? []
        : providers.map(section))
      .child(div().flex_1())
      .child(div().text_size(11).text_color(t.dim).child("Running agents keep their account; new ones pick this up. Add accounts with `acct add`."));
  }
}
