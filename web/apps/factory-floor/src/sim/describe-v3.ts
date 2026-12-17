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
import { eventTypeWords, GAP_REASON_WORDS, gateWords, humanizeCodes, outcomeWords, plainWords, reasonWords, stageIsWords, stationNameWords, TARGET_CLASS_WORDS, verdictWords } from "./human";
import { approverName, parkedRecordOf, personWords, PersonWords } from "./people";
import { recordedFileSentence } from "../text/files";
import { dollars } from "../text/money";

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
  "ticket.parked": "major",
  "ticket.unparked": "major",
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

/**
 * Kinds whose sentence quotes a label someone wrote (an agent's, a tool's): quoted as written. A
 * review record names its seat by the seat's own name (a project's seat is a slug, "team-panel").
 */
const QUOTES_LABELS = /^(agent\.|tool\.|artifact\.|review\.finding$|review\.verdict_submitted$)/;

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

/** "1 record", "3 records": a count with its noun, never "record(s)". */
const count = (n: number, noun: string, plural = `${noun}s`): string => `${n.toLocaleString("en-GB")} ${n === 1 ? noun : plural}`;
/** A sentence's own words closed with one full stop. */
const closed = (text: string): string => `${text.trim().replace(/[.\s]+$/, "")}.`;
/** A label someone wrote (an agent's, a tool's), quoted as written, without its own closing stop ("what next?" stays). */
const quoted = (label: unknown): string => `“${String(label ?? "").trim().replace(/[.]+$/, "")}”`;
/** How a supervisor's recovery began (`recovery.started` kind), in words. */
const RECOVERY_WORDS: Readonly<Record<string, string>> = {
  "ended-while-unwatched": "its last run ended while no supervisor was watching",
  "still-running": "its last run was still going",
  "claim-never-started": "a run was claimed for it and never started",
  "outcome-unknown": "how its last run ended is not known",
  "took-over-from-dead-supervisor": "the supervisor that had it stopped",
};
/** What a recorded file is (`artifact.recorded` nature). */
const NATURE_WORDS: Readonly<Record<string, string>> = { evidence: "an evidence file", record: "a record file", code: "a code file", prose: "a document" };

/** A review's count, as the panes say it ("3 of 3 reviewers approved, 3 needed"; shell/inspector/timing.ts reviewTally). */
function reviewCount(d: { readonly approvals: number; readonly approvals_needed: number; readonly votes?: Readonly<Record<string, unknown>> | null }): string {
  const seats = d.votes ? Object.keys(d.votes).length : 0;
  return seats ? `${d.approvals} of ${seats} reviewers approved, ${d.approvals_needed} needed` : `${d.approvals} approved, ${d.approvals_needed} needed`;
}

/** Whether a reason only repeats the check's own name ("it overlaps work already landed" for "Overlap with work already landed"). */
function repeats(reason: string, gate: string): boolean {
  const words = (s: string) => s.toLowerCase().split(/[^a-z]+/).filter((w) => w.length > 3);
  const said = words(gate);
  const own = words(reason);
  return own.length > 0 && own.every((w) => said.some((g) => g.startsWith(w.slice(0, 5)) || w.startsWith(g.slice(0, 5))));
}

/** A review's exception (M12: which findings a person excepted) or its secret scan (counts only), in words. */
function reviewRecordSentence(event: UnknownV3Event): string {
  const who = event.ids.ticket_id ?? "A ticket";
  const d = event.data as Record<string, unknown>;
  const n = (v: unknown): number => (typeof v === "number" && Number.isFinite(v) ? v : 0);
  if (event.type === "review.exception_recorded") {
    const findings = Array.isArray(d.findings) ? d.findings.length : 0;
    return `${who}: a person recorded an exception for ${count(findings, "review finding")}${d.expires_given === true ? ", with an end date" : ""}.`;
  }
  if (d.enabled === false) return `${who}: the secret scan is off for this project.`;
  const found = n(d.secret_candidates) || n(d.flagged);
  const deps = n(d.dependencies_added);
  return `${who}: the secret scan ${found ? `flagged ${count(found, "possible secret")}, ${n(d.real).toLocaleString("en-GB")} of them real` : "found no possible secret"}${deps ? `; ${count(deps, "dependency", "dependencies")} added, ${n(d.concerns).toLocaleString("en-GB")} with a concern` : ""}.`;
}

