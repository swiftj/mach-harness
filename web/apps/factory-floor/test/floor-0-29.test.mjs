// 0.29.0, the owner's report on the Factory Floor: one working station per cell, rounds counted from the
// last time a person started the work, the status said as what is happening now, no machine names for a
// person, one Evidence section (the Evidence Tracker holds everything recorded), a Floor that breathes
// where work goes on, and "Stop the Factory Floor".
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { sim, live } from "./_load.mjs";
import { ev, finalize } from "./fixtures/v3.mjs";
import { stoppedRun } from "./fixtures/stopped.mjs";

const L = await import("../src/line/model.ts");
const src = (path) => readFileSync(new URL(`../src/${path}`, import.meta.url), "utf8");
const ui = (path) => readFileSync(new URL(`../../../packages/ui/src/${path}`, import.meta.url), "utf8");

const T0 = Date.UTC(2026, 10, 24, 9, 53, 0);
const sceneOf = (events) => {
  const log = sim.createSceneLog({ definitions: live.LIVE_DEFINITIONS, provenance: sim.provenance("live") });
  log.ingest(events);
  return log.head();
};

/** A ticket built, then verified without the build ever recording its exit, then sent back to build mid-verification. */
function overlapping() {
  const out = [];
  let seq = 0;
  let t = T0;
  const key = "c:6:aa11bb22";
  const life = (type, station, visit, round, data) =>
    out.push(ev(type, { stream: "cell-lifecycle", key, seq: ++seq, t: (t += 60_000), ids: { ticket_id: "6", slice_id: "SLICE-011", cell_instance: "aa11bb22", visit_id: visit, station, round }, entities: ["cell:6", `station:6/${station}`, `visit:${visit}`], data }));
  const enter = (station, visit, round, stage, action = station) => life("station.entered", station, visit, round, { station, stage, action, resumed: false, unclosed_visit: null, head: null, counts: {} });
  enter("build", "6/build#1", 1, "building", "build");
  // The verify station starts; the build visit never recorded an exit and the entry names none.
  enter("verify", "6/verify#1", 1, "built");
  return { out, life, enter };
}

// ---------------------------------------------------------------- C. one station per cell

test("C: entering a station ends every other open visit of the cell as superseded; exactly one station works", () => {
  const { out } = overlapping();
  const cell = sceneOf(finalize(out)).cells["6"];
  assert.equal(cell.station, "verify");
  const open = cell.visits.filter((v) => v.leftAt === null);
  assert.deepEqual(open.map((v) => v.station), ["verify"], "only the verify visit is open");
  const build = cell.visits.find((v) => v.station === "build");
  assert.equal(build.unclosed?.reason, "superseded");
  assert.equal(cell.verifications.at(-1).status, "running");
});

test("C: a verification still running when the work goes back to build stops reading as running", () => {
  const { out, enter } = overlapping();
  enter("build", "6/build#2", 2, "building", "revise");
  const cell = sceneOf(finalize(out)).cells["6"];
  assert.equal(cell.station, "build");
  assert.deepEqual(cell.visits.filter((v) => v.leftAt === null).map((v) => v.station), ["build"]);
  assert.equal(cell.verifications.at(-1).status, "stopped");
  const S = sim;
  assert.ok(!cell.verifications.some((v) => v.status === "running"), "no verification reads as running");
  assert.ok(S.roundGroups(cell).every((g) => g.kind !== "round" || g.verification?.status !== "running"));
});

