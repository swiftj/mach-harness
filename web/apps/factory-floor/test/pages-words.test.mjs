// Analytics (every area), Decisions in force, the Help sheet and the Simulation's story, read as a
// product owner reads them: no record or event name, no snake_case field, no metric code or rule id
// inside a sentence, no API path, no comparison sign, and none of the words the Floor does not use
// ("kind", "cell", "script", "engine", "(s)", an em dash). Each area is rendered against the
// Simulation's history and against the observer's recorded replies (test/fixtures/analytics).
// The owner, 2026-11-29: plain sentences a non-engineer product owner can read.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./_render.mjs";
import { sim } from "./_load.mjs";

const { createElement } = await import("react");
const { renderToStaticMarkup } = await import("react-dom/server");
const { TooltipProvider } = await import("@mach/ui");
const { wallMoment } = await import("../src/shell/time.ts");
const { createSceneStore } = await import("../src/scene/store.ts");
const { manualClock } = await import("../src/scene/clock.ts");
const { SceneStoreProvider } = await import("../src/scene/react.ts");
const { EVENT_WORDS } = await import("../src/sim/human.ts");
const { AnalyticsView } = await import("../src/analytics/ui/Workspace.tsx");
const D = await import("../src/analytics/data/index.ts");
const L = await import("../src/analytics/wire/load.ts");
const Q = await import("../src/analytics/wire/query.ts");
const { beginSnapshot } = await import("../src/analytics/data/snapshot.ts");
const { simulatedAnalytics } = await import("../src/analytics/data/simulation.ts");
const { FIXTURE_END } = await import("../src/analytics/fixtures/index.ts");
const { createObserverClient } = await import("../src/live/observer.ts");
const { ListView, DecisionView } = await import("../src/decisions/Workspace.tsx");
const M = await import("../src/decisions/model.ts");
const F = await import("../src/decisions/fixture.ts");
const { timeExamples } = await import("../src/shell/HelpSheet.tsx");

/** The words of rendered HTML: text only, one space between. */
function wordsOf(html) {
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

const EVENT_TYPES = Object.keys(EVENT_WORDS);

/** What a product owner must never read, each with what it is. */
export function faultsIn(text) {
  const found = [];
  for (const type of EVENT_TYPES) if (new RegExp(`(^|[^A-Za-z0-9_./-])${type.replace(/[.]/g, "\\.")}($|[^A-Za-z0-9_-])`).test(text)) found.push(`record type ${type}`);
  const checks = [
    [/\b[a-z]+_[a-z_]+\b/g, "a field name"],
    [/\b[a-z]+\.[a-z][a-z_-]+(?::[a-z-]+)?\b/g, "a dotted id"],
    [/\b(?:[CKQRSTWXG][0-9]{1,2}b?)\b/g, "a metric code"],
    [/\/api\/v1\//g, "an API path"],
    [/>=|<=/g, "a comparison sign"],
    [/\bn \d/g, "'n' before a count"],
    [/\b(?:kinds?|cells?|scripts?|engine|light path)\b/gi, "a word the Floor does not use"],
    [/\(s\)/g, "an '(s)' plural"],
    [/—/g, "an em dash"],
    [/(?<!\d )\b(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) \d{1,2}\b(?!:)/g, "a date with its month first"],
    [/\b(?:Today|Yesterday|today|yesterday|\d{1,2} [A-Z][a-z]{2}) \d{1,2}:\d{2}:\d{2}/g, "seconds outside a list of records"],
    [/\bobserve\.py\b|\bcleanup writes\b|\blifecycle log\b|\bhuman_approval\b|\bevent contract\b/g, "a record or file name"],
  ];
  for (const [re, what] of checks) for (const m of text.matchAll(re)) found.push(`${what}: "${m[0]}"`);
  return [...new Set(found)];
}

test("the checker catches what the owner listed", () => {
  for (const bad of ["Refusals of the build.red gate", "flow.wait-p90:person", "scorecard.rounds", "result.num_turns", "K6", "(C1, …)", "(T2)", "Rule: p90 >= 8 h", "n 6", "/api/v1/runs", "Tokens by kind", "a cell's record", "A MACH script recorded it", "run records with human_approval", "1 ticket(s)", "a — b"])
    assert.ok(faultsIn(bad).length, bad);
  assert.deepEqual(faultsIn("The check that tests fail first refused work on 179 tickets; 6 waits measured; SYN-001 and ADR-0007."), []);
});

// ---------------------------------------------------------------- Analytics

const AREAS = ["pulse", "flow", "quality", "economics", "reliability", "compare", "opportunities"];
const VIEW = { window: "all", risk: null, appType: null, model: null, station: null, pick: null, compare: null, rows: null };

function renderArea(area, loaded, source) {
  const store = createSceneStore({ fixture: sim.SCENARIO, clock: manualClock() });
  const props = { data: loaded.data, insights: loaded.insights, configs: loaded.configs, source, asOf: Q.asOfWords({ area: source, window: "all" }), sourceLabel: source === "simulation" ? "Simulation" : "Live Factory", view: { ...VIEW, area }, onView() {}, onOpen() {} };
  return wordsOf(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(SceneStoreProvider, { store }, createElement(AnalyticsView, props)))));
}

