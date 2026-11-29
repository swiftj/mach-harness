// One reading of where a ticket is, on every screen (the owner, 2026-11-29: "it needs to be accurate and
// it's not"). Each screen used to read the cell its own way, so the Line, the drawing, the ticket pane,
// "Needs you" and the cell list disagreed. For every ticket of a real mach-synth history, read from the
// observer as the page reads it, both with its records loaded (the window) and seeded from the
// observer's summary alone, this test asks each screen's own code what it says and requires the same
// station, the same state word and the same round everywhere, and the same answer in both modes.
//
// The fixture: mach-synth --events 14000 --approvals --verifying --stopped --m15, read from
// mach-observer's /api/v1/events, /cells, /slices and /needs for the tickets it names (test/fixtures).
import "./_render.mjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import { sim, live } from "./_load.mjs";

const L = await import("../src/line/model.ts");
const N = await import("../src/needs/model.ts");
const S = await import("../src/stopped/model.ts");
const V = await import("../src/shell/vocab.ts");
const D = await import("../src/atlas/derive.ts");
const F = JSON.parse(gunzipSync(readFileSync(new URL("./fixtures/synth-tickets.json.gz", import.meta.url))).toString("utf8"));

const events = F.events.map((e) => sim.parseV3(e)).filter(Boolean);
const lastAt = Math.max(...events.map((e) => e.time.order_ms));
const NOW = lastAt + 60_000;
const needs = N.readNeeds(F.needs);

/** The page with every record of these tickets loaded. */
function windowed() {
  const log = live.createLiveLog();
  log.ingest(events);
  return log.head();
}

/** The page with none of their records: everything from the observer's summary (the cell list), as a large history starts. */
function seeded() {
  const state = live.readSnapshotState({ slices: F.slices, cells: F.cells, executions: [], history: null });
  const seed = live.untouched(state, []);
  const log = live.createLiveLog();
  log.ingest([live.clientEvent("client.snapshot_applied", 1, lastAt, { cursor: "", generation: "g", state: seed })]);
  return log.head();
}

/** What every screen says of one ticket. */
function screens(scene, ticket) {
  const cell = scene.cells[ticket];
  assert.ok(cell, `${ticket}: the page holds it`);
  const now = sim.ticketNow(scene, cell);
  const row = L.lineModel(scene, NOW).rows.find((r) => r.ticketId === ticket);
  const need = needs.tickets.find((t) => t.ticketId === ticket) ?? null;
  const stages = sim.ticketStages(scene, cell);
  return {
    now,
    line: { station: L.LINE_STATIONS[row.column].name, beforeMerge: row.beforeMerge, state: row.state, round: row.round, why: row.why },
    drawing: { label: D.ticketMark(now).label, activity: sim.activityOf(scene, `cell:${ticket}`).label ?? null },
    pane: { status: V.cellStatusLook(scene, cell).label, lastStage: stages.at(-1)?.word ?? null, list: V.ticketLook(now).label },
    card: need ? `${L.needVerbOf(row, need)} ${ticket}` : null,
    inNeeds: row.state === "person" || row.state === "stopped",
    stopped: now.state === "stopped" ? S.stoppedView({ ticketId: ticket, cell, sentence: row.why, at: row.since, need }) : null,
  };
}

/** What each ticket is, from the history mach-synth wrote (approvals.go, verifying.go, stopped.go, simulate.go). */
const TRUTH = {
  "SYN-VERIFY1": { state: "working", station: "Verify", word: "Verifying" },
  "SYN-BACK1": { state: "working", station: "Build", word: "Building" },
  "SYN-STOP1": { state: "stopped", station: "Verify", word: "Stopped at Verify" },
  "SYN-STOP2": { state: "working", station: "Build", word: "Building" },
  "SYN-006": { state: "stopped", station: "Review", word: "Stopped at Review" },
  "SYN-011": { state: "person", station: "Person's approval", word: "Waiting for a person's approval", card: "Approve or send back SYN-011" },
  "SYN-SENDBACK1": { state: "person", station: "Person's approval", word: "Waiting for a person's approval", card: "Approve or send back SYN-SENDBACK1" },
  "SYN-SENDBACK2": { state: "held", station: "Build", word: "Sent back to Build" },
  "SYN-APPROVE1": { state: "person", station: "Merge", word: "Approved, waiting for a person to merge it", card: "Merge SYN-APPROVE1" },
  "SYN-APPROVE2": { state: "person", station: "Merge", word: "Approved, waiting for a person to merge it", card: "Merge SYN-APPROVE2" },
  "SYN-APPROVE3": { state: "person", station: "Merge", word: "Approved, waiting for a person to merge it", card: "Merge SYN-APPROVE3" },
};

