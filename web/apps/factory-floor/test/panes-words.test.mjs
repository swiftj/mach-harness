// Every pane the inspector can show, rendered against the simulation's whole run and against a real
// history (the observer's event shapes), read as a person reads it: no raw event type, no record's
// field name printed as "by_role: person", no machine code where words belong, no "of N" after a
// round, and no "not checked for names" label. The owner, 2026-11-29: "these must never be shown".
import { test } from "node:test";
import assert from "node:assert/strict";
import "./_render.mjs";
import { sim, live } from "./_load.mjs";
import { beltRun, finalize } from "./fixtures/v3.mjs";

const { createElement } = await import("react");
const { renderToStaticMarkup } = await import("react-dom/server");
const { createSceneStore, installMachSimHook } = await import("../src/scene/store.ts");
const { manualClock } = await import("../src/scene/clock.ts");
const { SceneStoreProvider } = await import("../src/scene/react.ts");
const { Inspector } = await import("../src/shell/inspector/Inspector.tsx");
const { TooltipProvider } = await import("@mach/ui");
const { EVENT_WORDS } = await import("../src/sim/human.ts");
const outcomes = await import("../src/shell/inspector/outcomes.ts");

/** Every event type either history can hold: the simulation's and the observer's. */
const EVENT_TYPES = [...new Set([...Object.keys(EVENT_WORDS), ...sim.CATALOG_ENTRIES.map((e) => e.type ?? e.kind).filter(Boolean)])];

/** The words of a rendered pane: text only, one space between. */
export function wordsOf(html) {
  return html
    .replace(/<(script|style)[\s\S]*?<\/\1>/g, " ")
    .replace(/<[^>]+>/g, " ")
    .replace(/&amp;/g, "&")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, '"')
    .replace(/&#x27;|&#39;/g, "'")
    .replace(/\s+/g, " ")
    .trim();
}

/** What a person must never read in a pane, each with why. */
export function rawIn(text) {
  const found = [];
  for (const type of EVENT_TYPES) if (new RegExp(`(^|[^A-Za-z0-9_./-])${type.replace(/[.]/g, "\\.")}($|[^A-Za-z0-9_-])`).test(text)) found.push(`event type ${type}`);
  // A record's field dumped as "snake_case: value".
  for (const m of text.matchAll(/\b([a-z]+(?:_[a-z]+)+)\s*:\s*\S/g)) found.push(`field dump "${m[0]}"`);
  // A station's own outcome word or a vote in capitals, a gate id, an "of N" round.
  for (const m of text.matchAll(/\b(AWAITING_HUMAN|FAIL_WITH_EVIDENCE|INCOMPLETE_EVIDENCE|NEEDS_PERSON|SENT_BACK|APPROVED|REJECTED|ESCALATE|APPROVE|REJECT|PASS)\b/g)) found.push(`code ${m[0]}`);
  for (const m of text.matchAll(/\bRound \d+ of \d+\b/gi)) found.push(`"${m[0]}"`);
  if (/not checked for names/i.test(text)) found.push("the 'not checked for names' label");
  if (/\bauthoritative\b/i.test(text)) found.push("the word 'authoritative'");
  // Each fact once: a round the heading names is not a fact again below it ("Review, round 2 ... Round 2").
  for (const m of text.matchAll(/, round (\d+)\b[\s\S]*?\bRound \1\b/g)) found.push(`round ${m[1]} said twice`);
  // A check named twice ("AC-01 AC-01"), or offered as evidence with no file ("Evidence for AC-01, 0 files").
  for (const m of text.matchAll(/\b([A-Z]{1,4}\d*-\d+)\s+\1\b/g)) found.push(`"${m[0]}"`);
  if (/\b0 files\b/.test(text)) found.push("'0 files'");
  // An open thing said to have no recorded end, and the approval gate called a station.
  if (/\b(Waiting|Open|In progress) since\b[\s\S]*End not recorded, or still open/.test(text)) found.push("'End not recorded' on something open");
  if (/approval station (started|finished)/i.test(text)) found.push("'approval station'");
  // The round-limit check names the round it is about once: "Starting round 3".
  if (/Another round, round \d/.test(text)) found.push("'Another round, round N'");
  return found;
}

function render(store) {
  return wordsOf(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(SceneStoreProvider, { store }, createElement(Inspector)))));
}

