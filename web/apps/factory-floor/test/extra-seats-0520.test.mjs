// A project's own review seats (0.52.0): a panel may hold seats beside MACH's architecture, security,
// product and general, each by its own slug name (`team-panel`), counting or advisory. The Floor keeps
// every seat by its own name (never dropped, never relabelled "general"), lays it out in the chamber
// without throwing, letters it with its own first letter, and marks an advisory seat's findings so:
// an advisory finding is never a cause of a stop.
import { test } from "node:test";
import assert from "node:assert/strict";
import { sim, live } from "./_load.mjs";
import { ev, finalize } from "./fixtures/v3.mjs";

const { layout: layoutModule, locateModule } = await import("./_atlas.mjs");
const { plantLayout } = layoutModule;
const { locate } = locateModule;
const seats = await import("../src/atlas/seats.ts");
const { placeAgents } = await import("../src/atlas/derive.ts");
const S = await import("../src/stopped/model.ts");
const grammar = await import("../../../packages/ui/src/factory/grammar.ts");
const { describeV3 } = await import("../src/sim/describe-v3.ts");

const T0 = Date.UTC(2026, 11, 15, 9, 0, 0);
const TICKET = "52";
const EXEC = "x52abc";

let seq = 0;
let sseq = 0;
const life = (type, t, data, extra = {}) =>
  ev(type, {
    stream: "cell-lifecycle",
    key: `c:${TICKET}:c52`,
    seq: ++seq,
    t,
    ids: { ticket_id: TICKET, slice_id: "SLICE-052", cell_instance: "c52", execution_id: EXEC, visit_id: `${TICKET}/review#1`, station: "review", round: 1, ...extra.ids },
    entities: [`cell:${TICKET}`, `visit:${TICKET}/review#1`, ...(extra.entities ?? [])],
    data,
  });
const observer = (type, t, data, extra = {}) =>
  ev(type, { stream: "observer", key: `c:${TICKET}:c52`, seq: ++seq, t, ids: { ticket_id: TICKET, round: 1, station: "review", ...extra.ids }, entities: [`cell:${TICKET}`, ...(extra.entities ?? [])], data });
const stream = (type, t, data, ids) =>
  ev(type, { stream: "execution-stream", key: `s:${EXEC}`, seq: ++sseq, t, ids: { ticket_id: TICKET, execution_id: EXEC, ...ids }, entities: [`execution:${EXEC}`, `cell:${TICKET}`, ...(ids.agent_id ? [`agent:${ids.agent_id}`] : [])], data });

