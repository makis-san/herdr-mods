import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import * as d from "../mods/docker/docker.js";

// Record all strings sent to the GPUI builder, including tooltips and element IDs.
// The test only supplies the host API used during rendering.
function fixture(file, exports) {
  const strings = [];
  let masked = true;
  function element() {
    const el = new Proxy({}, {
      get: (_, method) => (...args) => {
        if (method === "when" && args[0]) args[1](el);
        for (const arg of args) if (typeof arg === "string") strings.push(arg);
        return el;
      },
    });
    return el;
  }
  const host = {
    d, View: class {}, div: element, svg: element, v_flex: element, h_flex: element,
    shared: key => key === "names.hidden" ? masked : undefined, hidden: () => masked,
    theme: () => ({}), home: () => "/home", panes: () => [],
    spaces: () => [{id: "space", name: "private", active: true, folder: "/private"}],
    notify: message => strings.push(JSON.stringify(message)),
  };
  const src = readFileSync(new URL("../mods/" + file, import.meta.url), "utf8")
    .replace(/^import .*;$/gm, "").replace(/^export (default )?/gm, "");
  const api = runInNewContext(src + "\n({" + exports + "})", host);
  return {...api, show() { masked = false; }, output() { return strings.splice(0).join(" "); }};
}

test("Docker masks paths, names, published ports, action targets and failures", () => {
  const f = fixture("docker/main.js", "Docker");
  const panel = Object.assign(new f.Docker(), {
    loaded: true, onlySpace: true, folded: {}, busy: {},
    containers: [{dir: "/private", id: "private-id", name: "private-db", image: "private-image",
      state: "running", status: "Up 3 minutes", ports: "127.0.0.1:43210->5432/tcp"}],
  });
  panel.render();
  const view = f.output();
  assert.match(view, /1 of 1 running.*Group 1.*Container 1/);
  assert.doesNotMatch(view, /private|43210|5432/);
  panel.error = "socket /private";
  panel.render();
  assert.doesNotMatch(f.output(), /private/);
  panel.error = null;
  f.show();
  panel.render();
  assert.match(f.output(), /private-db/);
});

for (const [mod, name] of [["acct", "Accounts"], ["folder-account", "FolderAccount"]]) {
  test(mod + " hides account views and late notifications", () => {
    const f = fixture(mod + "/main.js", name + ",notifyAccount");
    const panel = Object.assign(new f[name](), {title: "private", error: "private"});
    panel.render();
    if (mod === "acct") {
      panel.strip = true;
      panel.render();
    }
    f.notifyAccount({body: "private"});
    const view = f.output();
    assert.match(view, /Turn off Hide Names/);
    if (mod === "acct") assert.match(view, /Accounts hidden/);
    assert.doesNotMatch(view, /private/);
    f.show();
    f.notifyAccount({body: "private"});
    assert.match(f.output(), /private/);
  });
}

test("Hide Names removes shell and job rows, including their tooltips", () => {
  const f = fixture("spaces-sidebar/dev-terminals.js", "devRows,jobRows");
  const space = {id: "s", tabs: [{name: "Run · private", id: "tab"}]};
  const children = [{term: {address: "t12", name: "private"}}];
  const jobs = [{space: "s", title: "private", pid: 321, ports: [43210]}];
  const draw = () => [...f.devRows({}, space, 0, children), ...f.jobRows({}, space, 0, jobs)];
  assert.equal(draw().length, 0);
  assert.equal(f.output(), "");
  f.show();
  assert.equal(draw().length, 3);
  assert.match(f.output(), /43210/);
});
