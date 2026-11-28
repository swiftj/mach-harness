// Unit tests for "Stop Product Studio" (src/api/hostStop.ts, src/shared/StopStudio.tsx, src/Layout.tsx): shown only when
// the host offers it, the request carries the session's CSRF token like every write, and the stopped page says how to
// open Product Studio again with the command of this install.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { canStopHost, HOST_STOP_PATH, openCommand, requestHostStop, stoppedWords } from "../src/api/hostStop.ts";

const project = { csrf_token: "tok-1", capabilities: { interview: true, continue_command: "/mach-studio continue", host_stop: true } };
const plugin = { csrf_token: "tok-2", capabilities: { continue_command: "/mach:studio continue", host_stop: true } };

const answering = (status, json, calls = []) => async (url, init) => {
  calls.push({ url, init });
  return { status, json: async () => json };
};

test("the control is offered only when the host says the page may stop it", () => {
  assert.equal(canStopHost(project), true);
  assert.equal(canStopHost({ capabilities: { interview: true } }), false);
  assert.equal(canStopHost({ capabilities: { host_stop: "yes" } }), false);
  assert.equal(canStopHost(null), false);
});

test("the stopped page names the command of this install", () => {
  assert.equal(stoppedWords(project), "Product Studio is stopped. /mach-studio in Claude Code opens it again.");
  assert.equal(stoppedWords(plugin), "Product Studio is stopped. /mach:studio in Claude Code opens it again.");
  assert.equal(openCommand({ capabilities: {} }), "/mach-studio");
});

test("the request is a same-origin JSON POST with the session's CSRF token", async () => {
  const calls = [];
  const result = await requestHostStop(project, answering(202, { ok: true, data: { stopping: true } }, calls));
  assert.deepEqual(result, { ok: true });
  assert.equal(calls.length, 1);
  const { url, init } = calls[0];
  assert.equal(url, HOST_STOP_PATH);
  assert.equal(url, "/api/host/stop");
  assert.equal(init.method, "POST");
  assert.equal(init.headers["X-MACH-CSRF"], "tok-1");
  assert.equal(init.headers["Content-Type"], "application/json");
  assert.equal(init.credentials, "same-origin");
  assert.equal(init.body, "{}");
});

test("a refusal comes back in the host's own words; no answer says the terminal command", async () => {
  assert.deepEqual(await requestHostStop(project, answering(403, { ok: false, error: { kind: "unauthorized", message: "The CSRF token is missing." } })),
    { ok: false, message: "The CSRF token is missing." });
  assert.deepEqual(await requestHostStop(plugin, async () => { throw new TypeError("Failed to fetch"); }),
    { ok: false, message: "Product Studio did not answer. /mach:studio stop in Claude Code stops it." });
  const calls = [];
  assert.equal((await requestHostStop({ capabilities: { host_stop: true } }, answering(202, {}, calls))).ok, false);
  assert.equal(calls.length, 0, "nothing is sent without a token");
});

test("the control sits quietly in the More menu, asks first, and the page is replaced once stopped", () => {
  const layout = readFileSync(new URL("../src/Layout.tsx", import.meta.url), "utf8");
  const control = readFileSync(new URL("../src/shared/StopStudio.tsx", import.meta.url), "utf8");
  assert.match(layout, /footer=\{[\s\S]*<StopStudio session=\{session\.data\} onStopped=\{\(\) => setStopped\(true\)\} \/>/);
  assert.match(layout, /if \(stopped\) return <StudioStopped session=\{session\.data\} \/>;/);
  assert.match(control, /<Button variant="ghost" size="sm"/, "a quiet control, not a primary button");
  assert.match(control, /<ConfirmDialog[\s\S]*title="Stop Product Studio\?"[\s\S]*confirmLabel="Stop Product Studio"/);
  assert.doesNotMatch(control + layout, /—/, "no em dashes");
});
