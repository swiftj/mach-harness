// One moment format and one duration format, everywhere on the Factory Floor (the owner, 0.30.0):
// a moment with its day first ("Today 07:29 AM", "28 Nov 07:29 AM"), its clock in the person's own
// locale, to the minute except in a list of records; a duration with a unit on every number
// ("5 h 54 min", never "5 h 54"). Both come from the shared formatter (@mach/ui/datetime). This reads
// every pane the inspector can show, for the Simulation and for a real history, and fails on a time
// or a duration printed any other way; and it fails on a screen's source that formats a time itself.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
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
const time = await import("../src/shell/time.ts");

const words = (html) =>
  html
    .replace(/<[^>]+>/g, " ")
    .replace(/&#x27;|&#39;/g, "'")
    .replace(/&quot;/g, '"')
    .replace(/&amp;/g, "&")
    .replace(/\s+/g, " ")
    .trim();
const render = (store) => words(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(SceneStoreProvider, { store }, createElement(Inspector)))));

const MONTH = "(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)";
/** What may stand before a clock: the shared formatter's day words, or a span's "to". */
const BEFORE_CLOCK = new RegExp(`(?:Today|Yesterday|today|yesterday|\\d{1,2} ${MONTH}(?: \\d{4},)?|to|at most) $`);
const CLOCK = /\b\d{1,2}:\d{2}(?::\d{2})?(?:\.\d)?(?: ?[AP]M)?/g;

/** Every time or duration in `text` not in the one format: a list of what is wrong, with the words around it. */
export function strayTimes(text, { scenario = false } = {}) {
  const found = [];
  const around = (i, n) => text.slice(Math.max(0, i - 24), i + n + 12);
  for (const m of text.matchAll(CLOCK)) {
    const at = m.index;
    if (scenario) {
      // The Simulation's one form: mm:ss, never tenths, never a wall clock.
      if (!/^\d{2}:\d{2}$/.test(m[0])) found.push(`scenario time "${m[0]}" in "${around(at, m[0].length)}"`);
      continue;
    }
    if (/\.\d$/.test(m[0])) found.push(`tenths "${m[0]}"`);
    if (!BEFORE_CLOCK.test(text.slice(Math.max(0, at - 24), at))) found.push(`a clock without its day "${around(at, m[0].length)}"`);
  }
  // The month first ("Nov 11"): the shared formatter says the day first.
  for (const m of text.matchAll(new RegExp(`(?<!\\d )\\b${MONTH} \\d{1,2}\\b(?!:)`, "g"))) found.push(`month first "${around(m.index, m[0].length)}"`);
  // A unit left off the last number ("5 h 54"), or a duration in other words.
  for (const m of text.matchAll(/\b\d+ (?:d \d+(?! h)|h \d+(?! min)|min \d+(?! s))\b/g)) found.push(`a number without its unit "${around(m.index, m[0].length)}"`);
  for (const m of text.matchAll(/\b\d+(?:\.\d+)? ?(?:hours?|hrs?|minutes?|mins|seconds?|secs?)\b/g)) found.push(`a duration in other words "${m[0]}"`);
  for (const m of text.matchAll(/\b\d+\.\d+ s\b/g)) found.push(`a fraction of a second "${m[0]}"`);
  if (/≈ ?\d/.test(text)) found.push("an approximate duration (≈)");
  return found;
}

/** Every entity a pane can show in a scene. */
function entitiesOf(scene) {
  const out = new Set(["actor:supervisor", "actor:scheduler"]);
  for (const s of Object.values(scene.slices)) out.add(`slice:${s.id}`);
  for (const x of Object.values(scene.executions)) out.add(`execution:${x.id}`);
  for (const g of Object.values(scene.gates)) out.add(`gate:${g.id}`);
  for (const c of Object.values(scene.cells)) {
    out.add(`cell:${c.ticketId}`);
    for (const st of new Set(c.visits.map((v) => v.station))) out.add(`station:${c.ticketId}/${st}`);
    for (const id of c.agentOrder.slice(0, 6)) {
      const a = c.agents[id];
      if (!a) continue;
      out.add(`agent:${a.id}`);
      for (const call of a.toolCalls.slice(0, 2)) out.add(`tool:${call.id}`);
    }
    for (const a of c.artifacts.slice(0, 4)) out.add(`artifact:${a.id}`);
  }
  return [...out];
}

test("the guard bites: each form the owner saw is caught, the one format passes", () => {
  assert.ok(strayTimes("Builder · Sonnet · for 5 h 54").some((x) => x.includes("without its unit")));
  assert.ok(strayTimes("History held from Nov 11 04:49 AM · 18 d ago").some((x) => x.includes("month first")));
  assert.ok(strayTimes("Started 10:13:01 AM").some((x) => x.includes("without its day")));
  assert.ok(strayTimes("Delivery lag 1.2 s").some((x) => x.includes("fraction")));
  assert.ok(strayTimes("at 04:12.5", { scenario: true }).length);
  assert.deepEqual(strayTimes("Waiting since today 07:29 AM, for 5 h 54 min. 28 Nov 07:29 AM · 2 d ago. Today 14:53 to 14:55."), []);
  assert.deepEqual(strayTimes("Chapter 3, from 04:12. 04:12 to at most 04:18.", { scenario: true }), []);
});