/** Every entity a pane can show in a scene: one of each kind, and every gate. */
function entitiesOf(scene) {
  const out = new Set(["actor:supervisor", "actor:scheduler", "project:" + (scene.project.id || "project")]);
  for (const s of Object.values(scene.slices)) out.add(`slice:${s.id}`);
  for (const d of Object.values(scene.dependencies)) out.add(`dependency:${d.id}`);
  for (const x of Object.values(scene.executions)) out.add(`execution:${x.id}`);
  for (const g of Object.values(scene.gates)) out.add(`gate:${g.id}`);
  for (const c of Object.values(scene.cells)) {
    out.add(`cell:${c.ticketId}`);
    for (const v of c.visits) out.add(`station:${c.ticketId}/${v.station}`);
    for (const st of new Set(c.visits.map((v) => v.station))) out.add(`station:${st}`);
    for (const id of c.agentOrder) {
      const a = c.agents[id];
      if (!a) continue;
      out.add(`agent:${a.id}`);
      for (const call of a.toolCalls.slice(0, 2)) out.add(`tool:${call.id}`);
    }
    for (const a of c.artifacts.slice(0, 4)) out.add(`artifact:${a.id}`);
    for (const r of c.reviews) for (const f of r.findings) out.add(`finding:${f.id}`);
    for (const r of c.reviews) for (const seat of r.seats) out.add(`seat:${c.ticketId}/review#${r.round}/${seat.seat}`);
  }
  return [...out];
}

test("every pane of the simulation's whole run reads in words: no event type, field dump, code or label", () => {
  const store = createSceneStore({ fixture: sim.SCENARIO, clock: manualClock() });
  const hook = {};
  installMachSimHook(store, hook);
  hook.__machSim.seek(sim.SCENARIO.duration);
  const scene = sim.finalScene(sim.SCENARIO);
  const offenders = [];
  let panes = 0;
  for (const entity of entitiesOf(scene)) {
    store.select(entity);
    const text = render(store);
    panes += 1;
    for (const f of rawIn(text)) offenders.push(`${entity}: ${f}`);
    // A gate, a finding and a review seat read in whole words: never "1 contract(s)".
    if (/^(gate|finding|seat):/.test(entity) && /\w\(s\)/.test(text)) offenders.push(`${entity}: a '(s)' plural`);
  }
  assert.ok(panes > 40, `rendered ${panes} panes`);
  assert.deepEqual(offenders, [], offenders.slice(0, 40).join("\n"));
});

/** A store holding a real history (the observer's event shapes), at its last record. */
function liveStore(events) {
  const log = live.createLiveLog();
  const final = finalize(events);
  log.ingest(final);
  const store = createSceneStore({ source: "live", log, clock: manualClock() });
  store.logChanged();
  store.setLiveEdge(Math.max(...final.map((e) => Date.parse(e.time?.occurred_at ?? e.time?.recorded_at ?? 0) || 0)) + 1000);
  return store;
}

test("every pane of a real history reads in words, and the approver is named by the name MACH recorded", () => {
  const run = beltRun({ approve: true, decision: "APPROVED" });
  sim.clearApprovers();
  sim.setApprovers("131", [{ round: run.round, repeat: 0, decision: "approved", by: "Sam Rivera", note: "Checked the totals with finance.", at: null }]);
  try {
    const store = liveStore(run.events);
    const scene = store.getState().log.sceneAt(store.getState().now);
    assert.ok(entitiesOf(scene).length > 30, `${entitiesOf(scene).length} panes`);
    const offenders = [];
    for (const entity of entitiesOf(scene)) {
      store.select(entity);
      for (const f of rawIn(render(store))) offenders.push(`${entity}: ${f}`);
    }
    assert.deepEqual(offenders, [], offenders.slice(0, 40).join("\n"));
    store.select("gate:131/human-approval");
    const gate = render(store);
    assert.match(gate, /The approver Approved by Sam Rivera/);
    assert.match(gate, /Checked the totals with finance\./);
    assert.doesNotMatch(gate, /a person approved|Approved by a person/i, "the name, never the role, when one is recorded");
    store.select("cell:131");
    assert.match(render(store), /Approved by Sam Rivera/, "the ticket's rounds name the person too");
    const said = sim.describeEntry(store.getState().log.entries().find((e) => e.event.type === "human.approval_recorded"));
    assert.equal(said, "131: Sam Rivera approved.", "the feed's sentence");
  } finally {
    sim.clearApprovers();
  }
});

test("with no name recorded the approver is 'a person', and with no note, 'No note.'", () => {
  sim.clearApprovers();
  const store = liveStore(beltRun({ approve: true }).events);
  store.select("gate:131/human-approval");
  const gate = render(store);
  assert.match(gate, /The approver Approved by a person/);
  assert.match(gate, /No note\./);
  assert.equal(sim.describeEntry(store.getState().log.entries().find((e) => e.event.type === "human.approval_recorded")), "131: a person approved.");
});

