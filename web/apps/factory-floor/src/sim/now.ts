/**
 * Where a ticket is now and what is happening to it: one reading, for every view.
 *
 * The Line's row, the drawing's labels, the ticket pane's status and Stages list, the "Needs you" card
 * and the stopped panel all ask `ticketNow` and say what it says. Before it, each view read the cell its
 * own way and they disagreed (a ticket stopped at Verify on the Line was stopped at Build in the pane; a
 * ticket verifying read "Built"). Every answer comes from a recorded fact; what no record says is left
 * out, never guessed.
 *
 * The answer: the station or gate it is at (`station`: at work there, waiting there, stopped there, or
 * next there when it is between stations), its state, what a person must do when one must (`ask`), since
 * when, its round as a person reads it, and the last person's answer at the approval gate (`decision`,
 * named by the name MACH recorded, sim/people.ts).
 *
 * MACH's own list of what waits for a person (`/api/v1/needs`, read by the page where it can reach
 * MACH) is kept beside it (`setMachAnswers`): where the records alone say "approved, not merged yet",
 * MACH's answer says who merges; where they say a ticket is held, MACH may list it as waiting for a
 * person. The records lead; MACH's answer adds what the records do not carry.
 */
import type { AttentionEntry, CarriedOnState, CellState, ExecutionState, ReviewRoundState, Scene, StationVisit } from "./model";
import { gateId } from "./model";
import type { StationId } from "./vocabulary";
import { STATION_NAMES, stationActivityWords, stationNameWords } from "./human";
import { approverName, parkedRecordOf, peopleVersion } from "./people";
import { carryOns, roundNow } from "./rounds";
import { cellStopOf, mockWaitsOf, recordedNeeds, type CellStop } from "./stops";
import { finishedAt } from "./places";

// ---------------------------------------------------------------- MACH's own answer

/** One ticket as MACH's list of what waits for a person names it: its state and the keys of what it offers. */
export interface MachAnswer {
  readonly state: string;
  readonly options: readonly string[];
}

let answers: ReadonlyMap<string, MachAnswer> | null = null;
let answersVersion = 0;
const answerListeners = new Set<() => void>();

/** Bumped whenever MACH's list changes. */
export function machAnswersVersion(): number {
  return answersVersion;
}

export function subscribeMachAnswers(listener: () => void): () => void {
  answerListeners.add(listener);
  return () => answerListeners.delete(listener);
}

/**
 * Keeps MACH's list as last read (null: not read, as in the Simulation or where the page cannot reach
 * MACH). Notifies only when it changed.
 */
export function setMachAnswers(list: readonly { readonly ticketId: string; readonly state: string; readonly options: readonly { readonly key: string }[] }[] | null): void {
  const next = list === null ? null : new Map(list.map((t) => [t.ticketId, { state: t.state, options: t.options.map((o) => o.key) }] as const));
  const same = (a: ReadonlyMap<string, MachAnswer> | null, b: ReadonlyMap<string, MachAnswer> | null) => JSON.stringify(a ? [...a] : null) === JSON.stringify(b ? [...b] : null);
  if (same(answers, next)) return;
  answers = next;
  answersVersion += 1;
  for (const l of answerListeners) l();
}

/**
 * 0.37.0: the tickets MACH's list names as parked by a person (`/api/v1/needs` `parked`, apart from what waits for a
 * person): its sentence for each (who parked it, when and why, as MACH words it) and the keys of what it offers
 * (Unpark first). Null: the list was not read.
 */
export interface MachParked {
  readonly summary: string | null;
  readonly options: readonly string[];
}

let parkedList: ReadonlyMap<string, MachParked> | null = null;

/** Keeps MACH's list of parked tickets as last read (null: not read). Notifies with MACH's list when it changed. */
export function setMachParked(list: readonly { readonly ticketId: string; readonly summary?: string | null; readonly options: readonly { readonly key: string }[] }[] | null): void {
  const next = list === null ? null : new Map(list.map((t) => [t.ticketId, { summary: t.summary ?? null, options: t.options.map((o) => o.key) }] as const));
  if (JSON.stringify(parkedList ? [...parkedList] : null) === JSON.stringify(next ? [...next] : null)) return;
  parkedList = next;
  answersVersion += 1;
  for (const l of answerListeners) l();
}

/** MACH's word that a person parked this ticket; undefined when its list is not read, null when it does not say so. */
export function machParkedOf(ticket: string): MachParked | null | undefined {
  return parkedList === null ? undefined : (parkedList.get(ticket) ?? null);
}

/** MACH's answer for one ticket; undefined when MACH's list is not read, null when it is read and does not name the ticket. */
export function machAnswerOf(ticket: string): MachAnswer | null | undefined {
  return answers === null ? undefined : (answers.get(ticket) ?? null);
}

// ---------------------------------------------------------------- what the page knows of who is at work

/**
 * Past this age of the newest record, the records alone no longer say work goes on: a station records
 * something every few minutes while it works (the same ten minutes the freshness warning uses,
 * shell/freshness.ts STALE_RECORD_MS). Nothing is said to have stopped: MACH records no such cause.
 */
export const STILL_AFTER_MS = 10 * 60_000;

/**
 * Nothing recorded for STILL_AFTER_MS, and what else the page knows of who may be at work (the
 * observer's /factory/status): whether a Factory runs here (MACH's own `factory status`; null when it
 * cannot tell), whether that run is known live (its supervisor's heartbeat is fresh), and the tickets
 * a driver holds a fresh claim on (a Claude Code conversation running `/mach <ticket>`, a belt run:
 * claim.json, fresh by mach's claim rule).
 */
export interface RecordSilence {
  /** The last record's time. */
  readonly since: number;
  readonly running: boolean | null;
  readonly runLive: boolean;
  readonly claimed: ReadonlySet<string>;
}

let silence: RecordSilence | null = null;
let stillVersion = 0;

/** Bumped whenever the silence or what is known with it changes. */
export function factoryStillVersion(): number {
  return stillVersion;
}

/**
 * The silence, from the observer's status and the newest record: null while records are recent (or
 * nothing is recorded yet). No Factory runs here when MACH's `factory status` says so, or when its
 * records leave it disabled with no supervisor holding the line.
 */
