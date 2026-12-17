/**
 * The Line's model: the stations as columns, each ticket a row, and where each ticket stands now.
 * Pure: no React, no window, so every rule is tested in plain node (test/line-model.test.mjs).
 *
 * Everything here is read from the scene the store holds now (`log.sceneAt(now)`): cells, their
 * station visits, judging rounds, recorded waits and holds, executions and their recorded spend.
 * Nothing is estimated. A figure no record carries is null, and the view says "not recorded".
 *
 * A ticket is in one of five states, each drawn with its own shape as well as its own colour:
 * - `working`: a station visit is open (a worker is at it);
 * - `held`: nothing is at work on it and no person is needed (a recorded wait for a place, a
 *   dependency, a supervisor's hold, or simply its next step not started yet);
 * - `person`: a person must act (a person's approval, a question for the product owner, a recorded
 *   request for a person);
 * - `stopped`: the line stopped work on it (blocked: the round limit, or the supervisor stopped it for a person);
 * - `parked`: a person parked it (0.37.0, "not now"): nothing starts it and it takes no place; it never waits in
 *   "Needs you" and never looks like work going on or waiting; only a person takes it up again;
 * - `landed`: merged (finished once cleanup has closed it; until then "merged, waiting for cleanup");
 * - `closed`: finished without a merge: cleanup closed it as abandoned (its run record says so), or
 *   it was cleaned up with no merge recorded.
 * Finished tickets (landed and cleaned up, or closed) are listed after the rest, the newest few only.
 */
import {
  MODELS,
  STATION_NAMES,
  approverName,
  PersonWords,
  personWords,
  carryOns,
  roundLimit,
  roundNow,
  roundAt,
  roundShown,
  ticketNow,
  quietAt,
  type TicketNow,
  type ParkingNow,
  mockWaitsOf,
  recheckCount,
  type CellStop,
  riskWhyOf,
  type RiskWhy,
  type MockWait,
  costCompletenessOf,
  isKnown,
  holdOf,
  parkedWords,
  type CellState,
  type ExecutionState,
  type Moment,
  type Risk,
  type Scene,
  type SliceState,
  type SmallChangeFact,
  type StationId,
  type StationVisit,
} from "../sim";
import { ageWords, durationWords } from "@mach/ui/datetime";

// ---------------------------------------------------------------- the stations

/** The model tier keys under `models` in `.factory/config.json`. */
export type TierKey = "planning" | "contracts" | "build" | "utility";

export interface LineStation {
  readonly key: "groom" | "plan" | "build" | "verify" | "review" | "merge" | "cleanup";
  readonly name: string;
  /** The recorded stations whose visits are counted in this column. */
  readonly visits: readonly StationId[];
  /** Who works here, in plain words. */
  readonly worker: string;
  /** What the station does, in one sentence. */
  readonly does: string;
  /** Where the model for this station is set: `.factory/config.json`, `models.<tier>`. */
  readonly tiers: string;
}

/** The columns, left to right. The readiness check (audit) is counted with Plan; a person's approval with Review. */
export const LINE_STATIONS: readonly LineStation[] = [
  { key: "groom", name: "Groom", visits: ["groom"], worker: "Interviewer", does: "Interviews the product owner, one question at a time, and writes the slice spec.", tiers: "models.planning" },
  { key: "plan", name: "Plan", visits: ["plan", "audit"], worker: "Contract engineer", does: "Writes the contracts and a test-first plan from the spec; the readiness check of the repository is counted here too.", tiers: "models.contracts (the readiness check: models.build)" },
  { key: "build", name: "Build", visits: ["build"], worker: "Builder", does: "Writes failing tests first, then the code, one planned task at a time.", tiers: "models.build" },
  { key: "verify", name: "Verify", visits: ["verify"], worker: "Verifier", does: "Runs the slice the way its user would and captures proof for every scenario and rule.", tiers: "models.build" },
  { key: "review", name: "Review", visits: ["review", "human-approval"], worker: "Review panel", does: "Reviewers with fresh eyes each submit findings; any blocker is a vote to reject. A person's approval, when one is needed, is counted here.", tiers: "models.contracts for High risk, models.build otherwise" },
  { key: "merge", name: "Merge", visits: ["merge"], worker: "Merge station", does: "Lands exactly the commit review approved, or refuses.", tiers: "models.utility" },
  { key: "cleanup", name: STATION_NAMES.cleanup, visits: ["cleanup"], worker: "Clean-up station", does: "Archives the ticket's record and removes its workspace.", tiers: "models.utility" },
];

const COLUMN_OF: Readonly<Partial<Record<StationId, number>>> = Object.fromEntries(LINE_STATIONS.flatMap((s, i) => s.visits.map((v) => [v, i])));
const PLAN = 1;
const BUILD = 2;
const VERIFY = 3;
const REVIEW = 4;
const MERGE = 5;

/** The column a recorded station is drawn in, or null for one the Line does not show (intake, observe). */
export function columnOf(station: StationId | null | undefined): number | null {
  return station ? (COLUMN_OF[station] ?? null) : null;
}

// ---------------------------------------------------------------- one ticket

export type LineState = "working" | "held" | "person" | "stopped" | "parked" | "landed" | "closed";

/** What the state is called, in plain words. */
export const STATE_WORDS: Readonly<Record<LineState, string>> = {
  working: "Working",
  held: "Held",
  person: "Waiting for you",
  stopped: "Stopped",
  parked: "Parked",
  landed: "Landed",
  closed: "Abandoned",
};

/** A reason a ticket is held. `freeText`: the supervisor's own words, shown contained (never in a label). */
export type HeldReason =
  | { readonly kind: "capacity"; readonly words: string }
  | { readonly kind: "dependency"; readonly words: string }
  | { readonly kind: "supervisor"; readonly words: string; readonly freeText: string }
  | { readonly kind: "next"; readonly words: string }
  /** A person carried it on, or started work on it again, and its next step has not started. */
  | { readonly kind: "carried"; readonly words: string }
  /** M15: sent back by the merge-time recheck; it moves on by itself, to Verify. */
  | { readonly kind: "recheck"; readonly words: string };

export interface StationTime {
  readonly column: number;
  /** Milliseconds, or null when no record gives the length. */
  readonly ms: number | null;
  /** How the length is known: measured (entry and exit recorded), so far (still open), to the last record (open when the records went quiet), or at most (it never recorded an exit). */
  readonly basis: "measured" | "so-far" | "last-record" | "at-most";
  /** The station was visited before this visit: work sent back. */
  readonly rework: boolean;
  /** 0.38.1: how many visits of work the station had, this one included. Only the latest is listed. */
  readonly visits: number;
  readonly round: number;
  /** A wait for a person's approval (counted in the Review column), never a review station's work. */
  readonly person?: boolean;
  /** A wait at the approval gate: the station's name and, once a person answered, who did, by the name MACH recorded ("Person's approval, Sam Rivera"). */
  readonly who?: string;
}

