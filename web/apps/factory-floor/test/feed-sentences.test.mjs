// "What just happened" and every list of records read each record as a plain sentence. Every event type the
// Floor knows (src/sim/v3.ts V3_KINDS and the client's own) has its own sentence, never the fallback
// "<type in words> for <ticket>", and no sentence carries a raw event type, a code in capitals, "(s)" for a
// plural, a round "of N", an em dash or the words "engine", "light path" or "kind". The owner, 2026-11-29.
import { test } from "node:test";
import assert from "node:assert/strict";
import { sim } from "./_load.mjs";
import { ev } from "./fixtures/v3.mjs";

const T0 = Date.UTC(2026, 10, 29, 9, 0, 0);
const IDS = { ticket_id: "SYN-1", slice_id: "SLICE-001", epic_id: "EPIC-001", round: 2, station: "build" };

/** One plausible record of each kind, as the observer serves it. */
const DATA = {
  "intake.validated": { digest: "abc" },
  "intake.refused": { problems: ["The spec has no outcome."], waiting: null },
  "slice.materialized": { digest: "abc", adopted: false, dependencies: [] },
  "slice.integrated": { commit: "3f9a1c2b7d00" },
  "dependency.resolved": { depends_on: ["SLICE-000"] },
  "dependency.blocked": { reasons: ["SLICE-000 is not merged yet"] },
  "work.scheduled": { stage: "spec-ready", risk: "Medium", branch: "mach/SYN-1", by_role: "supervisor", authorization: null },
  "revision.superseded": { from_revision: 1, effect: "the waiting ticket takes the new revision" },
  "human.required": { reason: "waiting for policy-owner", needs: "policy-owner" },
  "factory.activated": { autonomy: "supervised", by_role: "engineer", limits: { max_parallel: 3 }, allow_merge: true, persistent: false, backlog: null, excluded_slices: [] },
  "factory.disabled": { by_role: "engineer", stopped: true },
  "factory.paused": { by_role: "engineer", reason: "budget-exhausted" },
  "factory.resumed": { by_role: "engineer", retrying: [] },
  "revision.discovered": { from_commit: null, commit: "3f9a1c2b7d00" },
  "scheduling.decided": { state: "supervised", dispatched: ["SLICE-001"], started: ["SYN-1"], held: [{ slice_id: "SLICE-002", why: "waiting" }] },
  "work.claimed": { stage: "spec-ready", next: "plan", attempt: 2 },
  "execution.started": { until: "merge", workflow: "mach-belt", limits: {} },
  "station.observed": { from_stage: "built", stage: "spec-ready" },
  "recovery.started": { kind: "ended-while-unwatched" },
  "execution.completed": { stage: "awaiting-human", next: "merge", waiting_for: "human-approval", how: "exit", seen_to_end: true, cost_usd: 1.2, refused_tools: [] },
  "execution.failed": { stage: "built", next: "verify", how: "exit", claude_error: null, exit_code: 1, attempt: 2 },
  "station.entered": { station: "human-approval", stage: "awaiting-human", action: null, resumed: false, unclosed_visit: null, head: null, counts: {} },
  "station.exited": { station: "verify", outcome: "FAIL_WITH_EVIDENCE", stage: "built", duration_ms: 1000, closed_by: null, head: null, counts: {} },
  "gate.evaluated": { gate: "build.red", verdict: "refused", reason_code: "suite-green", subject: "T1", status: null, audit_tier: null, counts: {} },
  "build.task_completed": { task_id: "T1", kind: "test", step: "red", first_run: "fail", suite: "red", commit: "3f9a1c2b7d" },
  "verify.check_recorded": { target_id: "AC-01", target_kind: "scenario", result: "fail", evidence: [], rerecorded: false },
  "review.round_started": { risk: "High", max_rounds: 3, tuning: false, approvals_needed: 2, human_approval_required: true, panel: [{ seat: "product", model: null }, { seat: "security", model: null }], delta: false, restarted: false },
  "review.verdict_submitted": { seat: "security", vote: "REJECT", blockers: 1, notes: 0, rules: [], model: null },
  "review.decided": { outcome: "AWAITING_HUMAN", approvals: 1, approvals_needed: 2, votes: {}, blockers: 0, security_veto: false, human_approval_required: true },
  "human.approval_recorded": { by_role: "person", note_given: false, decision: "SENT_BACK" },
  "merge.completed": { method: "local", merge_commit: "3f9a1c2b7d", approved_commit: null, landed_commit: null, revalidated: false, pull_request: null },
  "cleanup.completed": { outcome: "merged", archive: null, bundle: false, uncommitted_saved: false },
  "ticket.parked": { by_role: "person", via: "terminal", stage: "built", reason_given: true },
  "ticket.unparked": { by_role: "person", via: "floor", how: "decide" },
  "execution.process_started": {},
  "execution.process_ended": { ended: "timed-out", exit_code: null, seconds: 10 },
  "run.recorded": { record_version: 1, outcome: "abandoned", rounds: 2 },
  "session.initialized": { claude_code_version: "2.1.323", model: "claude-opus-5-5", permission_mode: "dontAsk", tools: [], agents: [] },
  "workflow.started": { workflow: "mach-belt", tickets: ["SYN-1"], until: "merge" },
  "workflow.phases_declared": { phases: [{ index: 1, title: "Preflight" }] },
  "workflow.finished": { status: "killed", tickets: [] },
  "agent.queued": { index: 1, label: "SYN-1: what next?", phase: null, phase_index: null, model: null },
  "agent.started": { index: 1, label: "contract engineer", phase: null, phase_index: null, agent_type: null, model: null, agent_try: 1 },
  "agent.progressed": { tool_calls: 1, tokens: 10, last_tool: "Bash" },
  "agent.finished": { status: "error", duration_ms: 1, tokens: 1, tool_calls: 1 },
  "tool.called": { tool: "Read", target_class: "cell-file", script: null, path_rel: "src/app.ts" },
  "tool.returned": { status: "error", duration_ms: 1 },
  "tool.refused": { tool: "Bash", summary: "not allowed" },
  "execution.usage": { total_cost_usd: 3.09, subtype: null, is_error: false, terminal_reason: null, budget_exhausted: false, models: {}, cost_complete: false },
  "review.finding": { seat: "product", n: 1, severity: "blocker", rule: null, file_rel: null, title: "The PDF shows no tax ID line" },
  "artifact.recorded": { kind: "evidence", path_rel: "evidence/AC-01/run.log", sha256: null, bytes: 1, media_type: null, commit: null, nature: "evidence", integrity: "unchecked" },
  "verify.targets_listed": { targets: [{ id: "AC-01", kind: "scenario" }], source: "spec.json" },
  "capacity.wait_changed": { state: "waiting", scope: "execution", limit: 3 },
  "history.began": { reason: "cell-found-mid-run", snapshot: {} },
  "history.gap": { source_key: "i:k", from_seq: 1, to_seq: 2, reason: "missing-seq", count: 2, class: "not-received", history_lost: true },
  "client.history_missing": { reason: "window", after: null, resumed_at: null },
  "client.snapshot_applied": { cursor: "c", generation: "g", state: {} },
};

