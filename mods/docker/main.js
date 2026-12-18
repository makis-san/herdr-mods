// Docker defaults to the project folder of the active space, including subfolders.
// All spaces also shows containers without a matching project.
//
// A group: start / stop all, a terminal in its folder, go to its space (or open one there).
// A container: start / stop, restart, logs and a shell (both as a new tab in the folder's space).
//
// Lives in the right panel's stack (`panel-body`, child `docker`). Reads `docker ps` only while it is
// on screen and the window is visible (shows()), every POLL ms, and right after any action.

import { View, div, svg } from "gpui-kit";
import { v_flex, h_flex } from "gpui-base";
import { exec, spaces, panes, theme, run, layout, home, checking, notify, shared, nextCommand, window as app } from "herdr";
import * as d from "./docker.js";

const MOD = "docker";
const POLL = 4000;
const CHROME = (n) => `mods/workspace-chrome/${n}.svg`;
const ICON = (n) => `mods/${MOD}/${n}.svg`;
const DOCKER = "icons/docker.svg";

// Is this copy on screen: not under a hidden node, and the active child of every stack above it.
function visible() {
  const walk = (node, shown) => {
    if (!node || typeof node !== "object") return null;
    const here = shown && !node.hidden;
    if (node.content?.mod === MOD) return here;
    let found = null;
    for (const child of node.children ?? []) {
      const r = walk(child, here && (node.type !== "stack" || node.active === child.id));
      if (r) return true;
      if (r === false) found = false;
    }
    return found;
  };
  return walk(layout(), true) !== false;
}

// "k8s_coredns_coredns-577d…_kube-system_ef80…_52" -> "kube-system/coredns".
function displayName(c) {
  if (c.service) return c.service;
  const k = (c.name ?? "").match(/^k8s_([^_]+)_[^_]+_([^_]+)_/);
  return k ? `${k[2]}/${k[1]}` : c.name;
}

export default class Docker extends View {
  init(_props, cx) {
    this.containers = [];
    this.error = null;
    this.loaded = false;
    this.busy = {}; // container id or group key -> "starting" | "stopping" | "restarting"
    this.hot = null;
    this.onlySpace = localStorage.getItem("dockerScope") !== "all";
    this.bindCache = new Map();
    this.hideK8s = localStorage.getItem("hideK8s") !== "0";
    try { this.folded = JSON.parse(localStorage.getItem("folded") ?? "{}") ?? {}; } catch { this.folded = {}; }
    if (!(d.K8S in this.folded)) this.folded[d.K8S] = true;
    if (checking()) return;
    this.refresh(cx);
    cx.timer.every(POLL, (cx) => { if (this.shows()) this.refresh(cx); });
    cx.spawn(async (cx) => {
      for (;;) {
        const c = await nextCommand();
        if (c === "refresh") this.refresh(cx);
        if (c === "toggle-scope") this.setOnlySpace(!this.onlySpace);
        cx.notify();
      }
    });
  }

  shows() { return visible() && app()?.visible !== false; }

  // Container mounts are immutable for a given ID. Read them once, in batches,
  // only for unlabelled containers. Never load environment or credential fields.
  async withBinds(containers) {
    const unknown = containers.filter(c => d.groupKey(c) === d.STANDALONE);
    const ids = new Set(unknown.map(c => c.id));
    for (const id of this.bindCache.keys()) if (!ids.has(id)) this.bindCache.delete(id);
    const missing = [...ids].filter(id => !this.bindCache.has(id));
    for (let i = 0; i < missing.length; i += 100) {
      try {
        const r = await exec("docker", ["inspect", "--type", "container", "--format", d.BIND_FORMAT, ...missing.slice(i, i + 100)], { timeout: 10000 });
        for (const row of d.parsePs(r.stdout)) {
          if (Array.isArray(row.binds)) this.bindCache.set(row.id, row.binds.filter(Boolean));
        }
      } catch { /* Keep labelled containers visible if inspect is unavailable. */ }
    }
    for (const c of unknown) c.binds = this.bindCache.get(c.id) ?? [];
    return containers;
  }

  refresh(cx) {
    if (this.reading) return;
    this.reading = true;
    cx.spawn(async (cx) => {
      try {
        const r = await exec("docker", d.PS_ARGS, { timeout: 15000 });
        if (r.code !== 0) {
          this.error = (r.stderr || r.stdout || "docker ps failed").trim().split("\n").slice(-2).join(" ");
        } else {
          this.error = null;
          this.containers = await this.withBinds(d.parsePs(r.stdout));
        }
      } catch (e) {
        this.error = `Docker isn't reachable: ${e?.message ?? e}`;
      }
      this.loaded = true;
      this.reading = false;
      cx.notify();
    });
  }

