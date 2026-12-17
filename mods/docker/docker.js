// Docker containers, grouped by the folder they belong to, and the space each folder belongs to.
//
// A container's folder comes from its labels, in this order:
//   com.docker.compose.project.working_dir   a compose stack: the folder `docker compose up` ran in
//   devcontainer.local_folder                a dev container: the project it was made for
// A container with neither has no folder ("standalone"). Kubernetes' own containers (k8s_*) go in a
// group of their own. Grouping by folder, not by compose project name, keeps two stacks with the same
// name apart (two worktrees both called "local").
//
// Nothing here touches the app, so this file runs under `node` too (docker.test.mjs).

export const LABEL_DIR = "com.docker.compose.project.working_dir";
export const LABEL_PROJECT = "com.docker.compose.project";
export const LABEL_SERVICE = "com.docker.compose.service";
export const LABEL_FILES = "com.docker.compose.project.config_files";
export const LABEL_DEV = "devcontainer.local_folder";

// One JSON object per line. Each label is read on its own: Docker's .Labels joins them with commas.
export const PS_FORMAT = "{" + [
  `"id":{{json .ID}}`,
  `"name":{{json .Names}}`,
  `"image":{{json .Image}}`,
  `"state":{{json .State}}`,
  `"status":{{json .Status}}`,
  `"ports":{{json .Ports}}`,
  `"project":{{json (.Label "${LABEL_PROJECT}")}}`,
  `"service":{{json (.Label "${LABEL_SERVICE}")}}`,
  `"dir":{{json (.Label "${LABEL_DIR}")}}`,
  `"files":{{json (.Label "${LABEL_FILES}")}}`,
  `"dev":{{json (.Label "${LABEL_DEV}")}}`,
].join(",") + "}";

export const PS_ARGS = ["ps", "-a", "--no-trunc", "--format", PS_FORMAT];

export const K8S = "k8s";
export const STANDALONE = "standalone";

const trim = (p) => (p.length > 1 ? p.replace(/\/+$/, "") : p);
const under = (p, dir) => p === dir || p.startsWith(dir === "/" ? "/" : `${dir}/`);

export function parsePs(stdout) {
  const out = [];
  for (const line of String(stdout ?? "").split("\n")) {
    const s = line.trim();
    if (!s.startsWith("{")) continue;
    try {
      const c = JSON.parse(s);
      if (c && typeof c.id === "string") out.push(c);
    } catch { /* a line Docker cut short: skip it */ }
  }
  return out;
}

// "0.0.0.0:5434->5432/tcp, [::]:5434->5432/tcp, 6379/tcp" -> ["5434→5432"]: published ports once each.
export function shortPorts(ports) {
  const seen = new Set();
  for (const part of String(ports ?? "").split(",")) {
    const m = part.trim().match(/:(\d+(?:-\d+)?)->(\d+(?:-\d+)?)\//);
    if (m) seen.add(m[1] === m[2] ? m[1] : `${m[1]}→${m[2]}`);
  }
  return [...seen];
}

// The first published host port, for "open in browser".
export function firstPort(ports) {
  const m = String(ports ?? "").match(/:(\d+)->\d+\/tcp/);
  return m ? Number(m[1]) : null;
}

export function folderOf(c) {
  if (c.dir) return trim(c.dir);
  if (c.dev) return trim(c.dev);
  return null;
}

export function groupKey(c) {
  const dir = folderOf(c);
  if (dir) return `dir:${dir}`;
  if (/^k8s_/.test(c.name ?? "")) return K8S;
  return STANDALONE;
}

// "running" | "partial" | "stopped": how a group is, for its dot.
export function overall(containers) {
  const up = containers.filter((c) => c.state === "running").length;
  if (!up) return "stopped";
  return up === containers.length ? "running" : "partial";
}

// Folders that say where a space is: its own folder, and its terminals' folders, never home or wider
// (a shell at ~ would claim every container).
export function spaceFolders(spaces, panes, home) {
  const h = trim(home ?? "");
  const wide = (f) => !f || f === "/" || f === h || under(h, f);
  const out = [];
  for (const s of spaces ?? []) {
    if (s.machine) continue; // Docker here only lists this computer's containers.
    const mine = new Set();
    if (s.folder && !wide(trim(s.folder))) mine.add(trim(s.folder));
    for (const p of panes ?? []) if (p.space === s.id && p.cwd && !wide(trim(p.cwd))) mine.add(trim(p.cwd));
    for (const f of mine) out.push({ space: s.id, folder: f });
  }
  return out;
}

// The space a folder belongs to: the space whose folder holds it most closely. A space opened inside
// the stack's folder (a subfolder of the compose project) counts too, after those holding it.
export function spaceFor(dir, folders) {
  if (!dir) return null;
  let best = null, bestLen = -1;
  for (const { space, folder } of folders) {
    if (under(dir, folder) && folder.length > bestLen) { best = space; bestLen = folder.length; }
  }
  if (best) return best;
  for (const { space, folder } of folders) if (under(folder, dir)) return space;
  return null;
}

// Containers into groups: { key, dir, projects, containers, space, state }, the active space's first,
// then those with a space, then running ones, then by folder; standalone and k8s last.
export function groups(containers, folders, active) {
  const byKey = new Map();
  for (const c of containers) {
    const key = groupKey(c);
    if (!byKey.has(key)) byKey.set(key, { key, dir: folderOf(c), projects: new Set(), containers: [] });
    const g = byKey.get(key);
    if (c.project) g.projects.add(c.project);
    g.containers.push(c);
  }
  const list = [...byKey.values()].map((g) => {
    g.projects = [...g.projects].sort();
    g.containers.sort((a, b) => (a.service || a.name).localeCompare(b.service || b.name));
    g.space = g.dir ? spaceFor(g.dir, folders) : null;
    g.state = overall(g.containers);
    g.files = g.containers.find((c) => c.files)?.files ?? "";
    return g;
  });
  const rank = (g) => {
    if (g.key === K8S) return 9;
    if (g.key === STANDALONE) return 8;
    let r = g.space === active && active ? 0 : g.space ? 2 : 4;
    if (g.state === "stopped") r += 1;
    return r;
  };
  return list.sort((a, b) => rank(a) - rank(b) || String(a.dir ?? a.key).localeCompare(String(b.dir ?? b.key)));
}

// "/home/me/work/example/api" -> "~/work/example/api".
export function tilde(path, home) {
  const h = trim(home ?? "");
  if (!path || !h) return path ?? "";
  return path === h ? "~" : path.startsWith(`${h}/`) ? `~${path.slice(h.length)}` : path;
}

export const baseName = (p) => String(p ?? "").replace(/\/+$/, "").split("/").pop() || p;
