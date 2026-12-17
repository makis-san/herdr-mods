// Local dev CLI tabs plus child terminals started directly by Herdr agents.
// Use the live model. Never inspect a terminal's screen or expose its arguments.
import { div } from "gpui-kit";
import { h_flex, v_flex } from "gpui-base";
import { agents, terminals, exec, hc, run, appHome, notify, window } from "herdr";
import { hidden } from "./names.js";

export function childShells(agents, terminals, panes) {
  const groups = new Map();
  const owner = new Map(agents.map(a => [a.address, a.space]));
  const byId = new Map(terminals.map(t => [t.address, t]));
  const attached = new Map(panes.filter(p => p.terminal).map(p => [p.terminal, p.pane]));
  for (const term of terminals) {
    if (term.state !== "live" || !term.parent || term.program?.agent || owner.has(term.address)) continue;
    let id = term.parent;
    const seen = new Set();
    while (id && !owner.has(id) && !seen.has(id)) {
      seen.add(id);
      id = byId.get(id)?.parent;
    }
    const space = owner.get(id);
    if (!space) continue;
    if (!groups.has(space)) groups.set(space, []);
    groups.get(space).push({ term, pane: attached.get(term.address) });
  }
  return groups;
}

function terminalRow(t, indent, id, name, label, active, open) {
  const logs = label === "Logs";
  const color = logs ? t.ansi2 : t.ansi6;
  return h_flex()
    .id("dev-tab-" + id).h(26).flex_none().rounded(6).pl(indent).pr(8)
    .items_center().cursor_pointer()
    .when(active, el => el.bg(t.selected))
    .hover(s => s.bg(t.hover))
    .tooltip((logs ? "Live app output" : "Terminal") + " · " + name)
    .on_click(open)
    .child(div().w(16).flex_none().text_size(12).font_semibold().text_color(color).child(logs ? "▶" : ">_"))
    .child(div().ml(5).flex_1().truncate().text_color(active ? t.foreground : t.muted).child(name))
    .child(div().ml(5).flex_none().text_size(11).text_color(color).child(label));
}

export function devRows(t, space, indent, children) {
  const rows = [];
  for (const tab of space.tabs ?? []) {
    const match = /^(Run|Shell) · (.+)$/.exec(tab.name);
    if (!match) continue;
    const label = match[1] === "Run" ? "Logs" : "Shell";
    const title = hidden() ? "Terminal " + tab.index : match[2];
    rows.push(terminalRow(t, indent, tab.id, title, label, space.active && tab.active,
      () => run("tab.select", { id: tab.id })));
  }
  for (const {term, pane} of children ?? []) {
    const name = hidden() ? "Terminal" : (term.name || term.program?.name || "Shell");
    rows.push(terminalRow(t, indent, term.address, name + " · " + term.address, "AI shell", false,
      () => pane ? run("pane.focus", { pane }) : run("terminal.peek", { terminal: term.address })));
  }
  return rows;
}

// Claude's own background Bash tasks have no core terminal of their own.
// Find the jobs under each agent's foreground PID and peek at a read-only viewer.
const helper = () => appHome() + "/mods/spaces-sidebar/helpers/agent_shells.py";

export function watchJobs(view, cx) {
  let pending = false, previous = "";
  const poll = cx => {
    if (pending || !window()?.visible) return;
    pending = true;
    cx.spawn(async cx => {
      try {
        const roots = {}, owners = new Map();
        const terms = new Map(terminals().map(t => [t.address, t]));
        for (const agent of agents()) {
          if (agent.address.includes("/")) continue;
          const term = terms.get(agent.address);
          const pid = term?.foreground?.pid ?? term?.pid;
          if (!Number.isSafeInteger(pid) || pid < 1) continue;
          roots[agent.address] = pid;
          owners.set(agent.address, agent.space);
        }
        const result = Object.keys(roots).length
          ? await exec(helper(), ["scan", JSON.stringify(roots)], {timeout: 3000})
          : {code: 0, stdout: "[]"};
        if (result.code !== 0) return;
        const jobs = JSON.parse(result.stdout).map(job => ({...job, space: owners.get(job.terminal)}));
        const key = JSON.stringify(jobs);
        if (key !== previous) {
          previous = key;
          view.localJobs = jobs;
          cx.notify();
        }
      } catch { /* The Linux helper may be unavailable on another platform. */ }
      finally { pending = false; }
    });
  };
  poll(cx);
  cx.timer.every(4000, poll);
}

function peekJob(job, cx) {
  cx.spawn(async cx => {
    try {
      const name = "dev-log-" + job.pid + "-" + job.started;
      let address = terminals().find(t => t.state === "live" && t.name === name)?.address;
      if (!address) {
        const r = await hc(["run", "--json", "--bg", "--no-parent", "--no-notify",
          "--rm", "--name", name, "--", helper(), "follow", String(job.pid), String(job.started)]);
        if (r.code !== 0) throw new Error("The log viewer could not start.");
        address = JSON.parse(r.stdout).address;
        for (let i=0; i<12 && !terminals().some(t => t.address === address); i++) await cx.sleep(60);
      }
      run("terminal.peek", { terminal: address });
    } catch (err) {
      notify({ title: "Could not open AI shell", body: String(err), level: "error" });
    }
  });
}

export function jobRows(t, space, indent, jobs) {
  return (jobs ?? []).filter(job => job.space === space.id).map(job => {
    const title = hidden() ? "AI shell" : job.title;
    const label = job.logs ? "Logs" : "Info";
    const color = job.logs ? t.ansi2 : t.ansi6;
    const detail = job.ports.length ? job.ports.map(port => ":" + port).join("   ") : "PID " + job.pid;
    return v_flex().id("local-agent-" + job.pid).flex_none().rounded(6)
      .pl(indent).pr(8).py(4).cursor_pointer().hover(s => s.bg(t.hover))
      .tooltip(title + " · " + detail + (job.logs ? " · View live output" : " · Show process info"))
      .on_click((_e, cx) => peekJob(job, cx))
      .child(h_flex().items_center().h(19)
        .child(div().w(16).flex_none().text_color(color).child("▶"))
        .child(div().flex_1().truncate().text_color(t.foreground).child(title))
        .child(div().ml(4).flex_none().text_size(11).text_color(color).child(label)))
      .child(div().ml(16).text_size(11).text_color(t.muted).truncate().child(detail));
  });
}
