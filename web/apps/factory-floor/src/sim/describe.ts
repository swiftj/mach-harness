/**
 * One plain sentence per event, for the inspector, the timeline and screen readers. Written from
 * the event alone (no scene), so it is the same wherever it is shown. Every code an event carries
 * (a station, a stage, a gate, an outcome, a vote) reads as words from the one table (human.ts);
 * the labels and notes the simulation's people and agents wrote are quoted as written.
 */
import type { AnySimEvent } from "./events";
import { gateWords, humanizeCodes, outcomeWords, plainWords, stageIsWords, stationNameWords } from "./human";
import { approverName, PersonWords } from "./people";

const voteWords = (vote: string): string => (vote === "APPROVE" ? "to approve" : vote === "REJECT" ? "to reject" : plainWords(vote).toLowerCase());
const station = (s: string): string => `the ${stationNameWords(s).toLowerCase()} station`;
const words = (code: string): string => plainWords(code).toLowerCase();

export function describe(event: AnySimEvent): string {
  const who = event.ticket_id ?? event.slice_id ?? "the Factory";
  switch (event.type) {
    case "factory.activated":
      return `${event.data.by} enabled the Factory (${words(event.data.autonomy)}, up to ${event.data.limits.max_parallel} tickets at once).`;
    case "factory.disabled":
      return `${event.data.by} disabled the Factory.`;
    case "factory.paused":
      return `${event.data.by} paused the Factory.`;
    case "factory.resumed":
      return `${event.data.by} resumed the Factory.`;
    case "intake.validated":
      return `Intake verified ${event.slice_id}` + (event.issue ? ` (issue #${event.issue})` : "") + " as it was marked ready.";
    case "intake.refused":
      return `Intake refused ${event.slice_id ?? "a slice"}: ${event.data.problems.join(" ")}`;
    case "slice.materialized":
      return `${event.slice_id} became ticket ${event.ticket_id}` + (event.data.dependencies.length ? `, waiting for ${event.data.dependencies.join(" and ")}.` : ".");
    case "slice.integrated":
      return `${event.slice_id} is integrated: ${event.data.commit.slice(0, 7)} is on main.`;
    case "dependency.resolved":
      return `${event.slice_id} is ready to start: ` + (event.data.depends_on.length ? `${event.data.depends_on.join(" and ")} integrated.` : "it depends on nothing.");
    case "dependency.blocked":
      return `${event.slice_id} waits. ${event.data.reasons.join(" ")}`;
    case "work.scheduled":
      return `Ticket ${event.ticket_id} opened for ${event.slice_id}: it ${stageIsWords(event.data.stage)} (${event.data.risk} risk).`;
    case "revision.superseded":
      return `${event.slice_id} revision superseded: ${event.data.effect}.`;
    case "human.required":
      return `A person is needed for ${who}: ${humanizeCodes(event.data.reason).replace(/[.\s]+$/, "")}.`;
    case "revision.discovered":
      return `The supervisor read product commit ${event.data.commit.slice(0, 7)}.`;
    case "scheduling.decided": {
      const d = event.data;
      if (!d.dispatched.length && !d.started.length && !d.held.length) return "The supervisor has nothing new to start.";
      return `The supervisor scheduled ${d.dispatched.join(", ") || "nothing"} and started ${d.started.join(", ") || "nothing"}` + (d.held.length ? `; held ${d.held.length} back.` : ".");
    }
    case "work.claimed":
      return `The supervisor picked up ${who} (attempt ${event.data.attempt}), to ${words(event.data.next)} next.`;
    case "execution.started":
      return `A run started for ${who}.`;
    case "station.observed":
      return `The supervisor looked in on ${who}: it ${stageIsWords(event.data.stage, "was")}` + (event.data.from_stage ? `, after it ${stageIsWords(event.data.from_stage, "was")}.` : ".");
    case "recovery.started":
      return `Recovering a run of ${who}: ${words(event.data.kind)}.`;
    case "execution.completed":
      return `A run of ${who} ended; it ` + (event.data.waiting_for && event.data.waiting_for !== "nothing" ? `waits for ${words(event.data.waiting_for)}` : "is finished") + ` ($${event.data.cost_usd.toFixed(2)} simulated).`;
    case "execution.failed":
      return `A run ended without moving ${who} (attempt ${event.data.attempt}).`;
    case "workflow.started":
      return `A workflow started for ${event.data.args.join(", ") || who}.`;
    case "workflow.phase":
      return `${who}: the workflow is at ${words(event.data.phase)}.`;
    case "workflow.finished":
      return `The workflow for ${who} returned.`;
    case "station.entered":
      // The approval gate is a person's decision, not a station at work.
      if (event.data.station === "human-approval") return `${who} is waiting for a person to approve it. ${event.data.reason}`;
      return `${who}: ${station(event.data.station)} started${event.data.action === "revise" ? " a revision" : ""}, round ${event.data.round}. ${event.data.reason}`;
    case "station.left":
      if (event.data.station === "human-approval" && ["approved", "sent-back"].includes(String(event.data.outcome))) {
        // The person by the name recorded (sim/people.ts), as every other sentence names them.
        const sent = String(event.data.outcome) !== "approved";
        const name = event.ticket_id ? approverName(event.ticket_id, null, sent ? "sent-back" : "approved") : null;
        return sent ? `${PersonWords(name)} sent ${who} back to the build station.` : `${PersonWords(name)} approved ${who}: it is ready to merge.`;
      }
      return `${who}: ${station(event.data.station)} finished (${outcomeWords(event.data.outcome)}).`;
    case "cell.stage_changed":
      return `${who} ${stageIsWords(event.data.to)} now.`;
    case "agent.started":
      // Its label as written; its role is the pane's heading, never a code here ("clerk").
      return `Agent “${event.data.label}” started${event.data.seat ? `, the ${event.data.seat} seat` : ""}.`;
    case "agent.finished":
      return `An agent finished: ${event.data.summary}`;
    case "tool.started":
      return `An agent used ${event.data.tool}: ${event.data.target}`;
    case "tool.finished":
      return `A tool ${event.data.ok ? "returned" : "failed"}` + (event.data.summary ? `: ${event.data.summary}` : ".");
    case "artifact.written":
      return `${who}: ${event.data.label} written.`;
    case "gate.checked":
      return `${who}: ${gateWords(event.data.gate).toLowerCase()} ${event.data.passed ? "passed" : "failed"}. ${event.data.detail}`;
    case "task.started":
      return `${who}: task ${event.data.task_id} started, ${words(event.data.kind)}. ${event.data.text}`;
    case "task.red":
      return `${who}: task ${event.data.task_id}'s new tests fail first, as required; committed (${event.data.commit.slice(0, 7)}).`;
    case "task.green":
      return `${who}: task ${event.data.task_id} passes, ${event.data.passed} tests (${event.data.commit.slice(0, 7)}).`;
    case "task.done":
      return `${who}: task ${event.data.task_id} committed (${event.data.commit.slice(0, 7)}).`;
    case "test.result":
      return `${who}: tests ran, ${event.data.passed} passed and ${event.data.failed} failed in ${event.data.seconds} s.`;
    case "build.revised":
      return `${who} returns to the build station after its ${event.data.because} failed: round ${event.data.round}.`;
    case "verification.started":
      return `${who}: verification round ${event.data.round} must prove ${event.data.targets.length} checks.`;
    case "evidence.captured":
      return `${who}: ${event.data.target_id} ${event.data.result === "pass" ? "proven" : "failed"}. ${event.data.note}`;
    case "verification.verdict":
      return `${who}: verification ${outcomeWords(event.data.status)} (${event.data.checks_passed} passed, ${event.data.checks_failed} failed).`;
    case "review.started":
      return `${who}: review round ${event.data.round}, ${event.data.panel.length} seats, ${event.data.approvals_needed} approvals needed` + (event.data.delta ? ", a review of what changed." : ".");
    case "review.finding":
      return `${who}: the ${event.data.seat} seat found a ${event.data.severity === "blocker" ? "blocker" : "note"}: ${event.data.title}`;
    case "review.vote":
      return `${who}: the ${event.data.seat} seat voted ${voteWords(event.data.vote)}.`;
    case "review.decided":
      return `${who}: review round ${event.data.round} ${outcomeWords(event.data.outcome)} (${event.data.approvals} approved, ${event.data.approvals_needed} needed)` + (event.data.overruled_blockers_from.length ? `; a blocker from ${event.data.overruled_blockers_from.join(", ")} was outvoted.` : ".");
    case "human.approval_recorded":
      return `${event.data.by} approved ${who}.` + (event.data.note ? ` “${event.data.note}”` : "");
    case "merge.revalidated":
      return `${who}: ` + (event.data.needed ? `checked again on main ${event.data.onto?.slice(0, 7)}; ${event.data.passed} tests pass.` : "nothing to check again; main has not moved.");
    case "merge.completed":
      return `${who} merged into ${event.data.into} as ${event.data.merge_commit.slice(0, 7)}.`;
    case "cleanup.completed":
      return `${who} cleaned up after ${event.data.rounds} round${event.data.rounds === 1 ? "" : "s"}.`;
  }
}