test("a send-back names the person and gives their reason", () => {
  const run = beltRun({ approve: true, decision: "SENT_BACK" });
  sim.clearApprovers();
  sim.setApprovers("131", [{ round: run.round, repeat: 0, decision: "sent-back", by: "Sam Rivera", note: "The totals must round half up.", at: null }]);
  try {
    const store = liveStore(run.events);
    store.select("gate:131/human-approval");
    const gate = render(store);
    assert.match(gate, /Sent back by Sam Rivera/);
    assert.match(gate, /The totals must round half up\./);
    assert.deepEqual(rawIn(gate), []);
    assert.equal(sim.describeEntry(store.getState().log.entries().find((e) => e.event.type === "human.approval_recorded")), "131: Sam Rivera sent it back to the build station.");
  } finally {
    sim.clearApprovers();
  }
});

test("a person's approval still waiting: since when and for how long once, in the header; no empty Decision, no 'End not recorded'", () => {
  sim.clearApprovers();
  const store = liveStore(beltRun({ approve: false }).events);
  store.select("gate:131/human-approval");
  const gate = render(store);
  // The header: the verdict, then since when and (drawn live, empty here) for how long.
  assert.match(gate, /Waiting for a person Waiting since [^.]+ , \./);
  assert.doesNotMatch(gate, /In progress since|End not recorded|Decision|\. \./);
  // The record behind it says its own sentence; its moment is the header's "Waiting since", said once there.
  assert.match(gate, /131 is waiting for a person to approve it\./);
  assert.doesNotMatch(gate, /Reached the approval gate/);
  assert.match(gate, /The approver No answer yet\. Nothing moves until a person approves this change or sends it back\./);
  assert.deepEqual(rawIn(gate), []);
});

test("a passed gate never gives an earlier refusal as its reason", () => {
  const { gateDecisionOf } = outcomes;
  const passed = { state: "passed", reasonCode: null, detail: "3 test tasks seen failing first, then 3 implementation tasks seen passing.", recorded: null, gate: "red-before-green" };
  const d = gateDecisionOf(passed, { verdict: "refused", reasonCode: "suite-red", subject: "T4", at: 1 });
  assert.equal(d.reason, null);
  assert.equal(d.subject, null);
  assert.match(d.detail, /seen failing first/);
  // A pass's code the table does not know only repeats the pass; one it knows is said.
  assert.equal(gateDecisionOf(passed, { verdict: "passed", reasonCode: "suite-green", subject: "T1", at: 1 }).reason, null);
  assert.ok(gateDecisionOf({ ...passed, gate: "merge-revalidation" }, { verdict: "passed", reasonCode: "landed-overlap", subject: null, at: 1 }).reason);
});

test("the guard bites: what the owner saw is caught", () => {
  assert.ok(rawIn("Why it looks like this human.approval_recorded today").some((x) => x.includes("human.approval_recorded")));
  assert.ok(rawIn("Evidence by_role: person decision: APPROVED note_given: false").some((x) => x.includes("by_role")));
  assert.ok(rawIn("Decision Round 5 of 5").some((x) => x.includes("Round 5 of 5")));
  assert.ok(rawIn("Titles, labels and reasons from the record: free text, not checked for names").length);
  assert.ok(rawIn("Recorded as: Authoritative 1").length);
  assert.ok(rawIn("A person's approval, round 5 Gate Decision Round 5 Waited").some((x) => x.includes("round 5 said twice")));
  assert.ok(rawIn("What it checked AC-01 AC-01 Evidence for AC-01, 0 files").length >= 2);
  assert.ok(rawIn("Waiting since today 08:23 AM. How this is known Times End not recorded, or still open").length);
  assert.ok(rawIn("SYN-1: the person's approval station started.").length);
  assert.ok(rawIn("Another round, round 3 Gate · Ticket 6").length);
  assert.deepEqual(rawIn("Approved by Sam Rivera. Round 5. Waited 20 h 13 min, from yesterday 11:16. A person's approval."), []);
});

// ---------------------------------------------------------------- MACH's own paths are not reader text

/**
 * A path into MACH's folders or one of its file names, in what a person reads or hears. A file of the
 * project named by its own path (specs/slices/…md, product/intents/…md, src/…) is the project's, and may be said.
 */
