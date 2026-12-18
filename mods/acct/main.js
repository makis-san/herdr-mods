// Accounts: which account each agent runs as, plan limits and token use per
// account, and starting agents or worktree jobs on a chosen account or pool.
// Everything goes through the `acct` CLI (tools/acct).
import { View, div } from "gpui-kit";
import { v_flex, h_flex, InputState, Input } from "gpui-base";
import { exec, run, theme, focused, spaces, agents, home, checking, shared, notify, window, props } from "herdr";

// Recheck when the command finishes, even if names were visible at launch.
function notifyAccount(message) {
  if (shared("names.hidden") !== true) notify(message);
}

const STATUS_MS = 8000;
const USAGE_MS = 90000;

function short(p) {
  const h = home();
  if (!p) return "";
  if (p === h) return "~";
  return p.startsWith(h + "/") ? "~" + p.slice(h.length) : p;
}

function human(n) {
  if (n == null) return "—";
  if (n >= 1e9) return (n / 1e9).toFixed(2) + "B";
  if (n >= 1e6) return (n / 1e6).toFixed(1) + "M";
  if (n >= 1e3) return (n / 1e3).toFixed(1) + "k";
  return String(n);
}

function usedNow(w) {
  if (!w) return null;
  return w.resets_at && Date.now() >= w.resets_at ? 0 : w.used_pct;
}

function resetLabel(w) {
  if (!w?.resets_at || Date.now() >= w.resets_at) return "";
  const d = new Date(w.resets_at);
  const soon = w.resets_at - Date.now() < 24 * 3600e3;
  const hm = d.toTimeString().slice(0, 5);
  return soon ? `resets ${hm}` : `resets ${d.toDateString().slice(0, 3)} ${hm}`;
}

function ago(ms) {
  const s = (Date.now() - ms) / 1000;
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 172800) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

const SAMPLE = () => {
  const now = Date.now();
  const lim = (a, b) => ({ five_hour: { used_pct: a, resets_at: now + 3600e3 }, week: { used_pct: b, resets_at: now + 3 * 86400e3 }, updated_at: now - 60e3, source: "statusline" });
  const account = (provider, id, email, l, pools) => ({ provider, id, home: "/x", identity: { logged_in: true, email, plan: "Max 5x" }, limits: l, running: 1, pools, tokens_7d: 123456789 });
  return {
    cwd: "/x", providers: ["claude", "codex"], pools: { team: { claude: ["work", "client"] } },
    shims: { installed: true, active: false, dir: "/x" },
    here: [{ provider: "claude", account: "work", source: "rule", detail: "~/sample-app/**", pool: "team" }, { provider: "codex", account: "main", source: "main" }],
    accounts: [account("claude", "main", "demo@example.invalid", lim(42, 27), []), account("claude", "work", "work@example.invalid", lim(91, 70), ["team"]), account("codex", "main", "demo@example.invalid", null, null)],
    running: [{ provider: "claude", account: "work", pid: 1, job: "TASK-1", dir: "/x/wt", since: "", source: "pool", terminal: "t99" }],
    leases: [{ job: "TASK-2", provider: "claude", account: "client", pool: "team", dir: "/x/wt2", pid: 0 }],
    pins: null, errors: null,
    usage: { rows: [{ key: "claude/work", total: 900000, output: 1000, calls: 10, sessions: 2 }, { key: "codex/main", total: 100000, output: 100, calls: 3, sessions: 1 }], total: {} },
  };
};

// Lists may arrive as null (an empty Go slice); make every one an array.
function normalize(s) {
  for (const k of ["here", "accounts", "running", "leases", "pins", "providers", "errors"]) s[k] = s[k] ?? [];
  s.pools = s.pools ?? {};
  s.shims = s.shims ?? { installed: false, active: false };
  for (const a of s.accounts) {
    a.pools = a.pools ?? [];
    a.problems = a.problems ?? [];
    a.identity = a.identity ?? {};
  }
  if (s.usage) s.usage.rows = s.usage.rows ?? [];
  return s;
}

