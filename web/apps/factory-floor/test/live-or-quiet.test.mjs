// One answer to "is this live" (sim/now.ts quietAt), for a ticket and everything under it. A history
// whose records went quiet with no Factory running says nothing is at work: no pane, no Line row or
// panel, no drawing label and no overview count says "working", "now", "so far", "to now", "in
// progress", "at work" or "Checking", and an open thing is measured to the last record. The same
// history with recent records says the work is under way. A named approver is never "a person".
import { test } from "node:test";
import assert from "node:assert/strict";
import "./_render.mjs";
import { sim, live } from "./_load.mjs";
import { beltRun, finalize } from "./fixtures/v3.mjs";

const { createElement } = await import("react");
const { renderToStaticMarkup } = await import("react-dom/server");
const { createSceneStore } = await import("../src/scene/store.ts");
const { manualClock } = await import("../src/scene/clock.ts");
const { SceneStoreProvider } = await import("../src/scene/react.ts");
const { Inspector } = await import("../src/shell/inspector/Inspector.tsx");
const { TicketPanel } = await import("../src/line/Panels.tsx");
const { Board } = await import("../src/line/Board.tsx");
const L = await import("../src/line/model.ts");
const { TooltipProvider } = await import("@mach/ui");
const derive = await import("../src/atlas/derive.ts");
const fresh = await import("../src/shell/freshness.ts");

const words = (html) => html.replace(/<[^>]+>/g, " ").replace(/&#x27;|&#39;/g, "'").replace(/&quot;/g, '"').replace(/&amp;/g, "&").replace(/\s+/g, " ").trim();
const BANNED = /\b(working|now|so far|to now|in progress|at work)\b|Checking/i;
const ALLOWED = [/No Factory is running now/g, /No Factory supervisor is running now/g, /0 at work now/g];
const banned = (text) => {
  let t = text;
  for (const a of ALLOWED) t = t.replace(a, "");
  const m = BANNED.exec(t);
  return m ? t.slice(Math.max(0, m.index - 60), m.index + 40) : null;
};

/** A real history cut while the build station is at work on 131: its visit open, its agents running. */
function openRun() {
  const run = beltRun({ approve: false });
  const cut = run.events.findIndex((e) => e.type === "station.exited" && e.data?.station === "build");
  assert.ok(cut > 0, "the run has a build exit to cut at");
  const events = run.events.slice(0, cut);
  const log = live.createLiveLog();
  const final = finalize(events);
  log.ingest(final);
  const store = createSceneStore({ source: "live", log, clock: manualClock() });
  store.logChanged();
  const last = Math.max(...final.map((e) => Date.parse(e.time?.occurred_at ?? e.time?.recorded_at ?? 0) || 0));
  store.setLiveEdge(last + 1000);
  return { store, last };
}

function entitiesOf(scene) {
  const out = new Set(["actor:supervisor", "actor:scheduler"]);
  for (const s of Object.values(scene.slices)) out.add(`slice:${s.id}`);
  for (const x of Object.values(scene.executions)) {
    out.add(`execution:${x.id}`);
    if (x.workflowId) out.add(`workflow:${x.workflowId}`);
  }
  for (const g of Object.values(scene.gates)) out.add(`gate:${g.id}`);
  for (const c of Object.values(scene.cells)) {
    out.add(`cell:${c.ticketId}`);
    for (const v of c.visits) {
      out.add(`station:${c.ticketId}/${v.station}`);
      out.add(`station:${v.station}`);
      if (v.visitId) out.add(`visit:${v.visitId}`);
    }
    for (const id of c.agentOrder) {
      const a = c.agents[id];
      if (!a) continue;
      out.add(`agent:${a.id}`);
      for (const call of a.toolCalls.slice(-3)) out.add(`tool:${call.id}`);
    }
  }
  return [...out];
}

/** Every text the person reads of this history: each pane, the overview, the Line's board and panel, the drawing's words, the time chip. */
function everything(store, wall = null) {
  const s = store.getState();
  const scene = s.log.sceneAt(s.now);
  const out = [];
  const pane = () => words(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(SceneStoreProvider, { store }, createElement(Inspector)))));
  store.select(null);
  out.push(["overview", pane()]);
  for (const entity of entitiesOf(scene)) {
    store.select(entity);
    out.push([entity, pane()]);
  }
  store.select(null);
  const model = L.lineModel(scene, s.now);
  const wrap = (el) => words(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(SceneStoreProvider, { store }, el))));
  const noop = () => {};
  out.push(["line board", wrap(createElement(Board, { rows: model.rows, stats: L.stationStats(scene, model.rows), now: s.now, landedHidden: model.landedHidden, selectedTicket: null, selectedColumn: null, onTicket: noop, onStation: noop, onRecord: noop, empty: { title: "", body: "" } }))]);
  for (const row of model.rows) {
    out.push([`line panel ${row.ticketId}`, wrap(createElement(TicketPanel, { row, now: s.now, onBack: noop, onRecord: noop, onFloor: noop }))]);
    out.push([`line row ${row.ticketId}`, [row.why, row.detail ?? "", row.word ?? "", row.activity ?? ""].join(" ")]);
  }
  for (const cell of Object.values(scene.cells)) {
    const now = sim.ticketNow(scene, cell);
    for (const [kinds, named] of [[["build", "audit"], "build"], [["verify"], "verify"], [["groom", "plan"], "plan"]]) out.push([`drawing ${cell.ticketId} ${named}`, derive.machineStateOf(cell, now, kinds, named).word ?? ""]);
    out.push([`drawing mark ${cell.ticketId}`, derive.ticketMark(now).label]);
    for (const v of cell.visits) out.push([`visit status ${cell.ticketId}`, sim.visitStatusOf(v, cell.ticketId).word]);
  }
  const atWork = fresh.ticketsAtWork(scene).length;
  out.push(["time chip", fresh.freshnessOf(s.log.headTime(), wall ?? s.now, atWork, sim.quietAt() !== null).full]);
  return { out, scene };
}