test("every pane of the Simulation's whole run says its moments as mm:ss and its durations with their units", () => {
  time.setTimeBase("scenario");
  const store = createSceneStore({ fixture: sim.SCENARIO, clock: manualClock() });
  const hook = {};
  installMachSimHook(store, hook);
  hook.__machSim.seek(sim.SCENARIO.duration);
  const offenders = [];
  for (const entity of entitiesOf(sim.finalScene(sim.SCENARIO))) {
    store.select(entity);
    for (const f of strayTimes(render(store), { scenario: true })) offenders.push(`${entity}: ${f}`);
  }
  assert.deepEqual(offenders, [], offenders.slice(0, 30).join("\n"));
});

test("every pane of a real history says its moments day first, to the minute, and its durations with their units", () => {
  time.setTimeBase("wall");
  try {
    const run = beltRun({ approve: true, decision: "APPROVED" });
    const log = live.createLiveLog();
    const final = finalize(run.events);
    log.ingest(final);
    const store = createSceneStore({ source: "live", log, clock: manualClock() });
    store.logChanged();
    store.setLiveEdge(Math.max(...final.map((e) => Date.parse(e.time?.occurred_at ?? 0) || 0)) + 1000);
    const scene = log.sceneAt(store.getState().now);
    const offenders = [];
    for (const entity of entitiesOf(scene)) {
      store.select(entity);
      const text = render(store);
      for (const f of strayTimes(text)) offenders.push(`${entity}: ${f}`);
      // To the minute on a pane: seconds belong to a list of records (the Evidence Tracker, a full record).
      for (const m of text.matchAll(/(?:Today|Yesterday|today|yesterday|\d{1,2} [A-Z][a-z]{2}) \d{1,2}:\d{2}:\d{2}/g)) offenders.push(`${entity}: seconds on a pane "${m[0]}"`);
    }
    assert.deepEqual(offenders, [], offenders.slice(0, 30).join("\n"));
  } finally {
    time.setTimeBase("scenario");
  }
});

/** Every source file of a screen: the Line, the Floor, Analytics, Decisions in force and Help (not the development pages). */
function screenSources(dir) {
  const out = [];
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) {
      if (name === "dev") continue;
      out.push(...screenSources(path));
    } else if (/\.(ts|tsx)$/.test(name)) out.push(path);
  }
  return out;
}

test("no screen formats a time or a duration itself: the shared formatter does", () => {
  const src = new URL("../src", import.meta.url).pathname;
  const offenders = [];
  for (const file of screenSources(src)) {
    const rel = file.slice(src.length + 1);
    // The formatter's own wrapper, and the drawing's internals (layout and motion, not words).
    if (rel === "shell/time.ts") continue;
    // Analytics' chart axes: tick labels on the observer's whole UTC buckets (style guide 9.5), not moments.
    if (rel === "analytics/model/scale.ts") continue;
    const text = readFileSync(file, "utf8");
    if (/new Intl\.DateTimeFormat|toLocale(?:Time|Date)String|\.getHours\(\)|\.getMinutes\(\)|\.getUTCHours\(\)/.test(text)) offenders.push(`${rel}: formats a time itself`);
    // A duration made by hand: hours and minutes counted out in a template ("${h} h ${m}").
    if (/\$\{[^}]*\} h \$\{[^}]*\}(?! min)/.test(text) && !/atlas\/derive\.ts$/.test(rel)) offenders.push(`${rel}: makes a duration by hand`);
  }
  assert.deepEqual(offenders, []);
});

// ---------------------------------------------------------------- Analytics (0.30.0)

test("every Analytics area says its durations in the one format, on screen and in the words given to a screen reader", async () => {
  const { AnalyticsView } = await import("../src/analytics/ui/Workspace.tsx");
  const L = await import("../src/analytics/wire/load.ts");
  const Q = await import("../src/analytics/wire/query.ts");
  const { beginSnapshot } = await import("../src/analytics/data/snapshot.ts");
  const { simulatedAnalytics } = await import("../src/analytics/data/simulation.ts");
  const { FIXTURE_END } = await import("../src/analytics/fixtures/index.ts");
  // Every text the page holds, the hidden summaries and the marks' names included.
  const all = (html) => words(html.replace(/aria-label="([^"]*)"/g, " $1 "));
  const offenders = [];
  for (const area of ["pulse", "flow", "quality", "economics", "reliability", "compare", "opportunities"]) {
    const data = simulatedAnalytics();
    const loaded = await L.loadArea({ session: beginSnapshot(data), data, source: "simulation", plan: Q.planFor(area, null), fromMs: null, toMs: null, filters: {}, model: null, contractFilters: { window: "all", risk: null, app_type: null, model: null }, endMs: FIXTURE_END });
    const store = createSceneStore({ fixture: sim.SCENARIO, clock: manualClock() });
    const view = { area, window: "all", risk: null, appType: null, model: null, station: null, pick: null, compare: null, rows: null };
    const props = { data: loaded.data, insights: loaded.insights, configs: loaded.configs, source: "simulation", asOf: Q.asOfWords({ area: "simulation", window: "all" }), sourceLabel: "Simulation", view, onView() {}, onOpen() {} };
    const text = all(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(SceneStoreProvider, { store }, createElement(AnalyticsView, props)))));
    assert.ok(text.length > 400, `${area} rendered`);
    // Spelled-out durations ("3 minutes 32 seconds"), fractions of a second and approximations. (Table cells run
    // together once tags are gone, so "a number without its unit" would read "2 d 9 h 114" across two cells.)
    for (const f of strayTimes(text).filter((x) => /other words|fraction|≈/.test(x))) offenders.push(`${area}: ${f}`);
  }
  assert.deepEqual(offenders, [], offenders.slice(0, 20).join("\n"));
});
