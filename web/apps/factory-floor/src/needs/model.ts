/**
 * "Needs you" (design M23 3 and 4.2): MACH's own list of what waits for a person (`GET /api/v1/needs`,
 * which is mach's `decide --json`), read into the page's model, and the words for deciding in the
 * Factory Floor. Pure: no React, no fetch, so tests read it directly.
 *
 * Text written by others (a spec's title, a reviewer's or the verifier's words, a stop's reason, an open
 * question) is wrapped as free text (`unchecked`), shown plain and labelled, never as a label, a button or
 * an instruction. Everything a button or a dialog says is MACH's own (`label`, `does`, `summary`) or this
 * file's.
 */
import type { DecisionBody } from "../live/observer";
import { unchecked, uncheckedView, type UncheckedText } from "../text/unchecked";
import { durationWords } from "@mach/ui/datetime";
import { pullRequestOf } from "../tooling/model";

export interface NeedOption {
  readonly key: string;
  /** MACH's own words for the button: one to five words. */
  readonly label: string;
  /** MACH's own sentence: what choosing it does. */
  readonly does: string;
  readonly needsReason: boolean;
  readonly recommended: boolean;
  /** The Factory Floor can record it (`decide do` carries it out by itself); otherwise it needs a conversation. */
  readonly canDo: boolean;
  readonly needsTestCommand: boolean;
  readonly needsAnswers: boolean;
  /** "Proven after release": the person names the unproven checks it is for (MACH's `needs: ["checks"]`). */
  readonly needsChecks: boolean;
  /** A decision confirmed in a dialog first: it cannot be undone, or it stops another worker. */
  readonly confirm: boolean;
  /** MACH takes the ticket's step from the other worker as it records this (the take-over, or a release to the Factory). */
  readonly takesOver: boolean;
  /** Optional free-text inputs the option takes, by name (MACH's `takes`, such as "guidance"): one text box each, never required. */
  readonly takes: readonly TakesName[];
  /**
   * 0.51.0: a send-back that may read the review on the ticket's pull request as its findings (MACH's `takes:
   * ["from_pr"]`). A yes-or-no, never text: the page sends `from_pr: true` and nothing else about it.
   */
  readonly fromPR: boolean;
}

/** The optional inputs the page knows how to ask for and send (each is a body field of the same name). */
export const TAKES = ["guidance"] as const;
export type TakesName = (typeof TAKES)[number];

/** What a text box for an optional input says, and how long its words may be (the observer's own limit). */
export const TAKES_WORDS: Readonly<Record<TakesName, { readonly label: string; readonly hint: string; readonly max: number }>> = {
  guidance: { label: "What should the builder do differently?", hint: "Recorded with your decision and given to the builder with the findings. Left empty, the builder works from the findings alone.", max: 4000 },
};

/** One item the stop names as failed: its ID (`AC-03`, `R2`), its text and the verifier's or reviewer's note, as recorded. */
export interface StoppedItem {
  readonly id: string;
  readonly text: UncheckedText | null;
  readonly note: UncheckedText | null;
}

/** MACH's facts of a stop (`situation.stopped`): where, the rounds, what failed, and the findings file. */
export interface StoppedFacts {
  readonly station: string | null;
  readonly round: { readonly used: number | null; readonly max: number | null };
  readonly failed: readonly StoppedItem[];
  /** Project-relative; never a link. */
  readonly findingsFile: string | null;
}

export interface NeedQuestion {
  readonly n: number;
  readonly text: UncheckedText | null;
  readonly followUp: UncheckedText | null;
}