/** One review round: MACH's three seats, a counting project seat and an advisory one; the security seat and the advisory seat each find a blocker. */
function panelRun({ outcome = "REJECTED" } = {}) {
  const panel = [
    { seat: "architecture", model: "claude-sonnet-5-5" },
    { seat: "security", model: "claude-sonnet-5-5" },
    { seat: "product", model: "claude-sonnet-5-5" },
    { seat: "team-panel", model: "claude-sonnet-5-5" },
    { seat: "house-style", model: "claude-sonnet-5-5", advisory: true },
  ];
  const rejected = outcome === "REJECTED";
  const out = [
    life("station.entered", T0, { station: "review", stage: "verified", action: "review", resumed: false, unclosed_visit: null, head: null, counts: {} }),
    life("review.round_started", T0 + 1000, { risk: "High", max_rounds: 3, tuning: false, approvals_needed: 4, human_approval_required: false, panel, advisory_seats: ["house-style"], delta: false, restarted: false }, { entities: [`gate:${TICKET}/review#1`, ...panel.map((p) => `seat:${TICKET}/review#1/${p.seat}`)] }),
    stream("agent.started", T0 + 2000, { index: 1, label: `${TICKET}: team-panel reviewer`, phase: "Review", phase_index: 5, agent_type: "mach:reviewer", model: "claude-sonnet-5-5", agent_try: 1 }, { agent_id: `${EXEC}/a1`, station: "review", seat: "team-panel" }),
  ];
  let t = T0 + 10_000;
  for (const p of panel) {
    const vote = (rejected && p.seat === "security") || p.seat === "house-style" ? "REJECT" : "APPROVE";
    out.push(life("review.verdict_submitted", (t += 1000), { seat: p.seat, vote, blockers: vote === "REJECT" ? 1 : 0, notes: 0, rules: [], model: p.model, ...(p.advisory ? { advisory: true } : {}) }, { ids: { seat: p.seat }, entities: [`seat:${TICKET}/review#1/${p.seat}`] }));
  }
  if (rejected) out.push(observer("review.finding", (t += 1000), { seat: "security", n: 1, severity: "blocker", rule: "INV-02", file_rel: "src/a.ts", title: "Token compared with ==" }, { ids: { seat: "security" }, entities: [`finding:${TICKET}/r1/security/1`] }));
  out.push(observer("review.finding", (t += 1000), { seat: "house-style", n: 1, severity: "blocker", rule: "STYLE-1", file_rel: "src/a.ts", title: "Names do not follow the house style", advisory: true }, { ids: { seat: "house-style" }, entities: [`finding:${TICKET}/r1/house-style/1`] }));
  const votes = Object.fromEntries(panel.filter((p) => !p.advisory).map((p) => [p.seat, rejected && p.seat === "security" ? "REJECT" : "APPROVE"]));
  out.push(life("review.decided", (t += 1000), { outcome, approvals: rejected ? 3 : 4, approvals_needed: 4, votes, blockers: rejected ? 1 : 0, security_veto: rejected, human_approval_required: false, advisory_votes: { "house-style": "REJECT" }, advisory_findings: 1 }, { entities: [`gate:${TICKET}/review#1`] }));
  return finalize(out);
}

const sceneOf = (events) => {
  const log = sim.createSceneLog({ definitions: live.LIVE_DEFINITIONS, provenance: sim.provenance("live") });
  log.ingest(events);
  return log.head();
};

test("the reducer keeps every seat by its own name, and marks the advisory seat and its finding", () => {
  const scene = sceneOf(panelRun());
  const round = scene.cells[TICKET].reviews[0];
  assert.deepEqual(round.seats.map((s) => s.seat), ["architecture", "security", "product", "team-panel", "house-style"], "no seat dropped, none relabelled general");
  assert.deepEqual(round.seats.filter((s) => s.advisory).map((s) => s.seat), ["house-style"]);
  assert.equal(round.seats.find((s) => s.seat === "team-panel").vote, "APPROVE");
  assert.equal(round.seats.find((s) => s.seat === "house-style").vote, "REJECT");
  const advisory = round.findings.find((f) => f.seat === "house-style");
  assert.equal(advisory.advisory, true);
  assert.equal(round.findings.find((f) => f.seat === "security").advisory, undefined);
  // The seat as an entity, by its own name, and marked advisory.
  const found = sim.entityAt(scene, sim.ref.seat(TICKET, 1, "house-style"));
  assert.equal(found?.kind, "seat");
  assert.equal(found.value.advisory, true);
});

test("an approved round never outvotes an advisory seat's blocker: it never counted", () => {
  const scene = sceneOf(panelRun({ outcome: "APPROVED" }));
  const round = scene.cells[TICKET].reviews[0];
  const f = round.findings.find((x) => x.seat === "house-style");
  assert.equal(f.outvoted, false);
  assert.deepEqual([...round.overruledBlockersFrom], [], "only counting seats' votes are in `votes`");
});

test("the feed names a project's seat by its own name, and an advisory finding as advisory", () => {
  const events = panelRun();
  const verdict = events.find((e) => e.type === "review.verdict_submitted" && e.data.seat === "team-panel");
  assert.match(describeV3(verdict), /the team-panel seat voted to approve/);
  const advisory = events.find((e) => e.type === "review.verdict_submitted" && e.data.seat === "house-style");
  assert.match(describeV3(advisory), /the house-style seat, advisory, voted to reject/);
  const finding = events.find((e) => e.type === "review.finding" && e.data.seat === "house-style");
  assert.match(describeV3(finding), /the house-style seat found an advisory blocker/);
  assert.equal(sim.isMachSeat("general"), true);
  assert.equal(sim.isMachSeat("team-panel"), false);
});

