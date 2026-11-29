/**
 * One plain sentence per log entry, and how prominent it is, for both dialects. Simulation events
 * keep their M6.0 sentences (describe.ts); version 3 events get sentences written from the event
 * alone, in the contract's words. People are "a person" (contract D15). An unknown kind says so.
 */
import type { Significance } from "./catalog";
import { describe } from "./describe";
import type { LogEntry } from "./log";
import type { AnyV3Event, UnknownV3Event } from "./v3";
import { isKnownV3Kind, isSentBack, isV3 } from "./v3";
import { gapClassWord } from "./provenance";
import { gapClassOf } from "./reduce-v3";
import { eventTypeWords, gateWords, humanizeCodes, outcomeWords, plainWords, reasonWords, stageWords, stationNameWords, verdictWords } from "./human";
import { approverName, personWords } from "./people";

const SIGNIFICANCE: Readonly<Record<string, Significance>> = {
  "factory.activated": "chapter",
  "slice.integrated": "major",
  "work.scheduled": "major",
  "dependency.resolved": "major",
  "dependency.blocked": "minor",
  "human.required": "major",
  "execution.started": "major",
  "execution.completed": "major",
  "execution.failed": "major",
  "recovery.started": "major",
  "station.entered": "major",
  "station.exited": "minor",
  "gate.evaluated": "minor",
  "review.round_started": "major",
  "review.decided": "major",
  "review.verdict_submitted": "minor",
  "human.approval_recorded": "major",
  "merge.completed": "major",
  "cleanup.completed": "minor",
  "workflow.started": "minor",
  "workflow.finished": "minor",
  "agent.started": "minor",
  "agent.finished": "minor",
  "agent.queued": "ambient",
  "agent.progressed": "ambient",
  "tool.called": "ambient",
  "tool.returned": "ambient",
  "tool.refused": "minor",
  "verify.check_recorded": "minor",
  "history.gap": "major",
  "history.began": "minor",
  "client.history_missing": "major",
  "client.snapshot_applied": "major",
};

export function significanceOf(type: string): Significance {
  return SIGNIFICANCE[type] ?? "ambient";
}

/**
 * One event's significance: its kind's, raised for what a person must see in "What just happened": a
 * person carrying a ticket on or giving it a fresh set of rounds, and a ticket abandoned.
 */
export function significanceOfEvent(event: { readonly type: string; readonly data?: unknown }): Significance {
  const d = (event.data ?? {}) as { carried_on?: unknown; outcome?: unknown };
  if (event.type === "station.exited" && d.carried_on) return "major";
  if (event.type === "run.recorded" && d.outcome === "abandoned") return "major";
  return significanceOf(event.type);
}

export function describeEntry(entry: LogEntry): string {
  const event = entry.event;
  if (!isV3(event)) return describe(event);
  return describeV3(event);
}

/** Who acted, by role only: the observer never serves a name. */
function roleWords(role: string | null | undefined): string {
  return role === "engineer" ? "An engineer" : role === "supervisor" ? "The supervisor" : "A person";
}

/** Kinds whose sentence quotes a label someone wrote (an agent's, a tool's): quoted as written. */
const QUOTES_LABELS = /^(agent|tool)\./;

/**
 * One version 3 event's sentence. Every code a record carries inside it (a reason, a stage, a
 * "waiting for main-conflict") reads as words (sim/human.ts), except where it quotes a label.
 */
export function describeV3(event: AnyV3Event | UnknownV3Event): string {
  const said = sentenceOf(event);
  return QUOTES_LABELS.test(event.type) ? said : humanizeCodes(said);
}

/**
 * A person's answer at the approval gate, naming them by the name MACH recorded (src/sim/people.ts);
 * "a person" when none is recorded: "6: Sam Rivera approved.", "6: Sam Rivera sent it back to the build station."
 */
export function approvalSentence(who: string, sentBack: boolean, name: string | null): string {
  return sentBack ? `${who}: ${personWords(name)} sent it back to the build station.` : `${who}: ${personWords(name)} approved.`;
}

