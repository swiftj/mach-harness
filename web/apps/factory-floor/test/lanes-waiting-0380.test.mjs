// 0.38.0: a lane that waits for a free builder place says why. The build station records, in the
// ticket's build.json, which lanes wait, the places given and the limit, the other tickets using the
// places and one sentence a person reads; the observer serves it as `lanes.waiting`. The Line's strip
// and the ticket's side panel show that lane as waiting, with the sentence, in the held state's shape
// (never at work, never stopped, nothing moving). A lane not handed out with no such record is shown
// exactly as before. The record is written here by hand, as the station writes it.
import { test } from "node:test";
import assert from "node:assert/strict";
import "./_load.mjs";
import "./_render.mjs";

const M = await import("../src/line/lanesModel.ts");
const { LanesStrip, LanesPart } = await import("../src/line/Lanes.tsx");
const { createElement } = await import("react");
const { renderToStaticMarkup } = await import("react-dom/server");

const T0 = Date.UTC(2026, 11, 3, 10, 0, 0);
const at = (min) => new Date(T0 + min * 60_000).toISOString().replace(".000Z", "Z");
const read = (r) => ({ read: r, why: null });
const WHY = "Lane L2 waits for a free builder place: 5 of 5 are in use, by tickets 12 and 14 and by lane L1 of this ticket (factory.max_builders).";

/** T-7 with L1 = T02 T03 at work and L2 = T04 T05 not handed out; `waiting` as given (absent: a reply from before 0.38.0). */
function reply(over = {}) {
  return {
    state: "open", source: "cell", build_json: read("read"), build_report: read("absent"), setting: 3, opened_at: at(5), before: [], after: [],
    lanes: [
      { lane: "L1", tasks: ["T02", "T03"], status: "open", waiting: null, record: read("read"), handed_at: at(5), started_at: at(5), last_step_at: at(9), finished_at: null, done: 1, total: 2, current: "T03" },
      { lane: "L2", tasks: ["T04", "T05"], status: "planned", waiting: "free-place", record: read("absent"), handed_at: null, started_at: null, last_step_at: null, finished_at: null, done: 0, total: 2, current: null },
    ],
    tasks: [
      { task: "T02", kind: "test", part: "lane", lane: "L1", status: "done", at: at(9) },
      { task: "T03", kind: "impl", part: "lane", lane: "L1", status: "pending" },
      { task: "T04", kind: "test", part: "lane", lane: "L2", status: "pending" },
      { task: "T05", kind: "impl", part: "lane", lane: "L2", status: "pending" },
    ],
    join: null, join_refusals: [], commits: [], gates: [],
    ...over,
  };
}

const record = (over = {}) => ({ at: at(5), lanes: ["L2"], granted: 1, max_builders: 5, used_by_others: 4, other_tickets: ["12", "14"], why: WHY, ...over });

test("the record is read tolerantly: lanes of this build, plain ticket IDs, whole numbers and one bounded line", () => {
  const r = M.readLanesReply(reply({ waiting: record({ lanes: ["L2", "L9", "lane two", "L2"], other_tickets: ["12", "../14", 14, "14"], granted: -1, why: `  ${WHY}\n` }) }));
  assert.deepEqual(r.waiting, { at: T0 + 5 * 60_000, lanes: ["L2"], granted: null, maxBuilders: 5, usedByOthers: 4, otherTickets: ["12", "14"], why: WHY });
  assert.equal(M.readLanesReply(reply()).waiting, null, "a reply from before 0.38.0");
  assert.equal(M.readLanesReply(reply({ waiting: null })).waiting, null, "no lane waits");
  assert.equal(M.readLanesReply(reply({ waiting: record({ lanes: ["L9"] }) })).waiting, null, "a record naming no lane of the build says nothing");
  assert.equal(M.readLanesReply(reply({ state: "joined", waiting: record() })).waiting, null, "once joined, nothing waits");
  assert.equal(M.readLanesReply(reply({ waiting: record({ why: "x".repeat(2000) }) })).waiting.why.length, 400, "bounded");
});

