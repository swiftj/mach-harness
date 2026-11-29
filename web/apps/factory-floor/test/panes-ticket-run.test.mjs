// The ticket, slice, dependency, run, workflow and project panes, read as a first-time reader reads
// them (the owner's check of 2026-11-29): each fact once, nothing that contradicts the pane, no code
// where words belong, no time made up for a moment no record gives.
import { test } from "node:test";
import assert from "node:assert/strict";
import "./_render.mjs";
import { sim, live } from "./_load.mjs";
import { beltRun, ev, finalize } from "./fixtures/v3.mjs";

const { createElement } = await import("react");
const { renderToStaticMarkup } = await import("react-dom/server");
const { createSceneStore } = await import("../src/scene/store.ts");
const { manualClock } = await import("../src/scene/clock.ts");
const { SceneStoreProvider } = await import("../src/scene/react.ts");
const { Inspector, cellHeaderLook } = await import("../src/shell/inspector/Inspector.tsx");
const { dependencyNow } = await import("../src/shell/inspector/anatomies.tsx");
const words = await import("../src/shell/inspector/words.ts");
const R = await import("../src/sim/reducer.ts");
const { TooltipProvider } = await import("@mach/ui");

const text = (html) => html.replace(/<[^>]+>/g, " ").replace(/&#x27;|&#39;/g, "'").replace(/&amp;/g, "&").replace(/\s+/g, " ").trim();
const render = (store) => text(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(SceneStoreProvider, { store }, createElement(Inspector)))));

function liveStore(events) {
  const log = live.createLiveLog();
  const final = finalize(events);
  log.ingest(final);
  const store = createSceneStore({ source: "live", log, clock: manualClock() });
  store.logChanged();
  store.setLiveEdge(Math.max(...final.map((e) => Date.parse(e.time?.occurred_at ?? 0) || 0)) + 1000);
  return store;
}