const input = (data, source, area, endMs) => ({ session: beginSnapshot(data), data, source, plan: Q.planFor(area, null), fromMs: null, toMs: null, filters: {}, model: null, contractFilters: { window: "all", risk: null, app_type: null, model: null }, endMs });

test("every Analytics area over the Simulation's history reads as a person's words", async () => {
  for (const area of AREAS) {
    const data = simulatedAnalytics();
    const loaded = await L.loadArea(input(data, "simulation", area, FIXTURE_END));
    assert.equal(loaded.data.state, "ready", area);
    const text = renderArea(area, loaded, "simulation");
    assert.ok(text.length > 400, `${area} rendered`);
    assert.deepEqual(faultsIn(text), [], `${area}: ${text.slice(0, 200)}`);
  }
});

const rec = (name) => JSON.parse(readFileSync(new URL(`./fixtures/analytics/${name}.json`, import.meta.url), "utf8")).body;
const R = { metrics: rec("metrics"), last: rec("metrics-last-runs"), phase: rec("metrics-phase"), head: rec("metrics-head"), insights: rec("insights"), concurrency: rec("concurrency"), status: rec("factory-status"), flow: rec("flow"), contributors: rec("contributors"), runs: rec("runs"), executions: rec("executions"), session: rec("session") };
function observer() {
  const route = (url) => {
    if (url.startsWith("/session")) return [200, R.session];
    if (url.startsWith("/analytics/metrics")) return [200, url.includes("phase") ? R.phase : url.includes("last_runs") ? R.last : url.includes("ids=T1%2CQ2%2CK1") ? R.head : R.metrics];
    if (url.startsWith("/analytics/flow")) return [200, R.flow];
    // The one recorded contributors list is C1's: any other figure's list is not served here.
    if (url.startsWith("/analytics/contributors")) return /metric=C1(&|$)/.test(url) ? [200, R.contributors] : [404, { ok: false, error: { kind: "not_found", message: "Not recorded for this test." } }];
    if (url.startsWith("/analytics/runs")) return [200, url.includes("of=executions") ? R.executions : R.runs];
    if (url.startsWith("/analytics/insights")) return [200, R.insights];
    if (url.startsWith("/concurrency")) return [200, R.concurrency];
    if (url.startsWith("/factory/status")) return [200, R.status];
    return [404, { ok: false, error: { kind: "not_found", message: "There is no such route." } }];
  };
  const fetch = async (url) => {
    const [status, body] = route(url.replace(/^\/api\/v1/, ""));
    return { status, json: async () => body };
  };
  return D.observerAnalytics(createObserverClient({ fetch }));
}