export default class Accounts extends View {
  init(_props, cx) {
    this.strip = Boolean(props()?.strip);
    this.bin = null;
    this.status = null;
    this.error = null;
    this.busy = {};
    this.cwd = null;
    this.jobProvider = "claude";
    this.jobTarget = null; // "pool:<name>" or "<account>"
    this.addProvider = "claude";
    this.jobName = InputState.new({ placeholder: "job / branch, e.g. TASK-42-update-docs" });
    this.jobPrompt = InputState.new({ placeholder: "first prompt (optional)" });
    this.addId = InputState.new({ placeholder: "account id, e.g. team-2" });
    for (const s of [this.jobName, this.jobPrompt, this.addId]) s.on("change", (_e, cx) => cx.notify());
    this.jobName.on("submit", (_e, cx) => this.startJob(cx));
    this.jobPrompt.on("submit", (_e, cx) => this.startJob(cx));
    this.addId.on("submit", (_e, cx) => this.addAccount(cx));
    if (checking()) {
      // Render every section during `herdr-app check`, without running acct.
      this.bin = "acct";
      this.cwd = home() + "/sample-app";
      this.status = normalize(SAMPLE());
      this.jobTarget = "pool:team";
      return;
    }
    cx.spawn(async (cx) => {
      this.bin = await this.findBin();
      await this.refresh(cx, !this.strip);
    });
    cx.timer.every(1500, (cx) => {
      if (this.folder() !== this.cwd && this.bin) this.refresh(cx, false);
    });
    cx.timer.every(this.strip ? 15000 : STATUS_MS, (cx) => {
      if (window()?.visible !== false && this.bin) this.refresh(cx, !this.strip && Date.now() - (this.usageAt ?? 0) > USAGE_MS);
    });
  }

  async findBin() {
    for (const b of [`${home()}/.local/bin/acct`, "acct"]) {
      try {
        const r = await exec(b, ["version"], { timeout: 5000 });
        if (r.code === 0) return b;
      } catch {}
    }
    this.error = "acct isn't installed: run `make install` in tools/acct";
    return null;
  }

  folder() {
    const f = focused();
    if (f?.cwd) return f.cwd;
    const sp = spaces().find((s) => s.active);
    return sp?.folder ?? home();
  }

  async acct(args, timeout = 20000) {
    const r = await exec(this.bin, args, { timeout });
    if (r.code !== 0) throw new Error((r.stderr || r.stdout).replace(/^acct: /, "").trim());
    return r.stdout;
  }

  async refresh(cx, withUsage) {
    if (!this.bin || this.loading) return;
    this.loading = true;
    const cwd = this.folder();
    try {
      const args = ["status", "--json", "--cwd", cwd];
      if (withUsage) args.push("--usage");
      const s = normalize(JSON.parse(await this.acct(args, withUsage ? 60000 : 15000)));
      if (!withUsage && this.status?.usage) {
        s.usage = this.status.usage;
        for (const a of s.accounts) {
          const old = this.status.accounts.find((o) => o.provider === a.provider && o.id === a.id);
          if (old?.tokens_7d != null) a.tokens_7d = old.tokens_7d;
        }
      }
      if (withUsage) this.usageAt = Date.now();
      this.status = s;
      this.cwd = cwd;
      this.error = null;
      if (!this.jobTarget) this.jobTarget = this.defaultTarget();
    } catch (e) {
      this.error = String(e.message ?? e);
    }
    this.loading = false;
    cx.notify();
  }

  defaultTarget() {
    const pools = this.poolsFor(this.jobProvider);
    if (pools.length) return "pool:" + pools[0];
    return this.accountsFor(this.jobProvider)[0]?.id ?? "main";
  }

  poolsFor(provider) {
    const p = this.status?.pools ?? {};
    return Object.keys(p).filter((n) => (p[n][provider] ?? []).length).sort();
  }

  accountsFor(provider) {
    return (this.status?.accounts ?? []).filter((a) => a.provider === provider);
  }

  // ------------------------------------------------------------ actions

  act(key, cx, fn) {
    if (this.busy[key]) return;
    this.busy[key] = true;
    cx.notify();
    cx.spawn(async (cx) => {
      try {
        await fn(cx);
      } catch (e) {
        notifyAccount({ title: "acct", body: String(e.message ?? e), level: "error" });
      }
      this.busy[key] = false;
      await this.refresh(cx, false);
    });
  }