export function recordSilenceFrom(input: {
  readonly running: boolean | null | undefined;
  readonly recordedState?: string | null;
  readonly leasePresent?: boolean | null;
  readonly heartbeatFresh?: boolean | null;
  readonly claims?: readonly { readonly ticketId: string }[] | null;
  readonly lastRecordAt: number | null;
  readonly wallNow: number;
}): RecordSilence | null {
  if (input.lastRecordAt === null || !(input.wallNow - input.lastRecordAt > STILL_AFTER_MS)) return null;
  const noFactory = input.running === false || ((input.running === null || input.running === undefined) && input.recordedState === "disabled" && input.leasePresent === false);
  const running = noFactory ? false : input.running === true ? true : null;
  return { since: input.lastRecordAt, running, runLive: running === true && input.heartbeatFresh === true, claimed: new Set((input.claims ?? []).map((c) => c.ticketId)) };
}

const sameSilence = (a: RecordSilence | null, b: RecordSilence | null): boolean =>
  a === b || (a !== null && b !== null && a.since === b.since && a.running === b.running && a.runLive === b.runLive && a.claimed.size === b.claimed.size && [...a.claimed].every((t) => b.claimed.has(t)));

/** Keeps the silence (null: records are recent, or nothing is known). True when it changed. */
export function setRecordSilence(next: RecordSilence | null): boolean {
  if (sameSilence(silence, next)) return false;
  silence = next;
  stillVersion += 1;
  return true;
}

/** The silence, or null. */
export function recordSilence(): RecordSilence | null {
  return silence;
}

/**
 * The last record's time when no Factory runs here and nothing has been recorded since: no Factory
 * run is at work then (the places, the runs, the agents). Null otherwise.
 */
export function factoryStillAt(): number | null {
  return silence && silence.running === false ? silence.since : null;
}

/**
 * The one answer to "is this live", for a ticket and for everything under it (its agents, tool
 * calls, open visits, open gates, its station panes, its record), and, without a ticket, for the
 * Factory as a whole (runs, places, stations across tickets, the counts).
 *
 * The last record's time when the records have gone quiet (nothing for STILL_AFTER_MS), no Factory
 * runs here and no driver holds the ticket: nothing under it is then said to be at work, "now", "so
 * far" or "in progress", and an open span is measured to that record, never to the clock (`openUntil`).
 * Null while records are recent, while a Factory runs or the page cannot tell, or while a driver
 * holds the ticket: then what is open may still be at work.
 */
export function quietAt(ticketId?: string | null): number | null {
  if (!silence || silence.running !== false) return null;
  if (ticketId && silence.claimed.has(ticketId)) return null;
  return silence.since;
}

/** Where an open span ends when it is spoken of: the last record when the records are quiet (`quietAt`), else `now`. */
export function openUntil(now: number, ticketId?: string | null): number {
  return quietAt(ticketId) ?? now;
}

/** The ticket an entity belongs to, for `quietAt`: a cell, a station visit, a gate, a seat, an execution's, an agent's or a tool call's ticket. */
export function ticketOfEntity(scene: Pick<Scene, "executions" | "cells">, kind: string, id: string): string | null {
  switch (kind) {
    case "cell":
      return id;
    case "station":
    case "gate":
    case "visit":
    case "seat":
      return id.includes("/") ? id.slice(0, id.indexOf("/")) : null;
    case "execution":
      return scene.executions[id]?.ticketId ?? null;
    case "agent":
      for (const c of Object.values(scene.cells)) if (c.agents[id]) return c.ticketId;
      return null;
    case "tool":
      for (const c of Object.values(scene.cells)) for (const a of Object.values(c.agents)) if (a.toolCalls.some((t) => t.id === id)) return c.ticketId;
      return null;
    default:
      return null;
  }
}

// ---------------------------------------------------------------- the answer

/**
 * - `working`: a station is at work on it (a visit is open), or a Factory run is at work on it between stations;
 * - `held`: nothing is at work and no person is needed: it waits for a place, a dependency, the line, or clean-up;
 * - `person`: a person must act (`ask` says what);
 * - `stopped`: the line stopped work on it until a person carries it on;
 * - `landed`: merged (finished once clean-up closes it);
 * - `closed`: finished without a merge.
 */
export type TicketState = "working" | "held" | "person" | "stopped" | "parked" | "landed" | "closed";

/**
 * 0.37.0: a person parked the ticket ("not now"). Nothing is at work on it, nothing starts it, and it takes no
 * place; only a person takes it up again. Its records (ticket.parked) give when, from where and the stage; the
 * ticket's own reply (sim/people.ts `parkedRecordOf`) gives who, by the name MACH recorded, and their words;
 * MACH's list gives its own sentence where the page holds neither.
 */
export interface ParkingNow {
  /** When it was parked (Unix ms), or null when no record the page holds says. */
  readonly at: number | null;
  /** The name MACH recorded; null when none is read ("a person"). */
  readonly by: string | null;
  /** The person's own words: free text, shown as a quotation, never as a label. Null when none is read. */
  readonly why: string | null;
  readonly via: "terminal" | "floor" | null;
  /** The stage it was at when it was parked, as recorded. */
  readonly stage: string | null;
  /** MACH's own sentence for it (`decide`'s parked list), when the page read it. */
  readonly machSentence: string | null;
}

/** What a person must do: approve (or send back), merge, answer the spec's questions, settle a conflict, the policy's owner decides, or decide what happens next. */
export type PersonAsk = "approve" | "merge" | "answer" | "conflict" | "policy" | "decide";

/** Why a ticket nothing is at work on is held. `last-record`: a station was at work at the last record, no Factory runs now, and no driver holds it. */
export type HeldWhy = "capacity" | "dependency" | "carried" | "recheck" | "sent-back" | "next" | "merge-next" | "clean-up" | "last-record";

/** A person's last answer at the approval gate. */
export interface PersonDecision {
  readonly decision: "approved" | "sent-back";
  /** The round it answered, as recorded. */
  readonly round: number;
  readonly at: number;
  /** The name MACH recorded; null when none is (then "a person"). */
  readonly name: string | null;
}