function sentenceOf(event: AnyV3Event | UnknownV3Event): string {
  // Two kinds the observer serves (codes and counts only) that the reducer does not read: said in words all the same.
  if (event.type === "review.exception_recorded" || event.type === "review.scan_recorded") return reviewRecordSentence(event as UnknownV3Event);
  if (!isKnownV3Kind(event.type)) return `A record this version of the Floor does not understand yet (${eventTypeWords(event.type).toLowerCase()}).`;
  const e = event as AnyV3Event;
  const who = e.ids.ticket_id ?? e.ids.slice_id ?? "the Factory";
  const station = e.ids.station ? `the ${stationNameWords(e.ids.station).toLowerCase()} station` : "a station";
  switch (e.type) {
    case "intake.validated":
      return e.ids.slice_id ? `${e.ids.slice_id} was read from the backlog and taken in.` : e.ids.epic_id ? `The backlog of ${e.ids.epic_id} was read.` : "The backlog was read.";
    case "intake.refused":
      if (e.data.waiting === "mocks") return `${e.ids.slice_id ?? "A slice"} waits for its design mocks before it is taken in.`;
      return `${e.ids.slice_id ?? "A slice"} was not taken in from the backlog${e.data.problems.length ? `: ${closed(e.data.problems.join(" "))}` : "."}`;
    case "revision.superseded":
      return `${who}: a newer revision replaced revision ${e.data.from_revision ?? "not recorded"}${e.data.effect ? `, and ${closed(e.data.effect)}` : "."}`;
    case "revision.discovered":
      return `The supervisor found a new product commit, ${String(e.data.commit ?? "").slice(0, 10) || "not recorded"}.`;
    case "scheduling.decided": {
      const d = e.data;
      const parts = [d.dispatched.length ? `opened ${d.dispatched.join(", ")}` : "", d.started.length ? `started ${d.started.join(", ")}` : "", d.held.length ? `held ${count(d.held.length, "ticket")}` : ""].filter(Boolean);
      return parts.length ? `The supervisor ${parts.length > 1 ? `${parts.slice(0, -1).join(", ")} and ${parts.at(-1)}` : parts[0]}.` : "The supervisor had nothing new to start.";
    }
    case "slice.materialized":
      return `${e.ids.slice_id} became ticket ${e.ids.ticket_id}.`;
    case "slice.integrated":
      return `${e.ids.slice_id} is merged into main.`;
    case "dependency.resolved":
      return `${e.ids.slice_id} can start: ${e.data.depends_on.length ? `${e.data.depends_on.join(" and ")} ${e.data.depends_on.length === 1 ? "is" : "are"} merged` : "it depends on nothing"}.`;
    case "dependency.blocked":
      return `${e.ids.slice_id} waits${e.data.reasons.length ? `: ${closed(e.data.reasons.join(" "))}` : "."}`;
    case "work.scheduled":
      return e.ids.slice_id && e.ids.ticket_id && e.ids.slice_id !== e.ids.ticket_id ? `${e.ids.ticket_id} opened for ${e.ids.slice_id}.` : `${who} opened.`;
    case "human.required":
      return `A person is needed for ${who}: ${closed(e.data.reason)}`;
    case "factory.activated":
      return `${roleWords(e.data.by_role)} turned on the Factory on this machine${e.data.autonomy === "observe" ? ", to watch only" : ""}.`;
    case "factory.disabled":
      return `${roleWords(e.data.by_role)} turned off the Factory on this machine${e.data.stopped ? ", stopping what was running" : ""}.`;
    case "factory.paused":
      return `${roleWords(e.data.by_role)} paused the Factory${e.data.reason ? `: ${e.data.reason.replace(/[.\s]+$/, "")}` : ""}.`;
    case "factory.resumed":
      return `${roleWords(e.data.by_role)} resumed the Factory.`;
    case "work.claimed":
      return `The supervisor picked up ${who}${e.data.next ? ` to ${plainWords(e.data.next).toLowerCase()}` : ""}${e.data.attempt > 1 ? ` (attempt ${e.data.attempt})` : ""}.`;
    case "execution.started":
      return `A run started for ${who}.`;
    case "execution.completed":
      return `The run for ${who} ended${e.data.stage ? `: it ${stageIsWords(e.data.stage)}` : ""}.`;
    case "execution.failed":
      return `The run for ${who} failed${e.data.attempt > 1 ? ` (attempt ${e.data.attempt})` : ""}.`;
    case "execution.process_started":
      return `The run's process started for ${who}.`;
    case "execution.process_ended": {
      const how = e.data.ended === "exited" ? "ended" : e.data.ended === "timed-out" ? "was stopped: it ran out of time" : e.data.ended === "interrupted" ? "was interrupted" : e.data.ended === "could-not-start" ? "could not start" : "ended";
      return `The run's process for ${who} ${how}.`;
    }
    case "execution.usage":
      return typeof e.data.total_cost_usd === "number" ? `The run for ${who} cost ${dollars(e.data.total_cost_usd)} recorded${e.data.cost_complete === false ? ", perhaps not all of it" : ""}.` : `The run for ${who} ended; its cost is not recorded.`;
    case "recovery.started":
      return `The supervisor picked up ${who} again: ${RECOVERY_WORDS[e.data.kind] ?? (plainWords(String(e.data.kind ?? "")).toLowerCase() || "how is not recorded")}.`;
    case "station.observed":
      return `The supervisor looked in on ${who}: it ${stageIsWords(e.data.stage, "was")}.`;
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
      // The build station's refusal of another round: the ticket stopped where its last round was judged, not at Build (sim/now.ts stopStationOf).
      if (e.data.outcome === "escalated" && e.data.station === "build") return `${who}: the build station refused another round: it has used every round it is allowed.`;
      if (e.data.outcome === "escalated") return `${who}: the ${stationNameWords(e.data.station).toLowerCase()} station stopped it for a person.`;
      if (e.data.station === "human-approval" && (e.data.outcome === "approved" || e.data.outcome === "sent-back")) {
        // The person by the name MACH recorded (sim/people.ts), as every other sentence and row names them.
        const name = e.ids.ticket_id ? approverName(e.ids.ticket_id, e.ids.round, e.data.outcome === "approved" ? "approved" : "sent-back") : null;
        return e.data.outcome === "approved" ? `${PersonWords(name)} approved ${who}: it is ready to merge.` : `${PersonWords(name)} sent ${who} back to the build station.`;
      }
      // A person's approval station "finishes" when the person answers: that answer has its own sentence.
      if (e.data.station === "human-approval") return `${who}: a person answered at the approval step (${outcomeWords(e.data.outcome)}).`;
      return `${who}: the ${stationNameWords(e.data.station).toLowerCase()} station finished (${outcomeWords(e.data.outcome)}).`;
    }
    case "run.recorded":
      return e.data.outcome === "abandoned" ? `${who} was abandoned: its work was deleted, and nothing of it was merged.` : `${who} is finished: merged, and its record kept.`;
    case "gate.evaluated": {
      if (e.data.gate === "round-limit" && e.data.verdict === "refused") return `${who}: the build station refused another round: it has used every round it is allowed.`;
      if (e.data.gate === "verify.verdict") return `${who}: the verification ${e.data.verdict === "passed" ? "passed" : e.data.verdict === "overridden" ? "was allowed past by a person" : `failed${e.data.reason_code === "INCOMPLETE_EVIDENCE" ? ": the evidence is incomplete" : ""}`}.`;
      // A code that only repeats the verdict (the intent station's `refused`) is not a reason: never "refused (refused)".
      const because = e.data.reason_code && !/^(refused?|pass(ed)?|overridden|override)$/i.test(e.data.reason_code) && !repeats(reasonWords(e.data.reason_code), gateWords(e.data.gate)) ? `: ${reasonWords(e.data.reason_code)}` : "";
      return `${who}: the check “${gateWords(e.data.gate)}” ${verdictWords(e.data.verdict)}${because}.`;
    }
    case "build.task_completed": {
      const step = e.data.step === "red" ? "its new test was seen failing first" : e.data.step === "green" ? "its test passes" : e.data.step === "done" ? "it is done" : plainWords(String(e.data.step ?? "")).toLowerCase() || "a step was recorded";
      // The task by what it is, never by its plan id ("R2-T4"): an id is not words a person reads.
      const what = ({ test: "a test task", impl: "an implementation task", contract: "a contract task", refactor: "a refactoring task", docs: "a documentation task" } as Record<string, string>)[e.data.kind] ?? "a build task";
      return `${who}: ${what}${e.data.lane ? ` (lane ${e.data.lane})` : ""}, ${step}.`;
    }
    case "verify.check_recorded":
      return `${who}: ${e.data.target_id} ${e.data.result === "pass" ? "proven" : "failed"}.`;
    case "verify.targets_listed":
      return `${who}: ${count(e.data.targets.length, "check")} to prove.`;
    case "review.round_started":
      return `${who}: ${e.ids.round ? `review round ${e.ids.round}` : "a review"} started, with ${count(e.data.panel.length, "reviewer")}.`;
    case "review.verdict_submitted":
      return `${who}: the ${seatInWords(e.data.seat)} seat${e.data.advisory === true ? ", advisory," : ""} voted ${e.data.vote === "APPROVE" ? "to approve" : e.data.vote === "REJECT" ? "to reject" : plainWords(String(e.data.vote)).toLowerCase()}.`;
    case "review.decided":
      return `${who}: the review ${e.data.outcome === "APPROVED" ? "approved it" : e.data.outcome === "NOTES_TO_FIX" ? "approved it, and the builder fixes the review's notes once" : e.data.outcome === "REJECTED" ? "rejected it" : e.data.outcome === "AWAITING_HUMAN" ? "approved it, and a person must approve too" : e.data.outcome === "ESCALATE" ? "stopped it for a person" : `decided (${plainWords(String(e.data.outcome)).toLowerCase()})`} (${reviewCount(e.data)}).`;
    case "review.finding":
      return `${who}: the ${seatInWords(e.data.seat)} seat found ${e.data.advisory === true ? (e.data.severity === "blocker" ? "an advisory blocker" : "an advisory note") : e.data.severity === "blocker" ? "a blocker" : "a note"}: ${closed(String(e.data.title ?? ""))}`;
    case "human.approval_recorded":
      return approvalSentence(who, isSentBack(e.data.decision), e.ids.ticket_id ? approverName(e.ids.ticket_id, e.ids.round, isSentBack(e.data.decision) ? "sent-back" : "approved") : null);
    case "merge.completed":
      return `${who} merged${e.data.merge_commit ? ` as ${e.data.merge_commit.slice(0, 7)}` : ""}.`;
    case "cleanup.completed":
      return e.data.outcome === "abandoned" ? `${who} was cleaned up after it was abandoned.` : e.data.outcome === "merged" ? `${who} was cleaned up after it merged.` : `${who} was cleaned up.`;
    case "ticket.parked": {
      // The name MACH recorded for this parking, when the page read it (sim/people.ts); else "a person".
      const own = e.ids.ticket_id ? parkedRecordOf(e.ids.ticket_id) : null;
      const by = own && own.at !== null && Math.abs(own.at - e.time.order_ms) < 120_000 ? own.by : null;
      return `${PersonWords(by)} parked ${who}${e.data.via === "floor" ? " from the Factory Floor" : ""}: nothing starts it again until a person takes it up.`;
    }
    case "ticket.unparked":
      return e.data.how === "named"
        ? `A person named ${who}, which took it up again: it carries on from where it stopped.`
        : `A person unparked ${who}${e.data.via === "floor" ? " from the Factory Floor" : ""}: it carries on from where it stopped.`;
    case "artifact.recorded":
      // The file by what it is ("the review decision, round 2"), never its path (src/text/files.ts).
      return recordedFileSentence(e) ?? `${who}: MACH recorded ${NATURE_WORDS[e.data.nature] ?? "a file"}.`;
    case "capacity.wait_changed":
      return e.data.state === "waiting" ? `${who} waits for a free place to run${typeof e.data.limit === "number" ? ` (at most ${e.data.limit} at once)` : ""}.` : `${who} has a place to run.`;
    case "session.initialized":
      return `A Claude Code session started for ${who}'s run${e.data.claude_code_version ? ` (Claude Code ${e.data.claude_code_version})` : ""}.`;
    case "workflow.started":
      return `A workflow started for ${e.data.tickets.length ? e.data.tickets.join(", ") : who}.`;
    case "workflow.phases_declared":
      return `The workflow for ${who} listed its ${count(e.data.phases.length, "step")}.`;
    case "workflow.finished":
      return `The workflow for ${who} ${e.data.status === "completed" ? "finished" : e.data.status === "killed" ? "was stopped before it finished" : "ended; how is not recorded"}.`;
    case "agent.queued":
      return `${who}: agent ${quoted(e.data.label)} is queued.`;
    case "agent.started":
      return `${who}: agent ${quoted(e.data.label)} started.`;
    case "agent.progressed":
      return typeof e.data.tool_calls === "number" ? `${who}: an agent reported ${count(e.data.tool_calls, "tool call")} made.` : `${who}: an agent reported its progress; how many tool calls it made is not recorded.`;
    case "agent.finished":
      return `${who}: an agent ${e.data.status === "done" ? "finished" : e.data.status === "error" ? "stopped with an error" : "ended; how is not recorded"}.`;
    case "tool.called":
      return `${who}: an agent used ${e.data.tool} ${e.data.path_rel ? `on ${e.data.path_rel}` : `for ${TARGET_CLASS_WORDS[e.data.target_class] ?? "a command"}`}.`;
    case "tool.returned":
      return `${who}: a tool ${e.data.status === "ok" ? "returned" : e.data.status === "error" ? "failed" : "ended; how is not recorded"}.`;
    case "tool.refused":
      return `${who}: ${e.data.tool} was refused in ${station}.`;
    case "history.gap": {
      // Said by the gap's class (observer M6.2): only a history-losing class is "lost".
      const cls = typeof e.data.class === "string" && e.data.class ? e.data.class : gapClassOf(e.data.reason);
      const lost = typeof e.data.history_lost === "boolean" ? e.data.history_lost : cls !== "unknown-type" && cls !== "conflict";
      const n = typeof e.data.count === "number" ? count(e.data.count, "record") : "Some records";
      const reason = String(e.data.reason ?? "");
      const why = GAP_REASON_WORDS[reason] ?? (plainWords(reason).toLowerCase() || "no reason recorded");
      if (cls === "unknown-type") return `${n} received, not interpreted: ${why}.`;
      if (cls === "conflict") return `A record was read again with different content; the first copy was kept.`;
      return lost ? `${n} of history lost: ${why}.` : `${n}: ${gapClassWord(cls)}, because ${why}.`;
    }
    case "history.began":
      return `History for ${who} begins here (${plainWords(String(e.data.reason ?? "")).toLowerCase() || "no reason recorded"}).`;
    case "client.history_missing":
      return e.data.reason === "window" ? "History before here is not loaded." : e.data.reason === "reset" ? "The observer rebuilt its index; the scene was reloaded." : "History missed while disconnected; the scene was reloaded.";
    case "client.snapshot_applied":
      return "What came before here was loaded from the observer's summary of the project.";
    default: {
      // Every known kind has its own sentence (test/feed-sentences.test.mjs); this is never reached.
      const unknown: { readonly type: string } = e;
      return `${eventTypeWords(unknown.type)} for ${who}.`;
    }
  }
}

/** A seat in words: a seat's own slug name as it is ("team-panel"), anything else as plain words. */
function seatInWords(seat: unknown): string {
  const name = String(seat);
  return /^[a-z][a-z0-9-]{1,30}$/.test(name) ? name : plainWords(name).toLowerCase();
}
