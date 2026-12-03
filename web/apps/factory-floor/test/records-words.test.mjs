// "Everything recorded for this ticket" (the Evidence Tracker) and the inspector's reason line print
// one row per record: a title (eventTitle) over a sentence (describeEntry). For every kind of record
// the observer serves (its allow-list, apps/observer/internal/redact/allow.go) and the Floor's own
// client kinds, a record carrying every field the allow-list lets through must read in words: its
// own sentence (never the "<kind> for <ticket>" fallback), no record name, no field name, no code,
// no "(s)", no "?" for a missing count, no "undefined", "null" or "[object Object]", no em dash. The
// owner, 2026-11-29: a person should never meet a record's raw names.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { sim } from "./_load.mjs";
import { ev } from "./fixtures/v3.mjs";

const T0 = Date.UTC(2026, 10, 24, 9, 0, 0);
const STREAM = { intake: "intake-log", life: "cell-lifecycle", exec: "execution-record", run: "run-record", claude: "execution-stream", observer: "observer" };
const IDS = { ticket_id: "SYN-1", slice_id: "SLICE-001", execution_id: "x1", agent_id: "a1", tool_call_id: "t1", station: "verify", round: 2, seat: "security" };
const carried = { outcome: "carried-on", round: 3, max: 4, number: 1, base: 3, by: "person-decision", stopped_at: "verify" };