for (const [mode, sceneOf] of [["with its records", windowed], ["seeded from the observer's summary", seeded]]) {
  test(`every screen says the same of each ticket, ${mode}`, () => {
    sim.setMachAnswers(needs.tickets);
    try {
      const scene = sceneOf();
      for (const ticket of F.tickets) {
        const s = screens(scene, ticket);
        const want = TRUTH[ticket];
        const at = `${ticket} (${mode})`;
        // The one reading is right.
        assert.equal(s.now.state, want.state, `${at}: state`);
        assert.equal(s.now.stationName, want.station, `${at}: station`);
        assert.equal(s.now.word, want.word, `${at}: word`);
        // The Line stands it at the same station, in the same state, at the same round.
        assert.equal(s.line.state, s.now.state, `${at}: the Line's state`);
        assert.equal(s.line.beforeMerge ? "Person's approval" : s.line.station, want.station === "Person's approval" ? "Person's approval" : want.station, `${at}: the Line's station`);
        assert.equal(s.line.round, s.now.round, `${at}: the Line's round`);
        // The drawing, the pane's status, its Stages list and the cell list say the same word.
        assert.equal(s.drawing.label, s.now.word, `${at}: the drawing's label`);
        assert.equal(s.drawing.activity, s.now.word, `${at}: the drawing's mast`);
        assert.equal(s.pane.status, s.now.word, `${at}: the pane's status`);
        assert.equal(s.pane.list, s.now.word, `${at}: the cell list`);
        if (s.pane.lastStage !== null) assert.equal(s.pane.lastStage, s.now.word, `${at}: the pane's Stages list ends with what is happening now`);
        // "Needs you" lists it when, and only when, a person must act; its title says what MACH offers.
        assert.equal(s.inNeeds, Boolean(needs.tickets.find((t) => t.ticketId === ticket)), `${at}: in Needs you`);
        if (want.card) assert.equal(s.card, want.card, `${at}: the card's title`);
        // A stopped ticket names one station, and its round, as every other screen does.
        if (s.stopped) {
          assert.equal(s.stopped.station, want.station, `${at}: the stopped panel's station`);
          assert.equal(s.stopped.round, s.now.round, `${at}: the stopped panel's round`);
        }
      }
    } finally {
      sim.setMachAnswers(null);
    }
  });
}

test("a ticket reads the same whether its records are loaded or it was seeded from the observer's summary", () => {
  sim.setMachAnswers(needs.tickets);
  try {
    const a = windowed();
    const b = seeded();
    for (const ticket of F.tickets) {
      const x = screens(a, ticket);
      const y = screens(b, ticket);
      for (const key of ["state", "stationName", "word", "round", "ask", "held", "sentBackBy", "merges"]) assert.equal(y.now[key], x.now[key], `${ticket}: ${key}`);
      assert.equal(y.now.decision?.decision ?? null, x.now.decision?.decision ?? null, `${ticket}: the last person's answer`);
      assert.equal(y.line.why, x.line.why, `${ticket}: the Line's sentence`);
      assert.equal(y.card, x.card, `${ticket}: the card's title`);
    }
    // The counts the Floor and the Line show, for these tickets.
    const ca = sim.floorCounts(a);
    const cb = sim.floorCounts(b);
    for (const key of ["needPerson", "approvalsByPerson", "sentBackByPerson", "merged", "ticketsWorking"]) assert.equal(cb[key], ca[key], key);
  } finally {
    sim.setMachAnswers(null);
  }
});

test("asked twice of the same scene, the reading is the same object (a React selector must not loop)", () => {
  const scene = windowed();
  for (const ticket of F.tickets) {
    const cell = scene.cells[ticket];
    const copy = { ...cell };
    assert.equal(sim.ticketNow(scene, cell), sim.ticketNow(scene, cell), ticket);
    assert.equal(sim.ticketNow(scene, copy), sim.ticketNow(scene, copy), `${ticket}: a view's copy`);
    assert.equal(sim.ticketStages(scene, copy), sim.ticketStages(scene, copy), `${ticket}: its Stages`);
  }
});

test("the approval gate's wait is one moment: the gate, the ticket pane, the Line and the record of reaching it", () => {
  const scene = windowed();
  const cell = scene.cells["SYN-SENDBACK1"];
  const reached = [...cell.visits].reverse().find((v) => v.station === "human-approval");
  const gate = scene.gates[sim.gateId("SYN-SENDBACK1", "human-approval")];
  assert.equal(gate.openedAt, reached.enteredAt, "the gate pane's 'Waiting since'");
  assert.equal(sim.ticketNow(scene, cell).since, reached.enteredAt, "the ticket pane and the Line");
  assert.equal(sim.ticketStages(scene, cell).at(-1).at, reached.enteredAt, "the Stages list");
});

test("a person's answer is named where it is listed; with no name recorded, 'a person'", () => {
  sim.setApprovers("SYN-SENDBACK1", [{ round: 1, repeat: 0, decision: "sent-back", by: "Sam Rivera", note: null, at: null }]);
  try {
    const scene = windowed();
    const row = L.rowOfCell(scene, scene.cells["SYN-SENDBACK1"], NOW);
    assert.match(row.why, /^Sam Rivera sent it back in round 1\. /);
    assert.deepEqual(row.times.filter((t) => t.person).map((t) => t.who), ["Person's approval, Sam Rivera", "Person's approval"]);
    const nameless = L.rowOfCell(scene, scene.cells["SYN-APPROVE3"], NOW);
    assert.deepEqual(nameless.times.filter((t) => t.person).map((t) => t.who), ["Person's approval, a person"]);
  } finally {
    sim.clearApprovers();
  }
});