export function pathsIn(text) {
  const found = [];
  for (const re of [/\.factory\//g, /\/round-\d/g]) for (const m of text.matchAll(re)) found.push(`"${m[0]}"`);
  for (const m of text.matchAll(/(?<![\w/.-])[\w./-]+\.(json|jsonl|md)\b/g)) if (!/^(specs|product|src)\//.test(m[0])) found.push(`"${m[0]}"`);
  return found;
}

/** The accessible labels in a rendered pane (aria-label only: a title is not a name). */
const labelsOf = (html) => [...html.matchAll(/aria-label="([^"]*)"/g)].map((m) => m[1].replace(/&amp;/g, "&").replace(/&#x27;|&#39;/g, "'"));

function renderHtml(store) {
  return renderToStaticMarkup(createElement(TooltipProvider, null, createElement(SceneStoreProvider, { store }, createElement(Inspector))));
}

test("no pane says a path into MACH's folders or a MACH file name, in its words or its accessible labels; a file is named by what it is", () => {
  const stores = [];
  const sims = createSceneStore({ fixture: sim.SCENARIO, clock: manualClock() });
  const hook = {};
  installMachSimHook(sims, hook);
  hook.__machSim.seek(sim.SCENARIO.duration);
  stores.push([sims, sim.finalScene(sim.SCENARIO)]);
  const lived = liveStore(beltRun({ approve: true, decision: "APPROVED" }).events);
  stores.push([lived, lived.getState().log.sceneAt(lived.getState().now)]);
  const offenders = [];
  for (const [store, scene] of stores) {
    for (const entity of entitiesOf(scene)) {
      store.select(entity);
      const html = renderHtml(store);
      for (const f of pathsIn(wordsOf(html))) offenders.push(`${entity}: ${f}`);
      for (const label of labelsOf(html)) for (const f of pathsIn(label)) offenders.push(`${entity} (label): ${f}`);
    }
  }
  assert.deepEqual([...new Set(offenders)], [], [...new Set(offenders)].slice(0, 30).join("\n"));
});

test("a path is named for a person, and a tool call says what it did", async () => {
  const F = await import("../src/text/files.ts");
  assert.equal(F.pathName(".factory/worktrees/SYN-SENDBACK1/review/round-2/findings.md"), "Review findings, round 2");
  assert.equal(F.pathName(".factory/worktrees/SYN-STOP1/verification-findings-3.md"), "Verification findings, round 3");
  assert.equal(F.pathName(".factory/worktrees/SYN-12/cell.json"), "The ticket's own record");
  assert.equal(F.pathName(".factory/config.json"), "The project's Factory settings");
  assert.equal(F.pathName("docs/changes/SYN-001.md"), "Change record");
  assert.equal(F.toolCallWords("Read", ".factory/worktrees/SYN-012/cell.json"), "Read the ticket's own record");
  // A project's older records name a station's script file: read the same way as mach's command words.
  assert.equal(F.toolCallWords("Bash", "run.py next 132 --headless"), "Run MACH's next step for 132");
  assert.equal(F.toolCallWords("Bash", "verify.py record 131 AC-01 --result pass"), "Run the verify station's record step for 131");
  // 0.50.0: MACH is one program, mach, called by its path with its command words.
  assert.equal(F.toolCallWords("Bash", "/p/.factory/bin/mach next 132 --headless --json"), "Run MACH's next step for 132");
  assert.equal(F.toolCallWords("Bash", ".factory/bin/mach verify record 131 AC-01 --result pass"), "Run the verify station's record step for 131");
  assert.equal(F.toolCallWords("Bash", "mach review-start 131 --json"), "Run MACH's review start step for 131");
  assert.equal(F.toolCallWords("Skill", "mach:intent 131 --headless"), "Use MACH's intent skill for 131");
  assert.equal(F.toolCallWords("Workflow", "workflow"), "Run a workflow");
  assert.equal(F.toolCallWords("Read", "review/round-1/packet.json"), "Read the review packet, round 1");
  assert.equal(F.lastToolWords("StructuredOutput"), "Reporting its result");
  assert.equal(F.agentTypeWords("mach-builder"), "Builder");
  for (const s of [F.pathName(".factory/worktrees/X/review/round-2/decision.json"), F.toolCallWords("Read", ".factory/intake.jsonl"), F.toolTargetWords("references/reviewer-brief.md")]) assert.deepEqual(pathsIn(s), [], s);
  // The guard bites.
  assert.ok(pathsIn("Read .factory/worktrees/SYN-012/cell.json").length >= 2);
  assert.ok(pathsIn("Change record docs/changes/SYN-001.md").length);
  assert.ok(pathsIn("review/round-1/decision.json").length >= 2);
});

export { render, entitiesOf };