export interface TicketNow {
  readonly ticketId: string;
  readonly state: TicketState;
  /**
   * Where it is: the station at work on it, the gate or station where it waits for a person, the station
   * it stopped at, the station it goes to next when held, clean-up when merged. Null only when nothing
   * is recorded of it at all.
   */
  readonly station: StationId | null;
  /** The station's name ("Verify", "Person's approval", "Clean-up"). */
  readonly stationName: string;
  /** What a person must do, when one must. */
  readonly ask: PersonAsk | null;
  /** Why it is held, when it is. */
  readonly held: HeldWhy | null;
  /** The one status word every view says ("Verifying", "Waiting for a person's approval", "Stopped at Verify", "Sent back to Build"). */
  readonly word: string;
  /** Since when it has been in this state (source time), or null when no record says. */
  readonly since: number | null;
  /** The round in force, as a person reads it. */
  readonly round: number;
  /** The last person's answer at the approval gate, when there is one. */
  readonly decision: PersonDecision | null;
  /** Held at Build after a judge or a person sent the work back: who did. */
  readonly sentBackBy: "verify" | "review" | "person" | "merge" | null;
  /** Approved, not merged: who merges, from MACH's answer or the records; null when neither says. */
  readonly merges: "person" | "line" | null;
  /** The M15 wait that put it here, when one did. */
  readonly stop: CellStop | null;
  /** The visit open now (a station at work, or the approval gate), if any. */
  readonly open: StationVisit | null;
  /** The supervisor's recorded request for a person, if any. */
  readonly attention: AttentionEntry | null;
  /** The execution after which the supervisor stopped it for a person (not progressing), if any. Not a person's parking: that is `parking`. */
  readonly parked: ExecutionState | null;
  /** 0.37.0: a person parked it, when they did; null otherwise. */
  readonly parking: ParkingNow | null;
  /** A person carried it on and its next step has not started. */
  readonly carried: CarriedOnState | null;
  /** The slices it waits for, when a dependency holds it. */
  readonly blocking: readonly string[];
  /** A recorded wait for a place to run. */
  readonly capacity: { readonly since: number; readonly limit: number | null } | null;
  /** Clean-up has closed it (merged or not). */
  readonly finished: boolean;
  /** Held `last-record`: what the station was doing at the last record ("Building"). */
  readonly wasDoing?: string;
  /** Working, with nothing recorded for a while: since when (the last record); absent while records are recent. */
  readonly quietSince?: number;
  /** 0.38.1: a station is open on it and its agents were recorded, but none is at work now: when the last one ended. Absent otherwise. */
  readonly idleSince?: number;
  /** Working with nothing recorded for a while: whether a run is known live (its supervisor's heartbeat is fresh), so it may be drawn breathing. Absent: records are recent. */
  readonly live?: boolean;
}

const JUDGES: ReadonlySet<StationId> = new Set<StationId>(["verify", "review", "human-approval", "merge"]);
const PASSED: ReadonlySet<string> = new Set(["passed", "approved", "awaiting-human", "merged", "done"]);

/** The visit open now: the last one with no exit that the scene did not close. */
export function openVisitOf(cell: Pick<CellState, "visits">): StationVisit | null {
  for (let i = cell.visits.length - 1; i >= 0; i--) {
    const v = cell.visits[i] as StationVisit;
    if (v.leftAt === null && !v.unclosed) return v;
  }
  return null;
}

function lastOf(cell: CellState, pick: (v: StationVisit) => boolean): StationVisit | null {
  for (let i = cell.visits.length - 1; i >= 0; i--) if (pick(cell.visits[i] as StationVisit)) return cell.visits[i] as StationVisit;
  return null;
}

/** The execution has ended: the supervisor recorded its end, or its process ended, or a later record moved on from it. */
export function executionEnded(x: ExecutionState): boolean {
  return x.state === "completed" || x.state === "failed" || x.ended !== null || x.processEndedAt !== null || x.movedOnAt !== null || x.endedAt != null;
}

/** A Factory run at work on the ticket now: running, not ended. One rule with the places count (`runningExecutionCount`). */
export function runningExecutionOf(scene: Pick<Scene, "executions">, ticket: string): ExecutionState | null {
  for (const x of Object.values(scene.executions)) if (x.ticketId === ticket && x.state === "running" && !executionEnded(x)) return x;
  return null;
}

/**
 * The station a ticket stopped at: the station whose judgment used its last round (the build station's
 * refusal of another round is not where it stopped), else the last station it visited.
 */
export function stopStationOf(cell: CellState): StationId | null {
  const judged = lastOf(cell, (v) => JUDGES.has(v.station));
  const lastBuild = lastOf(cell, (v) => v.station === "build");
  if (judged && lastBuild && judged.enteredAt < lastBuild.enteredAt && lastBuild.outcomeWord === "escalated") return judged.station;
  const last = lastOf(cell, (v) => v.station !== "intake" && v.station !== "observe");
  return last?.station ?? (lastBuild ? "build" : null);
}

/** The judged visit after the last build that did not pass: the work was sent back from it. */
function sentBackFrom(cell: CellState): StationVisit | null {
  const lastBuild = lastOf(cell, (v) => v.station === "build");
  const judged = lastOf(cell, (v) => JUDGES.has(v.station) && v.leftAt !== null);
  if (!judged || (lastBuild && judged.enteredAt < lastBuild.enteredAt)) return null;
  if (judged.outcomeWord === "landed-overlap") return null; // the merge-time recheck: it goes back to Verify (stops.ts)
  return judged.outcome !== null && PASSED.has(judged.outcome) ? null : judged;
}

/** The station a ticket waits at when nothing is open, from its recorded stage (mach next). */
export function nextStationOf(cell: CellState): StationId {
  switch (cell.stage) {
    case "interview":
    case "spec-open":
      return "groom";
    case "spec-ready":
      return "plan";
    case "planned":
    case "building":
      return "build";
    case "built": {
      // A person carried it on and its revision has not started: the build station is next.
      const carried = carryOns(cell).filter((c) => c.outcome === "carried-on-by-person").at(-1);
      const lastBuildAt = lastOf(cell, (v) => v.station === "build")?.enteredAt ?? Number.NEGATIVE_INFINITY;
      if (carried && carried.at >= lastBuildAt) return "build";
      // Judged after the last build and not passed (a verifier, the panel or a person sent it back): back to Build; else on to Verify.
      return sentBackFrom(cell) ? "build" : "verify";
    }
    case "verified":
      return "review";
    case "awaiting-human":
      return "human-approval";
    case "approved":
    case "pr-open":
      return "merge";
    case "merged":
      return "cleanup";
    case "blocked":
      return stopStationOf(cell) ?? "build";
  }
}