export interface LineRow {
  readonly ticketId: string;
  readonly sliceId: string | null;
  /** The slice's title as recorded (free text: shown contained, never in a label). Null when none is recorded. */
  readonly title: string | null;
  /** The slice's epic (M11), when recorded: its id, and its name as recorded (free text, like the title). */
  readonly epicId: string | null;
  readonly epicTitle: string | null;
  /** The slice's GitHub issue number, when recorded; shown as text, never as a link. */
  readonly issue: number | null;
  readonly risk: Risk | null;
  /** 0.38.1: what High risk means for it now (`highRiskWords`); null for other risks, and once it has landed. MACH's words only. */
  readonly riskNote?: string | null;
  /** 0.50.0: why it is High, said after `riskNote` on the panel (`highRiskWhy`); null when nothing is recorded. Holds free text. */
  readonly riskWhy?: HighRiskWhy | null;
  readonly state: LineState;
  /** The column the ticket stands at. */
  readonly column: number;
  /** A person's approval sits between Review and Merge: the marker is drawn on that boundary. */
  readonly beforeMerge: boolean;
  /** Columns finished (a visit there ended), left of the marker. */
  readonly passed: readonly number[];
  /** Short words on the marker beside the state: "task 4 of 9", "9 of 14 checks". Our words only. */
  readonly detail: string | null;
  /** Working: what the station at work is doing now ("Verifying"), the marker's word. */
  readonly activity?: string;
  /** The one status word every view says (`ticketNow`'s): a held ticket's marker says it ("Sent back to Build"). */
  readonly word?: string;
  /** Working with nothing recorded for a while: since when; the line under the marker says it. */
  readonly quietSince?: number;
  /** 0.38.1: working, with no agent at work now: when the last one ended (sim/now.ts `idleSince`). */
  readonly idleSince?: number;
  /** Working with nothing recorded for a while: whether a run is known live (the marker breathes only then). */
  readonly live?: boolean;
  /** Since when it has been in this state (source time), or null when no record says. */
  readonly since: number | null;
  /** Work sent back to an earlier station: from the column that sent it, to the column it went back to, how many times. */
  readonly sentBack: { readonly from: number; readonly to: number; readonly times: number } | null;
  readonly held: HeldReason | null;
  /** Why it is here, in our words. */
  readonly why: string;
  /** A person's recorded words that say why it needs a person (free text, contained), when there are any. */
  readonly personWords: string | null;
  /** What it needs from a person. */
  readonly needs: string;
  /** The `/mach` command to copy. */
  readonly command: string;
  /** A second command, shown below the first (M15: explain, beside a policy concern's accept command). */
  readonly alsoCommand?: string | null;
  /** M15: the wait M13 or M14 added that put it here, when one did (one code for every view). */
  readonly stop?: CellStop["kind"] | "waiting-mocks" | null;
  /** M15: the slice's Jira key, when recorded (an identifier, shown as text, never a link). */
  readonly jira?: string | null;
  /** M15: the change record's repository-relative path, when recorded (shown as text, never a link). */
  readonly changeRecord?: string | null;
  /** M18: a small change, said beside the ticket's facts; absent for every other ticket. */
  readonly smallChange?: SmallChangeFact | null;
  /** M15: the merge-time recheck sent it back this many times (each a repeat review round, no judging round used). */
  readonly rechecks?: number;
  readonly times: readonly StationTime[];
  /** Judging rounds started (verification or review) since a person last started or carried the work on. */
  readonly roundsUsed: number;
  /** The round in force, as a person reads it (counted from the last carry-on); absent for a ticket not yet judged. */
  readonly round?: number;
  /** The round limit in force (sim/rounds.ts): the configured one, or the one a person's carry-on set. */
  readonly roundLimit?: number;
  /** Recorded spend across its executions; null when none is recorded. `partial`: a record says it may be under-reported, or only some executions recorded one. */
  readonly cost: { readonly usd: number; readonly partial: boolean } | null;
  /** When its first record was made (for a stable order). */
  readonly openedAt: number;
  /** Finished: cleanup has closed it (merged or abandoned). A merged ticket not yet closed is not. */
  readonly finished?: boolean;
  /** 0.37.0: a person parked it: who, when, and their words (shown as a quotation), as `ticketNow` reads them. */
  readonly parking?: ParkingNow | null;
}

const ROUND_WORDS = ["", "once", "twice"];
export const timesWords = (n: number): string => ROUND_WORDS[n] ?? `${n} times`;

/** "sent back once", "sent back twice", "sent back 3 times" (lower case, as every line under a marker): under a stopped ticket's marker, counted since a person last started or carried it on. */
export function sentBackTimesWords(times: number): string {
  return `sent back ${timesWords(times)}`;
}

/**
 * 0.38.1: what High risk means for this ticket, said from the moment it is on the line until a person has
 * approved it: a person's approval is needed after review, before it can merge. Null for other risks.
 */
export function highRiskWords(row: Pick<LineRow, "risk" | "state">, t?: Pick<TicketNow, "ask" | "decision"> | null): string | null {
  if (row.risk !== "High") return null;
  if (row.state === "landed" || row.state === "closed") return null;
  if (t?.decision?.decision === "approved") return `High risk: ${personWords(t.decision.name)} approved it, as a High-risk ticket needs before it can merge.`;
  if (t?.ask === "approve") return "High risk: it waits for a person's approval now. Nothing merges it until a person approves it.";
  return "High risk: a person must approve it after review, before it can merge. MACH stops it there and lists it under Needs you.";
}

/**
 * 0.50.0: why a High-risk ticket is High, said after what High risk means for it (`highRiskWords`), from MACH's record
 * (`risk_reason`, `risk_by_person`, sim/people.ts): the rule's reason in its own words, and, when a person set the tier
 * or lowered it before a later raise, who and their words. The reason and the person's words are free text, never
 * checked for names: they are kept apart from MACH's own words here and shown only through UncheckedText, never in a
 * title. Null when nothing is recorded (every ticket from before 0.50.0) or the record is for another tier: the note
 * then reads exactly as before.
 */
export interface HighRiskWhy {
  /** The rule's reason in its own words (free text), said after "Why it is High:"; null when none applies. */
  readonly reason: string | null;
  /** The file whose rule decided (data), when one did. */
  readonly file: string | null;
  /** The person: MACH's sentence naming them (`lead`), then their own words (free text), when recorded. */
  readonly person: { readonly lead: string; readonly words: string | null } | null;
}