export interface NeedTicket {
  readonly ticketId: string;
  readonly state: string;
  /** MACH's own sentence for what happened. */
  readonly summary: string;
  readonly stage: string | null;
  readonly title: UncheckedText | null;
  readonly reason: UncheckedText | null;
  /** Further words behind it: the review's reasons for a person, the verifier's and reviewers' findings, the supervisor's hold. */
  readonly details: readonly UncheckedText[];
  /** MACH's own note on what it offers (`situation.note`), such as why approval is not offered now; null when it gives none. */
  readonly note?: string | null;
  /** Files to read first, relative to the project. */
  readonly showFirst: readonly string[];
  /** Recommended first, then in MACH's order. */
  readonly options: readonly NeedOption[];
  /** The command that walks this ticket in Claude Code. */
  readonly decideCommand: string;
  readonly questions: readonly NeedQuestion[];
  /**
   * MACH's own sentences to read before deciding, such as another worker that may still be on the ticket. Shown above
   * the options in the warning tone; they never disable an option or take its place.
   */
  readonly warnings: readonly string[];
  /** A ticket stopped for a person: what MACH says stopped it (`situation.stopped`); null when it says nothing of it. */
  readonly stopped: StoppedFacts | null;
  /** A worker's question to a person (`situation.question`), in the worker's words: shown in full, as a quote. */
  readonly question?: UncheckedText | null;
  /** The GitHub issue the ticket's slice came from (`situation.issue`), linked so nobody has to look for it. */
  readonly issue?: NeedIssue | null;
  /** The checks MACH could not prove (`situation.unproven`), by ID: what "Proven after release" may name. */
  readonly unproven?: readonly string[];
  /** The tests that failed twice at the merge, outside the ticket's files (`situation.merge_retry.tests`), as the runner named them. */
  readonly mergeRetryTests?: readonly UncheckedText[];
  /**
   * 0.51.0: how many people asked for changes on the pull request (the observer's `review_by_count`; it never serves
   * their names); null when MACH says nothing of a review.
   */
  readonly reviewCount?: number | null;
  /** The ticket's pull request, as a plain https address (`situation.pull_request`); null when MACH gives none. */
  readonly pullRequest?: string | null;
  /** 0.52.0: MACH's own sentence of the size of the change awaiting approval (`situation.size.words`); null when it gives none. */
  readonly sizeWords?: string | null;
  /** 0.52.0: MACH's own sentence of a plan past the project's size for one review (`situation.plan_size.said`). */
  readonly planSizeWords?: string | null;
  /** 0.52.0: MACH's proposed parts for splitting a large slice (`situation.split`): a suggestion, never applied by itself. */
  readonly split?: readonly SplitPart[];
}

/** One proposed part of a split: the requirement IDs it would keep, and how much of the plan serves them. */
export interface SplitPart {
  readonly part: number;
  readonly requirements: readonly string[];
  readonly tasks: number;
  readonly productFiles: number;
}

/** `situation.split`, read tolerantly: IDs that are plain IDs only; at most 4 parts of 40 requirements. */
function readSplit(v: unknown): SplitPart[] {
  const out: SplitPart[] = [];
  for (const raw of arr(v).slice(0, 4)) {
    const p = obj(raw);
    const part = typeof p.part === "number" && Number.isInteger(p.part) && p.part > 0 ? p.part : out.length + 1;
    const requirements = arr(p.requirements).filter((x): x is string => typeof x === "string" && SAFE_ID.test(x)).slice(0, 40);
    if (!requirements.length) continue;
    out.push({ part, requirements, tasks: arr(p.tasks).length, productFiles: typeof p.product_files === "number" && p.product_files >= 0 ? Math.floor(p.product_files) : 0 });
  }
  return out;
}

export interface NeedIssue {
  readonly repository: string;
  readonly number: number;
  readonly url: string;
}

/** `situation.issue`, only when it is an issue on github.com whose address matches its repository and number. */
function readIssue(v: unknown): NeedIssue | null {
  const i = obj(v);
  const repository = str(i.repository);
  const number = i.number;
  if (!repository || !/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/.test(repository) || typeof number !== "number" || !Number.isInteger(number) || number <= 0) return null;
  return { repository, number, url: `https://github.com/${repository}/issues/${number}` };
}