  // docker <op> on ids, marking `key` busy until it answers, then reading again.
  act(op, ids, key, cx) {
    if (!ids.length || this.busy[key]) return;
    this.busy[key] = { start: "starting", stop: "stopping", restart: "restarting" }[op] ?? op;
    cx.notify();
    cx.spawn(async (cx) => {
      try {
        const r = await exec("docker", [op, ...ids], { timeout: 120000 });
        if (r.code !== 0 && shared("names.hidden") !== true) notify({ title: `docker ${op} failed`, body: (r.stderr || r.stdout).trim().slice(0, 300), level: "error" });
      } catch (e) {
        if (shared("names.hidden") !== true) notify({ title: `docker ${op} failed`, body: String(e?.message ?? e), level: "error" });
      }
      delete this.busy[key];
      this.reading = false;
      this.refresh(cx);
    });
  }

  // A new tab in the group's space (else the shown one), in its folder, running argv.
  openTab(g, name, argv) {
    const args = { name, folder: g.dir ?? home(), argv };
    if (g.space) args.space = g.space;
    run("tab.new", args);
  }

  goToSpace(g) {
    if (g.space) run("space.select", { id: g.space });
    else if (g.dir) run("space.new", { folder: g.dir });
  }

  setOnlySpace(v) {
    this.onlySpace = v;
    localStorage.setItem("dockerScope", v ? "space" : "all");
  }

  toggleFold(key) {
    this.folded = { ...this.folded, [key]: !this.folded[key] };
    localStorage.setItem("folded", JSON.stringify(this.folded));
  }

  render(cx) {
    const t = theme();
    const all = spaces();
    const active = all.find((s) => s.active)?.id ?? null;
    const tabSpace = new Map();
    for (const s of all) for (const tb of s.tabs ?? []) tabSpace.set(tb.id, s.id);
    const paneList = panes().map((p) => ({ space: tabSpace.get(p.tab), cwd: p.cwd }));
    const folders = d.spaceFolders(all, paneList, home());
    const names = Object.fromEntries(all.map((s) => [s.id, s.name]));
    const colors = shared("space.colors") ?? {};

    const { list, running, total, root } = d.panelData(this.containers, folders, active, this.onlySpace, this.hideK8s);
    const masked = shared("names.hidden") === true;
    const empty = !this.onlySpace ? "No containers." : root
      ? "No containers in this folder or its subfolders. Choose All spaces to see the rest."
      : "No local project folder in this space. Choose All spaces to browse containers.";

    return v_flex().id("docker-root").size_full().bg(t.background).text_size(12.5).text_color(t.foreground)
      .child(this.header(t, running, total, masked ? null : root))
      .child(
        v_flex().id("docker-list").flex_1().min_h(0).overflow_y_scrollbar().px(6).pb(10).gap(2).children(
          this.error ? [this.message(t, masked ? "Docker unavailable" : this.error)]
          : !this.loaded ? [this.message(t, "Reading containers…")]
          : !list.length ? [this.message(t, empty)]
          : masked ? list.map((g, index) => this.privateGroup(t, g, index))
          : list.map((g) => this.group(g, t, names, colors, active))
        ));
  }

  // No links or actions on anonymous rows. Never pass real identifiers to tooltips.
  privateGroup(t, group, index) {
    return v_flex().px(8).py(6).gap(6)
      .child(h_flex().items_center().gap(6).child(this.dot(t, group.state))
        .child(div().font_semibold().child(`Group ${index + 1}`)))
      .children(group.containers.map((c, i) => h_flex().pl(18).gap(6).items_center()
        .child(this.dot(t, c.state, 6))
        .child(div().child(`Container ${i + 1}`))
        .child(div().text_color(t.muted).child(c.state))));
  }

  header(t, running, total, root) {
    const seg = (id, label, on, action) => div().id(id).px(8).h(22).flex().items_center().rounded(5).text_size(11.5)
      .text_color(on ? t.foreground : t.muted).when(on, (el) => el.bg(t.selected))
      .cursor_pointer().hover((s) => s.bg(t.hover).text_color(t.foreground))
      .on_click((_e, cx) => { action(); cx.notify(); }).child(label);
    return v_flex().flex_none().px(10).pt(10).pb(8).gap(8)
      .child(h_flex().items_center().gap(7)
        .child(svg(DOCKER).size(15).text_color(t.ansi4))
        .child(div().font_semibold().text_size(13).child("Docker"))
        .child(div().text_color(t.dim).text_size(11.5).child(this.loaded && !this.error ? `${running} of ${total} running` : ""))
        .child(div().flex_1())
        .child(this.iconButton("refresh", ICON("refresh"), "Refresh", t, (cx) => { this.reading = false; this.refresh(cx); }, this.reading)))
      .child(h_flex().gap(2).p(2).rounded(7).bg(t.surface)
        .child(seg("scope-space", "This space", this.onlySpace, () => this.setOnlySpace(true)))
        .child(seg("scope-all", "All spaces", !this.onlySpace, () => this.setOnlySpace(false)))
        .child(div().flex_1())
        .when(!this.onlySpace, el => el.child(seg("k8s", this.hideK8s ? "k8s hidden" : "k8s shown", !this.hideK8s, () => {
          this.hideK8s = !this.hideK8s;
          localStorage.setItem("hideK8s", this.hideK8s ? "1" : "0");
        }))))
      .when(Boolean(this.onlySpace && root), el => el.child(div().min_w(0).truncate().text_size(11)
        .text_color(t.muted).tooltip(root + " and its subfolders").child(d.tilde(root, home()) + "/")));
  }