/** What none of these panes may say: each a fault found on a real screen. */
const FAULTS = [
  [/or still open/, "an end 'not recorded, or still open' on something the status says is open or over"],
  [/plan's exit/, "the plan's provenance in its facts"],
  [/\bapp type (web|cli|api|rest|grpc|desktop|mobile|library)\b/i, "an app type code"],
  [/\(recorded\)|never per agent/, "a note on how a cost was recorded"],
  [/Execution of|Workflow ended|Still running/, "the old run words"],
  [/nothing here stands in/, "the old 'not recorded' sentence"],
  [/Started not yet/, "'not yet' for a run that is over"],
  [/Now Merged\./, "'Now' repeating the status"],
  [/Cleared not yet|Waits SLICE|In progress\./, "a dependency's facts repeating its heading"],
  [/the observer's fixtures come from/, "the observer's test words"],
];

const faultsIn = (pane) => FAULTS.filter(([re]) => re.test(pane)).map(([, why]) => why);

test("the ticket, slice, dependency, run, workflow and project panes of a real history say each fact once, in words", () => {
  const run = beltRun({ approve: true, decision: "APPROVED", dependencies: ["SLICE-020"] });
  const store = liveStore(run.events);
  const scene = store.getState().log.sceneAt(store.getState().now);
  const refs = [
    ...Object.keys(scene.cells).map((t) => `cell:${t}`),
    ...Object.keys(scene.slices).map((s) => `slice:${s}`),
    ...Object.keys(scene.dependencies).map((d) => `dependency:${d}`),
    ...Object.keys(scene.executions).map((x) => `execution:${x}`),
    ...Object.values(scene.executions).filter((x) => x.workflowId).map((x) => `workflow:${x.workflowId}`),
    `project:${scene.project.id || "project"}`,
  ];
  assert.ok(refs.some((r) => r.startsWith("workflow:")), "a workflow pane is among them");
  const offenders = [];
  for (const r of refs) {
    store.select(r);
    for (const f of faultsIn(render(store))) offenders.push(`${r}: ${f}`);
  }
  assert.deepEqual(offenders, []);
  store.select(`execution:${Object.keys(scene.executions)[0]}`);
  assert.match(render(store), /^Run of 131/, "a run is headed as the run it is");
});

test("a slice the window names without materializing is seeded, so a dependency on it reads satisfied once it is integrated", () => {
  const T0 = Date.UTC(2026, 10, 12, 9, 0, 0);
  const state = { slices: [{ slice_id: "SLICE-019", ticket_id: "129", state: "completed" }, { slice_id: "SLICE-020", ticket_id: "130", state: "completed", commit: "abc1234", dependencies: ["SLICE-019"] }], cells: [], executions: [] };
  // The window holds the slice's integration (it names it) but not its materialization.
  const integrated = ev("slice.integrated", { stream: "intake-log", key: "i:early", seq: 1, t: T0 - 60_000, precision: "s", ids: { slice_id: "SLICE-020", ticket_id: "130" }, entities: ["slice:SLICE-020"], data: { commit: "abc1234" } });
  const run = beltRun({ dependencies: ["SLICE-020"], t0: T0 });
  const window = [integrated, ...run.events];
  const seed = live.untouched(state, finalize(window));
  assert.deepEqual(seed?.slices.map((x) => [x.slice_id, x.if_absent === true]), [["SLICE-019", false], ["SLICE-020", true]]);
  const snap = ev("client.snapshot_applied", { stream: "observer", key: "o:snap", seq: 1, t: T0 - 120_000, data: { state: seed } });
  const store = liveStore([snap, ...window]);
  const scene = store.getState().log.sceneAt(store.getState().now);
  assert.equal(scene.slices["SLICE-020"]?.scheduler, "integrated");
  assert.equal(scene.dependencies["SLICE-021->SLICE-020"]?.state, "satisfied");
  // The seeded slice's own dependency, which its older materialization made: there, and satisfied.
  assert.equal(scene.dependencies["SLICE-020->SLICE-019"]?.state, "satisfied");
  for (const r of ["slice:SLICE-020", "dependency:SLICE-020->SLICE-019"]) {
    store.select(r);
    assert.doesNotMatch(render(store), /Nothing recorded for it yet/, r);
  }
  store.select("slice:SLICE-020");
  store.select("dependency:SLICE-021->SLICE-020");
  const dep = render(store);
  assert.match(dep, /Satisfied/);
  assert.match(dep, /SLICE-020 is integrated, so SLICE-021 is no longer held by it\./);
  assert.deepEqual(faultsIn(dep), []);
});

test("the words behind those panes", () => {
  // A dependency on an integrated slice holds nothing, whatever its own record last said.
  const blocking = { id: "A->B", from: "A", to: "B", state: "blocking", satisfiedAt: null, satisfiedSeq: null };
  assert.equal(dependencyNow(blocking, true).state, "satisfied");
  assert.equal(dependencyNow(blocking, false), blocking);
  // A ticket no stage is recorded for, whose slice waits: it waits; it is not "Grooming".
  const sceneWith = (scheduler) => {
    const s = sim.emptyScene(live.LIVE_DEFINITIONS, sim.provenance("live"));
    const slice = { id: "S", title: "S", summary: "", epicId: null, epicTitle: null, issue: null, revision: 1, risk: "Medium", ticketId: "T", dependsOn: [], scheduler, reasons: [], since: 0, integratedCommit: null, history: [], meta: R.newCell("T", "S", live.LIVE_DEFINITIONS, 0).meta };
    return { ...s, slices: { S: slice }, cells: { T: R.newCell("T", "S", live.LIVE_DEFINITIONS, 0) } };
  };
  const waiting = sceneWith("waiting-on-dependency");
  assert.equal(cellHeaderLook(sim.ticketNow(waiting, waiting.cells.T)).label, "Waiting on another slice");
  const going = sceneWith("dispatched");
  assert.notEqual(cellHeaderLook(sim.ticketNow(going, going.cells.T)).label, "Waiting on another slice");
  // The plan's facts and the end of something that is over.
  assert.equal(words.planWords({ appType: "cli", risk: "Medium", contracts: 1, tasks: 4, authority: "authoritative" }), "Command-line tool, Medium risk, 1 contract, 4 tasks");
  assert.equal(words.recordTimesWords({ start: "measured", end: "unknown" }), "End not recorded");
  assert.equal(sim.appTypeWords("web"), "web app");
  assert.equal(sim.RECOVERY_WORDS["outcome-unknown"], "The supervisor could not learn how it ended");
});