export interface NeedsList {
  readonly tickets: readonly NeedTicket[];
  /**
   * 0.37.0: the tickets a person parked, which MACH lists apart (`parked`): never in "Needs you", and never
   * counted with what waits for a person. Each offers what MACH offers for it (Unpark first). Absent: none, or
   * an observer from before 0.37.0.
   */
  readonly parked?: readonly NeedTicket[];
  /**
   * 0.51.0: the tickets that landed and can still be sent back with a person's review, which MACH lists apart
   * (`landed`): never in "Needs you" and never counted with it. Each offers "Send back with a review". Shown only
   * in a landed ticket's inspector. Absent: none, or an observer from before 0.51.0.
   */
  readonly landed?: readonly NeedTicket[];
  readonly readAt: number | null;
  /**
   * False when MACH could not list what waits (the observer then answers an empty list with `read: false`
   * and its reason): the page reads the records alone, as where it cannot reach MACH. Absent: read.
   */
  readonly read?: boolean;
  /** The observer's plain sentence when the list was not read. */
  readonly reason?: string | null;
}

/** MACH's list for the one reading of each ticket (sim/now.ts setMachAnswers): null when it was not read. */
export function machListOf(list: NeedsList | null | undefined): readonly NeedTicket[] | null {
  return list && list.read !== false ? list.tickets : null;
}

/** MACH's parked tickets for the one reading of each ticket (sim/now.ts setMachParked): null when the list was not read. */
export function machParkedListOf(list: NeedsList | null | undefined): readonly { readonly ticketId: string; readonly summary: string | null; readonly options: readonly NeedOption[] }[] | null {
  return list && list.read !== false ? (list.parked ?? []).map((t) => ({ ticketId: t.ticketId, summary: t.summary, options: t.options })) : null;
}

const obj = (v: unknown): Record<string, unknown> => (v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {});
const arr = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);
const str = (v: unknown): string | null => (typeof v === "string" && v.trim() !== "" ? v : null);
const TICKET = /^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$/;
const OPTION = /^[a-z][a-z-]{0,31}$/;

/** Field names for the free-text label (the observer declares them in `display_policy.free_text.catalog_fields`). */
export const FIELD = {
  title: "/api/v1/needs tickets[].situation.title",
  reason: "/api/v1/needs tickets[].situation.reason",
  detail: "/api/v1/needs tickets[].situation",
  question: "/api/v1/needs tickets[].questions[].text",
  workerQuestion: "/api/v1/needs tickets[].situation.question",
  stoppedText: "/api/v1/needs tickets[].situation.stopped.failed[].text",
  stoppedNote: "/api/v1/needs tickets[].situation.stopped.failed[].note",
  mergeRetryTest: "/api/v1/needs tickets[].situation.merge_retry.tests[]",
  parkedSummary: "/api/v1/needs parked[].situation.summary",
} as const;

const SAFE_ID = /^[A-Za-z0-9][A-Za-z0-9._#/-]{0,59}$/;
const roundNum = (v: unknown): number | null => (typeof v === "number" && Number.isInteger(v) && v >= 0 && v <= 99 ? v : null);
const relPath = (v: unknown): string | null => {
  const p = str(v);
  return p && !p.startsWith("/") && !p.includes("..") && p.length <= 300 ? p : null;
};

/** `situation.stopped`, read tolerantly: an item without a plain ID is left out; at most 50 items. */
export function readStopped(value: unknown): StoppedFacts | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const s = obj(value);
  const round = obj(s.round);
  const failed: StoppedItem[] = [];
  for (const item of arr(s.failed).slice(0, 50)) {
    const f = obj(item);
    const id = str(f.id);
    if (!id || !SAFE_ID.test(id)) continue;
    failed.push({ id, text: unchecked(f.text, FIELD.stoppedText, 300), note: unchecked(f.note, FIELD.stoppedNote, 600) });
  }
  return { station: str(s.station) && /^[a-z-]{1,30}$/.test(s.station as string) ? (s.station as string) : null, round: { used: roundNum(round.used), max: roundNum(round.max) }, failed, findingsFile: relPath(s.findings_file) };
}

/**
 * 0.37.0: MACH's keys for parking a ticket ("not now", with the person's reason) and taking it up again. The page
 * renders whatever choices MACH's list gives; these only name the words around them.
 */
export const PARK = "park";
export const UNPARK = "unpark";
/** The most characters of a reason for parking MACH keeps (mach's work.whyLimit). */
export const PARK_REASON_MAX = 2000;

/** MACH's key for abandoning a ticket: shown apart from the ways forward, and always confirmed. */
export const ABANDON = "abandon";