function sentenceOf(event: AnyV3Event | UnknownV3Event): string {
  if (!isKnownV3Kind(event.type)) return `A record this version of the Floor does not understand yet (${eventTypeWords(event.type).toLowerCase()}).`;
  const e = event as AnyV3Event;
  const who = e.ids.ticket_id ?? e.ids.slice_id ?? "the Factory";
  const station = e.ids.station ? `the ${stationNameWords(e.ids.station).toLowerCase()} station` : "a station";
  switch (e.type) {
    case "slice.materialized":
      return `${e.ids.slice_id} became ticket ${e.ids.ticket_id}.`;
    case "slice.integrated":
      return `${e.ids.slice_id} is integrated.`;
    case "dependency.resolved":
      return `${e.ids.slice_id} is eligible.`;
    case "dependency.blocked":
      return `${e.ids.slice_id} waits. ${e.data.reasons.join(" ")}`;
    case "work.scheduled":
      return `${e.ids.slice_id ?? who} dispatched: cell ${e.ids.ticket_id} opened.`;
    case "human.required":
      return `A person is needed for ${who}: ${e.data.reason}`;
    case "factory.activated":
      return `${roleWords(e.data.by_role)} enabled the Factory on this machine (${e.data.autonomy}).`;
    case "factory.disabled":
      return `${roleWords(e.data.by_role)} disabled the Factory on this machine${e.data.stopped ? ", stopping what was running" : ""}.`;
    case "factory.paused":
      return `${roleWords(e.data.by_role)} paused the Factory${e.data.reason ? `: ${e.data.reason.replace(/[.\s]+$/, "")}` : ""}.`;
    case "factory.resumed":
      return `${roleWords(e.data.by_role)} resumed the Factory.`;
    case "work.claimed":
      return `The supervisor claimed ${who} (attempt ${e.data.attempt}).`;
    case "execution.started":
      return `An execution started for ${who}.`;
    case "execution.completed":
      return `The run for ${who} ended${e.data.stage ? ` (${stageWords(e.data.stage)})` : ""}.`;
    case "execution.failed":
      return `The execution for ${who} failed.`;
    case "execution.process_ended":
      return `The run's process ${e.data.ended === "exited" ? "exited" : plainWords(String(e.data.ended ?? "ended")).toLowerCase()}.`;
    case "station.observed":
      return `The supervisor looked in on ${who}: it was ${stageWords(e.data.stage)}.`;
    case "station.entered":
      // The build station's refusal of another round: the ticket stops for a person (stage blocked).
      if (e.data.stage === "blocked") return `${who} stopped for a person: it used its judging rounds without passing, and the build station will not run another.`;
      // The approval gate is a person's decision, not a station at work.
      if (e.data.station === "human-approval") return `${who} is waiting for a person to approve it.`;
      return `${who}: the ${stationNameWords(e.data.station).toLowerCase()} station started${e.data.action === "revise" ? " a revision" : ""}.`;
    case "station.exited": {
      const c = e.data.carried_on;
      if (c?.outcome === "rounds-reset") return `A person started work on ${who} again, which gave it a fresh set of rounds: its rounds count from 1 again.`;
      if (c) {
        return c.by === "person-start"
          ? `A person started work on ${who} again, which gave it a fresh set of rounds: it is carried on from the build step, at round 1.`
          : `A person carried ${who} on with a fix, which gave it one more round: it is carried on from the build step, at round 1.`;
      }
      if (e.data.outcome === "escalated") return `${who}: the ${stationNameWords(e.data.station).toLowerCase()} station stopped it for a person.`;
      if (e.data.station === "human-approval" && (e.data.outcome === "approved" || e.data.outcome === "sent-back")) return e.data.outcome === "approved" ? `${who} is approved and moves on to merge.` : `${who} went back to the build station.`;
      return `${who}: the ${stationNameWords(e.data.station).toLowerCase()} station finished (${outcomeWords(e.data.outcome)}).`;
    }
    case "run.recorded":
      return e.data.outcome === "abandoned" ? `${who} was abandoned: its work was deleted, and nothing of it was merged.` : `${who} is finished: merged, and its record kept.`;
    case "gate.evaluated":
      if (e.data.gate === "round-limit" && e.data.verdict === "refused") return `${who}: the build station refused another round: it has used every round it is allowed.`;
      if (e.data.gate === "verify.verdict") return `${who}: the verification ${e.data.verdict === "passed" ? "passed" : e.data.verdict === "overridden" ? "was allowed past by a person" : `failed${e.data.reason_code === "INCOMPLETE_EVIDENCE" ? ": the evidence is incomplete" : ""}`}.`;
      // A code that only repeats the verdict (the intent station's `refused`) is not a reason: never "refused (refused)".
      return `${who}: ${gateWords(e.data.gate).toLowerCase()} ${verdictWords(e.data.verdict)}${e.data.reason_code && !/^(refused?|pass(ed)?|overridden|override)$/i.test(e.data.reason_code) ? `, because ${reasonWords(e.data.reason_code)}` : ""}.`;
    case "build.task_completed":
      return `${who}: task ${e.data.task_id} ${e.data.step}.`;
    case "verify.check_recorded":
      return `${who}: ${e.data.target_id} ${e.data.result === "pass" ? "proven" : "failed"}.`;
    case "review.round_started":
      return `${who}: review round ${e.ids.round ?? ""} seated ${e.data.panel.length} ${e.data.panel.length === 1 ? "reviewer" : "reviewers"}.`;
    case "review.verdict_submitted":
      return `${who}: the ${e.data.seat} seat voted ${e.data.vote === "APPROVE" ? "to approve" : e.data.vote === "REJECT" ? "to reject" : plainWords(String(e.data.vote)).toLowerCase()}.`;
    case "review.decided":
      return `${who}: the review ${e.data.outcome === "APPROVED" ? "approved it" : e.data.outcome === "REJECTED" ? "rejected it" : e.data.outcome === "AWAITING_HUMAN" ? "approved it, and a person must approve too" : e.data.outcome === "ESCALATE" ? "stopped it for a person" : `decided (${plainWords(String(e.data.outcome)).toLowerCase()})`} (${e.data.approvals} approved, ${e.data.approvals_needed} needed).`;
    case "human.approval_recorded":
      return approvalSentence(who, isSentBack(e.data.decision), e.ids.ticket_id ? approverName(e.ids.ticket_id, e.ids.round, isSentBack(e.data.decision) ? "sent-back" : "approved") : null);
    case "merge.completed":
      return `${who} merged.`;
    case "cleanup.completed":
      return `${who} cleaned up (${plainWords(String(e.data.outcome ?? "outcome not recorded")).toLowerCase()}).`;
    case "workflow.started":
      return `A Dynamic Workflow (${e.data.workflow}) started for ${who}.`;
    case "workflow.finished":
      return `The workflow for ${who} ended: ${plainWords(String(e.data.status ?? "how is not recorded")).toLowerCase()}.`;
    case "agent.queued":
      return `Queued: ${e.data.label}.`;
    case "agent.started":
      return `Started: ${e.data.label}.`;
    case "agent.progressed":
      return typeof e.data.tool_calls === "number" ? `An agent at work: ${e.data.tool_calls} ${e.data.tool_calls === 1 ? "tool call" : "tool calls"} so far.` : "An agent at work; how many tool calls it made is not recorded.";
    case "agent.finished":
      return `Finished (${plainWords(String(e.data.status ?? "how is not recorded")).toLowerCase()}).`;
    case "tool.refused":
      return `${e.data.tool} was refused in ${station}.`;
    case "history.gap": {
      // Said by the gap's class (observer M6.2): only a history-losing class is "lost".
      const cls = typeof e.data.class === "string" && e.data.class ? e.data.class : gapClassOf(e.data.reason);
      const lost = typeof e.data.history_lost === "boolean" ? e.data.history_lost : cls !== "unknown-type" && cls !== "conflict";
      const n = e.data.count ?? "Some";
      const why = plainWords(String(e.data.reason ?? "")).toLowerCase() || "no reason recorded";
      if (cls === "unknown-type") return `${n} record(s) received, not interpreted (${why}).`;
      if (cls === "conflict") return `A record was read again with different content; the first copy was kept (${why}).`;
      return lost ? `${n} record(s) of history lost: ${gapClassWord(cls)} (${why}).` : `${n} record(s): ${gapClassWord(cls)} (${why}).`;
    }
    case "history.began":
      return `History for ${who} begins here (${plainWords(String(e.data.reason ?? "")).toLowerCase() || "no reason recorded"}).`;
    case "client.history_missing":
      return e.data.reason === "window" ? "History before here is not loaded." : e.data.reason === "reset" ? "The observer rebuilt its index; the scene was reloaded." : "History missed while disconnected; the scene was reloaded.";
    case "client.snapshot_applied":
      return "Seeded from the observer's projected state (reconstructed), for what no later event here describes.";
    default:
      return `${eventTypeWords(e.type)} for ${who}.`;
  }
}