  startHere(a) {
    run("tab.new", {
      name: `${a.provider}·${a.id}`,
      folder: this.folder(),
      argv: [this.bin, "exec", "--account", a.id, "--provider", a.provider, "--", a.provider],
    });
  }

  login(a) {
    run("tab.new", { name: `login ${a.id}`, folder: this.folder(), argv: [this.bin, "login", a.provider, a.id] });
  }

  pin(a, cx) {
    this.act(`pin-${a.provider}-${a.id}`, cx, async () => {
      const out = await this.acct(["bind", this.folder(), `${a.provider}=${a.id}`]);
      notifyAccount({ title: "Pinned", body: out.trim(), level: "success", timeout: 4000 });
    });
  }

  unpin(provider, cx) {
    this.act(`unpin-${provider}`, cx, async () => {
      await this.acct(["unbind", this.folder(), provider]);
    });
  }

  release(job, cx) {
    this.act(`release-${job}`, cx, async () => {
      await this.acct(["release", job]);
    });
  }

  fetchLimits(cx) {
    this.act("limits", cx, async () => {
      await this.acct(["limits", "--refresh"], 60000);
    });
  }

  addAccount(cx) {
    const id = this.addId.value().trim();
    if (!id) return;
    run("tab.new", { name: `add ${id}`, folder: home(), argv: [this.bin, "add", this.addProvider, id] });
    this.addId.set_value("");
    cx.notify();
  }

  // A job: its own git worktree in <repo>/.claude/worktrees/<job>, a space for
  // it, and the agent started there on the chosen account or pool. The lease
  // lasts while the agent runs; the worktree stays pinned to its account.
  startJob(cx) {
    const raw = this.jobName.value().trim();
    if (!raw || !this.bin) return;
    const job = raw.replace(/[^A-Za-z0-9._/-]+/g, "-");
    if (job.startsWith("-") || job.split("/").some(part => !part || part.startsWith(".") || part.includes(".."))) {
      notifyAccount({ title: "Choose a valid relative branch name", level: "error" });
      return;
    }
    const prompt = this.jobPrompt.value().trim();
    const provider = this.jobProvider;
    const target = this.jobTarget ?? this.defaultTarget();
    this.act("job", cx, async (cx) => {
      const cwd = this.folder();
      const top = await exec("git", ["-C", cwd, "rev-parse", "--show-toplevel"]);
      if (top.code !== 0) throw new Error(`${short(cwd)} isn't in a git repo; focus a terminal in the repo first`);
      const repo = top.stdout.trim();
      const wt = `${repo}/.claude/worktrees/${job}`;
      const root = repo + "/.claude/worktrees";
      const canonical = await exec("realpath", ["-m", "--", wt]);
      if (canonical.code !== 0 || !canonical.stdout.trim().startsWith(root + "/")) {
        throw new Error("The job must stay inside this repository's worktree folder.");
      }
      const exists = (await exec("test", ["-d", wt])).code === 0;
      if (exists) {
        const worktrees = await exec("git", ["-C", repo, "worktree", "list", "--porcelain", "-z"]);
        if (worktrees.code !== 0 || !worktrees.stdout.split("\0").includes("worktree " + wt)) {
          throw new Error("This folder already exists outside the repository's registered worktrees.");
        }
      }
      if (!exists) {
        const branch = (await exec("git", ["-C", repo, "rev-parse", "--verify", "--quiet", `refs/heads/${job}`])).code === 0;
        const r = await exec("git", ["-C", repo, "worktree", "add", ...(branch ? [wt, job] : ["-b", job, wt])], { timeout: 120000 });
        if (r.code !== 0) throw new Error(r.stderr.trim() || "git worktree add failed");
      }
      const spec = target.startsWith("pool:") ? ["--pool", target.slice(5)] : ["--account", target];
      const argv = [this.bin, "exec", ...spec, "--provider", provider, "--job", job, "--pin", wt, "--", provider];
      run("space.new", { name: job, folder: wt, argv, ...(prompt ? { task: prompt } : {}) });
      this.jobName.set_value("");
      this.jobPrompt.set_value("");
      notifyAccount({ title: `Job ${job}`, body: `${provider} on ${target} in ${short(wt)}`, level: "success", timeout: 5000 });
    });
  }

  // ------------------------------------------------------------ view