test("every Analytics area over the observer's recorded replies reads as a person's words", async () => {
  for (const area of AREAS) {
    const data = observer();
    const loaded = await L.loadArea(input(data, "live", area, null));
    assert.equal(loaded.data.state, "ready", area);
    const text = renderArea(area, loaded, "live");
    assert.ok(text.length > 400, `${area} rendered`);
    assert.deepEqual(faultsIn(text), [], `${area}: ${text.slice(0, 200)}`);
  }
});

test("Improvement opportunities name a check by its name and a rule by its condition, never by its id", async () => {
  const loaded = await L.loadArea(input(observer(), "live", "opportunities", null));
  const text = renderArea("opportunities", loaded, "live");
  assert.match(text, /The check that tests fail first refused work on 32 tickets/);
  assert.match(text, /Rule when one wait in ten lasts 8 h or more/);
  assert.doesNotMatch(text, /Metrics|trend\.review-rejections|economics\.cost-later-window/);
});

test("Pulse says the steps of delivery once each: a count, never its unit again", async () => {
  const loaded = await L.loadArea(input(observer(), "live", "pulse", null));
  const text = renderArea("pulse", loaded, "live");
  assert.doesNotMatch(text, /Executions completed \S+ executions|Tickets merged \S+ tickets/);
});

// ---------------------------------------------------------------- behind a figure: the definition, the rows, Compare

const DEF = await import("../src/analytics/model/definition.ts");
const { Rows } = await import("../src/analytics/ui/areas/RefList.tsx");
const { CATALOG } = await import("../src/analytics/fixtures/catalog.ts");
const { pulse: pulseSrc } = { pulse: readFileSync(new URL("../src/analytics/ui/kit.tsx", import.meta.url), "utf8") };

test("a figure's definition says what it measures, what it counts and over what period, never its code", () => {
  // The pop-up's own words come from these; its frame (kit.tsx Definition) shows no id and no note about the catalog.
  assert.doesNotMatch(pulseSrc, /\{row\.id\}\s*<\/span>|catalog's name and meaning/);
  assert.match(pulseSrc, />Period</);
  assert.match(pulseSrc, />Counted</);
  const recorded = R.metrics?.data?.metrics ?? R.metrics?.data?.rows ?? [];
  const rows = [...CATALOG, ...(Array.isArray(recorded) ? recorded : [])];
  assert.ok(rows.length >= 40, "every catalog row is read");
  for (const row of rows) {
    if (!row.numerator) continue;
    for (const shows of ["value", "numerator"]) {
      const words = `${DEF.measuresWords(row, shows)} ${DEF.sourceWords(row)}`;
      assert.deepEqual(faultsIn(words), [], `${row.id}: ${words}`);
      assert.doesNotMatch(words, new RegExp(`\\b${row.id}\\b`), `${row.id}: its code`);
      assert.doesNotMatch(words, /\(recorded by MACH as it happened\)|as Claude Code reported it$/, `${row.id}: how it is known said twice`);
    }
  }
  assert.equal(DEF.measuresWords({ kind: "mean", unit: "usd", name: "Recorded cost per execution", numerator: "the cost Claude reported for each completed execution", denominator: "executions with a recorded cost" }, "numerator"), "The cost Claude reported for each completed execution, added up.");
  assert.equal(DEF.measuresWords({ kind: "rate", unit: "", name: "Executions that moved the ticket", numerator: "executions that completed", denominator: "executions that completed or failed" }, "numerator"), "The number of executions that completed.");
  assert.equal(DEF.exclusionWords("no merge in the lifecycle log"), "merged by its finished-ticket record, with no merge in its station history");
  assert.deepEqual(faultsIn(DEF.exclusionWords("completed with no usage record from the stream")), []);
});

test("the rows behind a figure name the ticket and when, never an execution's id as words", async () => {
  const pages = {};
  for (const area of AREAS) Object.assign(pages, (await L.loadArea(input(simulatedAnalytics(), "simulation", area, FIXTURE_END))).data.value.contributors);
  const keys = Object.keys(pages);
  assert.ok(keys.length >= 5, "the drawer is read for several figures");
  assert.ok(keys.some((k) => pages[k].items.some((c) => c.ref.startsWith("execution:"))), "executions are among the rows read");
  const units = { K1: "usd", K4: "usd", C1: "ms", C3: "ms", W3: "ms", Q2: "rate" };
  for (const key of keys) {
    const metric = key.split("|")[0];
    const req = { key, title: `Rows of ${metric}`, unit: units[metric] ?? "count", ...(metric === "Q2" ? { rateWords: ["first pass", "more rounds"] } : {}) };
    const text = wordsOf(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(Rows, { req, data: { state: "ready", value: pages[key] }, onClose() {}, onOpen() {} })))).replace(`Rows of ${metric}`, "");
    // The drawer is a list of records: its moments are to the second, where their order matters.
    assert.deepEqual(faultsIn(text).filter((f) => !f.startsWith("seconds outside a list of records")), [], `${key}: ${text.slice(0, 200)}`);
    for (const c of pages[key].items) if (c.execution) assert.ok(!text.includes(`execution ${c.execution}`), `${key}: "execution ${c.execution}" as words`);
    assert.doesNotMatch(text, /\b(?:build|verify|review|merge|groom|plan|audit|cleanup) (?:gate|round)\b|\bcontributing\b|\bserved\b|\byes\b/, `${key}: a key or an engineer's word`);
  }
});