export function highRiskWhy(why: RiskWhy | null | undefined): HighRiskWhy | null {
  if (!why) return null;
  const p = why.person;
  let person: HighRiskWhy["person"] = null;
  if (p && !p.lapsed && p.to === "High" && why.setBy === "person") {
    person = { lead: `${PersonWords(p.by)} set it to High${p.from && p.from !== "High" ? ` from ${p.from}` : ""}${p.why ? ", saying:" : "."}`, words: p.why };
  } else if (p && p.lapsed && p.to && p.to !== "High") {
    person = { lead: `${PersonWords(p.by)} had lowered it to ${p.to}; it was raised to High after that, so their decision no longer holds.${p.why ? " They said:" : ""}`, words: p.why };
  }
  // A person who set the tier says why in their own words; the rule's reason is said when a rule set it.
  const ruled = why.tier === "High" && why.setBy !== null && why.setBy !== "person" && why.reason !== null;
  if (!ruled && !person) return null;
  return { reason: ruled ? why.reason : null, file: ruled ? why.file : null, person };
}

/**
 * Whether a row draws its send-back arc: only where both ends are drawn, the marker at the station the
 * work went back to and the sending station's node. A stopped ticket draws none: the words under its
 * marker say how often it was sent back, and its panel lists every round.
 */
export function drawsSentBack(row: Pick<LineRow, "state" | "sentBack" | "column" | "beforeMerge">): boolean {
  return row.sentBack !== null && row.state !== "stopped" && !row.beforeMerge && row.sentBack.to === row.column && row.sentBack.from !== row.column;
}

function visitMs(v: StationVisit, now: number): StationTime["ms"] {
  if (v.leftAt === null) return Math.max(0, now - v.enteredAt);
  if (v.durationMs !== null) return v.durationMs;
  return Math.max(0, v.leftAt - v.enteredAt);
}

/**
 * The build station's refusal of another round: no build, the ticket stopped where it was judged. Its exit is
 * "escalated", or, once a person carried it on, the carry-on itself (the observer's summary records it so).
 */
const REFUSAL_EXITS: ReadonlySet<string> = new Set(["escalated", "carried-on-by-person", "rounds-reset"]);
export const refusedRound = (v: StationVisit): boolean => v.station === "build" && v.outcomeWord !== null && REFUSAL_EXITS.has(v.outcomeWord);

/**
 * Where the time went: one entry per station, its latest visit (0.38.1). Work that went back to a station is
 * measured afresh there, so earlier visits are counted (`visits`) and not listed; the ticket's record keeps
 * every one. Interrupted visits are left out (their span is not time spent). A visit still open is measured
 * from `openSince` when given: the start of the work going on now (sim/now.ts), not of a visit left open.
 */
export function stationTimes(cell: CellState, now: number, openSince: number | null = null): StationTime[] {
  // The one answer to "is this live" (sim/now.ts quietAt): an open visit of a quiet ticket is measured to the last record.
  const quiet = quietAt(cell.ticketId);
  const end = quiet ?? now;
  const latest = new Map<string, StationTime>();
  for (const v of cell.visits) {
    const column = columnOf(v.station);
    // Interrupted visits, and the build station's refusal of another round (no work: it stopped where it was judged), are left out.
    if (column === null || v.interrupted || refusedRound(v)) continue;
    const person = v.station === "human-approval";
    const key = person ? "person" : String(column);
    const before = latest.get(key)?.visits ?? 0;
    const basis: StationTime["basis"] = v.leftAt === null ? (quiet !== null ? "last-record" : "so-far") : v.unclosed ? "at-most" : "measured";
    const ms = v.leftAt === null && openSince !== null && openSince > v.enteredAt ? Math.max(0, end - openSince) : visitMs(v, end);
    // A station visited again takes its place in the order anew: the list reads in the order the latest visits happened.
    latest.delete(key);
    latest.set(key, { column, ms, basis, rework: before > 0, visits: before + 1, round: v.round, ...(person ? { person, who: approvalWaitWho(cell, v) } : {}) });
  }
  return [...latest.values()];
}

/** A wait at the approval gate in words: the station's name, and who answered it when someone did ("Person's approval, Sam Rivera"). */
export function approvalWaitWho(cell: CellState, v: StationVisit): string {
  const r = [...cell.reviews].reverse().find((x) => x.round === v.round && (x.humanApproval || x.humanSentBack));
  const answer = v.leftAt === null ? null : r?.humanApproval ? { d: "approved" as const, by: r.humanApproval.by } : r?.humanSentBack ? { d: "sent-back" as const, by: r.humanSentBack.by } : null;
  if (!answer) return STATION_NAMES["human-approval"];
  return `${STATION_NAMES["human-approval"]}, ${personWords(approverName(cell.ticketId, v.round, answer.d, answer.by))}`;
}

/**
 * The judging rounds started since a person last started or carried the work on (all of them when none
 * did): the highest round, as a person reads it, a verification or review began.
 */
export function roundsUsed(cell: CellState): number {
  let n = 0;
  for (const v of cell.verifications) n = Math.max(n, roundShown(cell, v.round) ?? 0);
  for (const r of cell.reviews) n = Math.max(n, roundShown(cell, r.round) ?? 0);
  return n;
}

/** The recorded spend of an execution, or null (never 0 for "not recorded"). */
function executionCost(x: ExecutionState): { usd: number; partial: boolean } | null {
  if (x.usage && x.usage.costUsd !== null) return { usd: x.usage.costUsd, partial: costCompletenessOf(x).complete === false };
  if (x.outcome && isKnown(x.meta, "costUsd")) return { usd: x.outcome.costUsd, partial: false };
  return null;
}

/** The ticket's recorded spend across its executions. */
export function ticketCost(scene: Scene, ticketId: string): LineRow["cost"] {
  let usd = 0;
  let recorded = 0;
  let total = 0;
  let partial = false;
  for (const x of Object.values(scene.executions)) {
    if (x.ticketId !== ticketId) continue;
    total += 1;
    const c = executionCost(x);
    if (!c) continue;
    recorded += 1;
    usd += c.usd;
    partial ||= c.partial;
  }
  if (!recorded) return null;
  return { usd, partial: partial || recorded < total };
}

/**
 * The visits sent back to Build (a revision) since a person last started or carried the work on, and the
 * judging station that sent the last one: the same rule as the round a person reads (sim/rounds.ts), so
 * "back to Build twice" and "round 3" count the same rounds. The first build after a carry-on takes the
 * stopped work up again and is not another send-back.
 */
function sentBackOf(cell: CellState): LineRow["sentBack"] {
  let builds = 0;
  let from: number | null = null;
  let last: number | null = null;
  const since = carryOns(cell).at(-1)?.at ?? Number.NEGATIVE_INFINITY;
  for (const v of cell.visits) {
    const c = columnOf(v.station);
    if (c === null || v.enteredAt < since) continue;
    // The build station's refusal of another round is no build: the ticket stopped where it was judged.
    if (refusedRound(v)) continue;
    if (c === BUILD) {
      builds += 1;
      if (builds > 1 && last !== null && last > BUILD) from = last;
    }
    last = c;
  }
  return builds > 1 && from !== null ? { from, to: BUILD, times: builds - 1 } : null;
}