test("on the Line: the waiting lane reads as waiting for a builder place, with MACH's sentence; the lane at work is as before", () => {
  const before = M.laneLine(M.readLanesReply(reply()), null);
  const line = M.laneLine(M.readLanesReply(reply({ waiting: record() })), null);
  assert.deepEqual(line.chips.map((c) => [c.words, c.tone]), [["L1: T03, 1 of 2 done", "working"], ["L2: waiting for a free builder place", "held"]]);
  assert.deepEqual(line.chips[0], before.chips[0], "the lane at work looks as it does today");
  assert.equal(line.waiting, WHY);
  assert.equal(line.marker, before.marker);
  assert.equal(line.moment, null);
});

test("a lane not started with no waiting record is shown exactly as before", () => {
  for (const waiting of [undefined, null]) {
    const raw = reply(waiting === undefined ? {} : { waiting });
    const line = M.laneLine(M.readLanesReply(raw), null);
    assert.deepEqual(line.chips.map((c) => [c.words, c.tone]), [["L1: T03, 1 of 2 done", "working"], ["L2: waiting for a free place", "held"]]);
    assert.equal(line.waiting, null);
    const panel = M.lanesPanel(M.readLanesReply(raw), null);
    assert.equal(panel.groups.find((g) => g.key === "L2").note, "waiting for a free place");
    assert.equal(panel.groups.find((g) => g.key === "L2").waits, null);
    assert.match(panel.summary, /1 lane waits for a free place\.$/);
  }
  // Planned and not opened yet, or built one task at a time: no strip, record or not.
  assert.equal(M.laneLine(M.readLanesReply(reply({ state: "planned", waiting: record() })), null), null);
  assert.equal(M.laneLine(M.readLanesReply(reply({ state: "sequential", waiting: record() })), null), null);
  // A lane the plan gives no task yet ("planned" status in an open build with nothing recorded) keeps its words too.
  const planned = reply();
  planned.lanes[1] = { ...planned.lanes[1], waiting: null };
  assert.equal(M.laneLine(M.readLanesReply(planned), null).chips[1].words, "L2: not started, 2 tasks");
});

test("in the side panel: the lane's heading says it waits, and the sentence is under it, said once", () => {
  const panel = M.lanesPanel(M.readLanesReply(reply({ waiting: record() })), null);
  const l2 = panel.groups.find((g) => g.key === "L2");
  assert.equal(l2.note, "waiting for a free builder place");
  assert.equal(l2.waits, WHY);
  assert.equal(panel.groups.find((g) => g.key === "L1").waits, null);
  assert.equal(panel.summary, "Built in 2 lanes at the same time, each by its own builder in its own worktree; 1 lane waits for a free builder place.");
  const all = [panel.summary, ...panel.groups.flatMap((g) => [g.title, g.note ?? "", g.waits ?? ""])].join(" ");
  assert.equal(all.split(WHY).length - 1, 1, "the sentence once");
});

test("a record without its own sentence says what it records, nothing more", () => {
  const words = (over) => M.laneLine(M.readLanesReply(reply({ waiting: record({ why: null, ...over }) })), null).waiting;
  assert.equal(words({}), "Lane L2 waits for a free builder place: 5 builders may work at once (factory.max_builders), and other tickets use 4 (tickets 12 and 14).");
  assert.equal(words({ other_tickets: ["12"] }), "Lane L2 waits for a free builder place: 5 builders may work at once (factory.max_builders), and other tickets use 4 (ticket 12).");
  assert.equal(words({ max_builders: null, used_by_others: null, other_tickets: [] }), "Lane L2 waits for a free builder place.");
});