/** Options in the order a person reads them: the recommended one first, then MACH's order. */
export function orderedOptions<T extends { readonly recommended: boolean; readonly key?: string }>(options: readonly T[]): T[] {
  // Abandoning is always reachable and always last: it deletes the work.
  const last = (o: T) => o.key === ABANDON;
  return [...options.filter((o) => o.recommended && !last(o)), ...options.filter((o) => !o.recommended && !last(o)), ...options.filter(last)];
}

/** The option a stopped ticket is carried on with (MACH's key; mach offers it). */
export const CARRY_ON = "carry-on";

/**
 * What happens after a carry-on is recorded, said truthfully: a Factory running here takes the ticket
 * up at the build step; with none running, /mach pull does. Unknown (the status is not read): both.
 */
export function carryOnNext(running: boolean | null | undefined): string {
  if (running === true) return "The Factory running here picks it up at the build step, with your words and the findings.";
  if (running === false) return "No Factory is running here. /mach pull in Claude Code carries it on from the build step.";
  return "A running Factory picks it up at the build step; if none is running, /mach pull in Claude Code carries it on from there.";
}

function readOption(value: unknown): NeedOption | null {
  const o = obj(value);
  const key = str(o.key);
  const label = str(o.label);
  if (!key || !OPTION.test(key) || !label) return null;
  const needs = arr(o.needs).filter((x): x is string => typeof x === "string");
  return {
    key,
    label,
    does: str(o.does) ?? "",
    needsReason: o.needs_reason === true,
    recommended: o.recommended === true,
    canDo: o.do === true,
    needsTestCommand: needs.includes("test_cmd"),
    needsAnswers: needs.includes("answers"),
    needsChecks: needs.includes("checks"),
    confirm: o.confirm === true || o.takes_over === true,
    takesOver: o.takes_over === true,
    takes: arr(o.takes).filter((x): x is TakesName => typeof x === "string" && (TAKES as readonly string[]).includes(x)),
    fromPR: arr(o.takes).includes("from_pr"),
  };
}

/** MACH's sentences, at most `max`, each plain text. */
function sentences(value: unknown, max = 5): string[] {
  return arr(value)
    .filter((s): s is string => typeof s === "string" && s.trim() !== "")
    .slice(0, max)
    .map((s) => s.slice(0, 1000));
}

/** The words, compared as a person reads them (case, spacing and a closing full stop aside). */
const sameWords = (v: unknown): string => (typeof v === "string" ? v.trim().replace(/\s+/g, " ").replace(/[.\s]+$/, "").toLowerCase() : "");

/**
 * The words behind a stop, each said once: a cause that repeats the reason (MACH often gives one cause
 * whose detail is the reason itself), or another cause, is left out, so no sentence reads twice.
 */
function details(situation: Record<string, unknown>): UncheckedText[] {
  const raw: unknown[] = [];
  for (const r of arr(situation.approval_reasons)) raw.push(r);
  for (const c of arr(situation.causes).slice(0, 5)) {
    const cause = obj(c);
    raw.push(cause.detail ?? cause.rule);
  }
  raw.push(obj(situation.parked).reason);
  const said = new Set([sameWords(situation.reason), sameWords(situation.summary), sameWords(situation.title)].filter(Boolean));
  const out: UncheckedText[] = [];
  raw.forEach((v, i) => {
    const key = sameWords(v);
    if (!key || said.has(key)) return;
    said.add(key);
    const t = unchecked(v, FIELD.detail, i < arr(situation.approval_reasons).length ? 200 : 300);
    if (t) out.push(t);
  });
  return out;
}

/** `situation.merge_retry.tests`: the tests that failed twice at the merge, outside the ticket's files, as the runner named them (data). */
function retryTests(situation: Record<string, unknown>): UncheckedText[] {
  return arr(obj(situation.merge_retry).tests)
    .slice(0, 10)
    .map((x) => unchecked(x, FIELD.mergeRetryTest, 200))
    .filter((x): x is UncheckedText => x !== null);
}

/** The words for a parked ticket in our own voice; MACH's sentence (it quotes the person) is shown apart, as their words. */
export const PARKED_SUMMARY = "A person parked this ticket. Nothing starts it again until a person takes it up.";