test("an extra seat is laid out in the chamber without throwing, after MACH's three; its agent sits there", () => {
  const scene = sceneOf(panelRun());
  const cell = scene.cells[TICKET];
  const L = plantLayout([{ sliceId: "SLICE-052", ticketId: TICKET, index: 0 }], 1);
  const round = cell.reviews[0];
  const extras = seats.extraSeatsOf(round.seats);
  assert.deepEqual(extras, ["team-panel", "house-style"]);
  // MACH's three keep their places.
  for (const s of ["architecture", "security", "product"]) assert.deepEqual(seats.seatAt(L, s, extras), L.review.seats[s]);
  const a = seats.seatAt(L, "team-panel", extras);
  const b = seats.seatAt(L, "house-style", extras);
  assert.ok(a && b, "both extra seats have a place");
  assert.notDeepEqual(a, b);
  for (const p of [a, b]) {
    assert.ok(p.x >= L.regions.review.x && p.x <= L.regions.review.x + L.regions.review.w, "inside the chamber");
    for (const s of ["architecture", "security", "product"]) assert.ok(Math.hypot(p.x - L.review.seats[s].x, p.y - L.review.seats[s].y) >= 26, `clear of the ${s} seat`);
  }
  assert.equal(seats.seatAt(L, "general", extras), null, "the general seat has no chair, as before");
  assert.equal(seats.seatAt(L, "not-on-this-panel", extras), null);
  // Its reviewer stands at its own seat.
  const placed = placeAgents(L, cell, T0 + 5000, false, { live: true, stale: false });
  const reviewer = placed.find((x) => x.agent.seat === "team-panel");
  assert.ok(reviewer, "the team-panel reviewer is placed");
  assert.equal(reviewer.at.x, a.x);
  assert.equal(reviewer.at.y, a.y);
  // Framing a finding or a seat of a project's own: its own chair, never a throw.
  const [box] = locate(L, scene, T0 + 60_000, `finding:${TICKET}/r1/house-style/1`);
  assert.ok(box);
  assert.doesNotThrow(() => locate(L, scene, T0 + 60_000, sim.ref.seat(TICKET, 1, "team-panel")));
  assert.doesNotThrow(() => locate(L, scene, T0 + 60_000, "finding:1/team-panel/2"));
});

test("an extra seat is labelled with its own name: its first letter on the floor, its name in words", () => {
  assert.equal(seats.seatLetter("security"), "S");
  assert.equal(seats.seatLetter("team-panel"), "T");
  assert.equal(seats.seatWords("team-panel"), "the team-panel seat");
  assert.equal(seats.seatWords("house-style", true), "the house-style seat, advisory");
  assert.deepEqual(grammar.seatLook("product"), { label: "Product", letter: "P", known: true });
  assert.deepEqual(grammar.seatLook("team-panel"), { label: "team-panel", letter: "T", known: false });
  assert.equal(grammar.reviewerWords("security"), "Security reviewer");
  assert.equal(grammar.reviewerWords("team-panel"), "Reviewer, team-panel seat");
  assert.doesNotThrow(() => grammar.seatLook("constructor"), "a name that is a property of every object is still a project's own seat");
  assert.equal(grammar.seatLook("constructor").known, false);
});

test("an advisory finding is never a cause of a stop; the counting seat's blocker is", () => {
  const scene = sceneOf(panelRun());
  const cell = scene.cells[TICKET];
  const v = S.stoppedView({ ticketId: TICKET, cell, sentence: "Review rejected it.", at: null, need: null });
  assert.deepEqual(v.failed.map((f) => [f.from, f.seat, f.id]), [["reviewer", "security", "INV-02"]]);
  const g = v.rounds.find((x) => x.kind === "round" && x.review);
  assert.equal(S.roundResultWords(g), "Review rejected, 1 blocking finding", "the advisory blocker is not counted");
});