test("a waiting lane that has started since is not said to wait: the record is read again", () => {
  const raw = reply({ waiting: record() });
  raw.lanes[1] = { ...raw.lanes[1], status: "open", waiting: null, record: read("read"), handed_at: at(12), current: "T04" };
  const line = M.laneLine(M.readLanesReply(raw), null);
  assert.equal(line.chips[1].words, "L2: T04, 0 of 2 done");
  assert.equal(line.chips[1].tone, "working");
  assert.equal(line.waiting, null);
  assert.equal(M.lanesPanel(M.readLanesReply(raw), null).groups.find((g) => g.key === "L2").waits, null);
});

test("every state a lane can meet on the Line has words of its own, and waiting is neither work nor a stop", () => {
  const states = {
    "at work": reply().lanes[0],
    "waiting, why recorded": null, // from the record, below
    "waiting, not recorded why": reply().lanes[1],
    "not started": { ...reply().lanes[1], waiting: null },
    done: { ...reply().lanes[0], status: "done", done: 2, current: null },
    "record unreadable": { ...reply().lanes[0], record: { read: "unreadable", why: null }, done: null },
    "handed back": { ...reply().lanes[0], status: "handed-back", handed_back: { at: at(9), finished_then: ["T02"], unfinished_then: ["T03"], built_in_cell: [] } },
    "set aside": { ...reply().lanes[0], status: "set-aside" },
  };
  const words = new Map();
  for (const [name, lane] of Object.entries(states)) {
    const raw = name === "waiting, why recorded" ? reply({ waiting: record() }) : reply({ lanes: [{ ...lane, lane: "L2" }] });
    const chip = M.laneLine(M.readLanesReply(raw), null).chips.find((c) => c.lane === "L2");
    assert.ok(chip.words.length > "L2: ".length, name);
    assert.ok(!words.has(chip.words), `${name} reads as ${words.get(chip.words)}: "${chip.words}"`);
    words.set(chip.words, name);
    if (name.startsWith("waiting")) assert.equal(chip.tone, "held", `${name}: neither at work nor stopped`);
  }
  const landed = M.laneLine(M.readLanesReply({ ...reply(), state: "joined", lanes: [{ ...reply().lanes[0], status: "joined", done: 2 }], join: { status: "JOINED", landed: 2, suite_passed: true, set_aside: [] } }), null);
  assert.ok(!words.has(landed.chips[0].words), "landed");
});

test("drawn: the waiting lane in the held shape, its sentence as plain text, nothing that moves", () => {
  const r = M.readLanesReply(reply({ waiting: record() }));
  const strip = renderToStaticMarkup(createElement(LanesStrip, { ticketId: "T-7", line: M.laneLine(r, null), offset: 30 }));
  const chip = strip.match(/<li[^>]*data-lane-chip="L2"[^>]*>/)[0];
  assert.match(chip, /data-lane-tone="held"/);
  assert.match(chip, /border-dashed/, "held is dashed");
  assert.doesNotMatch(chip, /factory-live|factory-fail|rounded-xs/, "not work in progress, not a stopped lane");
  assert.match(strip, /<p class="[^"]*text-ink-muted[^"]*" data-lanes-waiting="">Lane L2 waits for a free builder place: 5 of 5 are in use/);
  const part = renderToStaticMarkup(createElement(LanesPart, { panel: M.lanesPanel(r, null) }));
  assert.match(part, /data-lanes-waiting="L2">Lane L2 waits for a free builder place/);
  for (const html of [strip, part]) assert.doesNotMatch(html, /animate|breathe|pulse|mach-belt|transition/, "nothing moves");
});

test("the sentence is text, never markup", () => {
  const r = M.readLanesReply(reply({ waiting: record({ why: "<b>L2</b> waits" }) }));
  const strip = renderToStaticMarkup(createElement(LanesStrip, { ticketId: "T-7", line: M.laneLine(r, null), offset: 30 }));
  assert.match(strip, /&lt;b&gt;L2&lt;\/b&gt; waits/);
});
