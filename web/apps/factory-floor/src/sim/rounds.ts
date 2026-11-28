/**
 * A ticket's judging rounds, read once for every view: the round a person reads now, whether another
 * round follows, and the rounds since a person last started or carried the work on.
 *
 * The records number each round from the ticket's start (the lifecycle's `round`, build.json's loop + 1).
 * The build station records when a person changes the rounds (skills/intent/scripts/rounds.py): a
 * carry-on of a stopped ticket ("carried-on-by-person": by a person's decision, one more round; by a
 * person starting the Factory, a fresh set) or a fresh count ("rounds-reset", a person started the
 * Factory). Each says the limit in force (`max_rounds`), the rounds that no longer count (`rounds_base`)
 * and the number of the round it carries on with (`round_number`).
 *
 * A person reads a round as a plain number counted from the last time a person started or carried the
 * work on: the round that carries on reads "Round 1", whatever came before. There is no "of N": the
 * limit is MACH's business, and a person carrying the work on sets it again. Without such a record the
 * round reads as recorded. The limit (`roundLimit`) is still read, only to know whether another round
 * follows. Nothing here is estimated.
 */
import { MAX_ROUNDS } from "./vocabulary";
import type { CarriedOnState, CellState } from "./model";

type RoundCell = Pick<CellState, "round" | "stage"> & { readonly roundMax?: number | null; readonly roundBase?: number | null; readonly carriedOn?: readonly CarriedOnState[] };

/** The rounds that no longer count against the limit (a person started the Factory); 0 when none. */
export function roundBase(cell: RoundCell): number {
  return Math.max(0, cell.roundBase ?? 0);
}

/** The round limit in force: the recorded one, else the configured one; never below a round that really started. */
export function roundLimit(cell: RoundCell): number {
  return Math.max(cell.roundMax ?? MAX_ROUNDS, cell.round - roundBase(cell));
}

/** The rounds a person changing them leaves behind: the round it carries on with reads 1. */
function restartOf(c: Pick<CarriedOnState, "number" | "base">): number {
  return Math.max(0, c.number !== null ? c.number - 1 : (c.base ?? 0));
}

/** The rounds before the last time a person started or carried the work on (at or before `at`, if given); 0 when none. */
export function restartBase(cell: RoundCell, at?: number): number {
  let base = at === undefined ? roundBase(cell) : 0;
  for (const c of carryOns(cell)) {
    if (at !== undefined && c.at > at) break;
    base = restartOf(c);
  }
  return Math.max(0, base);
}

/** A recorded round's number less the rounds that no longer count against the limit; null for a round of an earlier set. */
export function shownRound(cell: RoundCell, round: number): number | null {
  const shown = round - roundBase(cell);
  return shown >= 1 ? shown : null;
}

/** A recorded round as a person reads it now (counted from the last time a person carried the work on), or null for a round before that. */
export function roundShown(cell: RoundCell, round: number): number | null {
  const shown = round - restartBase(cell);
  return shown >= 1 ? shown : null;
}

/** The round a person reads now: counted from the last time a person started or carried the work on, never below 1. */
export function roundNow(cell: RoundCell): number {
  return Math.max(1, cell.round - restartBase(cell));
}

/** When a person last started or carried the work on, or null when no record says one did. */
export function carriedOnAt(cell: RoundCell): number | null {
  const all = carryOns(cell);
  return all.length ? all[all.length - 1]!.at : null;
}

/**
 * Whether a record belongs to this run: at or after the last time a person started or carried the
 * work on (all records when none did). A refusal or a failure from the run before says nothing of now.
 */
export function inThisRun(cell: RoundCell, at: number): boolean {
  const since = carriedOnAt(cell);
  return since === null || at >= since;
}

/** "Round 1": the round in force, with no limit after it. */
export function roundWords(cell: RoundCell): string {
  return `Round ${roundNow(cell)}`;
}

/** This round is the last the limit allows: another failure stops the ticket for a person. */
export function lastRound(cell: RoundCell): boolean {
  return cell.round - roundBase(cell) >= roundLimit(cell);
}