/** One ticket of MACH's list, read tolerantly; null without an ID. */
function readNeedTicket(t: unknown): NeedTicket | null {
    const item = obj(t);
    const ticketId = str(item.ticket_id);
    if (!ticketId || !TICKET.test(ticketId)) return null;
    const situation = obj(item.situation);
    return {
      ticketId,
      state: str(item.state) ?? "",
      summary: str(situation.summary) ?? "This ticket waits for a person.",
      stage: str(situation.stage),
      title: unchecked(situation.title, FIELD.title, 120),
      // The reason, unless it only repeats MACH's summary above it.
      reason: sameWords(situation.reason) && sameWords(situation.reason) === sameWords(situation.summary) ? null : unchecked(situation.reason, FIELD.reason, 300),
      // The tests that failed twice at the merge are shown with the words behind the stop, as the runner named them.
      details: [...details(situation), ...retryTests(situation)],
      note: str(situation.note)?.slice(0, 600) ?? null,
      showFirst: arr(item.show_first).filter((p): p is string => typeof p === "string" && !p.startsWith("/") && !p.includes("..")),
      options: orderedOptions(arr(item.options).map(readOption).filter((o): o is NeedOption => o !== null)),
      decideCommand: str(item.decide_command) ?? `/mach decide ${ticketId}`,
      questions: arr(item.questions)
        .map((q) => obj(q))
        .filter((q) => typeof q.n === "number" && Number.isInteger(q.n) && q.n > 0)
        .map((q) => ({ n: q.n as number, text: unchecked(q.text, FIELD.question, 300), followUp: unchecked(q.follow_up, FIELD.question, 300) })),
      warnings: sentences(item.warnings),
      stopped: readStopped(situation.stopped),
      question: unchecked(situation.question, FIELD.workerQuestion, 4000),
      issue: readIssue(situation.issue),
      unproven: arr(situation.unproven).filter((x): x is string => typeof x === "string" && SAFE_ID.test(x)).slice(0, 60),
      mergeRetryTests: retryTests(situation),
      reviewCount: typeof situation.review_by_count === "number" && Number.isInteger(situation.review_by_count) && situation.review_by_count >= 0 ? Math.min(situation.review_by_count, 99) : null,
      pullRequest: pullRequestOf(situation.pull_request),
      sizeWords: str(obj(situation.size).words)?.slice(0, 400) ?? null,
      planSizeWords: str(obj(situation.plan_size).said)?.slice(0, 400) ?? null,
      split: readSplit(situation.split),
    };
}

/**
 * A parked ticket of MACH's list (0.37.0): its sentence names who parked it and quotes their words, so it is
 * shown as their words (free text), never as MACH's own; our own summary says what parking means.
 */
function readParkedTicket(t: unknown): NeedTicket | null {
  const need = readNeedTicket(t);
  if (!need) return null;
  const situation = obj(obj(t).situation);
  return { ...need, state: "parked", summary: PARKED_SUMMARY, reason: unchecked(situation.summary, FIELD.parkedSummary, 1000) };
}

/**
 * What a parked ticket's panel already says (who parked it, when, their words, its title), so its decision part
 * shows only the choices (Unpark first): every sentence once.
 */
export function parkedSaid(need: NeedTicket): string[] {
  return [need.summary, need.reason ? uncheckedView(need.reason).full : null, need.title ? uncheckedView(need.title).full : null].filter((x): x is string => x !== null);
}

/** `/api/v1/needs` `data`, read tolerantly: a ticket without an ID or a usable option list is left out. */
export function readNeeds(data: unknown): NeedsList {
  const d = obj(data);
  const tickets = arr(d.tickets).map(readNeedTicket).filter((t): t is NeedTicket => t !== null);
  const parked = arr(d.parked).map(readParkedTicket).filter((t): t is NeedTicket => t !== null);
  const landed = arr(d.landed).map(readNeedTicket).filter((t): t is NeedTicket => t !== null && t.state === "landed");
  const at = str(d.read_at);
  const read = d.read !== false;
  return { tickets, parked, landed, readAt: at && Number.isFinite(Date.parse(at)) ? Date.parse(at) : null, ...(read ? {} : { read: false, reason: str(d.reason)?.slice(0, 600) ?? null }) };
}