  // The sidebar strip: what claude / codex run as in the focused folder, and
  // how much of the 5-hour limit is used. Click for the full panel.
  renderStrip(t) {
    const s = this.status;
    const open = () => run("mod.open", { name: "acct" });
    const el = h_flex().id("acct-strip").size_full().px(16).gap(10).items_center().bg(t.chrome).text_size(12)
      .cursor_pointer().hover((st) => st.bg(t.hover)).on_click(open)
      .child(div().text_color(t.dim).flex_shrink_0().child("Accounts"));
    if (!s) return el.child(div().text_color(t.dim).truncate().child(this.error ? "acct missing" : "…"));
    const parts = s.here.filter((h) => !h.error && s.accounts.some((a) => a.provider === h.provider)).map((h) => {
      const a = s.accounts.find((x) => x.provider === h.provider && x.id === h.account);
      const pct = usedNow(a?.limits?.five_hour);
      const color = pct == null ? t.dim : pct >= 85 ? t.blocked : pct >= 60 ? t.working : t.done;
      return h_flex().gap(4).items_center().flex_shrink_0()
        .child(div().text_color(t.muted).child(h.provider === "claude" ? "cl" : h.provider === "codex" ? "cx" : h.provider))
        .child(div().text_color(t.foreground).child(h.account))
        .when(pct != null, (e) => e.child(div().text_color(color).child(`${Math.round(pct)}%`)));
    });
    return el.child(h_flex().gap(10).flex_1().min_w(0).overflow_hidden().children(parts));
  }

  render(cx) {
    const t = theme();
    if (shared("names.hidden") === true) {
      if (this.strip) return h_flex().size_full().items_center().px(16).bg(t.chrome)
        .text_color(t.dim).text_size(12).child("Accounts hidden");
      return v_flex().size_full().items_center().justify_center().bg(t.popover)
        .text_color(t.muted).child("Turn off Hide Names to view accounts.");
    }
    if (this.strip) return this.renderStrip(t);
    const s = this.status;
    const root = v_flex().id("acct-root").size_full().bg(t.popover).text_color(t.foreground).text_size(12.5);
    const body = v_flex().id("acct-body").flex_1().min_h(0).overflow_y_scrollbar().px(20).pb(20).gap(18);
    if (!s) {
      return root.child(this.header(t, cx)).child(body.child(div().pt(20).text_color(this.error ? t.blocked : t.dim).child(this.error ?? "Loading…")));
    }
    return root.child(this.header(t, cx)).child(
      body
        .when(Boolean(this.error), (el) => el.child(this.banner(t, this.error, t.blocked)))
        .when(!s.shims.active, (el) => el.child(this.banner(t,
          s.shims.installed
            ? "acct's shims aren't on PATH in your shell yet, so a plain `claude` typed in a terminal ignores folder rules. Agents started from here are fine: they run through `acct exec`. Fix: add  eval \"$(acct shell-init)\"  to ~/.bashrc."
            : "Shims aren't installed (`acct init`), so a plain `claude` typed in a terminal ignores acct. Agents started from here still use the account you pick.",
          t.working)))
        .child(this.hereSection(t, cx))
        .child(this.accountsSection(t, cx))
        .child(this.jobSection(t, cx))
        .child(this.agentsSection(t, cx))
        .child(this.usageSection(t))
        .child(this.addSection(t, cx)));
  }

  header(t, cx) {
    return h_flex().px(20).pt(18).pb(12).items_center().gap(10)
      .child(div().text_size(16).font_semibold().child("Accounts"))
      .child(div().text_color(t.dim).truncate().child(this.cwd ? `for ${short(this.cwd)}` : ""))
      .child(div().flex_1())
      .when(Boolean(this.loading), (el) => el.child(div().text_color(t.dim).frames(["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"], 90)))
      .child(this.button(t, "hdr-limits", this.busy.limits ? "Checking…" : "Fetch limits", false, (_e, cx) => this.fetchLimits(cx)))
      .child(this.button(t, "hdr-refresh", "Refresh", false, (_e, cx) => this.refresh(cx, true)));
  }

  banner(t, text, color) {
    return div().p(10).rounded(8).border_1().border_color(color).text_color(t.foreground).text_size(12).child(text);
  }