/** The last judging outcome before the open build visit (a revision), in words. */
/** A recorded round in words, as a person reads it now: counted from the last time a person carried the work on ("1"). */
export function roundName(cell: CellState, round: number): string {
  return String(roundShown(cell, round) ?? round);
}

function revisionWhy(cell: CellState): string | null {
  const reviews = cell.reviews.filter((r) => r.outcome !== null);
  const verifications = cell.verifications.filter((v) => v.status !== "running");
  const lastReview = reviews.at(-1) ?? null;
  const lastVerify = verifications.at(-1) ?? null;
  const reviewAt = lastReview?.decidedAt ?? -1;
  const verifyAt = lastVerify?.decidedAt ?? -1;
  // The last judging was before a person carried it on: this run's words, never a round of the run before.
  const lastJudged = reviewAt >= verifyAt ? lastReview : lastVerify;
  if (lastJudged && roundShown(cell, lastJudged.round) === null) {
    const carry = carryOns(cell).at(-1);
    return carry?.by === "person-decision"
      ? `A person carried it on with a fix. The builder is working on it, in round ${roundNow(cell)}.`
      : `A person started work on it again. The builder is fixing what the last round found, in round ${roundNow(cell)}.`;
  }
  if (lastReview?.humanSentBack && reviewAt >= verifyAt) return `${PersonWords(approverName(cell.ticketId, lastReview.round, "sent-back", lastReview.humanSentBack.by))} sent it back in round ${roundName(cell, lastReview.round)}. The builder is working on their reason.`;
  if (lastReview && lastReview.outcome === "NOTES_TO_FIX" && reviewAt >= verifyAt) {
    return `Review approved round ${roundName(cell, lastReview.round)}. Fixing the review's notes, once; no round is used.`;
  }
  if (lastReview && lastReview.outcome === "REJECTED" && reviewAt >= verifyAt) {
    const blockers = lastReview.findings.filter((f) => f.severity === "blocker" && !f.outvoted && !f.advisory).length;
    return `Review rejected round ${roundName(cell, lastReview.round)}${blockers ? ` with ${blockers} blocking finding${blockers === 1 ? "" : "s"}` : ""}. The builder is fixing what it found.`;
  }
  if (lastVerify && lastVerify.status !== "PASS") return `Verification failed in round ${roundName(cell, lastVerify.round)}. The builder is fixing what it found.`;
  return null;
}


function passedColumns(cell: CellState, before: number): number[] {
  const done = new Set<number>();
  for (const v of cell.visits) {
    const c = columnOf(v.station);
    if (c !== null && c < before && v.leftAt !== null) done.add(c);
  }
  return [...done].sort((a, b) => a - b);
}

/** What the marker says beside the state while work is open, from what the station recorded. */
function workingDetail(cell: CellState, column: number): string | null {
  if (column === BUILD) {
    // The task being worked on: the first one not done, numbered in plan order. Its total only when the plan recorded one.
    const at = cell.tasks.findIndex((t) => t.doneAt === null);
    if (at < 0) return null;
    const total = cell.plan?.tasks ?? null;
    return total ? `task ${at + 1} of ${total}` : `task ${at + 1}`;
  }
  if (column === VERIFY) {
    const v = cell.verifications.at(-1);
    if (!v || !v.checks.length) return null;
    return `${v.checks.filter((c) => c.result !== "pending").length} of ${v.checks.length} checks`;
  }
  if (column === REVIEW) {
    const r = cell.reviews.at(-1);
    if (!r || !r.seats.length) return null;
    return `${r.seats.filter((s) => s.vote !== null).length} of ${r.seats.length} votes`;
  }
  return null;
}

const command = (verb: "decide" | "explain", ticketId: string) => `/mach ${verb} ${ticketId}`;

/** A row's epic and issue, from its slice: what is recorded, else null. */
function epicOf(slice: SliceState | undefined): Pick<LineRow, "epicId" | "epicTitle" | "issue"> {
  return { epicId: slice?.epicId ?? null, epicTitle: slice?.epicTitle?.trim() ? slice.epicTitle : null, issue: slice?.issue ?? null };
}

/**
 * The review round a review visit sat: the k-th review visit of a judging round sat the k-th entry for
 * it, so a repeat (round-N.k, M13) is its own visit with its own findings and decision.
 */
export function reviewOfVisit(cell: Pick<CellState, "visits" | "reviews">, v: StationVisit): CellState["reviews"][number] | null {
  const nth = cell.visits.filter((x) => x.station === "review" && x.round === v.round && x.enteredAt < v.enteredAt).length;
  return cell.reviews.filter((r) => r.round === v.round)[nth] ?? cell.reviews.find((r) => r.round === v.round) ?? null;
}

/**
 * "round 1", or "round 1, repeat 1 (no judging round used)" for a repeat review round. A round reads
 * as it did when it ran: counted from the last time a person carried the work on before it.
 */
export function visitRoundWords(cell: (Pick<CellState, "visits" | "reviews"> & Partial<Pick<CellState, "round" | "stage" | "carriedOn" | "roundBase" | "roundMax">>) | null, v: StationVisit): string {
  const repeat = cell && v.station === "review" ? (reviewOfVisit(cell, v)?.repeat ?? 0) : 0;
  const n = cell?.carriedOn?.length ? roundAt({ round: cell.round ?? v.round, stage: cell.stage ?? "building", carriedOn: cell.carriedOn }, v.round, v.enteredAt) : v.round;
  // 0.54.0: the review of the notes' fix repeats the round that approved with notes.
  const afterNotes = repeat > 0 && cell?.reviews.some((r) => r.round === v.round && (r.repeat ?? 0) === repeat - 1 && r.outcome === "NOTES_TO_FIX");
  if (afterNotes) return `round ${n}, after fixing the review's notes (no judging round used)`;
  return repeat > 0 ? `round ${n}, repeat ${repeat} (no judging round used)` : `round ${n}`;
}

/** The verb a "Needs you" item starts with: what the person must do (style guide 8.8). */
export function needVerb(row: Pick<LineRow, "state" | "beforeMerge" | "stop">): string {
  if (row.state === "stopped") return "Unblock";
  if (row.beforeMerge) return "Approve or send back";
  switch (row.stop) {
    case "main-conflict":
      return "Decide on the conflict with main for";
    case "policy-owner":
      return "Ask the policy's owner about";
    case "waiting-mocks":
      return "Commit the design mocks for";
    default:
      return "Decide on";
  }
}

/**
 * Kept for callers written before MACH's own list was read in `ticketNow` (sim/now.ts, `setMachAnswers`):
 * the row already says what MACH's list says.
 */