/** The last person's answer at the approval gate, named as MACH recorded it. */
export function lastPersonDecision(cell: CellState): PersonDecision | null {
  let best: PersonDecision | null = null;
  for (const r of cell.reviews) {
    for (const [d, a] of [["approved", r.humanApproval], ["sent-back", r.humanSentBack]] as const) {
      if (!a) continue;
      if (best && best.at > a.at) continue;
      best = { decision: d, round: r.round, at: a.at, name: approverName(cell.ticketId, r.round, d, a.by) };
    }
  }
  return best;
}

/**
 * The one moment a ticket began waiting at the approval gate: when it reached the gate (its visit's
 * entry), else when the gate opened, else when the review decided. The gate pane, the ticket pane, the
 * Line and the record list all say this one moment.
 */
export function approvalWaitSince(scene: Pick<Scene, "gates">, cell: CellState): number | null {
  const open = openVisitOf(cell);
  if (open?.station === "human-approval" && open.meta.start !== "unknown") return open.enteredAt;
  const gate = scene.gates[gateId(cell.ticketId, "human-approval")];
  if (gate && gate.state === "waiting") return gate.openedAt;
  const r: ReviewRoundState | undefined = cell.reviews.at(-1);
  return r?.decidedAt ?? null;
}

/** A wait MACH's list names (its state `policy-owner` or `main-conflict`) that the records the page holds do not show. */
function machStop(mach: MachAnswer | null | undefined, cell: CellState, attention: AttentionEntry | null): CellStop | null {
  if (!mach || cell.merged || cell.stage === "blocked") return null;
  const since = attention?.at ?? [...cell.stageHistory].reverse().find((h) => h.stage === cell.stage)?.at ?? null;
  if (mach.state === "policy-owner" && cell.stage === "spec-open") return { kind: "policy-owner", since, basis: "supervisor", times: 0 };
  if (mach.state === "main-conflict" && (cell.stage === "planned" || cell.stage === "built" || cell.stage === "building")) return { kind: "main-conflict", since, basis: "supervisor", times: 0 };
  return null;
}

const nameOf = (station: StationId | null): string => (station ? stationNameWords(station) : "a station not recorded");

const SENT_BACK_BY: Readonly<Record<string, TicketNow["sentBackBy"]>> = { verify: "verify", review: "review", "human-approval": "person", merge: "merge" };

const cache = new WeakMap<Scene, Map<string, TicketNow>>();

/** Where a ticket is now and what is happening to it (see the file's comment). Answered once per scene, ticket, names and MACH's list. */
export function ticketNow(scene: Scene, cell: CellState): TicketNow {
  let perScene = cache.get(scene);
  if (!perScene) cache.set(scene, (perScene = new Map()));
  const key = `${cell.ticketId}\u0000${peopleVersion()}\u0000${answersVersion}\u0000${stillVersion}`;
  if (scene.cells[cell.ticketId] === cell) {
    const hit = perScene.get(key);
    if (hit) return hit;
    const out = derive(scene, cell);
    perScene.set(key, out);
    return out;
  }
  // A cell that is not the scene's own (a view's copy): answered once per cell object too, so a React
  // selector asking it returns the same object while nothing changed.
  const own = byCell.get(cell);
  if (own && own.scene === scene && own.key === key) return own.out;
  const out = derive(scene, cell);
  byCell.set(cell, { scene, key, out });
  return out;
}

const byCell = new WeakMap<CellState, { readonly scene: Scene; readonly key: string; readonly out: TicketNow }>();

/** `ticketNow` by ticket id; null when the scene holds no cell for it. */
export function ticketNowOf(scene: Scene, ticket: string): TicketNow | null {
  const cell = scene.cells[ticket];
  return cell ? ticketNow(scene, cell) : null;
}

/**
 * A ticket at work when nothing has been recorded for a while (`recordSilence`) says only what the
 * records and the observer's status say, never a cause MACH did not record:
 * - no Factory runs here and no driver holds a claim on it: nothing is at work on it, and it reads
 *   "Building at the last record" (held `last-record`), from that record;
 * - a Factory runs, a driver holds a fresh claim (a person's `/mach <ticket>` in Claude Code), or the
 *   page cannot tell: it may still be at work, so it stays "Building" with how long nothing has been
 *   recorded (`quietSince`); it breathes only where a run is known live (`live`).
 * No visit is closed and nothing is made up.
 */
function derive(scene: Scene, cell: CellState): TicketNow {
  const out = latestStart(scene, cell, deriveNow(scene, cell));
  if (out.state !== "working" || silence === null || cell.meta.authority === "simulated") return out;
  if (silence.running === false && !silence.claimed.has(cell.ticketId)) {
    const at = out.word === "Working" ? "In a Factory run" : out.word;
    // From the last record the page holds, or this ticket's own later one (the observer's summary can be newer than the window).
    return { ...out, state: "held", held: "last-record", wasDoing: out.word, word: `${at} at the last record`, since: Math.max(silence.since, out.since ?? silence.since) };
  }
  const live = silence.runLive && runningExecutionOf(scene, cell.ticketId) !== null;
  return { ...out, quietSince: Math.max(silence.since, out.since ?? silence.since), live };
}

/** 0.38.1: a break in a ticket's recorded work longer than this ends a stretch of work; the next record of work starts another. */
export const STRETCH_GAP_MS = 10 * 60_000;

const moment = (t: number | null | undefined): t is number => typeof t === "number" && Number.isFinite(t);

/**
 * The latest unbroken stretch of work the records hold for a ticket, from `notBefore` on: agents and
 * executions from start to end, tasks done, a person carrying it on or unparking it. `since` is where
 * the stretch began and `lastAt` its last record; `idle` when no agent or execution in it is still open.
 * Null when the records hold no such work.
 */