/** What the observer answered for one decision (`decide do`, without the person's name). */
export interface Decided {
  readonly ticketId: string | null;
  readonly option: string | null;
  readonly done: boolean;
  readonly inConversation: boolean;
  /** MACH's sentence: what is true now. */
  readonly now: string | null;
  /** For an option that needs a conversation: why, and the command. */
  readonly why: string | null;
  readonly command: string | null;
  readonly note: string | null;
  /** Why no Factory carries it on now ("No Factory is running here. ..."), when that is so. */
  readonly whyNot: string | null;
  readonly supervisor: "started" | "woken" | "none" | null;
  /** MACH's sentences recorded with the decision, such as another worker that may still be on the ticket. */
  readonly warnings: readonly string[];
  /**
   * Another person's decision on this ticket came first and made this one moot. Nothing was recorded, and it is not a
   * refusal: `now` says what was decided, when, and what the ticket waits for now (information, not an error).
   */
  readonly alreadyDecided: boolean;
  /** The step was taken from the other worker. */
  readonly tookOver: boolean;
}

export function readDecided(data: unknown): Decided {
  const d = obj(data);
  const sup = d.supervisor === "started" || d.supervisor === "woken" || d.supervisor === "none" ? d.supervisor : null;
  return {
    warnings: sentences(d.warnings),
    alreadyDecided: d.already_decided === true && d.done !== true,
    tookOver: d.took_over === true,
    ticketId: str(d.ticket_id),
    option: str(d.option),
    done: d.done === true,
    inConversation: d.in_conversation === true,
    now: str(d.now),
    why: str(d.why),
    command: str(d.command),
    note: str(d.note),
    whyNot: str(d.why_not),
    supervisor: sup,
  };
}

/** One answer being written: in the person's words, or left open. Nothing is chosen for them. */
export interface AnswerDraft {
  readonly mode: "answer" | "open" | null;
  readonly text: string;
}

/**
 * The answers to send, or what is still missing, in words. Every question is answered or left open, and at
 * least one answered (MACH's own rule, mach decide do answers). The person's words are sent as written.
 */
export function answersPayload(questions: readonly NeedQuestion[], drafts: Readonly<Record<number, AnswerDraft>>): { readonly answers: NonNullable<DecisionBody["answers"]> | null; readonly problem: string | null } {
  const out: ({ readonly n: number; readonly answer: string } | { readonly n: number; readonly leave_open: true })[] = [];
  const missing: number[] = [];
  for (const q of questions) {
    const d = drafts[q.n];
    if (d?.mode === "open") out.push({ n: q.n, leave_open: true });
    else if (d?.mode === "answer" && d.text.trim() !== "") out.push({ n: q.n, answer: d.text });
    else missing.push(q.n);
  }
  if (missing.length > 0) {
    return { answers: null, problem: `Answer question${missing.length > 1 ? "s" : ""} ${missing.join(", ")}, or leave ${missing.length > 1 ? "them" : "it"} open.` };
  }
  if (out.every((a) => "leave_open" in a)) return { answers: null, problem: "Answer at least one question: with every one left open, nothing would change." };
  return { answers: out, problem: null };
}

/** The body for one decision. A name only when the person gave one (else MACH records Git's user name); a reason only where asked for. */
export function decisionBody(
  option: NeedOption,
  input: {
    readonly name: string;
    readonly reason: string;
    readonly testCmd: string;
    readonly answers?: DecisionBody["answers"] | null;
    readonly takes?: Readonly<Partial<Record<TakesName, string>>>;
    readonly checks?: readonly string[];
    /** The person ticked "Use the review on the pull request" (an option that takes from_pr). */
    readonly fromPR?: boolean;
  },
): DecisionBody {
  const name = input.name.trim();
  // An optional input is sent only when the option takes it and the person wrote something, as written.
  const taken: Partial<Record<TakesName, string>> = {};
  for (const key of option.takes) {
    const v = input.takes?.[key] ?? "";
    if (v.trim()) taken[key] = v.slice(0, TAKES_WORDS[key].max);
  }
  const fromPR = option.fromPR && input.fromPR === true;
  return {
    ...(name ? { by: name } : {}),
    // With the review on the pull request as the findings, the reason is optional: sent only when written.
    ...(option.needsReason && !(fromPR && input.reason.trim() === "") ? { reason: input.reason } : {}),
    ...(fromPR ? { from_pr: true } : {}),
    ...(option.needsTestCommand ? { test_cmd: input.testCmd.trim() } : {}),
    ...(option.needsAnswers && input.answers ? { answers: input.answers } : {}),
    ...(option.needsChecks ? { checks: [...(input.checks ?? [])] } : {}),
    ...taken,
  };
}