test("C: the Atlas lights only the machine of the station the cell is at; a stopped cell's machine is stopped, never working", () => {
  // The machines are read with ticketNow (sim/now.ts), in atlas/derive.ts.
  const derive = src("atlas/derive.ts");
  assert.match(derive, /const state: MarkState = last\.leftAt === null && now\.open !== last \? "interrupted" : visitMark\(last\)/);
  assert.match(derive, /if \(now\.state === "stopped" && here\) return \{ state: "blocked"/);
});

test("C: the observer's snapshot round is read from `round` (what it writes), and from `rounds` too", () => {
  const snap = (cells) => ev("client.snapshot_applied", { stream: "observer", key: "o:snap", seq: 1, t: T0, data: { state: { cells } } });
  for (const key of ["round", "rounds"]) {
    const cell = sceneOf(finalize([snap([{ ticket_id: "7", slice_id: "SLICE-012", stage: "built", [key]: 3 }])])).cells["7"];
    assert.equal(cell?.round, 3, `the snapshot's \`${key}\` is the cell's round`);
  }
  const reducer = src("sim/reduce-v3.ts");
  assert.match(reducer, /typeof c\.round === "number"[^\n]*typeof c\.rounds === "number"/, "both keys are read, `round` first");
});

// ---------------------------------------------------------------- D. what is happening now

test("D: while a station is at work, the cell's word is what it does now; a finished stage only when nothing is", () => {
  assert.equal(sim.cellAtWorkWords({ stage: "built", station: "verify" }), "Verifying");
  assert.equal(sim.cellAtWorkWords({ stage: "planned", station: "build" }), "Building");
  assert.equal(sim.cellAtWorkWords({ stage: "spec-ready", station: "plan" }), "Planning");
  assert.equal(sim.cellAtWorkWords({ stage: "verified", station: "review" }), "Reviewing");
  assert.equal(sim.cellAtWorkWords({ stage: "approved", station: "merge" }), "Merging");
  assert.equal(sim.cellAtWorkWords({ stage: "built", station: null }), null, "nothing at work: the stage says it");
  assert.equal(sim.cellAtWorkWords({ stage: "blocked", station: "build" }), null, "stopped for a person is never at work");
  assert.equal(sim.cellAtWorkWords({ stage: "merged", station: "cleanup", merged: { at: 1 } }), null);
  // The scene's own "Now" reason says the activity, never "At verify."
  const { out } = overlapping();
  const scene = sceneOf(finalize(out));
  assert.equal(sim.activityOf(scene, sim.ref.cell("6")).reason, "Verifying.");
  // The pane, the scene label and the Line all ask the same rule.
  assert.match(src("shell/vocab.ts"), /return ticketLook\(ticketNow\(scene, cell\)\)/);
  assert.match(src("shell/inspector/Inspector.tsx"), /const l = now \? ticketLook\(now\)/);
  assert.match(src("atlas/Overlay.tsx"), /cellStatusWords\(scene, cell\)\.toLowerCase\(\)/);
  assert.match(src("atlas/Bay.tsx"), /const mast = now \? ticketMark\(now, mode\.live && mode\.stale\) : undefined/);
});

test("D: the status line says how long this visit has run, and the start and the carry-on separately, never 'In progress since' beside a finished stage", () => {
  const pane = src("shell/inspector/Inspector.tsx");
  assert.match(pane, /<Elapsed startedAt=\{now\.since\} finishedAt=\{null\} mode="for" \/>/, "Verifying for 8 min 53 s: this visit's own time");
  // Every moment in a pane says how old it is beside it, the start too (STYLE_GUIDE 8.12).
  assert.match(pane, /Started <When t=\{cell\.openedAt\} inline \/>\./);
  assert.match(pane, /Carried on <When t=\{carry\.at\} inline \/>\./);
  assert.match(pane, /\{cell \? <CellStatus cell=\{cell\} \/> : <TimeStatus look=\{look\} records=\{all\.length > 0\} named=\{[^}]+\} \/>\}/, "a cell says its status its own way");
  assert.match(src("shell/inspector/parts.tsx"), /mode === "for" \? `for \$\{durationWords\(timing\.elapsed\)\}`/);
});