  message(t, text) {
    return div().p(12).text_color(t.muted).text_size(12).child(text);
  }

  iconButton(id, icon, tip, t, action, spinning = false) {
    const img = svg(icon).size(13);
    return h_flex().id(id).size(22).flex_none().items_center().justify_center().rounded(5)
      .text_color(t.muted).cursor_pointer().hover((s) => s.bg(t.hover).text_color(t.foreground))
      .tooltip(tip)
      .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
      .on_click((_e, cx) => { cx.stop_propagation(); action(cx); cx.notify(); })
      .child(spinning ? img.spin(900) : img);
  }

  dot(t, state, size = 7) {
    const color = { running: t.ansi2, partial: t.ansi3, restarting: t.ansi3, paused: t.ansi3, dead: t.ansi1 }[state] ?? null;
    return div().size(size).flex_none().rounded(size / 2)
      .when(Boolean(color), (el) => el.bg(color))
      .when(!color, (el) => el.border(1).border_color(t.dim));
  }

  group(g, t, names, colors, active) {
    const folded = Boolean(this.folded[g.key]);
    const here = g.space && g.space === active;
    const title = g.inferred ? "Bind mounts" : g.key === d.K8S ? "Kubernetes" : g.key === d.STANDALONE ? "No folder" : d.baseName(g.dir);
    const path = g.dir ? d.tilde(g.dir, home()) : g.key === d.K8S ? "k8s_* system containers" : "No matching project folder";
    const up = g.containers.filter((c) => c.state === "running" || c.state === "restarting");
    const busy = this.busy[g.key];
    const hot = this.hot === g.key;
    const spaceColor = g.space ? (t[colors[g.space]] ?? (colors[g.space]?.startsWith?.("#") ? colors[g.space] : t.accent)) : null;

    const badge = g.dir
      ? div().id(`space-${g.key}`).flex_none().px(6).h(18).flex().items_center().gap(4).rounded(9).text_size(10.5)
        .bg(g.space ? t.surface : t.background).border(1).border_color(g.space ? t.surface : t.border)
        .text_color(g.space ? t.foreground : t.dim)
        .cursor_pointer().hover((s) => s.bg(t.hover))
        .tooltip(g.space ? `Belongs to space “${names[g.space]}”: click to go there` : "No space is open on this folder: click to open one")
        .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
        .on_click((_e, cx) => { cx.stop_propagation(); this.goToSpace(g); })
        .when(Boolean(spaceColor), (el) => el.child(div().size(6).rounded(3).bg(spaceColor)))
        .child(g.space ? names[g.space] ?? "space" : "+ space")
      : null;

    const actions = h_flex().flex_none().gap(1).items_center()
      .when(Boolean(busy), (el) => el.child(div().text_color(t.working).text_size(11).px(4).child(busy)))
      .when(!busy && hot, (el) => el
        .when(up.length > 0, (e) => e.child(this.iconButton(`stop-${g.key}`, ICON("stop"), `Stop ${up.length} running`, t, (cx) => this.act("stop", up.map((c) => c.id), g.key, cx))))
        .when(up.length < g.containers.length && g.key !== d.K8S, (e) => e.child(this.iconButton(`start-${g.key}`, ICON("play"), "Start all", t, (cx) => this.act("start", g.containers.filter((c) => !up.includes(c)).map((c) => c.id), g.key, cx))))
        .when(Boolean(g.dir), (e) => e.child(this.iconButton(`term-${g.key}`, ICON("terminal"), "Terminal in this folder", t, () => this.openTab(g, d.baseName(g.dir), null)))));

    const head = v_flex().id(`g-${g.key}`).px(6).py(6).gap(2).rounded(7).cursor_pointer()
      .when(here, (el) => el.bg(t.surface))
      .hover((s) => s.bg(t.hover))
      .on_hover((h, cx) => { const n = h ? g.key : this.hot === g.key ? null : this.hot; if (n !== this.hot) { this.hot = n; cx.notify(); } })
      .on_click((_e, cx) => { this.toggleFold(g.key); cx.notify(); })
      .tooltip(g.files ? `${g.dir}\n${g.files}` : path)
      .child(h_flex().items_center().gap(6).min_w(0)
        .child(svg(CHROME(folded ? "chevron-right" : "chevron-down")).size(12).flex_none().text_color(t.dim))
        .child(this.dot(t, g.state))
        .child(div().font_semibold().min_w(0).truncate().child(title))
        .when(g.projects.length > 0 && g.projects.join(",") !== title, (el) => el.child(div().flex_none().text_color(t.dim).text_size(11).child(g.projects.join(", "))))
        .child(div().flex_1())
        .child(actions)
        .when(Boolean(badge), (el) => el.child(badge))
        .child(div().flex_none().w(28).text_color(t.dim).text_size(11).child(`${up.length}/${g.containers.length}`)))
      .child(div().pl(25).text_color(t.dim).text_size(11).min_w(0).truncate().child(path));

    return v_flex().id(`grp-${g.key}`).gap(1)
      .child(head)
      .when(!folded, (el) => el.children(g.containers.map((c) => this.row(c, g, t))));
  }