export function rowWithNeed(row: LineRow, _need?: { readonly state?: string } | null): LineRow {
  return row;
}

/** The verb a person performs on an item in "Needs you", from MACH's own options when its list is read. */
export function needVerbOf(row: Pick<LineRow, "state" | "beforeMerge" | "stop"> | null, need: { readonly state?: string; readonly options?: readonly { readonly key: string }[] } | null | undefined): string {
  const keys = new Set((need?.options ?? []).map((o) => o.key));
  // MACH's list says what is on offer, and the title says it: never "Approve" when approving is not offered now.
  if (need && keys.size > 0) {
    if (keys.has("approve")) return "Approve or send back";
    if (keys.has("merge")) return "Merge";
    if (keys.has("send-back")) return "Send back";
    // MACH's own state, so a ticket seeded from the observer's summary reads as one whose records are loaded.
    if (need.state === "policy-owner") return "Ask the policy's owner about";
    if (need.state === "main-conflict") return "Decide on the conflict with main for";
  }
  return row ? needVerb(row) : "Decide on";
}

/** The accept command for a policy concern, as the run skill routes it (M14 part A). The POL id and the owner's words are the person's to fill in. */
export const policyAcceptCommand = (ticketId: string): string => `/mach policy accept ${ticketId} <POL-id> "<the owner's words>"`;

/** What M13, M14 and M18 put on a row besides its state: the Jira key, the change record, the rechecks, a small change. */
function m15Facts(cell: CellState, slice: SliceState | undefined): Pick<LineRow, "jira" | "changeRecord" | "rechecks" | "smallChange"> {
  return { jira: cell.jira ?? slice?.jira ?? null, changeRecord: cell.changeRecord?.path ?? null, rechecks: recheckCount(cell), ...(cell.smallChange ? { smallChange: cell.smallChange } : {}) };
}

/** M18: the words for a small change beside a ticket's facts. */
export const smallChangeWords = (f: SmallChangeFact): string => (f.widened ? "began as a small change and became a full slice" : "a small change");

/**
 * One cell as a row of the Line: where it is and what is happening to it is `ticketNow`'s (sim/now.ts),
 * the one reading every view says; the Line adds its column, the marker's words and the commands.
 */