function latestStretch(scene: Pick<Scene, "executions">, cell: CellState, notBefore: number): { readonly since: number; readonly lastAt: number; readonly idle: boolean } | null {
  const spans: { from: number; to: number }[] = [];
  const add = (from: number | null | undefined, to?: number | null) => {
    if (moment(from)) spans.push({ from, to: moment(to) && to >= from ? to : from });
  };
  let lastAgent: { readonly startedAt: number; readonly finishedAt: number | null; readonly status: string } | null = null;
  for (const a of Object.values(cell.agents)) {
    add(a.startedAt, a.finishedAt);
    if (moment(a.startedAt) && (!lastAgent || a.startedAt >= lastAgent.startedAt)) lastAgent = a;
  }
  let running = false;
  for (const x of Object.values(scene.executions)) {
    if (x.ticketId !== cell.ticketId) continue;
    add(x.startedAt ?? x.claimedAt, x.endedAt ?? x.processEndedAt);
    running ||= x.state === "running" && !executionEnded(x);
  }
  for (const t of cell.tasks) add(t.doneAt);
  for (const c of carryOns(cell)) add(c.at);
  add(cell.unparkedAt);
  const held = spans.filter((s) => s.to >= notBefore).map((s) => ({ from: Math.max(s.from, notBefore), to: s.to }));
  if (!held.length) return null;
  const newest = Math.max(...held.map((s) => s.to));
  // The agent started last and not ended is taken to be at work up to the newest record; an older one with no end is not.
  const open = lastAgent !== null && lastAgent.finishedAt === null && lastAgent.status === "running" && lastAgent.startedAt >= notBefore;
  if (open) held.push({ from: lastAgent!.startedAt, to: newest });
  held.sort((a, b) => a.from - b.from);
  let cur = { ...held[0]! };
  for (const s of held.slice(1)) {
    if (s.from - cur.to <= STRETCH_GAP_MS) cur.to = Math.max(cur.to, s.to);
    else cur = { ...s };
  }
  return { since: cur.from, lastAt: cur.to, idle: !open && !running };
}

/**
 * 0.38.1: a time counts from the latest start, never from an older one. Work at an open station counts from
 * the latest unbroken stretch of it (a visit left open for hours while nothing ran is not hours of work), and
 * says when its last agent ended if none is at work. A wait for a person counts from when a person last
 * unparked the ticket or carried it on, or work on it last started, when that is later than what began the wait.
 */
function latestStart(scene: Scene, cell: CellState, out: TicketNow): TicketNow {
  if (out.since === null || cell.meta.authority === "simulated") return out;
  if (out.state === "working" && out.open && out.open.station !== "human-approval") {
    const stretch = latestStretch(scene, cell, out.since);
    if (!stretch) return out;
    return { ...out, since: Math.max(out.since, stretch.since), ...(stretch.idle ? { idleSince: stretch.lastAt } : {}) };
  }
  if (out.state === "person" || out.state === "stopped") {
    let touched = moment(cell.unparkedAt) ? cell.unparkedAt : Number.NEGATIVE_INFINITY;
    for (const c of carryOns(cell)) touched = Math.max(touched, c.at);
    for (const a of Object.values(cell.agents)) if (moment(a.startedAt)) touched = Math.max(touched, a.startedAt);
    for (const x of Object.values(scene.executions)) if (x.ticketId === cell.ticketId && moment(x.startedAt)) touched = Math.max(touched, x.startedAt);
    return touched > out.since ? { ...out, since: touched } : out;
  }
  return out;
}

