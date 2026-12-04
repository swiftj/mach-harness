// 0.38.1: a time on the Factory Floor counts from the latest start, never from an older one. A wait for a
// person counts from when a person last unparked the ticket or carried it on; work at an open station counts
// from the latest unbroken stretch of it, and shows no running time when no agent has been at work for a
// while; "Where the time went" lists each station once, its latest visit; a station's typical time takes one
// length per ticket, its latest finished visit there.
import "./_render.mjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { sim, live } from "./_load.mjs";
import { ev, finalize } from "./fixtures/v3.mjs";

const L = await import("../src/line/model.ts");
const B = await import("../src/line/Board.tsx");

const T0 = Date.UTC(2026, 11, 3, 9, 0, 0);
const MIN = 60_000;

function history(steps) {
  const out = [];
  let seq = 0;
  let iseq = 0;
  const intake = (type, t, ids, data) => out.push(ev(type, { stream: "intake-log", key: "i:k", seq: ++iseq, t, ids: { project_id: "p", ...ids }, data }));
  const life = (type, station, visit, t, data) =>
    out.push(ev(type, { stream: "cell-lifecycle", key: "c:17:aa11bb22", seq: ++seq, t, ids: { ticket_id: "17", slice_id: "SLICE-017", cell_instance: "aa11bb22", visit_id: `17/${visit}`, station, round: 1 }, entities: ["cell:17", `station:17/${station}`, `visit:17/${visit}`], data }));
  intake("slice.materialized", T0, { slice_id: "SLICE-017", ticket_id: "17" }, { digest: "a", adopted: false, dependencies: [], reissued: null, title: "Sign in with the company identity service" });
  steps({ intake, life });
  return finalize(out);
}

const entered = (life, visit, t) => life("station.entered", "build", visit, t, { station: "build", stage: "building", action: "build", resumed: false, unclosed_visit: null, head: null, counts: {} });
const exited = (life, visit, t, ms) => life("station.exited", "build", visit, t, { station: "build", outcome: "built", stage: "built", duration_ms: ms, closed_by: null, head: null, counts: {} });

const sceneOf = (events) => {
  sim.setMachAnswers(null);
  sim.setMachParked(null);
  sim.clearParkedRecords();
  const log = sim.createSceneLog({ definitions: live.LIVE_DEFINITIONS, provenance: sim.provenance("live") });
  log.ingest(events);
  return log.head();
};

/** The same scene with ticket 17 changed (a new scene object, so nothing answered before is reused). */
const withCell = (scene, patch) => ({ ...scene, cells: { ...scene.cells, 17: { ...scene.cells["17"], ...patch } } });
const agent = (id, startedAt, finishedAt) => ({ id, ticketId: "17", station: "build", status: finishedAt === null ? "running" : "done", startedAt, finishedAt });

test("a wait for a person counts from when a person last unparked the ticket, not from what first began the wait", () => {
  const scene = sceneOf(
    history(({ intake, life }) => {
      entered(life, "build#1", T0 + 5 * MIN);
      exited(life, "build#1", T0 + 9 * MIN, 4 * MIN);
      intake("human.required", T0 + 10 * MIN, { ticket_id: "17", slice_id: "SLICE-017" }, { reason: "It is approved. A person merges it.", needs: "merge" });
      life("ticket.parked", "build", "build#2", T0 + 30 * 60 * MIN, { by_role: "person", via: "terminal", stage: "built", reason_given: true });
      life("ticket.unparked", "build", "build#2", T0 + 31 * 60 * MIN, { by_role: "person", via: "terminal", how: "named" });
    }),
  );
  assert.equal(scene.cells["17"].unparkedAt, T0 + 31 * 60 * MIN);
  const now = sim.ticketNow(scene, scene.cells["17"]);
  assert.equal(now.state, "person");
  assert.equal(now.since, T0 + 31 * 60 * MIN, "an hour ago, when it was taken up again; not 31 hours ago");
  const older = withCell(scene, { unparkedAt: null });
  assert.equal(sim.ticketNow(older, older.cells["17"]).since, T0 + 10 * MIN, "never unparked: from what began the wait, as before");
});

test("a ticket the records say was unparked is parked where MACH's own list says so", () => {
  const scene = sceneOf(
    history(({ life }) => {
      entered(life, "build#1", T0 + 5 * MIN);
      exited(life, "build#1", T0 + 9 * MIN, 4 * MIN);
      life("ticket.parked", "build", "build#2", T0 + 10 * MIN, { by_role: "person", via: "terminal", stage: "built", reason_given: true });
      life("ticket.unparked", "build", "build#2", T0 + 20 * MIN, { by_role: "person", via: "terminal", how: "named" });
    }),
  );
  assert.notEqual(sim.ticketNow(scene, scene.cells["17"]).state, "parked");
  sim.setMachParked([{ ticketId: "17", summary: "Dana parked it.", options: [{ key: "unpark" }] }]);
  try {
    assert.equal(sim.ticketNow(scene, scene.cells["17"]).state, "parked");
  } finally {
    sim.setMachParked(null);
  }
});