test("Compare with two groups chosen reads as a person's words, for each way of comparing", async () => {
  const choices = [
    { by: "risk", a: "Medium", b: "Low" },
    { by: "app_type", a: "web", b: "api" },
    { by: "period", a: null, b: null },
  ];
  for (const source of ["simulation", "live"]) {
    const loaded = source === "simulation" ? await L.loadArea(input(simulatedAnalytics(), "simulation", "compare", FIXTURE_END)) : await L.loadArea(input(observer(), "live", "compare", null));
    for (const compare of choices) {
      const store = createSceneStore({ fixture: sim.SCENARIO, clock: manualClock() });
      const props = { data: loaded.data, insights: loaded.insights, configs: loaded.configs, source, asOf: Q.asOfWords({ area: source, window: "all" }), sourceLabel: source, view: { ...VIEW, area: "compare", compare }, onView() {}, onOpen() {} };
      const text = wordsOf(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(SceneStoreProvider, { store }, createElement(AnalyticsView, props)))));
      assert.deepEqual(faultsIn(text), [], `${source} ${compare.by}: ${text.slice(0, 200)}`);
      assert.doesNotMatch(text, /\b(?:Cli|Api|Grpc) apps\b|\(\d+ points\)|\d+ (?:hours?|minutes?|seconds?)\b/, `${source} ${compare.by}`);
    }
  }
});

// ---------------------------------------------------------------- Decisions in force

/** A project's reply as the observer gives it, with the baseline missing two topics, no folder of decisions, and a project-added topic. */
function liveReply() {
  const s = structuredClone(F.SAMPLE_DECISIONS);
  s.source = { kind: "project", dir: "docs/adr", dir_found: false, dir_setting_problem: false, config: "read" };
  s.basis = "Read from the project's decision files as they are on disk in its main checkout.";
  s.adrs = [];
  s.problems = [];
  s.baseline.topics.push({ topic: "security", description: "A topic this project added to adr.required_topics in .factory/config.json.", added_by_project: true, covered_by: [], files: [] });
  return s;
}

const decisions = (view) => wordsOf(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(ListView, { load: { state: "ready", data: view }, onOpen() {}, onRetry() {} }))));

