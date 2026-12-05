/**
 * Who answered at a ticket's approval gate, by the name MACH recorded (the owner's decision of
 * 2026-11-29: the Floor names the person who approved or sent back a change).
 *
 * The events say "a person" only, by design. The name is in MACH's own record of the decision (the
 * ticket's decision files, or a merged ticket's change record), which the observer serves with the
 * ticket (`/api/v1/cells/{ticket}` `approvers`). The live source learns it for every ticket a person
 * answered (src/live/people.ts) and keeps it here; every view that names the person asks here, and
 * says "a person" only when no name is recorded or it could not be read. The simulation's own events
 * carry the name, so it needs nothing from here.
 *
 * Not part of the scene and never an event: a side table of names, keyed by ticket, with a version
 * so views re-render when a name arrives.
 */

export type ApprovalDecision = "approved" | "sent-back";

/** One person's answer, as the observer read it from MACH's records. */
export interface Approver {
  /** The judging round the record names (0 when it names none). */
  readonly round: number;
  /** k for a repeat of the round (round-N.k); 0 otherwise. */
  readonly repeat: number;
  readonly decision: ApprovalDecision;
  /** The name the person gave; null when none is recorded. */
  readonly by: string | null;
  /** Their note (an approval) or reason (a send-back), as served: free text, scrubbed and bounded. */
  readonly note: string | null;
  /** When MACH recorded it, Unix ms; null when not recorded. */
  readonly at: number | null;
}

/** The words for a person whose name is not recorded. */
export const A_PERSON = "a person";

const byTicket = new Map<string, readonly Approver[]>();
const listeners = new Set<() => void>();
let version = 0;

/** Bumped whenever a ticket's approvers change. */
export function peopleVersion(): number {
  return version;
}

export function subscribePeople(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Keeps a ticket's approvers as last read; notifies only when they changed. */
export function setApprovers(ticket: string, list: readonly Approver[]): void {
  const before = byTicket.get(ticket);
  if (before && JSON.stringify(before) === JSON.stringify(list)) return;
  byTicket.set(ticket, list);
  version += 1;
  for (const l of listeners) l();
}

/** Forget every name (a new source, or tests). */
export function clearApprovers(): void {
  if (!byTicket.size) return;
  byTicket.clear();
  version += 1;
  for (const l of listeners) l();
}

export function approversOf(ticket: string): readonly Approver[] {
  return byTicket.get(ticket) ?? [];
}

/**
 * The recorded answer for a ticket's round and decision: the latest of that round (a repeat after a
 * voided approval comes later), else, for an approval, the only approval recorded when the record
 * names no round (a change record).
 */
export function approverFor(ticket: string, round: number | null | undefined, decision: ApprovalDecision): Approver | null {
  const all = approversOf(ticket).filter((a) => a.decision === decision);
  if (!all.length) return null;
  const same = round ? all.filter((a) => a.round === round) : [];
  if (same.length) return same[same.length - 1]!;
  const unnumbered = all.filter((a) => a.round === 0);
  if (unnumbered.length) return unnumbered[unnumbered.length - 1]!;
  // No round to match: the latest answer of that kind.
  return round ? null : all[all.length - 1]!;
}

/**
 * The name of the person who gave that answer, or null when none is recorded: the observer's record
 * first, else the name the scene already holds (the simulation's events carry one); "a person" is never a name.
 */
export function approverName(ticket: string, round: number | null | undefined, decision: ApprovalDecision, recorded?: string | null): string | null {
  const found = approverFor(ticket, round, decision)?.by ?? null;
  if (found) return found;
  const own = recorded?.trim();
  return own && own.toLowerCase() !== A_PERSON ? own : null;
}

/** The person in a sentence: their name, or "a person" when none is recorded. */
export function personWords(name: string | null | undefined): string {
  return name?.trim() ? name.trim() : A_PERSON;
}

/** The same at the start of a sentence: "Sam Rivera", or "A person". */
export function PersonWords(name: string | null | undefined): string {
  const w = personWords(name);
  return w === A_PERSON ? "A person" : w;
}

/** Reads `/cells/{ticket}` `approvers` tolerantly; anything unreadable is left out. */
export function readApprovers(value: unknown): Approver[] | null {
  if (!Array.isArray(value)) return null;
  const out: Approver[] = [];
  for (const item of value) {
    if (!item || typeof item !== "object") continue;
    const r = item as Record<string, unknown>;
    const decision = r.decision === "approved" || r.decision === "sent-back" ? r.decision : null;
    if (!decision) continue;
    const at = typeof r.at === "string" ? Date.parse(r.at) : NaN;
    out.push({
      round: typeof r.round === "number" && Number.isInteger(r.round) && r.round >= 0 ? r.round : 0,
      repeat: typeof r.repeat === "number" && Number.isInteger(r.repeat) && r.repeat >= 0 ? r.repeat : 0,
      decision,
      by: typeof r.by === "string" && r.by.trim() ? r.by.trim().slice(0, 80) : null,
      note: typeof r.note === "string" && r.note.trim() ? r.note : null,
      at: Number.isFinite(at) ? at : null,
    });
  }
  return out;
}

// ---------------------------------------------------------------- who parked a ticket (0.37.0)

/**
 * A ticket a person parked, as MACH recorded it in the ticket's cell.json and the observer serves it with the
 * ticket (`/api/v1/cells/{ticket}` `parked`): who, by the name MACH recorded, when, from where, the stage it
 * was at, and the person's own words. The event (ticket.parked) carries codes only; this is where the name
 * and the words are. The words are free text: every view shows them as a quotation, never as a label.
 */
export interface ParkedRecord {
  readonly by: string | null;
  /** Unix ms; null when not recorded. */
  readonly at: number | null;
  readonly why: string | null;
  readonly via: "terminal" | "floor" | null;
  readonly stage: string | null;
}

const parkedByTicket = new Map<string, ParkedRecord | null>();

/** Keeps a ticket's parking record as last read (null: the ticket's reply says it is not parked). */
export function setParkedRecord(ticket: string, record: ParkedRecord | null): void {
  const before = parkedByTicket.get(ticket);
  if (before !== undefined && JSON.stringify(before) === JSON.stringify(record)) return;
  parkedByTicket.set(ticket, record);
  version += 1;
  for (const l of listeners) l();
}

/** The parking record last read for a ticket; undefined when none was read, null when it was read and says not parked. */
export function parkedRecordOf(ticket: string): ParkedRecord | null | undefined {
  return parkedByTicket.get(ticket);
}

/** Forget every parking record (a new source, or tests). */
export function clearParkedRecords(): void {
  if (!parkedByTicket.size) return;
  parkedByTicket.clear();
  version += 1;
  for (const l of listeners) l();
}

/** Reads `/cells/{ticket}` `parked` tolerantly: null when absent or unreadable. */
export function readParkedRecord(value: unknown): ParkedRecord | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const r = value as Record<string, unknown>;
  const at = typeof r.at === "string" ? Date.parse(r.at) : NaN;
  const text = (v: unknown, max: number): string | null => (typeof v === "string" && v.trim() ? v.trim().slice(0, max) : null);
  return {
    by: text(r.by, 80),
    at: Number.isFinite(at) ? at : null,
    why: text(r.why, 2000),
    via: r.via === "terminal" || r.via === "floor" ? r.via : null,
    stage: typeof r.stage === "string" && /^[a-z-]{1,30}$/.test(r.stage) ? r.stage : null,
  };
}

