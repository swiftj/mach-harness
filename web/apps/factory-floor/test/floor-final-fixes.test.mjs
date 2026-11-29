// The last fixes before the owner tries the Factory Floor: one "latest" moment (the newest record the page
// holds, read by time, never by arrival), two facts in the connection block, no "no Factory is running"
// beside a ticket at work in a Claude Code session, and one rule for ages.
import { test } from "node:test";
import assert from "node:assert/strict";
import { sim, live } from "./_load.mjs";
import { ev, finalize } from "./fixtures/v3.mjs";
import { fakeObserver, fakeTimers, settle } from "./fixtures/observer.mjs";

const { manualClock } = await import("../src/scene/clock.ts");
const L = await import("../src/line/model.ts");
const N = await import("../src/needs/model.ts");
const F = await import("../src/shell/floorStop.ts");
const G = await import("../src/shell/gaps.ts");
const { ageWords } = await import("../../../packages/ui/src/lib/datetime.ts");

const T0 = Date.UTC(2026, 10, 12, 0, 0, 0);
const unpos = (e) => {
  const copy = { ...e };
  delete copy.pos;
  return copy;
};
const task = (seq, t) => ev("build.task_completed", { stream: "cell-lifecycle", key: "c:77:aa", seq, t, ids: { ticket_id: "77" }, entities: ["cell:77"], data: { task_id: `T${seq}`, kind: "impl", step: "green", first_run: "pass", suite: "green", commit: null } });

/** 2,600 records where the observer read the newest 1,300 (by time) first and the oldest last, as a fresh observer reading one source after another can. */
function arrivedOutOfTime() {
  const newer = finalize(Array.from({ length: 1300 }, (_, i) => task(1301 + i, T0 + 3_600_000 + i * 1000)));
  const older = finalize(Array.from({ length: 1300 }, (_, i) => task(1 + i, T0 + i * 1000)));
  return [...newer, ...older].map(unpos);
}

async function load(byTime) {
  const server = fakeObserver();
  server.byTime = byTime;
  server.commit(arrivedOutOfTime());
  const { log, store, source } = live.createLiveFactory({ client: live.createObserverClient({ fetch: server.fetch }), openStream: server.openStream, clock: manualClock(), timers: fakeTimers(), liveWindow: 1000, pageLimit: 100 });
  await source.start();
  await settle();
  return { server, log, store, source };
}

test("item 1: the window is the newest records by time, not the newest to arrive; the same history gives the same window every load", async () => {
  const newest = T0 + 3_600_000 + 1299 * 1000;
  const a = await load(true);
  assert.ok(a.server.requests.some((r) => r.includes("/series")) && a.server.requests.some((r) => r.includes("/history")), "read by time");
  assert.equal(a.log.headTime(), newest, "the newest record by time is held");
  const held = a.log.entries().filter((e) => !String(e.event.type).startsWith("client."));
  assert.ok(held.every((e) => e.t >= T0 + 3_600_000 - 60_000), "no record older than the newest window by time");
  const state = a.log.head().completeness.state;
  a.source.stop();
  const b = await load(true);
  assert.equal(b.log.headTime(), newest);
  assert.equal(b.log.head().completeness.state, state, "the badge's state does not change between loads of one history");
  b.source.stop();
  // An observer without /series and /history: the window by position, as before (the newest to arrive).
  const c = await load(false);
  assert.ok(c.log.headTime() < newest, "by arrival, the older records came last");
  c.source.stop();
});

test("item 1: the inspector's Latest and the feed's first row are the newest record, by the order the top bar's last record reads", async () => {
  const { log, source } = await load(true);
  const newest = sim.newestMoment(log);
  assert.equal(newest.t, log.headTime());
  const significant = sim.moments(log, "major");
  const feed = L.feedOf(significant, significant.at(-1)?.t ?? Number.NEGATIVE_INFINITY, 12, newest);
  assert.equal(feed[0].id, newest.id, "the feed leads with the newest record");
  assert.equal(feed[0].t, log.headTime());
  // Already a significant moment: not listed twice.
  const again = L.feedOf([...significant, newest], newest.t, 12, newest);
  assert.equal(again.filter((m) => m.id === newest.id).length, 1);
  source.stop();
});

test("item 2: the connection block says when the observer last answered and when the last record was written, under two labels", async () => {
  const src = (await import("node:fs")).readFileSync(new URL("../src/shell/SourceBadge.tsx", import.meta.url), "utf8");
  assert.ok(src.includes('["Connection confirmed"') && src.includes('["Last record"'), "two labels");
  assert.ok(!src.includes('["Last confirmed"'), "never one label for both");
});

test("item 3: with no supervisor, a ticket at work in a Claude Code session is said, never 'No Factory is running' beside it", () => {
  assert.equal(N.notRunningWords(false, 0), N.NOT_RUNNING);
  assert.equal(N.notRunningWords(true, 0), N.NOT_RUNNING_STOPPED);
  assert.equal(N.notRunningWords(false, 1), "No Factory supervisor is running here; 1 ticket is being worked in a Claude Code session. /mach pull starts the Factory, which carries on the rest.");
  assert.match(N.notRunningWords(true, 2), /^No Factory supervisor is running here; 2 tickets are being worked in Claude Code sessions\. \/mach pull starts the Factory: /);
  assert.equal(F.stopFloorDescription(false, 1), "This closes the Factory Floor. No Factory supervisor is running here; the ticket being worked in a Claude Code session keeps working.");
  assert.equal(F.stopFloorDescription(false, 0), "This closes the Factory Floor. No Factory is running here.");
});

test("item 7: one rule for ages: the largest unit alone", () => {
  assert.equal(ageWords((17 * 24 + 14) * 3_600_000), "17 d ago");
  assert.equal(ageWords(5 * 3_600_000 + 54 * 60_000), "5 h ago");
});

test("item 8: a lost range of the intake log in the reader's words", () => {
  assert.equal(G.sourceWords("i:df29bf72"), "MACH's list of incoming work");
});