test("a quiet history with no Factory running says nothing is at work, anywhere", () => {
  const { store, last } = openRun();
  try {
    sim.setRecordSilence({ since: last, running: false, runLive: false, claimed: new Set() });
    store.logChanged();
    // The page's clock is the wall's: seventeen days after the last record.
    const { out, scene } = everything(store, last + 17 * 86_400_000);
    const now = sim.ticketNow(scene, scene.cells["131"]);
    assert.equal(now.held, "last-record", "the ticket reads at the last record");
    assert.equal(sim.floorCounts(scene).agentsWorking, 0);
    const offenders = out.flatMap(([where, text]) => (banned(text) ? [`${where}: …${banned(text)}…`] : []));
    assert.ok(out.length > 20, `${out.length} texts read`);
    assert.deepEqual(offenders, [], offenders.slice(0, 30).join("\n"));
    // An open span is measured to the last record, never to the clock.
    const times = L.stationTimes(scene.cells["131"], last + 30 * 86_400_000);
    const open = times.find((t) => t.basis === "last-record");
    assert.ok(open, "the open build visit is measured to the last record");
    assert.ok(open.ms < 86_400_000, `measured ${open.ms} ms, not thirty days`);
  } finally {
    sim.setRecordSilence(null);
  }
});

test("the same history with recent records says the work is under way", () => {
  const { store } = openRun();
  sim.setRecordSilence(null);
  store.logChanged();
  const { out, scene } = everything(store);
  assert.equal(sim.ticketNow(scene, scene.cells["131"]).state, "working");
  const all = out.map(([, t]) => t).join(" \n ");
  assert.match(all, /\bBuilding\b/, "the station says what it is doing");
  assert.match(all, /\b(at work|working)\b/i, "and that it is at work");
  assert.ok(sim.floorCounts(scene).agentsWorking > 0, "its agents count as at work");
  assert.doesNotMatch(all, /at the last record/, "nothing is said to be as at the last record");
});

test("a named approver is named everywhere: no sentence, row or label says 'a person approved' or 'by a person'", () => {
  const run = beltRun({ approve: true, decision: "APPROVED" });
  sim.clearApprovers();
  sim.setApprovers("131", [{ round: run.round, repeat: 0, decision: "approved", by: "Sam Rivera", note: null, at: null }]);
  try {
    const log = live.createLiveLog();
    const final = finalize(run.events);
    log.ingest(final);
    const store = createSceneStore({ source: "live", log, clock: manualClock() });
    store.logChanged();
    store.setLiveEdge(Math.max(...final.map((e) => Date.parse(e.time?.occurred_at ?? e.time?.recorded_at ?? 0) || 0)) + 1000);
    const { out } = everything(store);
    const feed = log.entries().map((e) => sim.describeEntry(e) ?? "");
    const all = [...out.map(([w, t]) => [w, t]), ...feed.map((t) => ["feed", t])];
    const offenders = all.filter(([, t]) => /a person approved|by a person/i.test(t)).map(([w, t]) => `${w}: ${t.slice(0, 160)}`);
    assert.deepEqual(offenders, [], offenders.join("\n"));
    assert.ok(all.some(([, t]) => /Sam Rivera/.test(t)), "the name is said");
  } finally {
    sim.clearApprovers();
  }
});