export function rowOfCell(scene: Scene, cell: CellState, now: number): LineRow {
  const slice = scene.slices[cell.sliceId];
  const title = cell.title.trim() && cell.title !== cell.ticketId ? cell.title : null;
  const t = ticketNow(scene, cell);
  const column = t.station === "human-approval" ? REVIEW : (columnOf(t.station) ?? (t.state === "stopped" ? BUILD : PLAN));
  const risk = cell.meta.unknown.includes("risk") ? null : cell.risk;
  const riskNote = highRiskWords({ risk, state: t.state }, t);
  const base = {
    ticketId: cell.ticketId,
    sliceId: cell.sliceId || null,
    title,
    ...epicOf(slice),
    risk,
    riskNote,
    riskWhy: riskNote === null ? null : highRiskWhy(riskWhyOf(cell.ticketId)),
    times: stationTimes(cell, now, t.state === "working" ? t.since : null),
    roundsUsed: roundsUsed(cell),
    round: t.round,
    roundLimit: roundLimit(cell),
    cost: ticketCost(scene, cell.ticketId),
    openedAt: cell.openedAt,
    sentBack: sentBackOf(cell),
    personWords: null as string | null,
    ...m15Facts(cell, slice),
    state: t.state,
    column,
    beforeMerge: false,
    passed: passedColumns(cell, column),
    detail: null as string | null,
    since: t.since,
    held: null as HeldReason | null,
    word: t.word,
  };
  const attention = t.attention;

  if (t.state === "landed") {
    return {
      ...base,
      why: t.finished ? "Finished: merged and cleaned up." : `Merged, waiting for ${CLEAN_UP}: it is finished once ${CLEAN_UP} closes it.`,
      needs: t.finished ? "Nothing." : `Nothing from you: ${CLEAN_UP} closes it.`,
      command: command("explain", cell.ticketId),
      finished: t.finished,
    };
  }
  if (t.state === "closed") {
    const abandoned = cell.runRecord?.outcome === "abandoned";
    return {
      ...base,
      why: abandoned ? "Finished: abandoned, and cleaned up. Nothing of it was merged." : "Finished: cleaned up with no merge recorded.",
      needs: "Nothing.",
      command: command("explain", cell.ticketId),
      finished: true,
    };
  }
  if (t.state === "parked" && t.parking) {
    return {
      ...base,
      parking: t.parking,
      detail: parkedDetail(t.parking),
      why: parkedWhy(t.parking, t.word !== "Parked"),
      needs: "Nothing, until you want it back. Unpark it, or name it in Claude Code, and it carries on from where it stopped.",
      command: `/mach ${cell.ticketId}`,
      alsoCommand: command("decide", cell.ticketId),
    };
  }
  if (t.state === "stopped") {
    const lastReview = cell.reviews.at(-1);
    const why = t.parked
      ? `${parkedWords(t.parked.notProgressing)}.`
      : lastReview?.outcome === "ESCALATE"
        ? `Review rejected it in round ${roundShown(cell, lastReview.round) ?? lastReview.round}. The line has stopped work on it until a person carries it on.`
        : `It used its judging rounds without passing. The line has stopped work on it until a person carries it on.`;
    return {
      ...base,
      why,
      needs: "Read what failed, then carry it on with a fix: the builder takes it up again at the build step. /mach decide in Claude Code lists what can be done.",
      command: command("decide", cell.ticketId),
    };
  }
  if (t.stop?.kind === "main-conflict") {
    return {
      ...base,
      stop: t.stop.kind,
      personWords: t.stop.basis === "supervisor" ? ownWords(attention?.reason) : null,
      detail: "conflict with main",
      why: "Bringing its branch up to date with the main branch conflicts, and the builder could not resolve it without changing what the spec asks. Nothing was changed.",
      needs: "Let the builder try again, or plan it again. /mach decide in Claude Code lists what can be done.",
      command: command("decide", cell.ticketId),
      alsoCommand: command("explain", cell.ticketId),
    };
  }
  if (t.stop?.kind === "policy-owner") {
    return {
      ...base,
      stop: t.stop.kind,
      personWords: t.stop.basis === "supervisor" ? ownWords(attention?.reason) : null,
      passed: [],
      detail: "policy owner",
      why: "The spec is held only by a policy concern: a statement of a policy pack it cannot meet. Only the policy's owner settles it.",
      needs: "The policy's owner accepts the concern in their own words, or the spec changes so the policy is met.",
      command: policyAcceptCommand(cell.ticketId),
      alsoCommand: command("explain", cell.ticketId),
    };
  }
  if (t.stop?.kind === "merge-recheck") {
    const held: HeldReason = { kind: "recheck", words: "Work that landed on the main branch after approval touches the same ground, so the approval did not carry over. It is verified and reviewed again on the merged result; this uses no judging round." };
    return {
      ...base,
      stop: t.stop.kind,
      sentBack: { from: MERGE, to: VERIFY, times: t.stop.times },
      detail: "verify again",
      held,
      why: held.words,
      needs: "Nothing. It moves on by itself.",
      command: command("explain", cell.ticketId),
    };
  }
  if (t.state === "person") {
    if (t.ask === "approve") {
      const r = cell.reviews.at(-1);
      const votes = r && r.approvals !== null ? `${r.approvals} of ${r.seats.filter((s) => !s.advisory).length} reviewers approved` : "The review panel approved it";
      // A person's earlier answer, named: "Sam Rivera sent it back in round 1."
      const earlier = t.decision?.decision === "sent-back" ? `${PersonWords(t.decision.name)} sent it back in round ${roundName(cell, t.decision.round)}. ` : "";
      return {
        ...base,
        beforeMerge: true,
        passed: passedColumns(cell, REVIEW + 1),
        why: `${earlier}${votes}${r ? ` in round ${roundName(cell, r.round)}` : ""}. Its risk needs a person's approval before it merges.`,
        needs: "Approve it, or send it back with your reason.",
        command: command("decide", cell.ticketId),
      };
    }
    if (t.ask === "answer") {
      return {
        ...base,
        passed: [],
        detail: "open questions",
        why: "The spec still has open questions only the product owner can answer.",
        needs: "Answer the open questions; the interview goes on with you.",
        command: `/mach ${cell.ticketId}`,
      };
    }
    if (t.ask === "merge") {
      const by = t.decision?.decision === "approved" ? `${PersonWords(t.decision.name)} approved it` : "It is approved";
      return {
        ...base,
        why: `${by}. The project's settings leave merging it to a person.`,
        needs: "Merge it, or park it.",
        command: command("decide", cell.ticketId),
      };
    }
    return {
      ...base,
      personWords: attention?.reason ?? null,
      why: attention ? "The line recorded that a person is needed before it can go on." : "Its last step finished, and MACH waits for a person before the next.",
      needs: "A question or a decision waits for you. The ticket's panel shows it, with what you can do.",
      command: command("decide", cell.ticketId),
    };
  }
  if (t.state === "working") {
    const revision = column === BUILD && cell.visits.filter((v) => v.station === "build").length > 1 ? revisionWhy(cell) : null;
    const st = LINE_STATIONS[column] as LineStation;
    // Nothing recorded for a while: said, with how long; it may still be at work (a Factory runs, a person holds it, or the page cannot tell).
    const quiet = t.quietSince !== undefined ? `Nothing recorded for ${durationWords(Math.max(0, now - t.quietSince))}.` : null;
    const why = revision ?? (t.open ? `${st.worker} at work. ${st.does}` : `A Factory run is at work on it; the ${st.name.toLowerCase()} step is next.`);
    return {
      ...base,
      detail: t.open ? workingDetail(cell, column) : null,
      activity: t.word,
      ...(t.quietSince !== undefined ? { quietSince: t.quietSince, live: t.live === true } : {}),
      ...(t.idleSince !== undefined ? { idleSince: t.idleSince } : {}),
      why: quiet ? `${why} ${quiet}` : why,
      needs: "Nothing. It moves on by itself.",
      command: command("explain", cell.ticketId),
    };
  }

  // Held: nothing is at work on it and no person is needed.
  const next = (LINE_STATIONS[column] as LineStation).name;
  const step = column === BUILD ? "the build step" : `the ${next.toLowerCase()} step`;
  const carried = t.carried;
  if (t.held === "last-record") {
    // Only what the records and the status say: what the station was doing at the last record, and that no Factory runs now.
    const ago = t.since !== null ? ageWords(now - t.since) : null;
    const words = `${t.word}${ago ? `, ${ago}` : ""}. No Factory supervisor is running now.`;
    return {
      ...base,
      detail: ago,
      held: { kind: "next", words },
      why: words,
      needs: `Nothing from you. A Factory running here takes it up again; if none is running, /mach pull in Claude Code carries it on from ${step}.`,
      command: command("explain", cell.ticketId),
    };
  }
  const held: HeldReason =
    t.held === "capacity"
      ? { kind: "capacity", words: `Waiting for a free place to work${t.capacity?.limit != null ? ` (at most ${t.capacity.limit} at once)` : ""}.` }
      : t.held === "dependency"
        ? { kind: "dependency", words: dependencyWords(scene, t.blocking) }
        : t.held === "carried" && carried
          ? { kind: "carried", words: `${carried.outcome === "rounds-reset" || carried.by === "person-start" ? "A person started work on it again, which gave it a fresh set of rounds" : "A person carried it on with a fix, which gave it one more round"}. It waits for the line to take it up at ${step}.` }
          : t.held === "sent-back"
            ? { kind: "next", words: `${sentBackByWords(t, cell)} It waits for the builder to take it up again.` }
            : t.held === "merge-next"
              ? { kind: "next", words: `${t.decision?.decision === "approved" ? `${PersonWords(t.decision.name)} approved it` : "It is approved"}; it is not merged yet.${t.merges === "line" ? " MACH merges it next." : ""}` }
              : { kind: "next", words: `Next: ${next}. Its last step finished; the next has not started yet.` };
  return {
    ...base,
    // The marker says the word (`word`); the line under it adds what the word does not.
    detail:
      t.held === "sent-back"
        ? sentBackDetail(t)
        : held.kind === "capacity"
          ? t.capacity?.limit != null
            ? `at most ${t.capacity.limit} at once`
            : null
          : held.kind === "dependency"
            ? t.blocking.length
              ? dependencyDetail(scene, t.blocking)
              : null
            : t.held === "merge-next" || t.held === "carried"
              ? `next: ${next.toLowerCase()}`
              : null,
    held,
    why: held.words,
    needs: carried
      ? `Nothing from you. A Factory running here takes it up; if none is running, /mach pull in Claude Code carries it on from ${step}.`
      : "Nothing. It moves on when the line takes it up.",
    command: command("explain", cell.ticketId),
  };
}

// ---------------------------------------------------------------- a parked ticket (0.37.0)

/** A ticket as a person names it: "#17" for a number (an issue's ticket), else its ID as it is ("LOCAL-014"). */
export const ticketRef = (ticket: string): string => (/^[0-9]+$/.test(ticket) ? `#${ticket}` : ticket);

/** Under a parked ticket's marker: who parked it. The marker itself says "Parked". */
export function parkedDetail(p: ParkingNow): string {
  return `by ${personWords(p.by)}`;
}