  row(c, g, t) {
    const busy = this.busy[c.id];
    const hot = this.hot === c.id;
    const running = c.state === "running" || c.state === "restarting";
    const ports = d.shortPorts(c.ports);
    const port = d.firstPort(c.ports);
    return h_flex().id(`c-${c.id}`).pl(31).pr(6).h(26).gap(6).items_center().rounded(6)
      .hover((s) => s.bg(t.hover))
      .on_hover((h, cx) => { const n = h ? c.id : this.hot === c.id ? null : this.hot; if (n !== this.hot) { this.hot = n; cx.notify(); } })
      .tooltip(`${c.name}\n${c.image}\n${c.status}${c.ports ? `\n${c.ports}` : ""}`)
      .child(this.dot(t, c.state, 6))
      .child(div().min_w(0).truncate().text_color(running ? t.foreground : t.muted).child(displayName(c)))
      .when(ports.length > 0, (el) => el.child(div().flex_none().text_color(t.ansi4).text_size(11).child(ports.slice(0, 2).join(" "))))
      .child(div().flex_1())
      .when(Boolean(busy), (el) => el.child(div().text_color(t.working).text_size(11).child(busy)))
      .when(!busy && !hot, (el) => el.child(div().flex_none().text_color(t.dim).text_size(11).truncate().child(shortStatus(c.status))))
      .when(!busy && hot, (el) => el
        .when(running && port, (e) => e.child(this.iconButton(`open-${c.id}`, ICON("globe"), `Open http://localhost:${port}`, t, () => exec("xdg-open", [`http://localhost:${port}`]))))
        .child(this.iconButton(`logs-${c.id}`, ICON("logs"), "Follow logs in a new tab", t, () => this.openTab(g, `logs ${displayName(c)}`, ["docker", "logs", "-f", "--tail", "200", c.name])))
        .when(running, (e) => e.child(this.iconButton(`sh-${c.id}`, ICON("terminal"), "Shell in the container", t, () => this.openTab(g, `sh ${displayName(c)}`, ["docker", "exec", "-it", c.name, "sh", "-c", "command -v bash >/dev/null && exec bash || exec sh"]))))
        .when(running, (e) => e.child(this.iconButton(`restart-${c.id}`, ICON("refresh"), "Restart", t, (cx) => this.act("restart", [c.id], c.id, cx))))
        .child(running
          ? this.iconButton(`stop-${c.id}`, ICON("stop"), "Stop", t, (cx) => this.act("stop", [c.id], c.id, cx))
          : this.iconButton(`start-${c.id}`, ICON("play"), "Start", t, (cx) => this.act("start", [c.id], c.id, cx))));
  }
}

// "Up 3 hours (healthy)" -> "3h", "Exited (0) 2 days ago" -> "exited 2d".
function shortStatus(s) {
  const str = String(s ?? "");
  const unit = (n, u) => `${n === "About a" || n === "About an" || n === "an" || n === "a" ? 1 : n}${{ second: "s", minute: "m", hour: "h", day: "d", week: "w", month: "mo", year: "y" }[u] ?? u}`;
  const m = str.match(/(\d+|About an?|an?) (second|minute|hour|day|week|month|year)s?/);
  const age = m ? unit(m[1], m[2]) : "";
  if (/^Up/.test(str)) return `${/unhealthy/.test(str) ? "unhealthy " : /healthy/.test(str) ? "" : ""}${age || "up"}`;
  if (/^Exited/.test(str)) return age ? `exited ${age}` : "exited";
  if (/^Created/.test(str)) return "created";
  if (/Restarting/.test(str)) return "restarting";
  if (/Paused/.test(str)) return "paused";
  return str.toLowerCase();
}