/** One record of each kind, with every field the observer's allow-list lets through. */
const SAMPLES = {
  "intake.validated": ["intake", { digest: "ab12" }],
  "intake.refused": ["intake", { problems: ["The slice has no acceptance criteria."], waiting: null }],
  "slice.materialized": ["intake", { digest: "ab12", adopted: false, dependencies: ["SLICE-000"], reissued: false, title: "Overdue invoices", epic_title: "Billing", jira: "BIL-12" }],
  "slice.integrated": ["intake", { commit: "3f9a1c2b7d" }],
  "dependency.resolved": ["intake", { depends_on: ["SLICE-000"] }],
  "dependency.blocked": ["intake", { reasons: ["Waits for SLICE-000."] }],
  "work.scheduled": ["intake", { stage: "planned", risk: "High", branch: "feature/SYN-1", by_role: "supervisor", authorization: "runner" }],
  "revision.superseded": ["intake", { from_revision: 1, effect: "restart" }],
  "human.required": ["intake", { reason: "waiting for main-conflict", needs: "main-conflict" }],
  "factory.activated": ["intake", { autonomy: "supervised", by_role: "engineer", limits: { max_parallel: 3 }, allow_merge: true, persistent: false, backlog: null, excluded_slices: [] }],
  "factory.disabled": ["intake", { by_role: "engineer", stopped: true }],
  "factory.paused": ["intake", { by_role: "supervisor", reason: "budget-exhausted" }],
  "factory.resumed": ["intake", { by_role: "person", retrying: [] }],
  "revision.discovered": ["intake", { from_commit: "1111111111", commit: "2222222222" }],
  "scheduling.decided": ["intake", { state: "supervised", dispatched: ["SLICE-002"], started: ["SYN-1"], held: [{ slice_id: "SLICE-003", ticket_id: null, why: "waits for SLICE-002" }] }],
  "work.claimed": ["intake", { stage: "built", next: "verify", attempt: 2 }],
  "execution.started": ["intake", { until: "merged", workflow: "mach-belt", limits: { minutes: 60, budget_usd: 5 } }],
  "station.observed": ["intake", { from_stage: "building", stage: "built" }],
  "recovery.started": ["intake", { kind: "outcome-unknown" }],
  "execution.completed": ["exec", { stage: "awaiting-human", next: "merge", waiting_for: "human-approval", needs: "human-approval", how: "exit", seen_to_end: true, cost_usd: 1.2, exit_code: 0, refused_tools: [] }],
  "execution.failed": ["exec", { stage: "built", next: "verify", how: "exit", claude_error: null, exit_code: 1, attempt: 2, not_progressing: "same-refusal" }],
  "station.entered": ["life", { station: "verify", stage: "built", action: "verify", resumed: false, unclosed_visit: null, head: "3f9a1c2", counts: {}, carried_on: null }],
  "station.exited": ["life", { station: "verify", outcome: "FAIL_WITH_EVIDENCE", stage: "built", duration_ms: 60_000, closed_by: null, head: "3f9a1c2", counts: {}, app_type: "web", risk: "High" }],
  "gate.evaluated": ["life", { gate: "verify.verdict", verdict: "refused", reason_code: "incomplete-evidence", subject: "AC-01", status: "INCOMPLETE_EVIDENCE", audit_tier: null, counts: {}, lane: null, carried_on: null }],
  "build.task_completed": ["life", { task_id: "T1", kind: "test", step: "red", first_run: "fail", suite: "red", commit: "3f9a1c2b7d", lane: null }],
  "verify.check_recorded": ["life", { target_id: "AC-01", target_kind: "scenario", result: "fail", evidence: [{ file: "evidence/AC-01.txt", sha256: null, bytes: 12 }], rerecorded: false }],
  "review.round_started": ["life", { risk: "High", max_rounds: 3, tuning: false, approvals_needed: 2, human_approval_required: true, panel: [{ seat: "security", model: "opus" }, { seat: "product", model: "sonnet" }], delta: false, restarted: false, repeat: 0 }],
  "review.verdict_submitted": ["life", { seat: "security", vote: "REJECT", blockers: 1, notes: 2, rules: ["S1"], model: "opus" }],
  "review.decided": ["life", { outcome: "AWAITING_HUMAN", approvals: 2, approvals_needed: 2, votes: { security: "APPROVE" }, blockers: 0, security_veto: false, human_approval_required: true }],
  "human.approval_recorded": ["life", { by_role: "person", note_given: false, decision: "SENT_BACK" }],
  "review.exception_recorded": ["life", { findings: [{ seat: "security", index: 1, impact: "low" }], expires_given: true, renewal: false, outcome: "recorded" }],
  "review.scan_recorded": ["life", { enabled: true, flagged: 2, panel_raised: 0, secret_candidates: 2, real: 0, not_a_secret: 2, overridden_by_builder: 0, dependencies: 4, dependencies_added: 1, acceptable: 1, concerns: 0, lockfile_only: false }],
  "merge.completed": ["life", { method: "local", merge_commit: "4a5b6c7d8e", approved_commit: "3f9a1c2b7d", landed_commit: "4a5b6c7d8e", revalidated: true, pull_request: null, change_record: { path: "docs/changes/SYN-1.md", sha256: null } }],
  "cleanup.completed": ["life", { outcome: "merged", archive: ".factory/archive/SYN-1", bundle: true, uncommitted_saved: false }],
  "ticket.parked": ["life", { by_role: "person", via: "floor", stage: "blocked", reason_given: true }],
  "ticket.unparked": ["life", { by_role: "person", via: "terminal", how: "named" }],
  "execution.process_started": ["exec", {}],
  "execution.process_ended": ["exec", { ended: "timed-out", exit_code: null, seconds: 3600 }],
  "run.recorded": ["run", { record_version: 2, outcome: "merged", rounds: 2, first_pass: false, verify_failures: 1, review_rejections: 0, escalated: false, human_approval: true, deviations: 0, blockers: 0, tests_seen_failing_first: 3, tests_passing_on_first_run: 0, risk: "High", app_type: "web", merge_method: "local", merge_commit: "4a5b6c7d8e", jira: null, change_record: null }],
  "session.initialized": ["claude", { claude_code_version: "2.1.323", model: "claude-opus-5-5", permission_mode: "default", tools: ["Read"], agents: [] }],
  "workflow.started": ["claude", { workflow: "mach-belt", tickets: ["SYN-1"], until: "merged" }],
  "workflow.phases_declared": ["claude", { phases: [{ index: 0, title: "Preflight" }, { index: 1, title: "Build" }] }],
  "workflow.finished": ["claude", { status: "killed", notification_status: null, total_tokens: 100, tool_uses: 4, duration_ms: 1000, stop_reason: "budget", workflow_json: true, tickets: [] }],
  "agent.queued": ["claude", { index: 1, label: "SYN-1: what next?", phase: "Preflight", phase_index: 0, model: "haiku" }],
  "agent.started": ["claude", { index: 1, label: "read the plan", phase: "Build", phase_index: 1, agent_type: null, model: "haiku", agent_try: 1 }],
  "agent.progressed": ["claude", { tool_calls: null, tokens: null, last_tool: null }],
  "agent.finished": ["claude", { status: "unknown", duration_ms: null, tokens: null, tool_calls: null }],
  "tool.called": ["claude", { tool: "Bash", target_class: "test-run", script: null, path_rel: null }],
  "tool.returned": ["claude", { status: "error", duration_ms: 20 }],
  "tool.refused": ["claude", { tool: "WebFetch", summary: "not allowed here" }],
  "execution.usage": ["claude", { total_cost_usd: 1.234, subtype: "success", is_error: false, terminal_reason: null, budget_exhausted: false, models: {}, cost_complete: true, cost_incomplete_reasons: [] }],
  "review.finding": ["life", { seat: "security", n: 1, severity: "blocker", rule: "S1", file_rel: "src/app.ts", title: "Secrets are logged" }],
  "artifact.recorded": ["observer", { kind: "evidence", path_rel: "evidence/AC-01.txt", sha256: null, bytes: 12, media_type: "text/plain", commit: null, nature: "evidence", integrity: "missing" }],
  "verify.targets_listed": ["life", { targets: [{ id: "AC-01", kind: "scenario" }], source: "spec.json" }],
  "capacity.wait_changed": ["observer", { state: "waiting", scope: "execution", limit: 3 }],
  "history.began": ["observer", { reason: "window", snapshot: { stage: "built", round: 2, station: "verify", state: null } }],
  "history.gap": ["observer", { source_key: "i:k", from_seq: 3, to_seq: 9, reason: "missing-seq", count: 7, class: "not-received", history_lost: true }],
  "client.history_missing": ["observer", { reason: "expired", after: null, resumed_at: null }],
  "client.snapshot_applied": ["observer", { cursor: "c", generation: "g", state: {} }],
};