/** What is still missing before a decision can be sent, in words; null when nothing is. */
export function missingInput(option: NeedOption, input: { readonly reason: string; readonly testCmd: string; readonly checks?: readonly string[]; readonly fromPR?: boolean }): string | null {
  if (option.needsChecks && (input.checks ?? []).length === 0) return "Choose the checks that are proven after release.";
  const fromPR = option.fromPR && input.fromPR === true;
  if (option.needsReason && option.fromPR && !fromPR && input.reason.trim() === "") return FROM_PR_MISSING;
  if (option.needsReason && !fromPR && input.reason.trim() === "") return option.key === "answer" ? "Write your answer, in your own words." : "Write your reason, in your own words.";
  if (option.needsTestCommand && input.testCmd.trim() === "") return "Write the command that runs the tests.";
  return null;
}

/** The box beside the reason for an option that takes from_pr (0.51.0). */
export const FROM_PR_WORDS = {
  label: "Use the review on the pull request",
  hint: "MACH reads the reviews and line comments on the ticket's pull request and gives them to the builder as findings. Your reason is then optional.",
} as const;

/** What is missing for such an option with neither a reason nor the review. */
export const FROM_PR_MISSING = "Write your reason, or use the review on the pull request.";

/**
 * Who asked for changes on the pull request, without names (the observer never serves them): "A person asked for
 * changes on the pull request." or "3 people asked ..."; null when MACH says nothing of a review.
 */
export function reviewWords(need: Pick<NeedTicket, "state" | "reviewCount">): string | null {
  const n = need.reviewCount ?? null;
  if (n === null && need.state !== "changes-requested") return null;
  return n !== null && n > 1 ? `${n} people asked for changes on the pull request.` : "A person asked for changes on the pull request.";
}

/** The confirm dialog for a decision that cannot be undone: what will happen, and that it cannot be undone. */
export function confirmWords(ticket: string, option: NeedOption): { readonly title: string; readonly description: string; readonly verb: string; readonly tone: "primary" | "danger" } {
  switch (option.key) {
    case "approve":
      return { title: `Approve ${ticket}?`, description: `Your approval of ${ticket} is recorded, and the Factory carries it on: it merges or waits, as the project's merge settings say. An approval cannot be undone.`, verb: "Approve", tone: "primary" };
    case "merge":
      return { title: `Merge ${ticket}?`, description: `MACH merges ${ticket} into the main branch, and clean-up follows. A merge cannot be undone from here.`, verb: "Merge", tone: "primary" };
    case "abandon":
      // MACH's own sentence of what abandoning does (it says the work is deleted for good).
      return { title: `Abandon ${ticket}?`, description: option.does ? `${option.does} This cannot be undone.` : `MACH takes ${ticket} off the line and deletes its work, with your reason. This cannot be undone.`, verb: "Abandon", tone: "danger" };
    case "retry-merge":
      return { title: `Try the merge of ${ticket} again?`, description: `${option.does} A merge cannot be undone from here.`, verb: "Try the merge again", tone: "primary" };
    case "after-release":
      return {
        title: `Mark checks on ${ticket} proven after release?`,
        description: `${option.does} Your name and your reason are recorded with each one, and it cannot be undone from here.`,
        verb: "Mark them proven after release",
        tone: "primary",
      };
    case "merge-anyway":
      return {
        title: `Merge ${ticket} anyway?`,
        description: `A person's review on the pull request asked for changes. MACH merges it as it is, over that review, and records in the merge record that it was merged anyway and who had asked for changes. A merge cannot be undone from here.`,
        verb: "Merge anyway",
        tone: "primary",
      };
    case "take-over":
      // MACH's own sentence says what happens to the other worker, in the words of the take-over it carries out:
      // "the other worker stops at its next step", and "the Factory's run on it is ended" when it was a Factory run.
      return { title: `Take over ${ticket}?`, description: option.does, verb: "Take it over", tone: "primary" };
    default:
      if (option.takesOver) {
        return {
          title: `${option.label}: ${ticket}?`,
          description: `${option.does} Another worker holds this ticket's step, so MACH takes the step over as it records this: the other worker stops at its next step.`,
          verb: option.label,
          tone: "primary",
        };
      }
      return { title: `${option.label}: ${ticket}?`, description: `${option.does} This cannot be undone from here.`, verb: option.label, tone: "primary" };
  }
}