/** A recorded round as a person read it when it ran (`at`: when it started): counted from the last carry-on then, never below 1. */
export function roundAt(cell: RoundCell, round: number, at?: number): number {
  return Math.max(1, round - restartBase(cell, at));
}

/** Stopped by the line (the round limit, or a stop for a person): no next round runs without a person. */
export function stoppedForPerson(cell: Pick<CellState, "stage">): boolean {
  return cell.stage === "blocked";
}

/**
 * The round, as a person reads it, that a failed judging round (its recorded number) sends the work back
 * to, or null when none follows: the failed round was the last of the limit, or the ticket is stopped
 * for a person.
 */
export function nextRoundAfter(cell: RoundCell, failedRound: number): number | null {
  if (stoppedForPerson(cell)) return null;
  const next = failedRound + 1 - roundBase(cell);
  return next >= 1 && next <= roundLimit(cell) ? Math.max(1, failedRound + 1 - restartBase(cell)) : null;
}

/** The records of a person changing the rounds, oldest first. */
export function carryOns(cell: RoundCell): readonly CarriedOnState[] {
  return cell.carriedOn ?? [];
}

/**
 * The rounds as the panels list them: only the rounds since a person last started or carried the work
 * on, numbered from 1 (`reads`), each with its verification and review, in the order they happened.
 * That carry-on leads the list, so a person sees why the count starts again. Rounds from before it
 * (an earlier run, hours or days ago) are not listed.
 */
export type RoundGroup<V, R> =
  | { readonly kind: "round"; readonly key: string; readonly round: number; readonly reads: number; readonly verification: V | null; readonly review: R | null }
  | { readonly kind: "carried-on"; readonly key: string; readonly carry: CarriedOnState };

export function roundGroups<V extends { readonly round: number; readonly startedAt: number }, R extends { readonly round: number; readonly startedAt: number }>(
  cell: RoundCell & { readonly verifications: readonly V[]; readonly reviews: readonly R[] },
): RoundGroup<V, R>[] {
  const from = restartBase(cell);
  const rounds = new Map<number, { at: number; verification: V | null; review: R | null }>();
  const put = (round: number, at: number, set: (g: { verification: V | null; review: R | null }) => void) => {
    if (round <= from) return;
    const g = rounds.get(round) ?? { at, verification: null, review: null };
    g.at = Math.min(g.at, at);
    set(g);
    rounds.set(round, g);
  };
  for (const v of cell.verifications) put(v.round, v.startedAt, (g) => (g.verification = v));
  // The first review of a round is the round's own; a repeat (no judging round used) does not replace it.
  for (const r of cell.reviews) put(r.round, r.startedAt, (g) => (g.review = g.review ?? r));
  const out: (RoundGroup<V, R> & { readonly order: number })[] = [...rounds.entries()].map(([round, g]) => ({
    kind: "round" as const,
    key: `round/${round}`,
    round,
    reads: round - from,
    verification: g.verification,
    review: g.review,
    order: g.at,
  }));
  const all = carryOns(cell);
  const carry = all[all.length - 1];
  if (carry) out.push({ kind: "carried-on", key: `carry/${all.length - 1}`, carry, order: Number.NEGATIVE_INFINITY });
  return out.sort((a, b) => a.order - b.order).map(({ order: _order, ...g }) => g as RoundGroup<V, R>);
}

/** What a person's change to the rounds was, in a few words. */
export function carriedOnTitle(c: Pick<CarriedOnState, "outcome" | "by">): string {
  if (c.outcome === "rounds-reset") return "A fresh set of rounds";
  return c.by === "person-start" ? "Carried on, with a fresh set of rounds" : "Carried on, with one more round";
}

/** The words for one record: who changed the rounds, and that the count starts again. */
export function carriedOnWords(c: Pick<CarriedOnState, "outcome" | "by">): string {
  const next = " Its rounds count from 1 again.";
  if (c.outcome === "rounds-reset") return `A person started work on it again, which gave it a fresh set of rounds.${next}`;
  if (c.by === "person-start") return `A person started work on it again, which gave it a fresh set of rounds and carried it on from the build step.${next}`;
  if (c.by === "person-decision") return `A person carried it on with a fix, which gave it one more round.${next}`;
  return `A person carried it on.${next}`;
}
