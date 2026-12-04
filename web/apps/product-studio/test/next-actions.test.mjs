// Unit tests for where the engine's next steps and refusal hints lead (src/api/nextActions.ts).
// Every next action MACH can give (brief.NextActionKinds in apps/mach) and every refusal hint the host
// builds from a refusal's code (hinted in apps/studio/internal/engine/result.go) has a route; the M13 and M14 commands give
// reopen_slice (a ready slice must be reopened first) and reconcile with the target "principles".
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { routeFor, routeForHint } from "../src/api/nextActions.ts";

const run = (name) => JSON.parse(readFileSync(new URL(`../../../fixtures/${name}.json`, import.meta.url), "utf8"));

test("someone else's newer principles: the hint leads to the principles page, not the inbox", () => {
  // Publishing no longer stops for it (never blocked); the next action still offers the choice for a PM who wants theirs.
  assert.equal(run("principle.publish.refused-newer-elsewhere").exit_code, 0);
  assert.deepEqual(routeForHint({ kind: "reconcile", target: "principles" }), { type: "navigate", to: "/principles", label: "Choose a version of the principles" });
  assert.equal(routeForHint({ kind: "reconcile", target: "SLICE-002" }).to, "/inbox", "a slice's newer version is still chosen in the inbox");
});

test("a ready slice refused by a new command leads to the slice, to reopen it", () => {
  const refused = run("slice.mock.add.refused-ready");
  assert.equal(refused.hint.kind, "reopen_slice");
  assert.deepEqual(routeForHint(refused.hint), { type: "navigate", to: `/slices/${refused.hint.target}`, label: `Open ${refused.hint.target} to reopen it` });
});

test("every hint kind the engine names has a route of its own", () => {
  const read = (path) => readFileSync(new URL(`../../../../${path}`, import.meta.url), "utf8");
  const nextActions = /var NextActionKinds = \[\]string\{([^}]*)\}/.exec(read("apps/mach/internal/studio/brief/status.go"))[1];
  const hinted = /var hinted = map\[string\]bool\{([^}]*)\}/.exec(read("apps/studio/internal/engine/result.go"))[1];
  const kinds = [...new Set([...nextActions.matchAll(/"([a-z_]+)"/g)].map((k) => k[1])
    .concat([...hinted.matchAll(/"([a-z-]+)": true/g)].map((k) => k[1].replaceAll("-", "_"))))];
  assert.ok(kinds.includes("reconcile") && kinds.includes("reopen_slice") && kinds.includes("ready_without_mocks"), kinds.join(","));
  assert.ok(kinds.includes("reconcile") && kinds.includes("reopen_slice"), kinds.join(","));
  for (const kind of kinds) {
    // Not an act (M20): AppHint shows the project issues it names as links, and never asks for a route.
    if (kind === "several_projects") continue;
    const route = routeForHint({ kind, target: "SLICE-001" });
    const fallback = routeFor({ kind: "no_such_kind", target: "SLICE-001", title: "", reason: null });
    if (kind !== "mark_ready" && kind !== "finish_ready") assert.notDeepEqual(route, fallback, `${kind} falls through to the default`);
  }
});
