// One reading of where a ticket is, on every screen (the owner, 2026-11-29: "it needs to be accurate and
// it's not"). Each screen used to read the cell its own way, so the Line, the drawing, the ticket pane,
// "Needs you" and the cell list disagreed. For every ticket of a real mach-synth history, read from the
// observer as the page reads it, both with its records loaded (the window) and seeded from the
// observer's summary alone, this test asks each screen's own code what it says and requires the same
// station, the same state word and the same round everywhere, and the same answer in both modes.
//
// The fixture: mach-synth --events 14000 --approvals --verifying --stopped --m15, read from
// mach-observer's /api/v1/events, /cells, /slices and /needs for the tickets it names (test/fixtures),
// MACH's list from the observer's stand-in for mach (apps/observer/internal/testkit/standin), which lists
// what mach's decide lists for these tickets (abandon taken out: mach never offers it).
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
const B = await import("../src/line/Board.tsx");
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
    line: { station: L.LINE_STATIONS[row.column].name, beforeMerge: row.beforeMerge, state: row.state, round: row.round, why: row.why, chip: B.markerLabel(row) },
    drawing: { label: D.ticketMark(now).label, activity: sim.activityOf(scene, `cell:${ticket}`).label ?? null },
    pane: { status: V.cellStatusLook(scene, cell).label, lastStage: stages.at(-1)?.word ?? null, list: V.ticketLook(now).label },
    card: need ? `${L.needVerbOf(row, need)} ${ticket}` : null,
    inNeeds: row.state === "person" || row.state === "stopped",
    waiting: sim.waitingForPerson(scene).tickets.includes(ticket),
    stopped: now.state === "stopped" ? S.stoppedView({ ticketId: ticket, cell, sentence: row.why, at: row.since, need }) : null,
  };
}

/** What each ticket is, from the history mach-synth wrote (approvals.go, verifying.go, stopped.go, simulate.go). */
const TRUTH = {
  "SYN-VERIFY1": { state: "working", station: "Verify", word: "Verifying" },
  "SYN-BACK1": { state: "working", station: "Build", word: "Building" },
  "SYN-STOP1": { state: "stopped", station: "Verify", word: "Stopped at Verify" },
  "SYN-STOP2": { state: "working", station: "Build", word: "Building" },
  "SYN-STOP3": { state: "working", station: "Build", word: "Building" },
  "SYN-M15A": { state: "person", station: "Build", word: "Waits for a person: conflict with main" },
  "SYN-M15B": { state: "person", station: "Groom", word: "Waits for the policy's owner", card: "Ask the policy's owner about SYN-M15B" },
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
        // The Line's chip says the one word for a ticket at work or held ("Sent back to Build", never a bare "Held").
        if (s.now.state === "working" || s.now.state === "held") assert.equal(s.line.chip, s.now.word, `${at}: the Line's chip`);
        // "Needs you" lists it when, and only when, a person must act (one definition: sim/now.ts
        // waitingForPerson); everything MACH's list names is in it; its title says what MACH offers.
        assert.equal(s.waiting, s.inNeeds, `${at}: in Needs you`);
        if (needs.tickets.find((t) => t.ticketId === ticket)) assert.ok(s.waiting, `${at}: MACH lists it, so Needs you does`);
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
    for (const key of ["needPerson", "needPersonSlices", "approvalsByPerson", "sentBackByPerson", "merged", "ticketsWorking", "reviewRounds", "blockingFindings", "inLine", "finished"]) assert.equal(cb[key], ca[key], key);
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
    // 0.38.1: one entry for the approval gate, its latest wait (still open here, so nobody has answered it yet).
    assert.deepEqual(row.times.filter((t) => t.person).map((t) => [t.who, t.visits]), [["Person's approval", 2]]);
    const nameless = L.rowOfCell(scene, scene.cells["SYN-APPROVE3"], NOW);
    assert.deepEqual(nameless.times.filter((t) => t.person).map((t) => t.who), ["Person's approval, a person"]);
  } finally {
    sim.clearApprovers();
  }
});

/** Both pages, MACH's list read. */
function both(run) {
  sim.setMachAnswers(needs.tickets);
  try {
    return run(windowed(), seeded());
  } finally {
    sim.setMachAnswers(null);
  }
}