test("D: the Line's working marker says what is happening now and for how long", () => {
  const scene = sceneOf(finalize(overlapping().out));
  const row = L.rowOfCell(scene, scene.cells["6"], T0 + 10 * 60_000);
  assert.equal(row.state, "working");
  assert.equal(row.activity, "Verifying");
  const board = src("line/Board.tsx");
  assert.match(board, /if \(row\.state === "working"\) return row\.activity \?\? row\.detail \?\? STATE_WORDS\.working;/);
  assert.match(board, /return since \? `for \$\{since\}/);
});

// ---------------------------------------------------------------- A and B. rounds

test("A: a round is never worded against a total anywhere a person reads it", () => {
  for (const [file, text] of [
    ["sim/rounds.ts", src("sim/rounds.ts")],
    ["atlas/Overlay.tsx", src("atlas/Overlay.tsx")],
    ["atlas/Bay.tsx", src("atlas/Bay.tsx")],
    ["line/model.ts", src("line/model.ts")],
    ["stopped/StoppedPanel.tsx", src("stopped/StoppedPanel.tsx")],
    ["sim/describe-v3.ts", src("sim/describe-v3.ts")],
    ["shell/inspector/anatomies.tsx", src("shell/inspector/anatomies.tsx")],
    ["machines.tsx", ui("factory/machines.tsx")],
    ["routes.tsx", ui("factory/routes.tsx")],
  ]) {
    assert.doesNotMatch(text, /round \$\{[^}]+\} of \$\{|Round \{judging\} of|\{judging\}\/\{|roundOfWords|roundAgainstLimit|\} of \$\{roundLimit|of \$\{c\.max\}/, file);
  }
  // Ticket 6 of the owner's report: carried on after its fourth round, it reads Round 1.
  const cell = sceneOf(stoppedRun({ carry: [{ by: "person-decision", max: 4, then: "build" }] })).cells["6"];
  assert.equal(cell.round, 4);
  assert.equal(sim.roundWords(cell), "Round 1");
});

test("B: the Rounds list holds only the rounds since the last carry-on, numbered from 1, and says what its numbers are", () => {
  const cell = sceneOf(stoppedRun({ carry: [{ by: "person-start", max: 3, then: "fail-build" }] })).cells["6"];
  const groups = sim.roundGroups(cell);
  assert.deepEqual(groups.map((g) => (g.kind === "round" ? g.reads : g.carry.by)), ["person-start", 1]);
  const anat = src("shell/inspector/anatomies.tsx");
  assert.match(anat, /Round \{g\.reads\}/);
  assert.doesNotMatch(anat, /detail=\{`\$\{passed\} of \$\{v\.checks\.length\}`\}/, "no bare '0 of 11' beside a verification");
  assert.match(anat, /\{verificationWords\(v, quiet !== null\)\}/);
});

// ---------------------------------------------------------------- E. no machine names

const KNOWN_TYPES = [...sim.V3_KINDS, ...sim.CLIENT_KINDS, "review.exception_recorded", "review.scan_recorded", ...Object.keys(sim.EVENT_CATALOG)];
const KNOWN_GATES = [
  ...sim.GATE_KINDS,
  // Every lifecycle check MACH's stations record (skills/*/scripts, gate.evaluated `gate`).
  "audit.readiness", "groom.finalize", "groom.policy", "plan.check", "plan.spec", "plan.replan", "plan.adr",
  "build.start", "build.revise", "build.red", "build.green", "build.task", "build.finish", "build.join", "build.lanes-open", "build.set-commands", "build.hand-back",
  "red-before-green", "frozen-tests", "round-limit",
  "verify.start", "verify.check", "verify.finish", "verify.verdict", "verify.compare",
  "review.start", "review.verdict", "review.decide",
  "merge.run", "merge.land", "merge.main_moved", "merge.landed_overlap", "cleanup.run",
];

test("E: every event type the Floor knows has words of its own, and none has a dot", () => {
  for (const type of KNOWN_TYPES) {
    assert.ok(sim.EVENT_WORDS[type], `no words for ${type}`);
    assert.doesNotMatch(sim.EVENT_WORDS[type], /\./, `${type}: "${sim.EVENT_WORDS[type]}"`);
    assert.doesNotMatch(sim.eventTypeWords(type), /[._]/, type);
  }
  // A type this version does not know still reads as words.
  assert.equal(sim.eventTypeWords("lane.opened_again"), "Lane opened again");
  assert.doesNotMatch(sim.describeV3({ type: "lane.opened_again", ids: {}, data: {} }), /lane\.opened_again/);
  // The owner's example: "station.entered, Today 09:46:06" reads as a station starting.
  assert.equal(sim.eventTitle({ type: "station.entered", data: { station: "verify" } }), "Verify station started");
  assert.equal(sim.eventTitle({ type: "station.entered", data: {} }), "Station started");
  assert.equal(sim.eventTitle({ type: "gate.evaluated", data: { gate: "build.revise", verdict: "refused" } }), "Starting a revision: refused");
});

test("E: every gate the Floor knows has words, none with a dot, and an unknown one reads by its station and step", () => {
  for (const gate of KNOWN_GATES) {
    const words = sim.gateWords(gate);
    assert.ok(words && words !== gate, `no words for ${gate}`);
    assert.doesNotMatch(words, /[._]|^\w+-\w+$/, `${gate}: "${words}"`);
  }
  assert.equal(sim.gateWords("build.lanes-close"), "Build: lanes close");
  assert.equal(sim.gateWords("odd_gate"), "Odd gate");
  assert.equal(sim.reasonWords("incomplete-evidence"), "the evidence is incomplete");
  assert.equal(sim.reasonWords("never-seen-before"), "never seen before");
  assert.equal(sim.gateStateWords({ state: "failed", reasonCode: "main-moved" }), "Refused: main moved on");
});

test("E: no raw event type, gate id, reason code or data key is printed in the pane, the scene or the Evidence Tracker", () => {
  const pane = src("shell/inspector/Inspector.tsx");
  assert.doesNotMatch(pane, /latest\.event\.type/, "the reason line names what happened in words");
  assert.doesNotMatch(pane, /AuthorityBadge/, "no 'Authoritative' chip beside the reason");
  const parts = src("shell/inspector/parts.tsx");
  assert.doesNotMatch(parts, /export function keyFields|export function Evidence\b|event\.type\}/, "no data keys, no second evidence list");
  assert.doesNotMatch(parts, /label: "Authoritative"/);
  const anat = src("shell/inspector/anatomies.tsx");
  assert.doesNotMatch(anat, /\{actor\.lastKind\}|\{decision\.event\.type\}/);
  const bay = src("atlas/Bay.tsx");
  assert.doesNotMatch(bay, /`REFUSED |`OVERRIDDEN |o\.gate\}\$\{o\.reasonCode/, "the scene's strip is in words");
  assert.match(bay, /text: `Refused: \$\{parts\.join\(", "\)\}`/);
  assert.doesNotMatch(src("sim/describe-v3.ts"), /replace\(\/\[\._\]\/g, " "\)/, "no de-dotting fallback");
  assert.doesNotMatch(src("sim/gates.ts"), /name\.replace\(\/\[-\._\]\+\/g, " "\)/);
  assert.match(src("evidence/Recorded.tsx"), /eventTitle\(entry\.event/);
});

// ---------------------------------------------------------------- F and G. the pane and the Evidence Tracker

test("F: the pane's header is the ticket once; no kicker repeating the name, no lone id line; facts said once", () => {
  const pane = src("shell/inspector/Inspector.tsx");
  assert.match(pane, /kindOf\(entity\) === "cell" \? `Ticket \$\{refId\(entity\)\}` : name/);
  assert.doesNotMatch(pane, /<p className="text-caption text-ink-subtle">\{identity\.kindWord\}<\/p>/);
  assert.doesNotMatch(pane, /Why it looks like this/);
  const cell = src("shell/inspector/anatomies.tsx");
  const anatomy = cell.slice(cell.indexOf("export function CellAnatomy"), cell.indexOf("// ---------------------------------------------------------------- station visit"));
  for (const gone of ['["Stage"', '["At station"', '["Slice"', '["Suite"', '["Agents"', '["Artifacts referenced"', '["Artifact records"', '["Worktree"']) assert.ok(!anatomy.includes(gone), `${gone} is gone`);
  assert.match(anatomy, /\["Tests", testsWords\(cell\)\]/);
  const words = await_words();
  assert.equal(words({ suite: "green", lastTest: { passed: 12, failed: 0 } }), "passing, 12 tests");
  assert.equal(words({ suite: "red", lastTest: { passed: 10, failed: 2 } }), "failing, 2 of 12 tests");
  assert.equal(words({ suite: "unknown", lastTest: null }), null);
});

function await_words() {
  // testsWords is plain logic inside a TSX file: read it from the source, as written.
  const text = src("shell/inspector/anatomies.tsx");
  const body = text.slice(text.indexOf("export function testsWords"), text.indexOf("\n}\n", text.indexOf("export function testsWords")) + 2);
  const js = body.replace(/export function testsWords\(cell: [^)]*\): string \| null/, "return function testsWords(cell)");
  return new Function(js)();
}

test("G: one Evidence section in the pane; everything recorded is in the Evidence Tracker, closed by default, drawn by window", () => {
  const pane = src("shell/inspector/Inspector.tsx");
  assert.doesNotMatch(pane, /<Evidence entity/);
  const tracker = src("evidence/EvidenceTracker.tsx");
  assert.match(tracker, /title=\{`Evidence Tracker, ticket \$\{open\.ticket\}`\}/);
  assert.match(tracker, /<RecordedForTicket ticket=\{open\.ticket\} \/>/);
  const recorded = src("evidence/Recorded.tsx");
  assert.match(recorded, /useState\(false\)/, "closed by default");
  assert.match(recorded, /Everything recorded for this ticket/);
  // Rows outside the view are never drawn: a thousand records draw about a dozen rows.
  const windowOf = new Function(`${recorded.slice(recorded.indexOf("export const RECORDED_ROW"), recorded.indexOf("export function RecordedForTicket")).replace(/export /g, "").replace(/: number/g, "").replace(/: \{ readonly first; readonly last \}/, "")}; return windowOf;`)();
  const w = windowOf(1000, 0);
  assert.equal(w.first, 0);
  assert.ok(w.last - w.first <= 20, `${w.last - w.first} rows drawn`);
  const mid = windowOf(1000, 56 * 500);
  assert.ok(mid.first > 480 && mid.last < 520);
  // No user-visible "evidence player" anywhere.
  for (const f of ["shell/inspector/anatomies.tsx", "shell/keyboard.ts", "evidence/EvidenceTracker.tsx", "evidence/model.ts", "line/Record.tsx"]) assert.doesNotMatch(src(f), /evidence player/i, f);
  assert.match(src("shell/inspector/anatomies.tsx"), />Open the Evidence Tracker</);
  assert.match(src("shell/keyboard.ts"), /Evidence Tracker: previous \/ next file/);
});

// ---------------------------------------------------------------- H. the Floor breathes

test("H: only a working machine breathes: opacity and transform only, invisible at rest and under reduced motion; never when stale", () => {
  const machines = ui("factory/machines.tsx");
  assert.match(machines, /\{working \? \([\s\S]{0,400}className="mach-breathe"/, "inside the working branch only");
  assert.match(machines, /<WorkSign kind=\{kind\}/);
  const css = ui("styles/index.css");
  const rule = css.slice(css.indexOf(".mach-breathe {"), css.indexOf("@keyframes mach-pulse-ring"));
  assert.match(rule, /\.mach-breathe \{\s*opacity: 0;\s*\}/, "invisible unless motion is welcome");
  assert.match(rule, /@media \(prefers-reduced-motion: no-preference\) \{[\s\S]*mach-breathe 3\.2s ease-in-out infinite/);
  assert.match(rule, /data-pace="build"\] \{\s*animation-duration: 3\.2s;/);
  assert.match(rule, /data-pace="verify"\] \{\s*animation-duration: 2\.4s;/);
  for (const k of rule.matchAll(/@keyframes [\w-]+ \{([\s\S]*?)\n\}/g)) assert.doesNotMatch(k[1], /(?<![-\w])(fill|stroke|width|height|r|cx|cy|filter):/, "opacity and transform only");
  assert.match(src("atlas/atlas.css"), /\[data-connection="stale"\] \.mach-breathe/);
  // The Line's working marker speaks the same language.
  assert.match(src("line/Marks.tsx"), /mach-line-breathe/);
  assert.match(src("line/line.css"), /mach-line-breathe 3\.2s ease-in-out infinite/);
  // A stopped cell stays still: nothing is at work on it, so no machine of it is drawn working.
  const cell = sceneOf(stoppedRun()).cells["6"];
  assert.equal(cell.stage, "blocked");
  assert.equal(sim.cellAtWorkWords(cell), null);
});

// ---------------------------------------------------------------- I. stop the Factory Floor

test("I: the session's host_stop capability, the POST with the Floor's write headers, and a 202 with no body", async () => {
  const calls = [];
  const fetch = async (url, init = {}) => {
    calls.push({ url, ...init });
    if (url.endsWith("/session")) return { status: 200, json: async () => ({ ok: true, data: { csrf_token: "tok-9", capabilities: { host_stop: true }, versions: { event: { schema: 3 } } } }) };
    if (url.endsWith("/host/stop")) return { status: 202, json: async () => { throw new Error("no body"); } };
    return { status: 404, json: async () => ({ ok: false, error: { kind: "not_found", message: "no" } }) };
  };
  const client = live.createObserverClient({ fetch });
  assert.equal((await client.session()).hostStop, true);
  const F = await import("../src/shell/floorStop.ts");
  assert.deepEqual(await F.stopFloor(client), { ok: true });
  const post = calls.find((c) => c.url.endsWith("/host/stop"));
  assert.equal(post.method, "POST");
  assert.equal(post.headers["X-MACH-CSRF"], "tok-9");
  assert.equal(post.headers["Content-Type"], "application/json");
  assert.equal(post.headers["X-MACH-Event-Schema"], "3");
  // A refusal comes back in the observer's own words; no client, no stop.
  const refusing = live.createObserverClient({ fetch: async (url) => (url.endsWith("/session") ? { status: 200, json: async () => ({ ok: true, data: { csrf_token: "t" } }) } : { status: 403, json: async () => ({ ok: false, error: { kind: "refused", message: "Not from this browser." } }) }) });
  assert.deepEqual(await F.stopFloor(refusing), { ok: false, message: "Not from this browser." });
  assert.equal((await F.stopFloor(null)).ok, false);
  // Without the capability the session says no, and the page offers nothing.
  const plain = live.createObserverClient({ fetch: async () => ({ status: 200, json: async () => ({ ok: true, data: { capabilities: {} } }) }) });
  assert.equal((await plain.session()).hostStop, false);
  assert.match(src("App.tsx"), /stopFloor: answer\?\.kind === "observer" && answer\.session\.hostStop === true/);
  assert.match(src("shell/StopFloor.tsx"), /if \(!can\?\.stopFloor\) return null;/);
});

test("I: the words: a quiet control apart from 'Stop the Factory', a confirmation, and the stopped page", async () => {
  const F = await import("../src/shell/floorStop.ts");
  assert.equal(F.STOP_FLOOR_WORDS.control, "Stop the Factory Floor");
  // True to what the page knows, from the status "Needs you" reads: never "keeps working" when none runs.
  assert.equal(F.STOP_FLOOR_WORDS.description, "This closes the Factory Floor. It does not stop a Factory.");
  assert.equal(F.stopFloorDescription(true), "This closes the Factory Floor. The Factory running here keeps working.");
  assert.equal(F.stopFloorDescription(false), "This closes the Factory Floor. No Factory is running here.");
  assert.equal(F.stopFloorDescription(null), F.STOP_FLOOR_WORDS.description);
  assert.doesNotMatch(src("shell/source/Gate.tsx"), /keeps working/);
  const gate = src("shell/source/Gate.tsx");
  assert.match(gate, /title: "The Factory Floor is stopped\.", body: "\/mach floor in Claude Code opens it again\."/, "read in order: 'The Factory Floor is stopped. /mach floor in Claude Code opens it again.'");
  assert.match(src("App.tsx"), /if \(floorIsStopped\) return <FloorStopped \/>;/);
  // Not beside the Factory's own stop: it lives in the source menu, the Factory's stop in the top bar.
  assert.match(src("shell/SourceBadge.tsx"), /<StopFloorButton/);
  assert.doesNotMatch(src("needs/TopBar.tsx"), /StopFloor/);
  for (const w of Object.values(F.STOP_FLOOR_WORDS)) assert.doesNotMatch(w, /—/);
});