test("work at a station left open counts from the latest stretch of work, and shows no running time once no agent is at work", () => {
  const base = sceneOf(history(({ life }) => entered(life, "build#1", T0 + 5 * MIN)));
  assert.equal(sim.ticketNow(base, base.cells["17"]).since, T0 + 5 * MIN, "no agent recorded: from when the station opened, as before");

  // A builder four hours ago, then nothing, then a builder that started 40 minutes before `now`.
  const now = T0 + 300 * MIN;
  const atWork = withCell(base, { agents: { a1: agent("a1", T0 + 6 * MIN, T0 + 20 * MIN), a2: agent("a2", T0 + 260 * MIN, null) } });
  const working = sim.ticketNow(atWork, atWork.cells["17"]);
  assert.equal(working.state, "working");
  assert.equal(working.since, T0 + 260 * MIN, "from the builder at work now, not from the visit opened hours before");
  assert.equal(working.idleSince, undefined);
  const row = L.rowOfCell(atWork, atWork.cells["17"], now);
  assert.match(B.underWords(row, now), /^for 40 min/);
  assert.equal(row.times.at(-1).ms, 40 * MIN, "the same length in 'Where the time went'");

  // Builders one after another with short breaks are one stretch.
  const inTurn = withCell(base, { agents: { a1: agent("a1", T0 + 250 * MIN, T0 + 262 * MIN), a2: agent("a2", T0 + 264 * MIN, T0 + 280 * MIN), a3: agent("a3", T0 + 281 * MIN, null) } });
  assert.equal(sim.ticketNow(inTurn, inTurn.cells["17"]).since, T0 + 250 * MIN);

  // The last builder ended and none started: no running time once that has lasted a while.
  const ended = withCell(base, { agents: { a1: agent("a1", T0 + 250 * MIN, T0 + 270 * MIN) } });
  const idle = sim.ticketNow(ended, ended.cells["17"]);
  assert.equal(idle.idleSince, T0 + 270 * MIN);
  const idleRow = L.rowOfCell(ended, ended.cells["17"], now);
  assert.match(B.underWords(idleRow, now), /^no agent at work for 30 min/);
  assert.match(B.underWords(L.rowOfCell(ended, ended.cells["17"], T0 + 272 * MIN), T0 + 272 * MIN), /^for 22 min/, "a short break between builders keeps its time");
});

test("where the time went lists a station once, its latest visit; a typical time takes each ticket's latest finished visit", () => {
  const scene = sceneOf(
    history(({ life }) => {
      entered(life, "build#1", T0 + 5 * MIN);
      exited(life, "build#1", T0 + 245 * MIN, 240 * MIN);
      entered(life, "build#2", T0 + 250 * MIN);
      exited(life, "build#2", T0 + 262 * MIN, 12 * MIN);
    }),
  );
  const times = L.stationTimes(scene.cells["17"], T0 + 300 * MIN);
  assert.equal(times.length, 1);
  assert.deepEqual({ ms: times[0].ms, visits: times[0].visits, rework: times[0].rework, basis: times[0].basis }, { ms: 12 * MIN, visits: 2, rework: true, basis: "measured" });
  const build = L.stationStats(scene, [])[2];
  assert.deepEqual({ typicalMs: build.typicalMs, sample: build.sample }, { typicalMs: 12 * MIN, sample: 1 }, "the four-hour visit that was sent back does not count");
});

test("High risk says what it means from the start until a person has approved it", () => {
  assert.equal(L.highRiskWords({ risk: "Medium", state: "working" }), null);
  assert.match(L.highRiskWords({ risk: "High", state: "working" }, { ask: null, decision: null }), /^High risk: a person must approve it after review, before it can merge\./);
  assert.match(L.highRiskWords({ risk: "High", state: "person" }, { ask: "approve", decision: null }), /waits for a person's approval now/);
  assert.match(L.highRiskWords({ risk: "High", state: "held" }, { ask: null, decision: { decision: "approved", name: "Sam Rivera" } }), /^High risk: Sam Rivera approved it/);
  assert.equal(L.highRiskWords({ risk: "High", state: "landed" }), null);
  const scene = sim.fixtureLog(sim.SCENARIO).sceneAt(1_000_000);
  const row = L.rowOfCell(scene, scene.cells["132"], 1_000_000);
  assert.ok(row.riskNote && row.riskNote.startsWith("High risk:"), "the sample's High-risk ticket carries it on its row");
});
