/**
 * Human words for every machine name the Floor knows: event types, gates, reason codes and stations.
 * No raw event type ("station.entered"), gate id ("build.revise"), reason code ("incomplete-evidence")
 * or data key reaches a person: every view asks here, and a name this table does not know still reads
 * as words (dots, dashes and underscores become spaces), never as the raw id.
 *
 * test/human-words.test.mjs holds the rule: every known type and gate has words, and none has a dot.
 */
import type { StationId } from "./vocabulary";

/** What happened, in a few words, for each event type the Floor knows (the observer's and the simulation's). */
export const EVENT_WORDS: Readonly<Record<string, string>> = {
  // Intake and the line
  "intake.validated": "Backlog read",
  "intake.refused": "Backlog refused",
  "slice.materialized": "Ticket opened",
  "slice.integrated": "Slice integrated",
  "dependency.resolved": "Ready to start",
  "dependency.blocked": "Waiting on another slice",
  "work.scheduled": "Work scheduled",
  "revision.superseded": "Replaced by a newer revision",
  "revision.discovered": "New revision found",
  "human.required": "A person is needed",
  "factory.activated": "Factory turned on",
  "factory.disabled": "Factory turned off",
  "factory.paused": "Factory paused",
  "factory.resumed": "Factory resumed",
  "scheduling.decided": "Scheduling decided",
  "work.claimed": "Work picked up",
  "execution.started": "Run started",
  "station.observed": "Stage seen by the supervisor",
  "recovery.started": "Recovery started",
  "execution.completed": "Run ended",
  "execution.failed": "Run failed",
  // A cell's lifecycle
  "station.entered": "Station started",
  "station.exited": "Station finished",
  "gate.evaluated": "Check made",
  "build.task_completed": "Task step done",
  "verify.check_recorded": "Check recorded",
  "verify.targets_listed": "Checks to prove listed",
  "review.round_started": "Review started",
  "review.verdict_submitted": "Reviewer voted",
  "review.decided": "Review decided",
  "review.finding": "Review finding",
  "review.exception_recorded": "Exception recorded",
  "review.scan_recorded": "Secret scan recorded",
  "human.approval_recorded": "Decided at the approval gate",
  "merge.completed": "Merged",
  "cleanup.completed": "Cleaned up",
  // 0.37.0: a person's "not now", and taking it up again
  "ticket.parked": "Parked by a person",
  "ticket.unparked": "Taken up again by a person",
  // Executions and runs
  "execution.process_started": "Process started",
  "execution.process_ended": "Process ended",
  "execution.usage": "Usage recorded",
  "run.recorded": "Run record kept",
  "session.initialized": "Claude Code session started",
  "workflow.started": "Workflow started",
  "workflow.phases_declared": "Workflow steps listed",
  "workflow.finished": "Workflow finished",
  "agent.queued": "Agent queued",
  "agent.started": "Agent started",
  "agent.progressed": "Agent progress",
  "agent.finished": "Agent finished",
  "tool.called": "Tool used",
  "tool.returned": "Tool returned",
  "tool.refused": "Tool refused",
  // What the observer adds
  "artifact.recorded": "File recorded",
  "capacity.wait_changed": "Waiting for a place to run",
  "history.began": "History starts here",
  "history.gap": "Gap in the history",
  "client.history_missing": "History not loaded",
  "client.snapshot_applied": "State loaded from the observer",
  // The simulation's own kinds
  "workflow.phase": "Workflow step",
  "station.left": "Station finished",
  "cell.stage_changed": "Stage changed",
  "tool.started": "Tool used",
  "tool.finished": "Tool returned",
  "artifact.written": "File written",
  "gate.checked": "Check made",
  "task.started": "Task started",
  "task.red": "Test seen failing",
  "task.green": "Test passing",
  "task.done": "Task done",
  "test.result": "Tests ran",
  "build.revised": "Revision started",
  "verification.started": "Verification started",
  "evidence.captured": "Evidence captured",
  "verification.verdict": "Verification decided",
  "review.started": "Review started",
  "review.vote": "Reviewer voted",
  "merge.revalidated": "Checked again before merge",
};