// ---------------------------------------------------------------- why a ticket's tier is what it is (0.50.0)

/**
 * Why a ticket's risk tier is what it is, as MACH recorded it in the ticket's cell.json (`risk_reason`, and a person's
 * decisions in `risk_by_person`) and the observer serves it with the ticket (`/api/v1/cells/{ticket}`). The reason and
 * the person's words are free text: scrubbed and bounded by the observer, shown as said, never as a label. A ticket
 * from before 0.50.0 has none; it is read as null and every view says what it said before.
 */
export interface RiskWhy {
  /** The tier the reason is for ("High", "Medium", "Low"); null when not recorded. */
  readonly tier: string | null;
  /** The rule's reason in its own words; null when none is recorded. */
  readonly reason: string | null;
  /** What set the tier: "grooming", "plan", "scan-floor" or "person"; null when not recorded. */
  readonly setBy: string | null;
  /** The file whose rule decided, when one did. */
  readonly file: string | null;
  /** The latest person's decision on the tier; null when no person decided. */
  readonly person: RiskByPerson | null;
}

/** A person's decision on a ticket's tier. */
export interface RiskByPerson {
  readonly by: string | null;
  readonly from: string | null;
  readonly to: string | null;
  readonly why: string | null;
  /** A later plan or grooming raised the tier above what the person lowered it from, so their decision no longer holds. */
  readonly lapsed: boolean;
}

const riskByTicket = new Map<string, RiskWhy | null>();

const TIER = /^(High|Medium|Low)$/;

/** Reads `/cells/{ticket}` `risk_reason` and `risk_by_person` tolerantly: null when neither holds anything readable. */
export function readRiskWhy(reason: unknown, byPerson: unknown): RiskWhy | null {
  const text = (v: unknown, max: number): string | null => (typeof v === "string" && v.trim() ? v.trim().slice(0, max) : null);
  const tier = (v: unknown): string | null => (typeof v === "string" && TIER.test(v) ? v : null);
  const r = reason && typeof reason === "object" && !Array.isArray(reason) ? (reason as Record<string, unknown>) : null;
  const people = Array.isArray(byPerson) ? byPerson.filter((p): p is Record<string, unknown> => !!p && typeof p === "object" && !Array.isArray(p)) : [];
  const last = people.length ? people[people.length - 1] : null;
  const person: RiskByPerson | null = last ? { by: text(last.by, 80), from: tier(last.from), to: tier(last.to), why: text(last.why, 2000), lapsed: last.lapsed === true } : null;
  if (!r && !person) return null;
  const setBy = r && typeof r.set_by === "string" && /^(grooming|plan|scan-floor|person)$/.test(r.set_by) ? r.set_by : null;
  return { tier: tier(r?.tier), reason: text(r?.reason, 600), setBy, file: text(r?.file, 300), person };
}

/** Keeps why a ticket's tier is what it is, as last read (null: its reply holds no such record). */
export function setRiskWhy(ticket: string, why: RiskWhy | null): void {
  const before = riskByTicket.get(ticket);
  if (before !== undefined && JSON.stringify(before) === JSON.stringify(why)) return;
  riskByTicket.set(ticket, why);
  version += 1;
  for (const l of listeners) l();
}

/** Why a ticket's tier is what it is, as last read; undefined when nothing was read, null when the reply holds none. */
export function riskWhyOf(ticket: string): RiskWhy | null | undefined {
  return riskByTicket.get(ticket);
}

/** Forget every risk record (a new source, or tests). */
export function clearRiskWhy(): void {
  if (!riskByTicket.size) return;
  riskByTicket.clear();
  version += 1;
  for (const l of listeners) l();
}
