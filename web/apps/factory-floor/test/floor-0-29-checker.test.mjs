// 0.29.0, the independent checker's findings on `mach-synth --stopped` data: a carried-on ticket reads
// this run only; no code reaches text; the feed names a ticket once; the stopped pane says each thing
// once; the epic fact reads as words; a landed ticket's box, station and words agree; "Needs you" is
// capped; a ticket whose window holds no opening record is still shown; the Evidence Tracker counts
// this run's rounds from 1.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { sim, live } from "./_load.mjs";
import { beltRun, ev, finalize } from "./fixtures/v3.mjs";
import { stoppedRun } from "./fixtures/stopped.mjs";

const L = await import("../src/line/model.ts");
const W = await import("../src/line/words.ts");
const S = await import("../src/stopped/model.ts");
const M = await import("../src/evidence/model.ts");
const src = (path) => readFileSync(new URL(`../src/${path}`, import.meta.url), "utf8");
const sceneOf = (events) => {
  const log = sim.createSceneLog({ definitions: live.LIVE_DEFINITIONS, provenance: sim.provenance("live") });
  log.ingest(events);
  return log.head();
};
const now = (scene) => Math.max(...Object.values(scene.cells).flatMap((c) => c.visits.map((v) => v.leftAt ?? v.enteredAt))) + 60_000;

// ---------------------------------------------------------------- 1. a carried-on ticket reads this run only