test("Decisions in force: topics by name, the setting named once beside what it does, and a person, never an engineer", () => {
  for (const reply of [F.SAMPLE_DECISIONS, liveReply()]) {
    const text = decisions(M.readDecisions(reply));
    // The setting's name may appear once, as a secondary reference after the sentence it belongs to, never inside it.
    assert.ok((text.match(/adr\.required_topics/g) ?? []).length <= 1, "the setting is named at most once");
    assert.match(text, /the project's settings\. Setting: adr\.required_topics/, "the sentence ends before the setting is named");
    assert.doesNotMatch(text, /\(adr\.required_topics\)/, "not in brackets inside the sentence");
    const rest = text.replace("Setting: adr.required_topics", "").replace(/\S+\.md\b/g, "");
    assert.deepEqual(faultsIn(rest), [], rest.slice(0, 300));
    assert.doesNotMatch(rest, /\bengineer\b(?! found)/, "a person decides, as everywhere else");
    assert.doesNotMatch(rest, /\.factory\/config\.json|docs\/adr|topic:</);
    assert.match(text, /Coding standards/);
    assert.doesNotMatch(text, /coding-standards/);
  }
  const live = decisions(M.readDecisions(liveReply()));
  assert.match(live, /This project has no folder of decisions yet\. A person drafts the baseline/);
  assert.match(live, /Security A topic this project added to its required list\./);
});

test("one decision's page: what it applies to in words, and its topics by name", () => {
  for (const id of ["ADR-0001", "ADR-0004", "ADR-0008"]) {
    const sample = F.sampleDecision(id);
    if (!sample) continue;
    const text = wordsOf(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(DecisionView, { id, load: { state: "ready", data: M.readDecision(sample, id) }, headingRef: { current: null }, onBack() {}, onOpen() {}, onRetry() {} }))));
    // The decision's own text is the file as written (people's words, quoted); the page's words are checked around it.
    const page = text.replace(/The decision as written[\s\S]*?(?=Tickets planned under it)/, "").replace(/Why: [^.]*\./g, "").replace(/\S+\.md\b/g, "");
    assert.deepEqual(faultsIn(page), [], `${id}: ${page.slice(0, 300)}`);
    assert.doesNotMatch(page, /topic:/, id);
    // Each fact once: the status is the mark, a topic is not repeated as "the topic …", no empty section, Escape said in words.
    assert.doesNotMatch(page, /\bStatus (?:Accepted|Proposed|Superseded)|the topic “|\(Escape\)/, id);
    assert.doesNotMatch(page, /Where it is changed (?:The decision as written|Tickets planned)/, `${id}: an empty section`);
  }
});

// ---------------------------------------------------------------- Help

test("Help describes the Floor as it is, and its times come from the app's one formatter", () => {
  const help = readFileSync(new URL("../src/shell/HelpSheet.tsx", import.meta.url), "utf8");
  const said = help.replace(/\/\*[\s\S]*?\*\//g, "").replace(/\/\/.*$/gm, "");
  assert.doesNotMatch(said, /\bscript\b/i, "MACH records things, never a script");
  assert.doesNotMatch(said, /shows the present only|has no control that starts, pauses, schedules or approves/);
  assert.match(said, /records that person's decision \(approve, send back, carry on, merge\)/);
  assert.match(said, /It never starts, enables or schedules a Factory/);
  assert.doesNotMatch(said, /“Today 14:53”|“Yesterday 20:02”|“24 Nov 20:02”/, "no hard-coded example: the formatter writes them");
  const now = Date.UTC(2026, 10, 29, 12, 0);
  const t = timeExamples(now);
  const at = (back, h, m) => {
    const d = new Date(now);
    d.setDate(d.getDate() - back);
    d.setHours(h, m, 0, 0);
    return d.getTime();
  };
  assert.equal(t.today, wallMoment(at(0, 14, 53), "minute", now).text);
  assert.equal(t.yesterday, wallMoment(at(1, 20, 2), "minute", now).text);
  const older = wallMoment(at(3, 20, 2), "minute", now);
  assert.equal(t.older, `${older.text} · ${older.age}`, "an older moment says how old it is, as the screens do");
});

// ---------------------------------------------------------------- the Simulation's story

test("the Simulation's chapters are told in the reader's words", () => {
  for (const c of sim.SCENARIO.chapters) {
    assert.deepEqual(faultsIn(`${c.title} ${c.summary}`), [], `${c.id}: ${c.title}: ${c.summary}`);
  }
  assert.ok(sim.SCENARIO.chapters.some((c) => c.title === "Three tickets start"));
});
