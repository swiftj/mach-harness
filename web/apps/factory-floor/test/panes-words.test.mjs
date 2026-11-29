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

test("the guard bites: what the owner saw is caught", () => {
  assert.ok(rawIn("Why it looks like this human.approval_recorded today").some((x) => x.includes("human.approval_recorded")));
  assert.ok(rawIn("Evidence by_role: person decision: APPROVED note_given: false").some((x) => x.includes("by_role")));
  assert.ok(rawIn("Decision Round 5 of 5").some((x) => x.includes("Round 5 of 5")));
  assert.ok(rawIn("Titles, labels and reasons from the record: free text, not checked for names").length);
  assert.ok(rawIn("Recorded as: Authoritative 1").length);
  assert.deepEqual(rawIn("Approved by Sam Rivera. Round 5. Waited 20 h 13 min, from yesterday 11:16. A person's approval."), []);
});

export { render, entitiesOf };