test("1: a ticket carried on after three failed rounds says this run's words: round 1, no stale failure, no refusal, never 'its last'", () => {
  const scene = sceneOf(stoppedRun({ carry: [{ by: "person-decision", max: 4, then: "build" }] }));
  const cell = scene.cells["6"];
  const row = L.rowOfCell(scene, cell, now(scene));
  assert.equal(row.why, "A person carried it on with a fix. The builder is working on it, in round 1.");
  assert.doesNotMatch(row.why, /round 3/);
  assert.equal(row.needs, "Nothing. It moves on by itself.");
  assert.equal(row.round, 1);
  for (const words of [row.why, row.needs]) assert.doesNotMatch(words, /its last|the last round|\bof \d/);
  // The refusal of a fourth round and the round 3 failure came before the carry-on: not this run's.
  const refusal = cell.gateLog.find((g) => g.gate === "round-limit");
  assert.equal(sim.inThisRun(cell, refusal.at), false);
  assert.equal(sim.roundShown(cell, 3), null);
  const bay = src("atlas/Bay.tsx");
  assert.match(bay, /g\.verdict === "refused" && g\.gateId === null && inThisRun\(cell, g\.at\)/, "the scene's strip and the cell's name drop refusals from before");
  assert.match(bay, /g\.verdict === "overridden" && inThisRun\(cell, g\.at\)/);
  assert.match(src("atlas/derive.ts"), /\(named === "verify" \|\| named === "review"\) && roundShown\(cell, found\.round\) === null/, "a judging station of the run before reads not reached yet");
  assert.match(bay, /roundShown\(cell, failed\.round\) === null\) return null/, "no return-to-build loop for a failure from before");
  assert.match(src("atlas/Overlay.tsx"), /roundShown\(cell, v\.round\) === null\) continue;/, "no failure callout from before");
  for (const f of ["line/model.ts", "atlas/Overlay.tsx", "stopped/model.ts"]) assert.doesNotMatch(src(f), /its last|the last round it had|, the last`/, f);
  // A fresh set: the same.
  const fresh = sceneOf(stoppedRun({ carry: [{ by: "person-start", max: 3, then: "fail-build" }] }));
  const r = L.rowOfCell(fresh, fresh.cells["6"], now(fresh));
  assert.equal(r.why, "Verification failed in round 1. The builder is fixing what it found.");
});

// ---------------------------------------------------------------- 2. no code reaches text

const CODE = new RegExp(sim.CODE_IN_TEXT.source, "g");
const codesIn = (text) => [...text.matchAll(CODE)].map((m) => m[0]).filter((c) => !sim.HYPHENATED_WORDS.has(c));

test("2: no reason code, stage or gate id reaches a sentence, on every fixture's records and the supervisor's 'waiting for' codes", () => {
  const T0 = Date.UTC(2026, 10, 24, 9, 0, 0);
  const said = (type, data, ids = { ticket_id: "SYN-1" }) => sim.describeV3(ev(type, { stream: "intake-log", key: "i:k", seq: 1, t: T0, ids, data }));
  const crafted = [
    said("human.required", { reason: "waiting for policy-owner", needs: "policy-owner" }),
    said("human.required", { reason: "waiting for main-conflict", needs: "main-conflict" }),
    said("human.required", { reason: "waiting for a-future-stop", needs: null }),
    said("dependency.blocked", { reasons: ["waits on SLICE-002 (spec-ready)"] }, { slice_id: "SLICE-003" }),
    said("factory.paused", { by_role: "engineer", reason: "budget-exhausted" }),
    said("gate.evaluated", { gate: "build.lanes-close", verdict: "refused", reason_code: "lane-code-not-written-yet", subject: null, status: null, audit_tier: null, counts: {} }),
    said("station.exited", { station: "verify", outcome: "INCOMPLETE_EVIDENCE", stage: "built", duration_ms: 1, closed_by: null, head: null, counts: {} }),
    said("station.observed", { from_stage: "built", stage: "spec-open" }),
    said("execution.completed", { stage: "awaiting-human", next: "merge", how: "exit" }),
  ];
  assert.equal(crafted[0], "A person is needed for SYN-1: waiting for the owner of a policy to decide.");
  assert.equal(crafted[1], "A person is needed for SYN-1: waiting for a conflict with main to be settled.");
  const fixtures = [...beltRun().events, ...stoppedRun({ carry: [{ by: "person-decision", max: 4, then: "build" }], reset: true }), ...JSON.parse(readFileSync(new URL("./fixtures/reissued-ticket-6.events.json", import.meta.url), "utf8"))];
  const leaks = [];
  // An agent's or a tool's label, and a recorded file's name ("intent.md"), are quoted as written: not codes.
  for (const text of [...crafted, ...fixtures.filter((e) => !/^(agent|tool|artifact)\./.test(e.type)).map((e) => sim.describeV3(e))]) for (const c of codesIn(text)) leaks.push(`${c} in "${text}"`);
  assert.deepEqual(leaks, []);
  // The guard bites: a code left in a sentence is found.
  assert.deepEqual(codesIn("waiting for policy-owner at build.start"), ["policy-owner", "build.start"]);
  assert.deepEqual(codesIn("spec sign-off, SYN-STOP2, src/a-b.ts"), [], "English hyphenated words, ticket IDs and paths are not codes");
  // What waits for a person reads in words on the Line too (the supervisor's attention).
  const scene = sceneOf(finalize([ev("human.required", { stream: "intake-log", key: "i:k", seq: 1, t: T0, ids: { ticket_id: "SYN-1" }, data: { reason: "waiting for policy-owner", needs: "policy-owner" } })]));
  assert.equal(Object.values(scene.supervisor.attention)[0].reason, "waiting for the owner of a policy to decide");
});

// ---------------------------------------------------------------- 3. the feed names a ticket once

test("3: 'What just happened' names the ticket once, as the link, where the sentence names it", () => {
  assert.deepEqual(W.feedParts("SYN-STOP2: the build station started a revision.", "SYN-STOP2"), { before: "", after: ": the build station started a revision." });
  assert.deepEqual(W.feedParts("A person carried SYN-STOP2 on with a fix.", "SYN-STOP2"), { before: "A person carried ", after: " on with a fix." });
  assert.deepEqual(W.feedParts("SLICE-008 is integrated.", "SYN-008"), { before: "", after: " SLICE-008 is integrated." });
  assert.deepEqual(W.feedParts("SYN-0012 merged.", "SYN-001"), { before: "", after: " SYN-0012 merged." }, "never a part of a longer ID");
  const feed = src("line/Panels.tsx");
  // 0.30.0: a person's answer is described again as it reads now, so it names them (momentText).
  assert.match(feed, /const text = source === "simulation" \? m\.text : momentText\(log, m\);\s*const parts = m\.ticketId \? feedParts\(text, m\.ticketId\) : null;/);
  assert.doesNotMatch(feed, /<KindWords kind=\{[^}]*\} text=\{m\.text\} \/>\s*<\/span>\s*<\/li>/);
});

// ---------------------------------------------------------------- 4. the stopped pane says each thing once

test("4: a stopped ticket: one word for the station, its stop time once, its rounds once", () => {
  const scene = sceneOf(stoppedRun());
  const cell = scene.cells["6"];
  const row = L.rowOfCell(scene, cell, now(scene));
  const v = S.stoppedView({ ticketId: "6", cell, sentence: row.why, at: row.since, need: null });
  assert.equal(v.station, "Verify", "as the Line's column says it, never 'Verification' beside it");
  const panel = src("stopped/StoppedPanel.tsx");
  assert.doesNotMatch(panel, /` · round \$\{view\.round\}`/, "the rounds are listed below: not repeated in the stop line");
  const pane = src("shell/inspector/Inspector.tsx");
  assert.doesNotMatch(pane, /Stopped <When/, "the pane's status line leaves the stop time to the stopped panel");
  const line = src("line/Panels.tsx");
  assert.match(line, /\.\.\.\(row\.state === "stopped" \? \[\] : \(\[\["Round", String\(row\.round \?\? 1\)\]\] as const\)\)/, "no 'Rounds used' beside 'Rounds so far'");
  assert.match(line, /\|\| stopped \? null : <span/, "the header leaves where it stopped to the stop line");
});

// ---------------------------------------------------------------- 5. the epic fact

test("5: the epic fact: the name, then its ID, apart; one plain sentence about names under the facts", () => {
  const line = src("line/Panels.tsx");
  assert.match(line, /<EpicName row=\{row\} \/>/);
  assert.match(line, /\{` · \$\{row\.epicId\}`\}/);
  // 0.30.0: no sentence about names under the facts: it told a person nothing.
  assert.doesNotMatch(line, /check them for names|data-free-text-note/);
});

// ---------------------------------------------------------------- 6. a landed ticket

test("6: a landed ticket stands at Clean up, says so, and its words agree", () => {
  const scene = sceneOf(finalize(beltRun().events));
  const cell = Object.values(scene.cells)[0];
  const row = L.rowOfCell(scene, { ...cell, merged: cell.merged ?? { commit: "abc1234", at: now(scene) - 1000, revalidated: true }, stage: "merged" }, now(scene));
  assert.equal(row.state, "landed");
  assert.equal(L.LINE_STATIONS[row.column].name, "Clean-up");
});

// ---------------------------------------------------------------- 7. "Needs you" is capped

test("7: 'Needs you' shows at most two rows of whole cards, one line with its count on a phone; more tickets scroll inside, a row at a time", () => {
  const ws = src("line/Workspace.tsx");
  const band = ws.slice(ws.indexOf("function NeedsYou("), ws.indexOf("export function LineWorkspace"));
  assert.match(band, /snap-y[^"]*overflow-y-auto[^"]*min-\[700px\]:max-h-\[124px\]/);
  assert.match(band, /min-h-\[44px\] min-w-0 flex-\[1_1_260px\] snap-start/);
  // On a phone: one tappable line with the count, the cards behind it.
  assert.match(band, /data-needs-toggle=""/);
  assert.match(band, /aria-expanded=\{open\}/);
  // What you must do is never cut: no truncation or line clamp on a card.
  assert.doesNotMatch(band, /truncate|line-clamp/);
});

// ---------------------------------------------------------------- 8. tickets the window does not open

test("8: a ticket whose window holds only records that do not open a cell is seeded from the observer's summary", () => {
  const state = { slices: [], cells: [{ ticket_id: "SYN-006", slice_id: "SLICE-006", stage: "blocked" }, { ticket_id: "SYN-007", slice_id: "SLICE-007", stage: "building" }], executions: [] };
  const T0 = Date.UTC(2026, 10, 24, 9, 0, 0);
  const window = [
    ev("human.required", { stream: "intake-log", key: "i:k", seq: 1, t: T0, ids: { ticket_id: "SYN-006", slice_id: "SLICE-006" }, entities: ["cell:SYN-006"], data: { reason: "waiting for a person" } }),
    ev("station.entered", { stream: "cell-lifecycle", key: "c:SYN-007:1", seq: 1, t: T0, ids: { ticket_id: "SYN-007", station: "build", round: 1 }, data: { station: "build", stage: "building", action: "build", resumed: false, unclosed_visit: null, head: null, counts: {} } }),
  ];
  const seed = live.untouched(state, window);
  assert.deepEqual(seed.cells.map((c) => [c.ticket_id, c.if_absent === true]), [["SYN-006", true]], "SYN-007 is opened by its window; SYN-006 by the seed, if the scene lacks it");
  // Seeded: the scene shows it. Already held: the summary never stands in for it.
  const snap = (cells) => ev("client.snapshot_applied", { stream: "observer", key: "o:snap", seq: 1, t: T0 - 1, data: { state: { ...seed, cells } } });
  assert.equal(sceneOf(finalize([snap(seed.cells), ...window])).cells["SYN-006"]?.stage, "blocked");
  // Not said while the page is still catching up on the history.
  assert.match(src("shell/OnDiskNotice.tsx"), /\.filter\(\(l\) => caughtUp \|\| l\.kind === "no-records"\)/);
});

test("8b: a ticket at work since before the window is at its station now, in the stage the summary says, with no made-up start", () => {
  const state = { slices: [], cells: [{ ticket_id: "SYN-VERIFY1", slice_id: "SLICE-098", stage: "built", round: 1, current_visit: "SYN-VERIFY1/verify#1" }, { ticket_id: "SYN-007", slice_id: "SLICE-007", stage: "building", current_visit: "SYN-007/build#1" }, { ticket_id: "SYN-008", slice_id: "SLICE-008", stage: "building", round: 2, current_visit: "SYN-008/build#2", current_visit_entered_ms: Date.UTC(2026, 10, 24, 8, 0, 0) }], executions: [] };
  const T0 = Date.UTC(2026, 10, 24, 9, 0, 0);
  const window = [
    // SYN-VERIFY1's entry to verify is older than the window: only a check of it is in it.
    ev("verify.check_recorded", { stream: "cell-lifecycle", key: "c:SYN-VERIFY1:9", seq: 9, t: T0, ids: { ticket_id: "SYN-VERIFY1", station: "verify", round: 1 }, data: { target_id: "AC-01", target_kind: "acceptance", result: "pass", evidence: [] } }),
    ev("station.entered", { stream: "cell-lifecycle", key: "c:SYN-007:1", seq: 1, t: T0, ids: { ticket_id: "SYN-007", station: "build", round: 1 }, data: { station: "build", stage: "building", action: "build", resumed: false, unclosed_visit: null, head: null, counts: {} } }),
  ];
  const seed = live.untouched(state, window);
  assert.deepEqual(seed.cells.map((c) => [c.ticket_id, c.current === true, c.if_absent === true]), [["SYN-VERIFY1", true, false], ["SYN-008", true, false]], "SYN-007's entry is in the window: the records say where it is");
  const snap = ev("client.snapshot_applied", { stream: "observer", key: "o:snap", seq: 1, t: T0 - 1, data: { state: seed } });
  const scene = sceneOf(finalize([snap, ...window]));
  const cell = scene.cells["SYN-VERIFY1"];
  assert.equal(cell.station, "verify");
  assert.equal(cell.stage, "built");
  assert.equal(cell.stationSince, null, "when it entered is not known");
  assert.equal(cell.verifications.at(-1).checks.length, 1, "the window's check lands on the running verification");
  const row = L.rowOfCell(scene, cell, T0 + 1000);
  assert.equal(row.state, "working");
  assert.equal(row.since, null);
  // The summary says when SYN-008's visit began: that moment, never the window's start.
  assert.equal(scene.cells["SYN-008"].station, "build");
  assert.equal(scene.cells["SYN-008"].stationSince, Date.UTC(2026, 10, 24, 8, 0, 0));
  assert.equal(L.rowOfCell(scene, scene.cells["SYN-008"], T0 + 1000).since, Date.UTC(2026, 10, 24, 8, 0, 0));
});

// ---------------------------------------------------------------- the Evidence Tracker's rounds

test("the Evidence Tracker numbers this run's rounds from 1 and says which came before the carry-on", () => {
  assert.equal(M.runWords({ round: 4, visitId: "6/verify#4" }, 3), "Round 1");
  assert.equal(M.runWords({ round: 3, visitId: "6/verify#3" }, 3), "Before it was carried on: round 3");
  assert.equal(M.runWords({ round: 2, visitId: "6/verify#2" }), "Round 2");
  assert.match(src("evidence/EvidenceTracker.tsx"), /\{runWords\(run, restart\)\}/);
});