test("a seeded ticket says what a loaded one says: where the time went, what failed, the verdict gate, its sends back, its start", () =>
  both((a, b) => {
    for (const ticket of F.tickets) {
      const ca = a.cells[ticket];
      const cb = b.cells[ticket];
      const ra = L.rowOfCell(a, ca, NOW);
      const rb = L.rowOfCell(b, cb, NOW);
      // Where the time went: the same visits (a refusal of another round is no build, either way).
      assert.deepEqual(rb.times.map((t) => `${t.column}${t.rework ? "+" : ""}`), ra.times.map((t) => `${t.column}${t.rework ? "+" : ""}`), `${ticket}: where the time went`);
      assert.deepEqual(rb.sentBack, ra.sentBack, `${ticket}: back to Build`);
      // A stopped ticket's time ends where it stopped, as its Stages do (the refusal of another round is no build).
      const nowA = sim.ticketNow(a, ca);
      if (nowA.state === "stopped") assert.equal(L.LINE_STATIONS[ra.times.at(-1).column].name, nowA.stationName, `${ticket}: where the time went ends where it stopped`);
      // What failed, from the records alone (MACH's list aside): the same items.
      if (sim.ticketNow(a, ca).state === "stopped") {
        const fa = S.stoppedView({ ticketId: ticket, cell: ca, sentence: "", at: null, need: null }).failed.map((f) => f.id);
        const fb = S.stoppedView({ ticketId: ticket, cell: cb, sentence: "", at: null, need: null }).failed.map((f) => f.id);
        if (sim.ticketNow(a, ca).stationName === "Verify") assert.ok(fa.length > 0, `${ticket}: what failed, loaded`);
        assert.deepEqual(fb, fa, `${ticket}: what failed, seeded`);
      }
      // The verdict gate of each decided verification, and its checks.
      for (const v of ca.verifications.filter((x) => x.decidedAt !== null)) {
        const ga = a.gates[sim.gateId(ticket, "verification", v.round)];
        const gb = b.gates[sim.gateId(ticket, "verification", v.round)];
        assert.equal(gb?.state, ga?.state, `${ticket} round ${v.round}: the verdict gate`);
        const vb = cb.verifications.find((x) => x.round === v.round && x.decidedAt !== null);
        assert.equal(vb?.checks.filter((k) => k.result === "pass").length, new Set(v.checks.filter((k) => k.result === "pass").map((k) => k.targetId)).size, `${ticket} round ${v.round}: checks passed`);
      }
      // A start is shown where the summary gives one: never "start not recorded" beside it.
      if (cb.visits.length) assert.notEqual(cb.meta.start, "unknown", `${ticket}: its start, seeded`);
    }
  }));

test("one risk per ticket: the Line, the plan, the review panel and the full record say the same", () =>
  both((a, b) => {
    for (const scene of [a, b]) {
      for (const ticket of F.tickets) {
        const cell = scene.cells[ticket];
        const row = L.rowOfCell(scene, cell, NOW);
        const said = new Set([row.risk, cell.plan?.risk ?? null, ...cell.reviews.map((r) => r.risk)].filter(Boolean));
        assert.ok(said.size <= 1, `${ticket}: one risk, not ${[...said].join(" and ")}`);
      }
    }
  }));

test("back to Build counts as the round does: from the last time a person started or carried the work on", () =>
  both((a, b) => {
    for (const scene of [a, b]) {
      for (const ticket of F.tickets) {
        const row = L.rowOfCell(scene, scene.cells[ticket], NOW);
        // Each send-back starts the next round: never more send-backs than rounds after the first.
        assert.ok((row.sentBack?.times ?? 0) <= Math.max(0, (row.round ?? 1) - 1), `${ticket}: back to Build ${row.sentBack?.times} times in round ${row.round}`);
      }
    }
  }));

test("one count of what waits for a person, for the band, the Line's list and the Floor", () =>
  both((a, b) => {
    for (const scene of [a, b]) {
      const w = sim.waitingForPerson(scene);
      const lineNeeds = L.lineModel(scene, NOW).needs.map((r) => r.ticketId);
      assert.deepEqual([...lineNeeds].sort(), [...w.tickets, ...w.slices].sort(), "the Line's list is the one count");
      assert.equal(sim.floorCounts(scene).needPerson, w.tickets.length, "the Floor's count");
      for (const t of needs.tickets) assert.ok(w.tickets.includes(t.ticketId), `${t.ticketId}: MACH lists it`);
    }
  }));