function deriveNow(scene: Scene, cell: CellState): TicketNow {
  const attention = scene.supervisor.attention[cell.ticketId] ?? (cell.sliceId ? scene.supervisor.attention[cell.sliceId] : undefined) ?? null;
  const parked = Object.values(scene.executions).filter((x) => x.ticketId === cell.ticketId && x.notProgressing).at(-1) ?? null;
  const decision = lastPersonDecision(cell);
  const open = openVisitOf(cell);
  const slice = scene.slices[cell.sliceId];
  const capacityWait = scene.capacityWaits[cell.ticketId] ?? null;
  const capacity = capacityWait ? { since: capacityWait.since, limit: capacityWait.limit } : cell.capacityWait ? { since: cell.capacityWait.since, limit: cell.capacityWait.limit } : null;
  const blocking = slice ? slice.dependsOn.filter((d) => scene.dependencies[`${slice.id}->${d}`]?.state === "blocking") : [];
  const lastEntry = cell.visits.at(-1)?.enteredAt ?? Number.NEGATIVE_INFINITY;
  const carried = carryOns(cell).filter((c) => c.at >= lastEntry).at(-1) ?? null;
  const mach = machAnswerOf(cell.ticketId);
  const base = {
    ticketId: cell.ticketId,
    round: roundNow(cell),
    decision,
    open,
    attention,
    parked,
    carried,
    blocking,
    capacity,
    parking: null as ParkingNow | null,
    stop: null as CellStop | null,
    sentBackBy: null as TicketNow["sentBackBy"],
    merges: null as TicketNow["merges"],
    ask: null as PersonAsk | null,
    held: null as HeldWhy | null,
    finished: false,
  };
  const at = (station: StationId | null) => ({ station, stationName: nameOf(station) });

  // Merged: it waits at Clean-up until clean-up closes it.
  const landed = cell.merged !== null || cell.stage === "merged" || cell.runRecord?.outcome === "merged";
  const closedAt = finishedAt(cell);
  if (landed) {
    const cleaned = closedAt !== null || cell.visits.some((v) => v.station === "cleanup" && v.leftAt !== null);
    return {
      ...base,
      ...at("cleanup"),
      state: "landed",
      held: cleaned ? null : "clean-up",
      word: cleaned ? "Merged" : `Merged, waiting for ${STATION_NAMES.cleanup.toLowerCase()}`,
      since: cleaned ? (closedAt ?? cell.merged?.at ?? null) : (cell.merged?.at ?? cell.runRecord?.at ?? null),
      finished: cleaned,
    };
  }
  if (closedAt !== null) {
    const abandoned = cell.runRecord?.outcome === "abandoned";
    return { ...base, ...at("cleanup"), state: "closed", word: abandoned ? "Abandoned" : "Closed with no merge", since: closedAt, finished: true };
  }

  // 0.37.0: a person parked it. Before every other wait: nothing starts it, and only a person takes it up again.
  const parking = parkingOf(scene, cell);
  if (parking) {
    const station = open?.station ?? (cell.stage === "blocked" || parked ? (stopStationOf(cell) ?? "build") : nextStationOf(cell));
    // A step at work when it was parked is not stopped (MACH lets it finish, and starts nothing after it): said, never drawn as work.
    const finishing = open !== null && open.station !== "human-approval" && cell.meta.authority !== "simulated" && (!parking.at || open.enteredAt <= parking.at);
    return { ...base, ...at(station), parking, state: "parked", word: finishing ? "Parked; its current step finishes" : "Parked", since: parking.at };
  }

  // Stopped for a person: at the station that stopped it, one station for every view.
  if (cell.stage === "blocked" || parked) {
    const station = stopStationOf(cell) ?? "build";
    return {
      ...base,
      ...at(station),
      state: "stopped",
      ask: "decide",
      word: `Stopped at ${nameOf(station)}`,
      since: attention?.at ?? [...cell.stageHistory].reverse().find((h) => h.stage === "blocked")?.at ?? null,
    };
  }

  // M15: the waits M13 and M14 added, each with its own reason.
  // The records' own reading first; where the page holds none of them (a ticket seeded from the
  // observer's summary), MACH's list names the same wait.
  const stop = open ? null : (cellStopOf(scene, cell) ?? machStop(mach, cell, attention));
  if (stop?.kind === "main-conflict") return { ...base, ...at("build"), stop, state: "person", ask: "conflict", word: "Waits for a person: conflict with main", since: stop.since };
  if (stop?.kind === "policy-owner") return { ...base, ...at("groom"), stop, state: "person", ask: "policy", word: "Waits for the policy's owner", since: stop.since };
  if (stop?.kind === "merge-recheck") return { ...base, ...at("verify"), stop, state: "held", held: "recheck", sentBackBy: "merge", word: "Held: back to verify", since: stop.since };

  // At the approval gate: waiting for a person's approval.
  if (cell.stage === "awaiting-human" || open?.station === "human-approval") {
    return { ...base, ...at("human-approval"), state: "person", ask: "approve", word: "Waiting for a person's approval", since: approvalWaitSince(scene, cell) ?? attention?.at ?? null };
  }
  if (cell.stage === "spec-open") {
    return { ...base, ...at("groom"), state: "person", ask: "answer", word: "Waiting for answers to its spec", since: [...cell.stageHistory].reverse().find((h) => h.stage === "spec-open")?.at ?? null };
  }

  // Approved, not merged: who merges is MACH's answer where the page has it, else what the records say.
  if (!open && (cell.stage === "approved" || cell.stage === "pr-open")) {
    const since = [...cell.stageHistory].reverse().find((h) => h.stage === cell.stage)?.at ?? decision?.at ?? null;
    const x = cell.executionId ? scene.executions[cell.executionId] : undefined;
    const stopped = x?.outcome && x.outcome.stage === cell.stage && x.outcome.waitingFor ? x.outcome : null;
    const refused = [...cell.gateLog].reverse().find((g) => (g.gate === "merge.run" || g.gate === "merge.land") && g.verdict === "refused" && g.at >= (since ?? 0));
    const person = mach ? mach.state === "merge" || mach.options.includes("merge") : Boolean(stopped || refused || attention);
    const pr = cell.stage === "pr-open";
    if (person) return { ...base, ...at("merge"), state: "person", ask: "merge", merges: "person", word: pr ? "Pull request open, waiting for a person to merge it" : "Approved, waiting for a person to merge it", since: refused?.at ?? since };
    const running = runningExecutionOf(scene, cell.ticketId);
    if (running) return { ...base, ...at("merge"), state: "working", merges: "line", word: stationActivityWords("merge"), since: running.startedAt ?? running.claimedAt };
    return { ...base, ...at("merge"), state: "held", held: "merge-next", merges: mach === null ? "line" : null, word: pr ? "Pull request open, not merged yet" : "Approved, not merged yet", since };
  }

  // The supervisor recorded that a person is needed, or MACH lists it as waiting for a person.
  if (attention) {
    const station = open ? open.station : nextStationOf(cell);
    // 0.36.0: its agents kept ending on errors outside the work (`needs: interrupted`): a person carries it on.
    const interrupted = attention.needs === "interrupted";
    return { ...base, ...at(station), state: "person", ask: "decide", word: interrupted ? "Waiting for a person to carry it on" : "Waiting for a person's decision", since: attention.at };
  }

  // A station at work on it. Live: only while the execution doing the work has not ended.
  if (open) {
    const owner = open.executionId ? scene.executions[open.executionId] : cell.executionId ? scene.executions[cell.executionId] : undefined;
    const live = cell.meta.authority !== "simulated";
    if (!live || !owner || !executionEnded(owner)) {
      return { ...base, ...at(open.station), state: "working", word: stationActivityWords(open.station), since: open.meta.start === "unknown" ? null : open.enteredAt };
    }
  }

  const next = nextStationOf(cell);
  // The last execution stopped here waiting for a person (execution.completed `waiting_for`).
  const lastX = cell.executionId ? scene.executions[cell.executionId] : undefined;
  if (lastX?.outcome?.waitingFor && (lastX.state === "completed" || lastX.state === "failed") && (lastX.outcome.stage === null || lastX.outcome.stage === cell.stage)) {
    return { ...base, ...at(next), state: "person", ask: "decide", word: "Waiting for a person's decision", since: lastX.endedAt ?? lastX.processEndedAt };
  }
  if (mach) {
    const ask: PersonAsk = mach.state === "merge" ? "merge" : mach.state === "approval" ? "approve" : mach.state === "questions" ? "answer" : "decide";
    return { ...base, ...at(next), state: "person", ask, word: ask === "merge" ? "Waiting for a person to merge it" : "Waiting for a person's decision", since: cell.visits.at(-1)?.leftAt ?? null };
  }

  const since = capacity?.since ?? carried?.at ?? cell.visits.at(-1)?.leftAt ?? cell.stationSince ?? null;
  if (capacity) return { ...base, ...at(next), state: "held", held: "capacity", word: "Waits for a place to run", since };
  if (blocking.length || slice?.scheduler === "waiting-on-dependency") return { ...base, ...at(next), state: "held", held: "dependency", word: "Waiting on another slice", since: slice?.since ?? since };

  // A Factory run at work on it between two stations (claimed or running, not ended).
  const running = Object.values(scene.executions).find((x) => x.ticketId === cell.ticketId && (x.state === "running" || x.state === "claimed") && x.releasedAt == null && !executionEnded(x)) ?? null;
  if (running) return { ...base, ...at(next), state: "working", word: "Working", since: running.startedAt ?? running.claimedAt };
  if (carried) return { ...base, ...at(next), state: "held", held: "carried", word: "Carried on; waits for the line", since };
  const back = next === "build" && cell.stage === "built" ? sentBackFrom(cell) : null;
  if (back) {
    return { ...base, ...at("build"), state: "held", held: "sent-back", sentBackBy: SENT_BACK_BY[back.station] ?? null, word: `Sent back to ${nameOf("build")}`, since: back.leftAt ?? since };
  }
  // Live: idle between two Factory runs; what the last one recorded says so.
  if (lastX && cell.meta.authority !== "simulated" && executionEnded(lastX)) {
    const recorded = lastX.state === "completed" || lastX.state === "failed";
    return { ...base, ...at(next), state: "held", held: "next", word: recorded ? "Idle between executions" : "Idle, outcome not recorded yet", since: (recorded ? (lastX.processEndedAt ?? lastX.endedAt) : lastX.processEndedAt) ?? since };
  }
  return { ...base, ...at(next), state: "held", held: "next", word: `Next: ${nameOf(next)}`, since };
}