/**
 * Why a parked ticket is where it is, in our words; the person's own words are shown apart, as a quotation.
 * `finishing`: a step was at work when it was parked, and MACH lets it finish.
 */
export function parkedWhy(p: ParkingNow, finishing = false): string {
  const at = p.stage ? ` while it was ${STAGE_PHRASES[p.stage] ?? p.stage.replace(/-/g, " ")}` : "";
  const step = finishing ? " The step at work when it was parked finishes; nothing is started after it." : "";
  return `${PersonWords(p.by)} parked it${at}. Nothing starts it again and it takes no place to run; its branch, its work and its rounds are kept as they are.${step}`;
}

const STAGE_PHRASES: Readonly<Record<string, string>> = {
  interview: "being groomed",
  "spec-open": "waiting for answers to its spec",
  "spec-ready": "ready to plan",
  planned: "planned",
  building: "building",
  built: "built",
  verified: "verified",
  "awaiting-human": "waiting for a person's approval",
  approved: "approved",
  "pr-open": "waiting on its pull request",
  blocked: "stopped for a person",
};

/** The ticket a slice belongs to, when a person parked it; null otherwise. */
function parkedTicketOf(scene: Scene, sliceId: string): string | null {
  const ticket = scene.slices[sliceId]?.ticketId;
  const cell = ticket ? scene.cells[ticket] : undefined;
  return cell && ticketNow(scene, cell).state === "parked" ? cell.ticketId : null;
}

/**
 * Why a slice waits on others: "Waits for SLICE-021 to be merged first.", or, when a person parked the ticket of
 * one, "Waits for #17, parked: a person parked it, so it is not built until a person takes it up again."
 */
export function dependencyWords(scene: Scene, blocking: readonly string[]): string {
  const parked = blocking.map((d) => parkedTicketOf(scene, d)).filter((t): t is string => t !== null);
  const rest = blocking.filter((d) => parkedTicketOf(scene, d) === null);
  const one = parked.length === 1;
  const parts: string[] = [];
  if (parked.length) {
    parts.push(`Waits for ${parked.map((t) => `${ticketRef(t)}, parked`).join("; ")}: a person parked ${one ? "it" : "them"}, so ${one ? "it is" : "they are"} not built until a person takes ${one ? "it" : "them"} up again.`);
  }
  if (rest.length) parts.push(`${parked.length ? "It also waits" : "Waits"} for ${rest.join(", ")} to be merged first.`);
  return parts.join(" ");
}

/** Under a waiting slice's marker: "on SLICE-021", or "waits for #17, parked". */
export function dependencyDetail(scene: Scene, blocking: readonly string[]): string {
  const parked = blocking.map((d) => parkedTicketOf(scene, d)).filter((t): t is string => t !== null);
  if (parked.length) return `waits for ${parked.map((t) => `${ticketRef(t)}, parked`).join("; ")}`;
  return `on ${blocking.join(", ")}`;
}

/**
 * The supervisor's recorded words, unless they only name the wait the row's sentence already says
 * ("waiting for the owner of a policy to decide" under "Only the policy's owner settles it"): one fact, said once.
 */
function ownWords(reason: string | null | undefined): string | null {
  if (!reason) return null;
  return /^waiting for\b/i.test(reason.trim()) ? null : reason;
}

const CLEAN_UP = STATION_NAMES.cleanup.toLowerCase();

/** Under a sent-back marker, who sent it (the marker itself says "Sent back to Build"). */
function sentBackDetail(t: TicketNow): string {
  // The person by the name MACH recorded (sim/people.ts personWords), never "a person" beside a recorded name.
  return t.sentBackBy === "person" ? `by ${personWords(t.decision?.decision === "sent-back" ? t.decision.name : null)}` : t.sentBackBy === "verify" ? "by verification" : t.sentBackBy === "review" ? "by review" : t.sentBackBy === "merge" ? "by the merge check" : "to be built again";
}

/** Who sent the work back to the build station, in one sentence. */
function sentBackByWords(t: TicketNow, cell: CellState): string {
  if (t.sentBackBy === "person" && t.decision?.decision === "sent-back") return `${PersonWords(t.decision.name)} sent it back to the build station in round ${roundName(cell, t.decision.round)}.`;
  if (t.sentBackBy === "verify") return "Verification failed, so it goes back to the build station.";
  if (t.sentBackBy === "review") return "Review rejected it, so it goes back to the build station.";
  return "It was sent back to the build station.";
}

/** A slice with a ticket and no cell yet (approved, not dispatched): held before Plan, with its recorded reason. */
export function rowOfSlice(scene: Scene, slice: SliceState): LineRow {
  const hold = holdOf(scene.supervisor.holds, slice);
  const blocking = slice.dependsOn.filter((d) => scene.dependencies[`${slice.id}->${d}`]?.state === "blocking");
  const held: HeldReason = blocking.length
    ? { kind: "dependency", words: dependencyWords(scene, blocking) }
    : hold
      ? { kind: "supervisor", words: "The supervisor holds it. Its recorded words:", freeText: hold.why }
      : { kind: "next", words: "Approved and taken in; its cell is not open yet." };
  return {
    ticketId: slice.ticketId,
    sliceId: slice.id,
    title: slice.title.trim() && slice.title !== slice.id ? slice.title : null,
    ...epicOf(slice),
    risk: slice.meta.unknown.includes("risk") ? null : slice.risk,
    state: "held",
    column: PLAN,
    beforeMerge: false,
    passed: [],
    // The one word a held ticket says (sim/now.ts), so the same wait reads the same with or without its cell.
    word: held.kind === "dependency" ? "Waiting on another slice" : held.kind === "supervisor" ? "Held by the supervisor" : "Not started",
    detail: held.kind === "dependency" ? (blocking.length ? dependencyDetail(scene, blocking) : null) : null,
    since: hold?.since ?? slice.since,
    sentBack: null,
    held,
    why: held.words,
    personWords: null,
    needs: "Nothing. It starts when the supervisor or an engineer dispatches it.",
    command: command("explain", slice.ticketId),
    times: [],
    roundsUsed: 0,
    cost: null,
    openedAt: slice.since,
  };
}

/**
 * M15: a slice issue intake holds until its approved design mocks are committed (M14 part C). It has no
 * cell and no ticket yet; its row is named by its slice, before Plan, and waits for a person.
 */
export function rowOfMockWait(wait: MockWait): LineRow {
  return {
    ticketId: wait.sliceId,
    sliceId: wait.sliceId,
    title: null,
    epicId: null,
    epicTitle: null,
    issue: wait.issue,
    risk: null,
    state: "person",
    column: PLAN,
    beforeMerge: false,
    passed: [],
    detail: "waits for mocks",
    since: wait.since,
    sentBack: null,
    held: null,
    // Said once, in a plain sentence: intake's own words name the same folder and the missing files, so they are not repeated.
    why: "Intake holds this slice until its approved design mocks are on the main branch.",
    personWords: null,
    needs: `Commit the approved design mocks that Product Studio wrote for ${wait.sliceId}. They belong in the folder product/ready/${wait.sliceId}/mocks on the main branch. The next intake then takes the slice in.`,
    command: "/mach product status",
    alsoCommand: "/mach pull --dry-run",
    stop: "waiting-mocks",
    times: [],
    roundsUsed: 0,
    cost: null,
    openedAt: wait.since,
  };
}