  section(t, title, hint) {
    return v_flex().gap(8)
      .child(h_flex().gap(8).items_center()
        .child(div().text_size(11.5).font_semibold().text_color(t.muted).child(title.toUpperCase()))
        .when(Boolean(hint), (el) => el.child(div().text_size(11.5).text_color(t.dim).child(hint))));
  }

  button(t, id, text, primary, onClick, disabled) {
    return h_flex().id(id).h(28).px(11).items_center().rounded(7).flex_shrink_0()
      .border_1().border_color(primary ? t.solid : t.input).bg(primary ? t.solid : t.raised)
      .text_color(primary ? t.solid_foreground : t.foreground).text_size(12)
      .when(!disabled, (el) => el.cursor_pointer().hover((s) => s.opacity(0.85)).on_click(onClick))
      .when(Boolean(disabled), (el) => el.opacity(0.5))
      .child(text);
  }

  chip(t, id, text, on, onClick) {
    return h_flex().id(id).h(26).px(10).items_center().rounded(13).flex_shrink_0().cursor_pointer()
      .border_1().border_color(on ? t.accent : t.border).bg(on ? t.selected : t.background)
      .text_color(on ? t.foreground : t.muted).text_size(12)
      .hover((s) => s.bg(t.hover)).on_click(onClick).child(text);
  }

  bar(t, pct, width = 110) {
    if (pct == null) return div().w(width + 44).text_color(t.dim).child("—");
    const color = pct >= 85 ? t.blocked : pct >= 60 ? t.working : t.done;
    return h_flex().gap(6).items_center().w(width + 44)
      .child(div().w(width).h(7).rounded(4).bg(t.border)
        .child(div().h(7).rounded(4).bg(color).w(Math.max(2, (width * Math.min(pct, 100)) / 100))))
      .child(div().text_size(11.5).text_color(t.muted).child(`${Math.round(pct)}%`));
  }

  hereSection(t, cx) {
    const s = this.status;
    const sec = this.section(t, "In this folder", "what claude / codex started here run as");
    return sec.child(h_flex().gap(10).flex_wrap().children(s.here.map((h) => {
      const pinned = h.source === "pin";
      return h_flex().id(`here-${h.provider}`).gap(8).items_center().px(12).py(8).rounded(9).border_1().border_color(t.border).bg(t.background)
        .child(div().font_semibold().child(h.provider))
        .child(div().text_color(t.accent).child(h.error ? "error" : h.account))
        .child(div().text_color(t.dim).text_size(11.5).child(h.error ?? (h.source === "main" ? "no rule here: the default login" : [h.source, h.detail, h.pool && `pool ${h.pool}`, h.pick_reason].filter(Boolean).join(" · "))))
        .when(pinned, (el) => el.child(this.button(t, `unpin-${h.provider}`, "Unpin", false, (_e, cx) => this.unpin(h.provider, cx))));
    })));
  }