/**
 * A person's parking of the ticket, from what the page holds: its records first (ticket.parked, and its
 * unparking), else MACH's list where the records say nothing of it (a ticket seeded from the summary of an
 * older observer); who and why from the ticket's own reply. Null when it is not parked.
 */
export function parkingOf(scene: Pick<Scene, "supervisor" | "executions">, cell: CellState): ParkingNow | null {
  const mach = machParkedOf(cell.ticketId);
  const recorded = cell.parking;
  // The records say a person unparked it. MACH's own list is read from the ticket itself, so where it says parked (parked again, and that record not held here) it is.
  if (recorded === null && !mach) return null;
  // mach next's routing sheet says so (`needs: parked`, revision 7), where no parking record is held.
  const said = recorded === undefined ? recordedNeeds(scene, cell) : null;
  const stopSays = said?.needs === "parked";
  if (recorded === undefined && !mach && !stopSays) return null;
  const own = parkedRecordOf(cell.ticketId);
  return {
    at: recorded?.at ?? own?.at ?? (stopSays ? said!.at : null),
    by: own?.by ?? null,
    why: own?.why ?? null,
    via: recorded?.via ?? own?.via ?? null,
    stage: recorded?.stage ?? own?.stage ?? null,
    machSentence: mach?.summary ?? null,
  };
}

// ---------------------------------------------------------------- the stages a ticket went through

/** One entry of a ticket's Stages list: what it was doing or where it waited, from when. */
export interface StageEntry {
  readonly key: string;
  readonly word: string;
  readonly at: number;
  /** The entry for what is happening now (the last one). */
  readonly now: boolean;
  readonly look: "active" | "human" | "blocked" | "succeeded" | "idle" | "failed";
}

const STAGE_ENTRY_WORDS: Readonly<Record<string, { readonly word: string; readonly look: StageEntry["look"] }>> = {
  interview: { word: "Grooming", look: "active" },
  "spec-open": { word: "Waiting for answers to its spec", look: "human" },
  "spec-ready": { word: "Spec ready", look: "idle" },
  planned: { word: "Planned", look: "idle" },
  building: { word: "Building", look: "active" },
  built: { word: "Built", look: "idle" },
  verified: { word: "Verified", look: "succeeded" },
  "awaiting-human": { word: "Waiting for a person's approval", look: "human" },
  approved: { word: "Approved", look: "succeeded" },
  "pr-open": { word: "Pull request open", look: "active" },
  merged: { word: "Merged", look: "succeeded" },
  blocked: { word: "Stopped for a person", look: "blocked" },
};

/**
 * The stages a ticket went through since a person last started or carried it on, oldest first, ending
 * with what is happening now in `ticketNow`'s words: a ticket the verify station is at work on ends
 * "Verifying" (never "Built"); one at the approval gate waits from the one moment `approvalWaitSince` gives.
 */
const stagesCache = new WeakMap<TicketNow, readonly StageEntry[]>();
export function ticketStages(scene: Scene, cell: CellState): readonly StageEntry[] {
  const now = ticketNow(scene, cell);
  const hit = stagesCache.get(now);
  if (hit) return hit;
  const out = stagesOf(scene, cell, now);
  stagesCache.set(now, out);
  return out;
}

function stagesOf(scene: Scene, cell: CellState, now: TicketNow): readonly StageEntry[] {
  const carriedAt = cell.carriedOn?.length ? cell.carriedOn[cell.carriedOn.length - 1]!.at : null;
  const history = carriedAt === null ? cell.stageHistory : cell.stageHistory.filter((h) => h.at >= carriedAt);
  const out: StageEntry[] = history.map((h) => {
    const w = STAGE_ENTRY_WORDS[h.stage] ?? { word: h.stage, look: "idle" as const };
    // The approval wait starts at the one moment every view says.
    const at = h.stage === "awaiting-human" ? (approvalWaitSinceAt(scene, cell, h.at) ?? h.at) : h.at;
    return { key: `s${h.seq}`, word: w.word, at, now: false, look: w.look };
  });
  const last = out.at(-1);
  const look: StageEntry["look"] = now.state === "working" ? "active" : now.state === "person" ? "human" : now.state === "stopped" ? "blocked" : now.state === "landed" ? "succeeded" : now.state === "closed" ? "failed" : "idle";
  const since = now.since ?? now.open?.enteredAt ?? null;
  if (last && last.word === now.word) return out.map((e, i) => (i === out.length - 1 ? { ...e, now: true } : e));
  // The last stage recorded is what is happening now, said in the one word ("Stopped at Verify", not
  // "Stopped for a person" and then "Stopped at Verify" at the same moment).
  if (last && (since === null || since <= last.at)) return out.map((e, i) => (i === out.length - 1 ? { ...e, word: now.word, now: true, look } : e));
  // What is happening now, when it says more than the last stage recorded ("Verifying" after "Built").
  if (since !== null && (!last || since >= last.at)) return [...out, { key: "now", word: now.word, at: since, now: true, look }];
  return out;
}

/** The approval wait's one moment for a stage entry at `stageAt`: the wait that stage began. */
function approvalWaitSinceAt(scene: Scene, cell: CellState, stageAt: number): number | null {
  // The approval visit entered at or after this stage entry, before any later stage.
  const visit = cell.visits.find((v) => v.station === "human-approval" && v.enteredAt >= stageAt && v.meta.start !== "unknown");
  if (visit) return visit.enteredAt;
  const open = openVisitOf(cell);
  return open?.station === "human-approval" ? approvalWaitSince(scene, cell) : null;
}

// ---------------------------------------------------------------- counts, computed once