test("nothing recorded for a while: only what the records and the status say, never that the Factory stopped", () =>
  both((a) => {
    const working = F.tickets.filter((t) => sim.ticketNow(a, a.cells[t]).state === "working");
    assert.ok(working.length >= 3, "the history leaves tickets at work");
    const [held, ...rest] = working;
    const silent = (over) => ({ since: lastAt, running: false, runLive: false, claimed: new Set(), ...over });
    // The rule: ten minutes with no record; what runs is MACH's own status, and the claims are claim.json's.
    assert.equal(sim.recordSilenceFrom({ running: false, lastRecordAt: lastAt, wallNow: lastAt + 60_000 }), null, "recorded a minute ago: as recorded");
    const s0 = sim.recordSilenceFrom({ running: false, claims: [{ ticketId: held }], lastRecordAt: lastAt, wallNow: lastAt + 11 * 60_000 });
    assert.deepEqual([s0.since, s0.running, s0.runLive, [...s0.claimed]], [lastAt, false, false, [held]]);
    const s1 = sim.recordSilenceFrom({ running: true, heartbeatFresh: true, lastRecordAt: lastAt, wallNow: lastAt + 11 * 60_000 });
    assert.deepEqual([s1.running, s1.runLive], [true, true]);
    assert.equal(sim.recordSilenceFrom({ running: null, lastRecordAt: lastAt, wallNow: lastAt + 11 * 60_000 }).running, null, "not known: never 'no Factory'");
    const words = [];
    const read = (silence) => {
      sim.setRecordSilence(silence);
      const scene = windowed();
      return (t) => {
        const now = sim.ticketNow(scene, scene.cells[t]);
        const row = L.rowOfCell(scene, scene.cells[t], lastAt + 14 * 60_000);
        words.push(now.word, row.why, B.underWords(row, lastAt + 14 * 60_000) ?? "", sim.activityOf(scene, `cell:${t}`).reason);
        return { scene, now, row };
      };
    };
    try {
      // 1. No Factory runs here and nobody holds the ticket: what the station was doing at the last record, and that no Factory runs now.
      let at = read(silent({ claimed: new Set(rest) }));
      let { scene, now, row } = at(held);
      assert.equal(now.state, "held", "nothing is at work on it");
      assert.equal(now.word, `${now.wasDoing} at the last record`);
      // The chip says what it was doing, whole (never cut); the line under it says when: "last record 17 d ago".
      assert.equal(B.markerLabel(row), now.wasDoing, "the Line's chip");
      assert.match(B.underWords(row, scene.now ?? Date.now()) ?? "", /^last record |^at the last record$/);
      assert.match(row.why, /at the last record, .+ ago\. No Factory supervisor is running now\.$/);
      assert.equal(D.ticketMark(now).state, "stale", "drawn as last seen, never breathing");
      assert.equal(sim.runningExecutionCount(scene), 0, "no run is at work");
      // 2. A person runs a ticket in Claude Code (/mach <ticket>), with no supervisor: its claim says someone may be at work.
      for (const t of rest) {
        ({ now, row } = at(t));
        assert.equal(now.state, "working", `${t}: a person holds it, so it may be at work`);
        assert.equal(now.quietSince, lastAt);
        assert.equal(now.live, false, `${t}: no run known live`);
        assert.equal(B.markerLabel(row), now.word);
        assert.equal(B.underWords(row, lastAt + 14 * 60_000), "nothing recorded for 14 min");
        assert.match(row.why, /Nothing recorded for 14 min\.$/);
        assert.equal(D.ticketMark(now).state, "stale", `${t}: not breathing`);
      }
      assert.equal(sim.floorCounts(scene).ticketsWorking, rest.length, "the tickets a person holds count as at work, the other not");
      // 3. A supervised Factory whose builder is in one long tool call: a live supervisor keeps the present tense.
      at = read(silent({ running: true, runLive: true }));
      for (const t of working) {
        ({ scene, now, row } = at(t));
        assert.equal(now.state, "working", `${t}: a Factory runs`);
        assert.equal(now.live, sim.runningExecutionOf(scene, t) !== null, `${t}: breathes only where its run is known live`);
        assert.equal(B.underWords(row, lastAt + 14 * 60_000), "nothing recorded for 14 min");
      }
      // 4. The page cannot tell whether a Factory runs: as recorded, with how long nothing has been.
      at = read(silent({ running: null }));
      for (const t of working) assert.equal(at(t).now.state, "working", `${t}: cannot tell`);
      // Never a cause MACH did not record.
      for (const w of words) assert.doesNotMatch(w, /Factory stopped|when the Factory|has stopped|was stopped/, w);
    } finally {
      sim.setRecordSilence(null);
    }
    const scene = windowed();
    for (const t of working) {
      const now = sim.ticketNow(scene, scene.cells[t]);
      assert.equal(now.state, "working", `${t}: records recent: at work`);
      assert.equal(now.live, undefined, `${t}: and breathing`);
    }
  }));

test("a person's approval reads as what it is: approved and ready to merge, never 'moves on to merge'", () => {
  const approved = events.filter((e) => e.type === "station.exited" && e.data.station === "human-approval" && e.data.outcome === "approved");
  assert.ok(approved.length > 0);
  for (const e of approved) {
    const words = sim.describeV3(e);
    assert.doesNotMatch(words, /moves on to merge/);
    assert.match(words, /^A person approved .+: it is ready to merge\.$/);
  }
});