/** The kinds the observer serves, read from its allow-list, so a kind it adds and this test lacks fails here. */
const ALLOW = readFileSync(new URL("../../../../apps/observer/internal/redact/allow.go", import.meta.url), "utf8");
const SERVED = [...ALLOW.slice(ALLOW.indexOf("var Allow = map"), ALLOW.indexOf("var RequiredIDs")).matchAll(/^\s*"([a-z_]+\.[a-z_]+)":/gm)].map((m) => m[1]);
/** Every field name the allow-list lets through (snake_case only: a one-word name is an English word). */
const FIELDS = new Set([...ALLOW.matchAll(/"([a-z]+(?:_[a-z]+)+)"/g)].map((m) => m[1]).filter((f) => !f.includes(".")));

const CODE = new RegExp(sim.CODE_IN_TEXT.source, "g");
/** Kinds whose sentence quotes a label or a file name as written. */
const QUOTES = /^(agent|tool|artifact)\./;

function faults(type, title, said) {
  const out = [];
  const both = `${title} | ${said}`;
  if (said === `${sim.eventTypeWords(type)} for SYN-1.`) out.push("the fallback sentence");
  if (/does not understand/.test(said)) out.push("said as not understood");
  if (/\(s\)|\?\s*tool|\bundefined\b|\bnull\b|NaN|\[object/.test(both)) out.push("a placeholder");
  if (/—/.test(both)) out.push("an em dash");
  if (new RegExp(`(^|[^A-Za-z0-9_.-])${type.replace(/[.]/g, "\\.")}($|[^A-Za-z0-9_-])`).test(both)) out.push(`its record name ${type}`);
  for (const f of FIELDS) if (new RegExp(`\\b${f}\\b`).test(both)) out.push(`the field name ${f}`);
  for (const m of both.matchAll(/\b(AWAITING_HUMAN|FAIL_WITH_EVIDENCE|INCOMPLETE_EVIDENCE|NEEDS_PERSON|SENT_BACK|APPROVED|REJECTED|ESCALATE|APPROVE|REJECT|PASS)\b/g)) out.push(`the code ${m[0]}`);
  if (!QUOTES.test(type)) for (const m of said.matchAll(CODE)) if (!sim.HYPHENATED_WORDS.has(m[0])) out.push(`the code ${m[0]}`);
  for (const m of title.matchAll(CODE)) if (!sim.HYPHENATED_WORDS.has(m[0])) out.push(`the code ${m[0]} in the title`);
  return out;
}

test("every kind the observer serves has a sample here", () => {
  assert.ok(SERVED.length > 50, `${SERVED.length} kinds read from allow.go`);
  assert.deepEqual(SERVED.filter((k) => !SAMPLES[k]), []);
});

test("every record row reads in words: its own sentence, no record name, field name, code or placeholder", () => {
  const offenders = [];
  for (const [type, [stream, data]] of Object.entries(SAMPLES)) {
    const event = ev(type, { stream: STREAM[stream], key: "k", seq: 1, t: T0, ids: IDS, data });
    const title = sim.eventTitle(event);
    const said = sim.describeV3(event);
    for (const f of faults(type, title, said)) offenders.push(`${type}: ${f} in "${title} | ${said}"`);
  }
  assert.deepEqual(offenders, [], offenders.join("\n"));
});

test("a record row's title says what happened when the record says more than its kind", () => {
  const row = (type, data) => sim.eventTitle(ev(type, { stream: "cell-lifecycle", key: "k", seq: 1, t: T0, ids: IDS, data }));
  assert.equal(row("station.entered", { station: "build", stage: "blocked", action: "revise", counts: {} }), "Stopped for a person");
  assert.equal(row("station.exited", { station: "build", outcome: "escalated", counts: {}, carried_on: { ...carried, by: "person-decision" } }), "A person carried it on");
  assert.equal(row("station.exited", { station: "build", outcome: "escalated", counts: {}, carried_on: { ...carried, by: "person-start" } }), "A person started it again");
  assert.equal(row("station.exited", { station: "verify", outcome: "PASS", counts: {} }), "Verify station finished");
});

test("the guard bites", () => {
  assert.ok(faults("agent.progressed", "Agent progress", "Progress: ? tool call(s) so far.").includes("a placeholder"));
  assert.ok(faults("tool.called", "Tool used", "Tool used for SYN-1.").includes("the fallback sentence"));
  assert.ok(faults("human.approval_recorded", "x", "by_role: person").some((f) => f.includes("by_role")));
  assert.ok(faults("gate.evaluated", "x", "refused because suite-green").some((f) => f.includes("suite-green")));
});
