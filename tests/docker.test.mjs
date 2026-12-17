import test from "node:test";
import assert from "node:assert/strict";
import { parsePs, shortPorts, firstPort, groups, spaceFolders, spaceFor, K8S, STANDALONE } from "../mods/docker/docker.js";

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
