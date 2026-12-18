import test from "node:test";
import assert from "node:assert/strict";
import { parsePs, shortPorts, firstPort, panelData, groups, spaceFolders, spaceFor, K8S, STANDALONE } from "../mods/docker/docker.js";

test("project directories separate worktrees that share a Compose name", () => {
  const data = [
    { dir: "/repo", name: "web", state: "running", project: "local" },
    { dir: "/repo", name: "db", state: "exited", project: "local" },
    { dir: "/repo/branch", name: "web", state: "running", project: "local" },
    { name: "k8s_job", state: "running" }, { name: "scratch", state: "exited" }
  ];
  const items = parsePs("warning\n{broken\n" + data.map(c => JSON.stringify({id:c.name, ...c})).join("\n"));
  const roots = spaceFolders([{id:"project", folder:"/repo"}, {id:"branch", folder:"/repo/branch"}], [], "/home");
  const list = groups(items, roots, "project");
  assert.equal(list.length, 4);
  assert.equal(list[0].state, "partial");
  assert.equal(list[1].space, "branch");
  assert.deepEqual(list.slice(2).map(g => g.key), [STANDALONE, K8S]);
});

test("home and remote tabs cannot claim local projects", () => {
  const roots = spaceFolders([{id:"local", folder:"/user"}, {id:"server", machine:"remote", folder:"/app"}],
    [{space:"local", cwd:"/work/app"}], "/user");
  assert.equal(spaceFor("/user/demo", roots), null);
  assert.equal(spaceFor("/app", roots), null);
  assert.equal(spaceFor("/work/app2", roots), null);
  assert.equal(spaceFor("/work/app/backend", roots), "local");
});

test("published ports are deduplicated and browser links use TCP", () => {
  const ports = "0.0.0.0:8080->80/tcp, [::]:8080->80/tcp, 6379/tcp";
  assert.deepEqual(shortPorts(ports), ["8080→80"]);
  assert.equal(firstPort(ports), 8080);
  assert.equal(firstPort("0.0.0.0:53->53/udp"), null);
});

const folders = [
  { space: "app", folder: "/work/app" },
  { space: "nested", folder: "/work/app/infra" },
  { space: "sibling", folder: "/work/app-dev" },
];
const names = view => view.list.flatMap(g => g.containers.map(c => c.name)).sort();

test("This space uses the space root, independent of unrelated tab directories", () => {
  const roots = spaceFolders([{id: "app", folder: "/work//app/./"}],
    [{space: "app", cwd: "/work/other"}], "/user");
  assert.deepEqual(roots, [folders[0]]);
  assert.equal(spaceFor("/work", roots), null);
  assert.equal(spaceFor("/work/other", roots), null);
});

test("folder scope includes nested spaces once and excludes parents, siblings and escapes", () => {
  const items = [
    { name: "web", dir: "/work/app", state: "running" },
    { name: "db", dir: "/work/app/infra/db/", state: "exited" },
    { name: "parent", dir: "/work", state: "running" },
    { name: "sibling", dir: "/work/app-dev", state: "running" },
    { name: "other", dir: "/work/app/../other", state: "running" },
    { name: "no-path", state: "running" },
    { name: "k8s_pod", state: "running" },
  ];
  const parent = panelData(items, folders, "app");
  assert.deepEqual(names(parent), ["db", "web"]);
  assert.equal(parent.total, 2);
  assert.equal(parent.running, 1);
  assert.deepEqual(names(panelData(items, folders, "nested")), ["db"]);
  assert.deepEqual(names(panelData(items, folders, "sibling")), ["sibling"]);
  assert.equal(panelData(items, folders, "remote").total, 0);
  const all = panelData(items, folders, "app", false);
  assert.equal(all.total, 6);
  assert.equal(all.running, 5);
  assert.equal(all.list.find(g => g.dir === "/work/app/infra/db").space, "nested");
  assert.equal(panelData(items, folders, "app", false, false).total, 7);
});

test("Compose config and Dev Container labels map to the project folder", () => {
  const items = [
    { name: "compose", files: "/work/app/api/compose.yml,/work/app/api/extra.yml" },
    { name: "dev", dev: "/work/app/.devcontainer" },
    { name: "external", dir: "/work/other", files: "/work/app/compose.yml", binds: ["/work/app"] },
    { name: "relative", files: "compose.yml" },
  ];
  assert.deepEqual(names(panelData(items, folders, "app")), ["compose", "dev"]);
});

test("bind sources match on directory boundaries without duplicating a container", () => {
  const items = [
    { name: "multi", binds: ["/work/app/infra/api", "/work/app/data", "/work/app-dev/config", null] },
    { name: "named", binds: ["volume"] },
    { name: "root", binds: ["/work"] },
    { name: "k8s_pod", binds: ["/work/app"] },
  ];
  for (const id of ["app", "nested", "sibling"]) {
    const view = panelData(items, folders, id);
    assert.deepEqual(names(view), ["multi"]);
    assert.equal(view.list[0].inferred, true);
    assert.equal(view.list[0].space, id);
  }
  assert.deepEqual(names(panelData(items, folders, "app", false)), ["multi", "named", "root"]);
  assert.equal(items[0].dir, undefined);
});