export interface FloorCounts {
  /** Tickets in the line: not yet closed by clean-up. */
  readonly inLine: number;
  /** Tickets a station or a Factory run is at work on now (`ticketNow` working). */
  readonly ticketsWorking: number;
  /** Factory runs at work now (each takes one place); a ticket worked on in a conversation takes none. None while the Factory is still. */
  readonly runsWorking: number;
  /** Factory runs the page holds a record of. */
  readonly runsSeen: number;
  /** The most Factory runs at once, when recorded (`max_parallel`): runs, not tickets. */
  readonly places: number | null;
  /** Agents at work now; none while the Factory is still. */
  readonly agentsWorking: number;
  /** Tickets waiting for a person or stopped (`waitingForPerson`, the tickets of it). */
  readonly needPerson: number;
  /** Slices intake holds for a person (their design mocks), before they are tickets. */
  readonly needPersonSlices: number;
  /** Judging review rounds across the tickets the page holds (each round once, a repeat included in it). */
  readonly reviewRounds: number;
  /** Blocking findings the review decisions counted (or the findings recorded, where loaded), across the same rounds. */
  readonly blockingFindings: number;
  /** Approvals and send-backs by a person, one per answer, across every ticket the page holds. */
  readonly approvalsByPerson: number;
  readonly sentBackByPerson: number;
  /** Tickets merged (finished or waiting for clean-up). */
  readonly merged: number;
  /** Tickets clean-up has closed (merged or not). */
  readonly finished: number;
}

const countsCache = new WeakMap<Scene, { readonly key: string; readonly out: FloorCounts }>();

/** MACH's list of what waits for a person, as last read (ticket ids, MACH's order); null when not read. */
export function machListed(): readonly string[] | null {
  return answers === null ? null : [...answers.keys()];
}

/**
 * What waits for a person, one definition for every count and list: each ticket `ticketNow` says waits
 * for a person or stopped, each ticket MACH's own list names (it offers a decision on it), and each slice
 * intake holds for a person (its design mocks). Tickets first, MACH's order where it gives one.
 */
export function waitingForPerson(scene: Scene): { readonly tickets: readonly string[]; readonly slices: readonly string[] } {
  // A ticket a person parked never waits for a person, whatever list names it (0.37.0).
  const parkedHere = (id: string) => {
    const cell = scene.cells[id];
    return cell ? ticketNow(scene, cell).state === "parked" : false;
  };
  const tickets: string[] = (machListed() ?? []).filter((id) => !parkedHere(id));
  const seen = new Set(tickets);
  const ours = Object.values(scene.cells)
    .map((cell) => ticketNow(scene, cell))
    .filter((t) => (t.state === "person" || t.state === "stopped") && !seen.has(t.ticketId))
    .sort((a, b) => (a.since ?? Infinity) - (b.since ?? Infinity) || (a.ticketId < b.ticketId ? -1 : 1));
  for (const t of ours) tickets.push(t.ticketId);
  return { tickets, slices: mockWaitsOf(scene).map((w) => w.sliceId) };
}

/** Every count the Floor and the Line show, from one pass over the tickets the page holds, so they agree. */
export function floorCounts(scene: Scene): FloorCounts {
  const key = `${peopleVersion()}\u0000${answersVersion}\u0000${stillVersion}`;
  const hit = countsCache.get(scene);
  if (hit && hit.key === key) return hit.out;
  let inLine = 0;
  let ticketsWorking = 0;
  let approvals = 0;
  let sendBacks = 0;
  let merged = 0;
  let finished = 0;
  let agents = 0;
  let rounds = 0;
  let blockers = 0;
  for (const cell of Object.values(scene.cells)) {
    const t = ticketNow(scene, cell);
    if (t.finished) finished += 1;
    else inLine += 1;
    if (t.state === "working") ticketsWorking += 1;
    if (t.state === "landed") merged += 1;
    for (const r of cell.reviews) {
      if (r.humanApproval) approvals += 1;
      if (r.humanSentBack) sendBacks += 1;
      if (!r.repeat) rounds += 1;
      const recorded = r.findings.filter((f) => f.severity === "blocker" && !f.outvoted && !f.advisory).length;
      blockers += recorded || (r.blockersDecided ?? 0);
    }
    agents += agentsAtWork(cell);
  }
  const runs = runsAtWork(scene);
  const waiting = waitingForPerson(scene);
  const out: FloorCounts = {
    inLine,
    ticketsWorking,
    runsWorking: runs,
    runsSeen: Object.keys(scene.executions).length,
    places: scene.factory.limits?.max_parallel ?? null,
    agentsWorking: agents,
    needPerson: waiting.tickets.length,
    needPersonSlices: waiting.slices.length,
    reviewRounds: rounds,
    blockingFindings: blockers,
    approvalsByPerson: approvals,
    sentBackByPerson: sendBacks,
    merged,
    finished,
  };
  countsCache.set(scene, { key, out });
  return out;
}

/** The project's integration branch as recorded (the product's definitions, or the records'); null when none says, never assumed "main". */
export function integrationBranchOf(scene: Pick<Scene, "project">): string | null {
  return scene.project?.integrationBranch || null;
}

/** Factory runs at work now, as the places count says it: none when no Factory runs and nothing is recorded (`factoryStillAt`). */
export function runsAtWork(scene: Pick<Scene, "executions">): number {
  let n = 0;
  for (const x of Object.values(scene.executions)) if (x.state === "running" && !executionEnded(x) && quietAt(x.ticketId) === null) n += 1;
  return n;
}

/** The agents at work on a ticket now, as every count and list says it: none when its records are quiet (`quietAt`). */
export function agentsAtWork(cell: Pick<CellState, "ticketId" | "activeAgentIds">): number {
  return quietAt(cell.ticketId) === null ? cell.activeAgentIds.length : 0;
}

/** Whether an agent, a tool call or a visit open in the records may be said to be at work now: open, and its ticket's records not quiet. */
export function openAtWork(open: boolean, ticketId: string | null | undefined): boolean {
  return open && quietAt(ticketId) === null;
}

/** An agent at work now: running in the records, and its ticket's records not quiet. */
export function agentAtWorkNow(agent: { readonly status: string; readonly ticketId: string }): boolean {
  return openAtWork(agent.status === "running", agent.ticketId);
}

/** A tool call under way now: running in the records, and its ticket's records not quiet. */
export function toolAtWorkNow(call: { readonly status: string; readonly ticketId: string }): boolean {
  return openAtWork(call.status === "running", call.ticketId);
}
