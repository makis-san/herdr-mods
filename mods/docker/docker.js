// Docker containers, grouped by the folder they belong to, and the space each folder belongs to.
//
// Prefer explicit Compose and Dev Container labels. Only infer a folder from a bind
// mount when Docker has no project path. Group by path so worktrees stay separate.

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

// Ask only for host bind sources. Named volumes and container-side paths are unrelated.
export const BIND_FORMAT = '{"id":{{json .Id}},"binds":[{{range .Mounts}}{{if eq .Type "bind"}}{{json .Source}},{{end}}{{end}}null]}';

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

function absolute(path) {
  if (typeof path !== "string" || !path.startsWith("/")) return null;
  const parts = [];
  for (const segment of path.split("/")) {
    if (segment === "..") parts.pop();
    else if (segment && segment !== ".") parts.push(segment);
  }
  return "/" + parts.join("/");
}

export function folderOf(c) {
  const explicit = absolute(c.dir) || absolute(c.dev);
  if (explicit) return explicit;
  const config = (c.files || "").split(",").map(absolute).find(Boolean);
  return config ? config.slice(0, config.lastIndexOf("/")) || "/" : null;
}

export function groupKey(c) {
  const dir = folderOf(c);
  if (dir) return `${c.inferred ? "bind" : "dir"}:${dir}`;
  if (/^k8s_/.test(c.name ?? "")) return K8S;
  return STANDALONE;
}

// "running" | "partial" | "stopped": how a group is, for its dot.
export function overall(containers) {
  const up = containers.filter((c) => c.state === "running").length;
  if (!up) return "stopped";
  return up === containers.length ? "running" : "partial";
}

// A space with a project root stays scoped there even when a tab visits another
// checkout. If no project root is set, use the first local project pane.
export function spaceFolders(spaces, panes, home) {
  const h = absolute(home);
  const usable = f => f && f !== "/" && !(h && under(h, f));
  const out = [];
  for (const s of spaces ?? []) {
    if (s.machine) continue;
    let folder = absolute(s.folder);
    if (!usable(folder)) {
      folder = (panes ?? []).filter(p => p.space === s.id).map(p => absolute(p.cwd)).find(usable);
    }
    if (folder) out.push({ space: s.id, folder });
  }
  return out;
}

function closest(paths, folders) {
  let best = null;
  for (const item of folders) {
    if ((!best || item.folder.length > best.folder.length) && paths.some(p => under(p, item.folder))) {
      best = item;
    }
  }
  return best;
}

export function spaceFor(dir, folders) {
  const path = absolute(dir);
  return path ? closest([path], folders)?.space ?? null : null;
}

// Filter before grouping. A nested checkout belongs in a parent folder view even
// when it has its own space. A multi-mount container appears once per view.
export function panelData(containers, folders, active, onlySpace = true, hideK8s = true) {
  const root = folders.find(f => f.space === active)?.folder;
  const candidates = onlySpace ? folders.filter(f => f.space === active) : folders;
  const visible = [];
  for (const c of containers) {
    const dir = folderOf(c);
    if (dir) {
      if (!onlySpace || (root && under(dir, root))) visible.push(c);
    } else if (groupKey(c) === K8S) {
      if (!onlySpace && !hideK8s) visible.push(c);
    } else {
      const paths = (c.binds ?? []).map(absolute).filter(Boolean);
      const bound = closest(paths, candidates);
      if (bound) visible.push({ ...c, dir: bound.folder, inferred: true });
      else if (!onlySpace) visible.push(c);
    }
  }
  return {
    list: groups(visible, candidates, active),
    running: visible.filter(c => c.state === "running" || c.state === "restarting").length,
    total: visible.length,
    root,
  };
}

// Containers into groups: { key, dir, projects, containers, space, state }, the active space's first,
// then those with a space, then running ones, then by folder; standalone and k8s last.
export function groups(containers, folders, active) {
  const byKey = new Map();
  for (const c of containers) {
    const key = groupKey(c);
    if (!byKey.has(key)) byKey.set(key, { key, dir: folderOf(c), inferred: Boolean(c.inferred), projects: new Set(), containers: [] });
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