const KINDS = [...sim.V3_KINDS, ...sim.CLIENT_KINDS];

/** What no sentence may hold, each with why. */
function faults(text, type) {
  const found = [];
  if (!text || !text.trim()) found.push("empty");
  if (!/[.?!”]$/.test(text)) found.push("no closing full stop");
  for (const k of [...KINDS, ...Object.keys(sim.EVENT_WORDS)]) if (text.includes(k)) found.push(`event type ${k}`);
  if (new RegExp(`^${sim.eventTypeWords(type).replace(/[.*+?^${}()|[\]\\]/g, "\\$&")} for [^ ]+\\.$`).test(text)) found.push("the fallback sentence");
  if (/\(s\)/.test(text)) found.push('"(s)"');
  if (/\bround \d+ of \d+/i.test(text)) found.push("a round 'of N'");
  if (/—/.test(text)) found.push("an em dash");
  if (/\b(engine|light path|kind)\b/i.test(text)) found.push("a forbidden word");
  for (const m of text.matchAll(/\b(AWAITING_HUMAN|FAIL_WITH_EVIDENCE|INCOMPLETE_EVIDENCE|NEEDS_PERSON|SENT_BACK|APPROVED|REJECTED|ESCALATE|APPROVE|REJECT|PASS)\b/g)) found.push(`code ${m[0]}`);
  if (/\.\./.test(text.replace(/\.\.\./g, ""))) found.push("a doubled full stop");
  return found;
}

test("every event type the Floor knows has a record to say", () => {
  assert.deepEqual(KINDS.filter((k) => !(k in DATA)), []);
});

test("every event type reads as its own plain sentence, free of raw names and codes", () => {
  const bad = [];
  for (const type of KINDS) {
    const text = sim.describeV3(ev(type, { stream: "cell-lifecycle", key: "c:k", seq: 1, t: T0, ids: IDS, data: DATA[type] }));
    for (const f of faults(text, type)) bad.push(`${type}: ${f} in "${text}"`);
  }
  assert.deepEqual(bad, []);
});

test("the simulation's records read the same way", () => {
  const events = Array.isArray(sim.SCENARIO) ? sim.SCENARIO : sim.SCENARIO.events;
  const bad = new Set();
  // A tool's own input and output, and an agent's summary, are quoted as the simulated agents wrote them.
  for (const e of events.filter((x) => !/^(tool\.started|tool\.finished|agent\.finished)$/.test(x.type))) for (const f of faults(sim.describe(e), e.type)) if (f !== "no closing full stop") bad.add(`${e.type}: ${f} in "${sim.describe(e)}"`);
  assert.deepEqual([...bad], []);
});

test("sentences a person reads in the feed", () => {
  const say = (type, data, ids = IDS) => sim.describeV3(ev(type, { stream: "cell-lifecycle", key: "c:k", seq: 1, t: T0, ids, data }));
  assert.equal(say("station.entered", DATA["station.entered"]), "SYN-1 is waiting for a person to approve it.");
  assert.equal(say("review.round_started", DATA["review.round_started"]), "SYN-1: review round 2 started, with 2 reviewers.");
  assert.equal(say("agent.queued", DATA["agent.queued"]), "SYN-1: agent “SYN-1: what next?” is queued.");
  assert.equal(say("agent.progressed", { tool_calls: 3 }), "SYN-1: an agent reported 3 tool calls made.");
  assert.equal(say("execution.process_ended", { ended: "interrupted" }), "The run's process for SYN-1 was interrupted.");
  assert.equal(say("history.gap", DATA["history.gap"], {}), "2 records of history lost: some records never arrived.");
  assert.equal(say("work.scheduled", DATA["work.scheduled"]), "SYN-1 opened for SLICE-001.");
  assert.equal(say("gate.evaluated", DATA["gate.evaluated"]), "SYN-1: the check “Test seen failing first” refused: the tests already passed.");
});