export interface LineModel {
  /** Rows in the order they entered the line; finished ones (landed or abandoned, and cleaned up) after the rest, the newest few only. */
  readonly rows: readonly LineRow[];
  /** Finished tickets not shown as rows (only the newest LANDED_SHOWN are). */
  readonly landedHidden: number;
  /** Tickets waiting for a person or stopped, longest waiting first. */
  readonly needs: readonly LineRow[];
}

/** How many finished tickets keep a row. */
export const LANDED_SHOWN = 5;

export function lineModel(scene: Scene, now: number): LineModel {
  const rows: LineRow[] = [];
  const withCell = new Set<string>();
  for (const cell of Object.values(scene.cells)) {
    withCell.add(cell.ticketId);
    rows.push(rowOfCell(scene, cell, now));
  }
  for (const slice of Object.values(scene.slices)) {
    if (!slice.ticketId || withCell.has(slice.ticketId) || slice.scheduler === "integrated" || slice.scheduler === "dispatched") continue;
    rows.push(rowOfSlice(scene, slice));
  }
  for (const wait of mockWaitsOf(scene)) rows.push(rowOfMockWait(wait));
  const byOpen = (a: LineRow, b: LineRow) => a.openedAt - b.openedAt || (a.ticketId < b.ticketId ? -1 : a.ticketId > b.ticketId ? 1 : 0);
  // Finished tickets (cleanup has closed them) after the rest, the newest few; a merged ticket not yet
  // cleaned up is still in the line.
  const done = (r: LineRow) => r.finished === true;
  const active = rows.filter((r) => !done(r)).sort(byOpen);
  const landed = rows.filter(done).sort((a, b) => (b.since ?? 0) - (a.since ?? 0));
  // A parked ticket never waits in "Needs you" (0.37.0): only "person" and "stopped" do.
  const needs = active.filter((r) => r.state === "person" || r.state === "stopped").sort((a, b) => (a.since ?? Infinity) - (b.since ?? Infinity));
  return { rows: [...active, ...landed.slice(0, LANDED_SHOWN).sort(byOpen)], landedHidden: Math.max(0, landed.length - LANDED_SHOWN), needs };
}

// ---------------------------------------------------------------- one station

export interface StationStat {
  readonly column: number;
  /** Tickets at work here now. */
  readonly atWork: number;
  /** The median length of each ticket's latest finished, measured visit here, and how many tickets that is. */
  readonly typicalMs: number | null;
  readonly sample: number;
  /** Judging stations: visits whose outcome sent the work back, of those decided. Null for the others. */
  readonly sentBack: { readonly back: number; readonly of: number } | null;
  /** The models recorded for agents that worked here (their recorded names), most seen first. */
  readonly models: readonly string[];
}

const JUDGING = new Set([VERIFY, REVIEW, MERGE]);

function median(xs: number[]): number | null {
  if (!xs.length) return null;
  const s = [...xs].sort((a, b) => a - b);
  const mid = s.length >> 1;
  return s.length % 2 ? (s[mid] as number) : ((s[mid - 1] as number) + (s[mid] as number)) / 2;
}

export function stationStats(scene: Scene, rows: readonly LineRow[]): StationStat[] {
  return LINE_STATIONS.map((_, column) => {
    const lengths: number[] = [];
    let back = 0;
    let of = 0;
    const models = new Map<string, number>();
    for (const cell of Object.values(scene.cells)) {
      // 0.38.1: one length per ticket, its latest finished visit here: work sent back is measured afresh, and earlier visits do not count.
      let latest: number | null = null;
      for (const v of cell.visits) {
        if (columnOf(v.station) !== column || v.station === "human-approval") continue;
        if (v.leftAt !== null && !v.unclosed && !v.interrupted && !refusedRound(v)) latest = v.durationMs ?? v.leftAt - v.enteredAt;
        if (JUDGING.has(column) && v.leftAt !== null && v.outcome !== null && !v.unclosed) {
          of += 1;
          // M15: the merge-time recheck sends work back too (to Verify), though it is no rejection.
          if (v.outcome === "failed" || v.outcome === "rejected" || v.outcomeWord === "landed-overlap") back += 1;
        }
      }
      if (latest !== null) lengths.push(latest);
      for (const a of Object.values(cell.agents)) {
        if (columnOf(a.station) !== column) continue;
        // The model as recorded; the simulation's agents carry its own (simulated) model.
        const name = a.modelName ?? (a.meta.authority === "simulated" ? MODELS[a.model].name : null);
        if (name) models.set(name, (models.get(name) ?? 0) + 1);
      }
    }
    return {
      column,
      atWork: rows.filter((r) => r.column === column && r.state === "working").length,
      typicalMs: median(lengths),
      sample: lengths.length,
      sentBack: JUDGING.has(column) ? { back, of } : null,
      models: [...models.entries()].sort((a, b) => b[1] - a[1]).map(([m]) => m),
    };
  });
}

// ---------------------------------------------------------------- what just happened

/**
 * The newest significant moments at or before `now`, newest first. The simulation's index holds every
 * moment of its whole scenario, so a moment later than the clock is filtered out here (live, the log
 * holds only what has arrived and the clock never trails it, but the same rule holds). Nothing is
 * invented or moved: recorded moments are only filtered and ordered by their own time.
 */
export function feedOf(moments: readonly Moment[], now: number, limit = 12, newest: Moment | null = null): readonly Moment[] {
  const significant = moments.filter((m) => m.t <= now);
  // The newest record the page holds leads the feed, whatever its significance: the feed, the
  // inspector's "Latest" and the top bar's "last record" then name one moment.
  const past = newest && !significant.some((m) => m.id === newest.id) ? [...significant, newest] : significant;
  // Ascending by t by contract; ordering by t (stable) keeps the feed right if a list ever is not.
  return past
    .map((m, i) => ({ m, i }))
    .sort((a, b) => a.m.t - b.m.t || a.i - b.i)
    .slice(-limit)
    .reverse()
    .map(({ m }) => m);
}

/** "1 in 6 sent back", "none sent back", or null when nothing was decided here. */
export function sentBackWords(s: StationStat["sentBack"]): string | null {
  if (!s || s.of === 0) return null;
  if (s.back === 0) return `none of ${s.of} sent back`;
  return `${s.back} of ${s.of} sent back`;
}
