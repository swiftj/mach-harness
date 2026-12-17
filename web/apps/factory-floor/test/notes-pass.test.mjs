// 0.54.0: the review's notes pass on the Factory Floor. A round the panel approved with notes the project asks to have
// fixed goes back to the builder once: drawn as a revision that is not a rejection, "Fixing the review's notes", and the
// review of the fix is a repeat of the same round, using no judging round.
import { test } from "node:test";
import assert from "node:assert/strict";
import { sim, live } from "./_load.mjs";
import { ev, finalize } from "./fixtures/v3.mjs";

const L = await import("../src/line/model.ts");
const { createSceneLog, provenance } = sim;

const T0 = Date.UTC(2026, 11, 16, 9, 0, 0);
const ticket = "T-54";

function history() {
  const out = [];
  let seq = 0;
  let t = T0;
  const visits = {};
  let current = null;
  const api = {
    life(type, data) {
      out.push(ev(type, { stream: "cell-lifecycle", key: `c:${ticket}:3f2a9c1e`, seq: ++seq, t, ids: { ticket_id: ticket, slice_id: "SLICE-054", cell_instance: "3f2a9c1e", visit_id: current?.id ?? null, station: current?.station ?? null, round: 1 }, entities: [`cell:${ticket}`], data }));
      t += 1000;
      return api;
    },
    enter(station, stage, counts = {}) {
      visits[station] = (visits[station] ?? 0) + 1;
      current = { station, id: `${ticket}/${station}#${visits[station]}` };
      return api.life("station.entered", { station, stage, action: null, resumed: false, unclosed_visit: null, head: null, counts });
    },
    exit(outcome, stage) {
      api.life("station.exited", { station: current.station, outcome, stage, duration_ms: 1000, closed_by: null, head: null, counts: {} });
      current = null;
      return api;
    },
    review(outcome, repeat) {
      return api
        .enter("review", "verified")
        .life("review.round_started", { risk: "Medium", max_rounds: 3, tuning: false, approvals_needed: 2, human_approval_required: false, panel: [{ seat: "architecture", model: null }], delta: repeat > 0, restarted: false, repeat })
        .life("review.decided", { outcome, approvals: 3, approvals_needed: 2, votes: {}, blockers: 0, security_veto: false, human_approval_required: false })
        .exit(outcome, outcome === "NOTES_TO_FIX" ? "built" : "approved");
    },
    scene() {
      const log = createSceneLog({ definitions: live.LIVE_DEFINITIONS, provenance: provenance("live") });
      log.ingest(finalize(out));
      return log.head();
    },
  };
  return api;
}

const approvedWithNotes = () =>
  history()
    .enter("groom", "interview").exit("spec-ready", "spec-ready").enter("plan", "spec-ready").exit("planned", "planned")
    .enter("build", "planned").exit("built", "built")
    .enter("verify", "built").exit("PASS", "verified")
    .review("NOTES_TO_FIX", 0);

test("an approval whose notes go back to the builder is a revision, never a rejection", () => {
  const scene = approvedWithNotes().enter("build", "built", { notes_pass: true }).scene();
  const row = L.lineModel(scene, T0 + 3_600_000).rows.find((r) => r.ticketId === ticket);
  assert.notEqual(row.state, "person", "nobody is waited for");
  assert.match(row.why ?? "", /Fixing the review's notes/);
  assert.doesNotMatch(row.why ?? "", /rejected|failed/i);
});

test("the review of the fix is a repeat of the same round and uses no judging round", () => {
  const scene = approvedWithNotes()
    .enter("build", "built", { notes_pass: true }).exit("built", "built")
    .enter("verify", "built").exit("PASS", "verified")
    .review("APPROVED", 1)
    .scene();
  const cell = scene.cells[ticket];
  assert.deepEqual(cell.reviews.map((r) => [r.round, r.repeat ?? 0, r.outcome]), [[1, 0, "NOTES_TO_FIX"], [1, 1, "APPROVED"]]);
  assert.equal(scene.counters.reviewRounds, 1, "the notes pass is not another review round");
  const reviews = cell.visits.filter((v) => v.station === "review");
  assert.equal(L.visitRoundWords(cell, reviews[1]), "round 1, after fixing the review's notes (no judging round used)");
});