  accountsSection(t, cx) {
    const s = this.status;
    const sec = this.section(t, "Accounts", "Start opens a new tab here on that account");
    const head = h_flex().gap(12).px(10).text_size(11).text_color(t.dim)
      .child(div().w(150).child("ACCOUNT")).child(div().w(220).child("SIGNED IN AS")).child(div().w(150).child("5-HOUR"))
      .child(div().w(150).child("WEEK")).child(div().w(46).child("RUN")).child(div().w(60).child("7 DAYS")).child(div().flex_1());
    const rows = s.accounts.map((a) => {
      const l = a.limits;
      const signed = a.identity?.logged_in;
      return v_flex().id(`acc-${a.provider}-${a.id}`).px(10).py(8).rounded(8).bg(t.background).border_1().border_color(t.border).gap(4)
        .child(h_flex().gap(12).items_center()
          .child(v_flex().w(150).child(div().font_semibold().truncate().child(`${a.provider}/${a.id}`))
            .child(div().text_size(11).text_color(t.dim).truncate().child([a.identity?.plan, ...(a.pools ?? []).map((p) => `pool ${p}`)].filter(Boolean).join(" · ") || " ")))
          .child(div().w(220).truncate().text_color(signed ? t.foreground : t.blocked).child(signed ? (a.identity.email || a.identity.method) : "not signed in"))
          .child(div().w(150).child(this.bar(t, usedNow(l?.five_hour))))
          .child(div().w(150).child(this.bar(t, usedNow(l?.week))))
          .child(div().w(46).text_color(a.running ? t.done : t.dim).child(String(a.running ?? 0)))
          .child(div().w(60).text_color(t.muted).child(human(a.tokens_7d)))
          .child(h_flex().flex_1().gap(6).justify_end()
            .child(this.button(t, `start-${a.provider}-${a.id}`, "Start here", true, () => this.startHere(a), !signed))
            .child(this.button(t, `pin-${a.provider}-${a.id}`, "Pin folder", false, (_e, cx) => this.pin(a, cx)))
            .child(this.button(t, `login-${a.provider}-${a.id}`, signed ? "Re-login" : "Log in", false, () => this.login(a)))))
        .when(Boolean(l), (el) => el.child(div().pl(162).text_size(11).text_color(t.dim)
          .child([`limits from ${l.source} ${ago(l.updated_at)}`, resetLabel(l.week) && `week ${resetLabel(l.week)}`, resetLabel(l.five_hour) && `5h ${resetLabel(l.five_hour)}`].filter(Boolean).join(" · "))))
        .when((a.problems ?? []).length > 0, (el) => el.children(a.problems.map((p, i) => div().id(`prob-${a.provider}-${a.id}-${i}`).pl(162).text_size(11).text_color(t.working).child("! " + p))));
    });
    return sec.child(head).children(rows);
  }

  jobSection(t, cx) {
    const s = this.status;
    const provider = this.jobProvider;
    const targets = [
      ...this.poolsFor(provider).map((p) => ({ key: "pool:" + p, label: `pool ${p}` })),
      ...this.accountsFor(provider).map((a) => ({ key: a.id, label: a.id })),
    ];
    const target = targets.find((x) => x.key === this.jobTarget) ? this.jobTarget : targets[0]?.key;
    const input = (state, id, w) => Input.new(state).h(32).px(10).rounded(8).border_1().border_color(t.input).bg(t.background).text_size(12.5).text_color(t.foreground).when(Boolean(w), (el) => el.w(w)).when(!w, (el) => el.flex_1());
    return this.section(t, "New job", "a git worktree + space, with the agent on the chosen account or pool")
      .child(h_flex().gap(8).items_center()
        .child(div().w(70).text_color(t.dim).child("Agent"))
        .children(s.providers.filter((p) => this.accountsFor(p).length).map((p) =>
          this.chip(t, `jp-${p}`, p, p === provider, (_e, cx) => { this.jobProvider = p; this.jobTarget = null; cx.notify(); }))))
      .child(h_flex().gap(8).items_center().flex_wrap()
        .child(div().w(70).text_color(t.dim).child("Runs on"))
        .children(targets.map((x) => this.chip(t, `jt-${x.key}`, x.label, x.key === target, (_e, cx) => { this.jobTarget = x.key; cx.notify(); }))))
      .child(h_flex().gap(8).items_center()
        .child(div().w(70).text_color(t.dim).child("Job"))
        .child(input(this.jobName, "job-name", 300))
        .child(input(this.jobPrompt, "job-prompt"))
        .child(this.button(t, "job-start", this.busy.job ? "Starting…" : "Start job", true, (_e, cx) => { this.jobTarget = target; this.startJob(cx); }, !this.jobName.value().trim() || this.busy.job)))
      .child(div().pl(78).text_size(11).text_color(t.dim).child(`In the repo of ${short(this.cwd)}: worktree at .claude/worktrees/<job>, branch <job>. A pool gives the account with the most headroom left.`));
  }