/** A name read as words: dots, dashes and underscores become spaces, the first letter upper case. */
export function plainWords(name: string): string {
  const words = name.replace(/[._\-/:#]+/g, " ").replace(/\s+/g, " ").trim();
  return words ? words[0]!.toUpperCase() + words.slice(1) : "";
}

/** An event type in words: "station.entered" reads "Station started"; one this table does not know reads as words. */
export function eventTypeWords(type: string): string {
  return EVENT_WORDS[type] ?? (plainWords(type) || "A record");
}

/** What a station does while it is at work on a cell. */
export const STATION_ACTIVITY: Readonly<Record<StationId, string>> = {
  intake: "Reading the backlog",
  groom: "Grooming",
  plan: "Planning",
  audit: "Auditing",
  build: "Building",
  verify: "Verifying",
  review: "Reviewing",
  "human-approval": "Waiting for a person",
  merge: "Merging",
  cleanup: "Cleaning up",
  observe: "Observing",
};

/** A station's name, as a person says it. */
export const STATION_NAMES: Readonly<Record<StationId, string>> = {
  intake: "Intake",
  groom: "Groom",
  plan: "Plan",
  audit: "Audit",
  build: "Build",
  verify: "Verify",
  review: "Review",
  "human-approval": "Person's approval",
  merge: "Merge",
  cleanup: "Clean-up",
  observe: "Observe",
};

/** "Verifying": what a station does while at work; a station this table does not know reads as words. */
export function stationActivityWords(station: string | null | undefined): string {
  if (!station) return "Working";
  return STATION_ACTIVITY[station as StationId] ?? `At ${plainWords(station).toLowerCase()}`;
}

/**
 * What a cell is doing now, when a station is at work on it ("Verifying"); null when nothing is (then
 * the last stage reached says where it stands, "Built"). Stopped for a person, or merged, it is not at
 * work whatever visit is open. Every view's status word for a cell starts here.
 */
export function cellAtWorkWords(cell: { readonly stage: string; readonly station: string | null; readonly merged?: unknown }): string | null {
  if (!cell.station || cell.stage === "blocked" || cell.merged) return null;
  return stationActivityWords(cell.station);
}

/** "Verify": a station's name; one this table does not know reads as words. */
export function stationNameWords(station: string | null | undefined): string {
  if (!station) return "A station";
  return STATION_NAMES[station as StationId] ?? plainWords(station);
}

/** Every gate the Floor knows: the line's own gate kinds and each lifecycle check MACH's stations record. */
export const GATE_WORDS: Readonly<Record<string, string>> = {
  // The line's gate kinds
  audit: "Readiness check",
  "plan-check": "Plan check",
  "red-before-green": "Tests fail before they pass",
  verification: "Verification",
  review: "Review",
  "human-approval": "Person's approval",
  "merge-revalidation": "Checks again before merge",
  // Lifecycle checks (gate.evaluated `gate`)
  "audit.readiness": "Readiness check",
  "groom.finalize": "Spec sign-off",
  "groom.policy": "Grooming rules",
  "plan.check": "Plan check",
  "plan.spec": "Spec questions",
  "plan.replan": "Planning again",
  "plan.adr": "Architecture decision check",
  "build.start": "Starting the build",
  "build.revise": "Starting a revision",
  "build.red": "Test seen failing first",
  "build.green": "Test seen passing",
  "build.task": "A task step",
  "build.finish": "Finishing the build",
  "build.join": "Joining the lanes",
  "build.lanes-open": "Opening the lanes",
  "build.set-commands": "Setting the test commands",
  "build.hand-back": "Handing a lane back",
  "red-before-green.task": "Tests fail before they pass",
  "frozen-tests": "Tests left unchanged",
  "round-limit": "Another round",
  "verify.start": "Starting verification",
  "verify.check": "Recording a check",
  "verify.finish": "Finishing verification",
  "verify.verdict": "Verification verdict",
  "verify.compare": "Comparing with the design",
  "review.start": "Starting the review",
  "review.verdict": "A reviewer's vote",
  "review.decide": "The review's decision",
  "merge.run": "Starting the merge",
  "merge.land": "Landing on main",
  "merge.main_moved": "Main moved on",
  "merge.landed_overlap": "Overlap with work already landed",
  "merge.rerun": "Running the tests once more",
  "merge.send_back": "Sending the stopped merge back",
  "verify.after_release": "Proven after release",
  "cleanup.run": "Cleaning up",
};

/** A gate or check in words; one this table does not know reads by its station and its step ("Build: lanes close"). */
export function gateWords(gate: string | null | undefined): string {
  if (!gate) return "A check";
  const known = GATE_WORDS[gate];
  if (known) return known;
  const m = /^([a-z-]+)[.]([a-z0-9._-]+)$/.exec(gate);
  if (m && STATION_NAMES[m[1] as StationId]) return `${STATION_NAMES[m[1] as StationId]}: ${plainWords(m[2]!).toLowerCase()}`;
  return plainWords(gate) || "A check";
}

/** Reason codes the stations record, in words. */
export const REASON_WORDS: Readonly<Record<string, string>> = {
  "adr-accepted": "the architecture decision was accepted",
  "adr-changed": "an architecture decision changed",
  "adr-conflict": "it conflicts with an architecture decision",
  "adr-exception": "a person allowed an exception to an architecture decision",
  "approval-void": "the approval no longer holds",
  "commands-set": "the test commands were set",
  "incomplete-evidence": "the evidence is incomplete",
  // Verify (0.29.0): what its gates say when they refuse, and why a ticket stopped.
  "not-proven": "MACH could not prove a check: it could not be driven and no test names it",
  "proven-after-release": "a person marked it proven after release",
  "tests-outside-ticket": "tests outside the ticket failed twice",
  "suspected-flaky": "tests outside the ticket failed once, then passed",
  "pass-contradicted": "a pass was refused because MACH's own record of the check says otherwise",
  "helper-shadowed": "the build's code has a module with the name of MACH's driver helper",
  "kit-shadowed": "a verify kit file has the name of a module in the build's code",
  "overrides-invalid": "a check's own run settings could not be read",
  "overrides-without-recipe": "a check has its own run settings but MACH does not yet know how to run the app",
  "secret-in-overrides": "a check's own run settings looked like they hold a secret",
  "secret-in-recipe": "the way to run the app looked like it holds a secret",
  "secret-in-kit": "a verify kit file looked like it holds a secret",
  "recipe-invalid": "the way to run the app could not be read",
  "recipe-needs-stop": "the way to run the app starts it in the background and needs a stop command",
  "kit-missing": "the verify kit file was not found",
  "kit-name": "the verify kit file's name cannot be used",
  "config-unreadable": "the project's settings could not be read",
  "app-run-missing": "MACH's way of running the app is not installed",
  "no-driver": "a check has no driver yet",
  "unknown-item": "it is not one of the checks to prove",
  "join-started": "joining the lanes had started",
  "landed-on-moved-branch": "it landed after main moved on",
  "landed-overlap": "it overlaps work already landed",
  "lane-handed-back": "a lane was handed back",
  "lane-made-fresh": "a lane was started afresh",
  "lane-set-aside": "a lane was set aside",
  "main-moved": "main moved on",
  "not-finished": "the work is not finished",
  "open-questions": "the spec has open questions",
  "plan-invalid": "the plan is not valid",
  "policy-accepted": "the rules were accepted",
  "round-limit": "its rounds are used",
  sequential: "the work runs one step at a time",
  "spec-changed": "the spec changed",
  "spec-invalid": "the spec is not valid",
  "spec-question": "the spec has a question",
  "spec-answer": "a person answered the question about the spec",
  "step-recovered": "a step was picked up again",
  "test-passed-first-run": "a test passed the first time it ran",
  "not-red-first": "a test was not seen failing first",
  "frozen-tests-changed": "tests that must not change were changed",
  // What the supervisor says a ticket waits for (`human.required`, "waiting for <code>").
  "main-conflict": "a conflict with main to be settled",
  "policy-owner": "the owner of a policy to decide",
  "human-approval": "approval",
  "needs-person": "a person",
  "open-questions-on-spec": "answers to the spec's open questions",
  "design-mocks": "its design mocks",
  "not-progressing": "it was not making progress",
  // 0.36.0: the supervisor stopped it for errors outside the work (its reason code), and the stop's own code.
  "not-the-work": "its agent kept ending on errors outside the work, such as the API or the network",
  interrupted: "a person to carry it on after errors outside the work",
  // 0.37.0: a person parked it ("not now"); only a person takes it up again.
  parked: "a person to take it up again: a person parked it",
  // 0.38.0: a slice a person's decision made it depend on is not merged yet; it carries on by itself.
  dependency: "a slice it depends on to be merged; then it carries on by itself",
  // The build's test gates, as a record may name them.
  "suite-failing": "the tests were failing",
  "suite-green": "the tests already passed",
  "suite-red": "the tests do not pass",
};

/** A cell's recorded stage in words, for sentences ("stopped for a person", not "blocked"). */
export const STAGE_WORDS: Readonly<Record<string, string>> = {
  interview: "being groomed",
  "spec-open": "with open questions on its spec",
  "spec-ready": "with its spec ready",
  planned: "planned",
  building: "building",
  built: "built",
  verified: "verified",
  "awaiting-human": "waiting for a person's approval",
  approved: "approved",
  "pr-open": "with its pull request open",
  merged: "merged",
  blocked: "stopped for a person",
};

/** A stage in words; one this table does not know reads as words. */
export function stageWords(stage: string | null | undefined): string {
  if (!stage) return "at a stage not recorded";
  return STAGE_WORDS[stage] ?? plainWords(stage).toLowerCase();
}

/**
 * A stage as the end of a sentence about the ticket: "is building", "has its spec ready" (never "is
 * with its spec ready"); `was` for the past ("was building", "had its spec ready").
 */
export function stageIsWords(stage: string | null | undefined, tense: "is" | "was" = "is"): string {
  const words = stageWords(stage);
  return words.startsWith("with ") ? `${tense === "is" ? "has" : "had"} ${words.slice(5)}` : `${tense} ${words}`;
}

/** Why the observer's history has a gap (`history.gap` reason), in words. */
export const GAP_REASON_WORDS: Readonly<Record<string, string>> = {
  "missing-seq": "some records never arrived",
  truncated: "a file was cut short",
  rewritten: "a file was rewritten",
  "unparsable-line": "a line could not be read",
  "unknown-type": "a record of a kind the observer does not know",
  "unexpected-shape": "a record had an unexpected shape",
  "state-mismatch": "a record disagreed with what came before",
  conflict: "a record was read again with different content",
  unreadable: "a file could not be read",
  evicted: "older records were let go from memory",
};

/** How a station's visit ended, as the stations record it, in words. */
export const OUTCOME_WORDS: Readonly<Record<string, string>> = {
  PASS: "passed",
  FAIL_WITH_EVIDENCE: "failed, with evidence",
  INCOMPLETE_EVIDENCE: "the evidence is incomplete",
  NEEDS_PERSON: "stopped for a person: some checks could not be proven, and nothing failed",
  APPROVED: "approved",
  REJECTED: "rejected",
  AWAITING_HUMAN: "approved, a person must approve too",
  NOTES_TO_FIX: "approved; fixing the review's notes",
  "notes-to-fix": "fixing the review's notes",
  "notes-answered": "the review's notes answered; the approval stands",
  "notes-skipped": "went on without fixing the review's notes",
  ESCALATE: "stopped for a person",
  escalated: "stopped for a person",
  built: "built",
  planned: "planned",
  merged: "merged",
  done: "done",
  passed: "passed",
  failed: "failed",
  stopped: "stopped",
  archived: "archived",
  // Station exits as they are written ("spec-ready" is groom's), and the audit's tiers.
  "spec-ready": "spec ready",
  "landed-overlap": "stopped: what landed on main touches the same ground",
  "tests-outside-ticket": "stopped: tests outside the ticket failed twice, and no round was used",
  "sent-back": "sent back to the build station",
  gold: "gold tier",
  silver: "silver tier",
  bronze: "bronze tier",
};

/** A station's outcome in words; one this table does not know reads as words. */
export function outcomeWords(outcome: string | null | undefined): string {
  if (!outcome) return "no outcome recorded";
  return OUTCOME_WORDS[outcome] ?? OUTCOME_WORDS[outcome.toLowerCase()] ?? plainWords(outcome).toLowerCase();
}

/** An app type as the plan records it (`web`, `cli`), in words. */
export const APP_TYPE_WORDS: Readonly<Record<string, string>> = {
  web: "web app",
  cli: "command-line tool",
  api: "API",
  rest: "REST API",
  grpc: "gRPC service",
  desktop: "desktop app",
  mobile: "mobile app",
  library: "library",
};

/** An app type in words; one this table does not know reads as words. */
export function appTypeWords(appType: string | null | undefined): string {
  if (!appType) return "app type not recorded";
  return APP_TYPE_WORDS[appType] ?? plainWords(appType).toLowerCase();
}

/** Why the supervisor recovered a run (`recovery.started` kind), in words. */
export const RECOVERY_WORDS: Readonly<Record<string, string>> = {
  "ended-while-unwatched": "It ended while no supervisor was watching",
  "still-running": "A supervisor found it still running after a restart",
  "claim-never-started": "It was claimed but never started",
  "outcome-unknown": "The supervisor could not learn how it ended",
  "took-over-from-dead-supervisor": "A new supervisor took it over from one that had stopped",
};

/** English words that are written with a hyphen, never codes: left as they are in a sentence. */
export const HYPHENATED_WORDS: ReadonlySet<string> = new Set(["sign-off", "clean-up", "follow-up", "read-only", "one-time", "re-run", "re-check", "built-in", "up-to-date", "set-up", "e-mail", "co-author", "first-pass", "write-once", "append-only", "so-far"]);

/** A code inside a sentence: lower case, joined by a hyphen, a dot or an underscore, not part of a path or a word. */
export const CODE_IN_TEXT = /(?<![A-Za-z0-9/@:#._-])[a-z][a-z0-9]*(?:[-_.][a-z0-9]+)+(?![A-Za-z0-9/@#])/g;

/**
 * A sentence with every code in it read as words: "waiting for main-conflict" reads "waiting for a
 * conflict with main to be settled". English hyphenated words ("sign-off") and paths stay as written.
 */
export function humanizeCodes(text: string): string {
  return text.replace(CODE_IN_TEXT, (code) => (HYPHENATED_WORDS.has(code) ? code : reasonWords(code)));
}

/** A reason code in words; one this table does not know reads as words, lower case ("not ready yet"). */
export function reasonWords(code: string | null | undefined): string {
  if (!code) return "";
  return REASON_WORDS[code] ?? OUTCOME_WORDS[code] ?? plainWords(code).toLowerCase();
}

/** How a recorded file compares with the hash its record gives (`artifact.recorded` integrity), in words. */
export const INTEGRITY_WORDS: Readonly<Record<string, string>> = {
  match: "matches the hash MACH recorded",
  mismatch: "differs from the hash MACH recorded",
  missing: "missing from disk",
  unchecked: "not compared with a recorded hash",
};

/**
 * A record's field names in words, for every place that lists what a record holds or lacks (the
 * pane's "How this is known"): never a data key such as `by_role` or `note_given`.
 */
export const FIELD_WORDS: Readonly<Record<string, string>> = {
  title: "Title",
  risk: "Risk",
  appType: "App type",
  app_type: "App type",
  effort: "Effort",
  tier: "Tier",
  model: "Model",
  phase: "Phase",
  startedAt: "Start time",
  started_at: "Start time",
  costUsd: "Cost",
  cost_usd: "Cost",
  stage: "Stage",
  next: "Next step",
  attempt: "Attempt",
  claimedAt: "Claim time",
  text: "Task text",
  files: "Files",
  ids: "Requirement IDs",
  writer: "Writer",
  summary: "Summary",
  kind: "What it is",
  epicTitle: "Epic",
  approvedAt: "Approval time",
  discoveredAt: "Arrival time",
  outcome: "How it ended",
  ticket_id: "Ticket",
  slice_id: "Slice",
  station: "Station",
  seat: "Seat",
  leftAt: "End time",
  by_role: "By role",
  by: "By",
  note_given: "Note",
  note: "Note",
  decision: "Decision",
  reason: "Reason",
  reason_code: "Reason",
  verdict: "Verdict",
  vote: "Vote",
  round: "Round",
  action: "Step",
  gate: "Check",
  subject: "For",
  status: "Status",
  head: "Commit",
  commit: "Commit",
  // What the observer infers or cannot say about an agent, a visit or a tool call.
  "ids.ticket_id": "Ticket",
  "ids.slice_id": "Slice",
  finishedAt: "End time",
  enteredAt: "Start time",
  role: "Role",
  label: "Label",
  agentType: "Agent type",
};

/**
 * What a tool call was aimed at, when the observer records only its class (`tool.called`
 * target_class): "a file in the project", never the class name.
 */
export const TARGET_CLASS_WORDS: Readonly<Record<string, string>> = {
  workflow: "a workflow",
  agent: "an agent",
  skill: "a skill",
  search: "a search",
  "repo-file": "a file in the project",
  "cell-file": "a file in the ticket's workspace",
  "outside-project": "a file outside the project",
  "station-script": "a MACH station step",
  git: "a git command",
  "test-run": "a test run",
  other: "a command",
  untyped: "something not recorded",
};

/** A tool call's target in words: a path or a step as recorded, a class in the table's words. */
export function targetWords(target: string | null | undefined): string {
  if (!target) return "something not recorded";
  return TARGET_CLASS_WORDS[target] ?? target;
}

/** A field name in words; one this table does not know reads as words ("Started at" for startedAt), never the raw key. */
export function fieldWords(name: string): string {
  return FIELD_WORDS[name] ?? (plainWords(name.replace(/([a-z])([A-Z])/g, "$1 $2").toLowerCase()) || "A field");
}

/**
 * A field's value in words: a person's role ("person" reads "A person"), a yes or no ("note_given:
 * false" reads "No note"), a decision or outcome code in the table's words, anything else as words.
 */
export function fieldValueWords(name: string, value: unknown): string {
  if (value === null || value === undefined || value === "") return "Not recorded";
  if (name === "note_given") return value === true ? "A note was given" : "No note";
  if (typeof value === "boolean") return value ? "Yes" : "No";
  if (typeof value === "number") return value.toLocaleString("en-GB");
  if (typeof value !== "string") return "Recorded";
  if (name === "by_role") return value === "person" ? "A person" : value === "engineer" ? "An engineer" : value === "supervisor" ? "The supervisor" : plainWords(value);
  if (name === "decision") return value.toUpperCase() === "SENT_BACK" ? "Sent back to the build station" : value.toUpperCase() === "APPROVED" ? "Approved" : plainWords(value);
  const words = OUTCOME_WORDS[value] ?? REASON_WORDS[value];
  if (words) return words[0]!.toUpperCase() + words.slice(1);
  return /^[a-z0-9]+([._-][a-z0-9]+)+$/.test(value) || /^[A-Z][A-Z_]+$/.test(value) ? plainWords(value.toLowerCase()) : value;
}

/** A verdict in words. */
export function verdictWords(verdict: string | null | undefined): string {
  switch (verdict) {
    case "passed":
    case "pass":
      return "passed";
    case "refused":
    case "refuse":
      return "refused";
    case "overridden":
    case "override":
      return "allowed by a person";
    default:
      return verdict ? plainWords(verdict).toLowerCase() : "decided";
  }
}

/**
 * One event's title in words, saying what happened where the data says more than the type alone:
 * "Verify station started", "Starting a revision: refused". Never a raw type, gate or code.
 */
export function eventTitle(event: { readonly type: string; readonly data?: unknown; readonly ids?: { readonly station?: string | null } | null }): string {
  const d = (event.data ?? {}) as Record<string, unknown>;
  const station = typeof d.station === "string" ? d.station : (event.ids?.station ?? null);
  switch (event.type) {
    case "station.entered":
      // The build station's refusal of another round: the ticket stops for a person.
      if (d.stage === "blocked") return "Stopped for a person";
      if (station === "human-approval") return "Reached the approval gate";
      return station ? `${stationNameWords(station)} station started` : EVENT_WORDS["station.entered"]!;
    case "station.exited":
    case "station.left": {
      // A person carrying the ticket on closes the stopped visit: that is what happened.
      const carried = d.carried_on as { outcome?: unknown; by?: unknown } | null | undefined;
      if (carried) return carried.outcome === "rounds-reset" || carried.by === "person-start" ? "A person started it again" : "A person carried it on";
      if (station === "human-approval") return "Left the approval gate";
      return station ? `${stationNameWords(station)} station finished` : EVENT_WORDS["station.exited"]!;
    }
    case "gate.evaluated":
    case "gate.checked": {
      const gate = typeof d.gate === "string" ? d.gate : null;
      const verdict = typeof d.verdict === "string" ? d.verdict : typeof d.outcome === "string" ? d.outcome : typeof d.result === "string" ? d.result : null;
      // A verification's verdict fails or passes; any other check is refused or passed.
      const said = gate === "verify.verdict" && (verdict === "refused" || verdict === "refuse") ? "failed" : verdictWords(verdict);
      return gate ? `${gateWords(gate)}${verdict ? `: ${said}` : ""}` : eventTypeWords(event.type);
    }
    default:
      return eventTypeWords(event.type);
  }
}