/** While another decision on the project is being recorded, a decision made here waits for it, and the page asks again by itself. */
export const WAITING_WORDS = "Recording after another decision finishes";

/** How often the page asks again while another decision is being recorded. */
export const RETRY_MS = 2000;

/** "for 12 s", "for 3 min 5 s": how long a decision made here has waited for another one, in the one duration format. */
export function waitedWords(ms: number): string {
  return `for ${durationWords(Math.max(0, ms))}`;
}

/** The sentence when something waits and no Factory runs here. */
export const NOT_RUNNING = "No Factory is running here. /mach pull in Claude Code carries it on.";

/**
 * The same, when a ticket stopped for a person is among them: true for it too, said in full. Starting the
 * Factory gives a ticket stopped for its rounds a fresh set of rounds; a decision made here first is
 * taken into account.
 */
export const NOT_RUNNING_STOPPED =
  "No Factory is running here. /mach pull in Claude Code starts it: it takes up each decision made here, and gives a ticket stopped for its rounds a fresh set of rounds, from the build step.";

/** "1 ticket is", "2 tickets are": tickets worked on in Claude Code with no supervisor. */
const workedWords = (n: number): string => (n === 1 ? "1 ticket is being worked in a Claude Code session" : `${n} tickets are being worked in Claude Code sessions`);

/**
 * The "Needs you" footer when no Factory supervisor runs here (MACH's `factory status`). `worked`: the
 * tickets a driver's fresh claim or an open run shows under way (the observer's status and records), so
 * the footer never says nothing runs beside a ticket at work in a Claude Code session.
 */
export function notRunningWords(stopped: boolean, worked: number): string {
  if (worked <= 0) return stopped ? NOT_RUNNING_STOPPED : NOT_RUNNING;
  const head = `No Factory supervisor is running here; ${workedWords(worked)}.`;
  return stopped
    ? `${head} /mach pull starts the Factory: it takes up each decision made here, and gives a ticket stopped for its rounds a fresh set of rounds, from the build step.`
    : `${head} /mach pull starts the Factory, which carries on the rest.`;
}

/** The stop's confirmation. */
export const STOP_WORDS = { title: "Stop the Factory?", description: "Stops the Factory's running work on this computer. /mach pull starts it again.", verb: "Stop the Factory" } as const;

/** How a running Factory was started, in words. */
export function startedWords(lifetime: "session" | "background" | null | undefined): string | null {
  return lifetime === "session" ? "with this Claude Code session" : lifetime === "background" ? "in the background" : null;
}

/** Where the person's name is kept in this browser. */
export const NAME_KEY = "mach.floor.name";

export function loadName(storage: Pick<Storage, "getItem"> | null | undefined): string {
  try {
    const v = storage?.getItem(NAME_KEY);
    return typeof v === "string" ? v.slice(0, 120) : "";
  } catch {
    return "";
  }
}

export function saveName(storage: Pick<Storage, "setItem" | "removeItem"> | null | undefined, name: string): void {
  try {
    const v = name.trim();
    if (v) storage?.setItem(NAME_KEY, v.slice(0, 120));
    else storage?.removeItem(NAME_KEY);
  } catch {
    // Storage refused: the name lasts for this visit.
  }
}
