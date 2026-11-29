/**
 * How fresh the page is (the top bar's freshness, beside the connection badge), and the tickets on
 * this computer the page does not show. Pure: words and thresholds, tested in plain node
 * (test/floor-freshness.test.mjs).
 *
 * Freshness is the age of the newest record the page has received (its own time, not when it
 * arrived), in words that follow the clock: "last record 12 s ago", "last record 3 min ago". While a
 * ticket is at work the Factory records something every few seconds to minutes: a station entering
 * or leaving, each build task, each verification check, each review verdict. The longest normal
 * silence is one build task or one check, which is minutes; ten minutes with nothing while a ticket
 * is at work is longer than any of them, so the words turn to the warning tone then. That is a fact
 * to look at, never a verdict: the page does not say anything stopped. With no ticket at work there
 * is nothing to expect, so it says so ("no ticket at work") and never warns.
 */
import type { CellState, Scene } from "../sim";
import { finishedAt, ticketNow } from "../sim";
import { wallMoment } from "./time";
import { ageWords as sharedAgeWords } from "@mach/ui/datetime";

/** Past this age of the newest record, while a ticket is at work, the freshness turns to the warning tone. */
export const STALE_RECORD_MS = 10 * 60_000;

/** An age in one unit, the largest that fits: "12 s", "3 min", "2 h", "4 d"; under a second, null ("just now"). */
export function ageWords(ms: number): string | null {
  const s = Math.floor(Math.max(0, ms) / 1000);
  if (s < 1) return null;
  if (s < 60) return `${s} s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h} h`;
  return `${Math.floor(h / 24)} d`;
}

/** "12 s ago", "3 min ago", "17 d ago", or "just now": the shared rule for ages (@mach/ui/datetime). */
export function agoWords(ms: number): string {
  return sharedAgeWords(ms);
}


/**
 * The exact moment, in full, in the person's locale and time zone, with the zone (the shared formatter):
 * "Tuesday 24 November 2026, 14:00:05 GMT". The name is older than the rule: it is no longer UTC.
 */
export function exactUtc(t: number): string {
  return wallMoment(Math.max(0, t), "second").exact;
}

/**
 * Whether a ticket is at work: it is in the line (cleanup has not closed it) and a station visit is
 * open that is not a person's approval. A ticket waiting for a person, held for a place or between
 * steps records nothing until it moves, so it is not counted.
 */
export function atWork(cell: Pick<CellState, "visits" | "archived" | "runRecord" | "station">): boolean {
  if (finishedAt(cell) !== null) return false;
  const last = cell.visits[cell.visits.length - 1];
  return Boolean(last && last.leftAt === null && last.station !== "human-approval");
}

/**
 * The tickets at work in a scene, as every count says it (sim/now.ts ticketNow `working`): a ticket
 * whose records have gone quiet with no Factory running is at work at the last record, not now.
 */
export function ticketsAtWork(scene: Scene): string[] {
  return Object.values(scene.cells)
    .filter((c) => atWork(c) && ticketNow(scene, c).state === "working")
    .map((c) => c.ticketId)
    .sort();
}

export interface Freshness {
  /** The words shown: "last record 12 s ago", "no ticket at work", "no record received yet". */
  readonly text: string;
  readonly tone: "neutral" | "warning";
  /** The newest record's time (for the exact moment), or null when none has been received. */
  readonly at: number | null;
  /** The accessible name and tooltip: the words and the exact moment. */
  readonly full: string;
  /** No Factory runs and the records are quiet: nothing is expected, so nothing is "arriving again". */
  readonly still?: boolean;
}

/**
 * The freshness words at `now` (Unix ms): the newest record's age, the warning tone past
 * STALE_RECORD_MS while `working` tickets are at work, "no ticket at work" when none is.
 */
export function freshnessOf(newest: number | null, now: number, working: number, still = false): Freshness {
  const exact = newest !== null ? exactUtc(newest) : null;
  const last = newest !== null ? `last record ${agoWords(now - newest)}` : null;
  // No Factory runs here and nothing has been recorded for a while (sim/now.ts quietAt): the age of
  // the last record, and nothing said to be at work.
  if (still && last) {
    return { text: last, tone: "neutral", at: newest, full: `${last[0]!.toUpperCase()}${last.slice(1)}, ${exact}. No Factory supervisor is running now.`, still: true };
  }
  if (working === 0) {
    return { text: "no ticket at work", tone: "neutral", at: newest, full: `No ticket at work. ${last ? `The ${last}, ${exact}.` : "No record received yet."}` };
  }
  if (newest === null) return { text: "no record received yet", tone: "neutral", at: null, full: "No record received yet." };
  const old = now - newest > STALE_RECORD_MS;
  const at = `${working} ticket${working === 1 ? "" : "s"} at work`;
  return {
    text: last as string,
    tone: old ? "warning" : "neutral",
    at: newest,
    full: `${(last as string)[0]!.toUpperCase()}${(last as string).slice(1)}, ${exact}; ${at}.${old ? ` Nothing has been recorded for over ${STALE_RECORD_MS / 60_000} minutes while a ticket is at work.` : ""}`,
  };
}

/** What the page announces when the freshness tone changes (polite, once per change), or null for no change worth saying. */
export function freshnessAnnouncement(before: Freshness["tone"] | null, now: Freshness): string | null {
  if (before === null || before === now.tone) return null;
  // Learning that no Factory runs is not records arriving: nothing is announced.
  if (now.still) return null;
  if (now.tone === "warning") return `Nothing recorded for over ${STALE_RECORD_MS / 60_000} minutes while a ticket is at work.`;
  return now.text === "no ticket at work" ? "No ticket at work." : "Records are arriving again.";
}

/**
 * How many tickets MACH's records or the observer's status show under way (a ticket at work by its
 * records, as every count says it, or one a driver holds a fresh claim on): with no Factory supervisor,
 * these are being worked in a Claude Code session. The store's state in, a number out (a stable selector).
 */
export function ticketsUnderWay(s: { readonly log: { sceneAt(t: number): Scene }; readonly now: number; readonly factoryStatus: { readonly claims?: readonly { readonly ticketId: string }[] | null } | null }): number {
  const under = new Set(ticketsAtWork(s.log.sceneAt(s.now)));
  for (const c of s.factoryStatus?.claims ?? []) under.add(c.ticketId);
  return under.size;
}