  agentsSection(t, cx) {
    const s = this.status;
    const byTerm = {};
    for (const r of s.running) if (r.terminal && !byTerm[r.terminal]) byTerm[r.terminal] = r;
    const list = agents();
    const seen = new Set();
    const rows = list.map((a) => {
      const r = byTerm[a.address];
      if (r) seen.add(r.pid);
      const statusColor = { working: t.working, blocked: t.blocked, done: t.done }[a.status] ?? t.dim;
      return h_flex().id(`ag-${a.address}`).gap(12).px(10).py(6).rounded(7).items_center().cursor_pointer()
        .hover((st) => st.bg(t.hover)).on_click(() => run("agent.focus", { terminal: a.address }))
        .child(div().w(8).h(8).rounded_full().bg(statusColor))
        .child(div().w(190).truncate().child(`${a.space_name} / ${a.tab_name || a.tab_index}`))
        .child(div().w(110).truncate().text_color(t.muted).child(a.program?.name ?? a.app ?? ""))
        .child(div().w(170).truncate().text_color(r ? t.accent : t.dim).child(r ? `${r.provider}/${r.account}` : "not via acct"))
        .child(div().w(150).truncate().text_color(t.dim).child(r?.job ?? ""))
        .child(div().flex_1().truncate().text_color(t.dim).child(r ? short(r.dir) : ""));
    });
    // Sessions acct started outside herdr (or before it tracked terminals).
    const others = s.running.filter((r) => !seen.has(r.pid)).map((r) =>
      h_flex().id(`run-${r.pid}`).gap(12).px(10).py(6).items_center()
        .child(div().w(8).h(8).rounded_full().bg(t.idle))
        .child(div().w(190).truncate().text_color(t.dim).child(r.terminal ? `terminal ${r.terminal}` : `pid ${r.pid}`))
        .child(div().w(110).text_color(t.muted).child(r.provider))
        .child(div().w(170).truncate().text_color(t.accent).child(`${r.provider}/${r.account}`))
        .child(div().w(150).truncate().text_color(t.dim).child(r.job ?? ""))
        .child(div().flex_1().truncate().text_color(t.dim).child(short(r.dir))));
    const leases = s.leases.map((l) =>
      h_flex().id(`lease-${l.job}-${l.provider}`).gap(12).px(10).py(6).items_center()
        .child(div().w(190).truncate().child(`lease ${l.job}`))
        .child(div().w(110).text_color(t.muted).child(l.pid ? `pid ${l.pid}` : "waiting"))
        .child(div().w(170).text_color(t.accent).child(`${l.provider}/${l.account}`))
        .child(div().flex_1().truncate().text_color(t.dim).child(short(l.dir)))
        .child(this.button(t, `rel-${l.job}`, "Release", false, (_e, cx) => this.release(l.job, cx))));
    const sec = this.section(t, "Agents", "click to show; the account is known for agents started through acct");
    if (!rows.length && !others.length && !leases.length) return sec.child(div().px(10).text_color(t.dim).child("No agents running."));
    return sec.children(rows).children(others).children(leases);
  }

  usageSection(t) {
    const u = this.status.usage;
    const sec = this.section(t, "Tokens, last 7 days", "input + output + cache, from the CLIs' session logs");
    if (!u) return sec.child(div().px(10).text_color(t.dim).child(this.loading ? "Reading session logs…" : "Loading with the next refresh…"));
    const max = Math.max(1, ...u.rows.map((r) => r.total));
    return sec.children(u.rows.map((r) =>
      h_flex().id(`use-${r.key}`).gap(12).px(10).items_center()
        .child(div().w(170).truncate().child(r.key))
        .child(div().w(70).text_color(t.muted).child(human(r.total)))
        .child(div().w(300).h(8).rounded(4).bg(t.border).child(div().h(8).rounded(4).bg(t.accent).w(Math.max(2, (300 * r.total) / max))))
        .child(div().text_size(11.5).text_color(t.dim).child(`${human(r.output)} out · ${r.calls} calls · ${r.sessions} sessions`))));
  }

  addSection(t, cx) {
    const providers = this.status.providers;
    return this.section(t, "Add an account", "its own home; history, skills and settings stay shared")
      .child(h_flex().gap(8).items_center()
        .children(providers.map((p) => this.chip(t, `ap-${p}`, p, p === this.addProvider, (_e, cx) => { this.addProvider = p; cx.notify(); })))
        .child(Input.new(this.addId).w(260).h(32).px(10).rounded(8).border_1().border_color(t.input).bg(t.background).text_size(12.5).text_color(t.foreground))
        .child(this.button(t, "add-go", "Add and log in", true, (_e, cx) => this.addAccount(cx), !this.addId.value().trim())))
      .child(div().text_size(11).text_color(t.dim).child("Opens a tab that runs `acct add` and the provider's login. Pools and folder rules: ~/.config/acct/config.toml."));
  }
}
