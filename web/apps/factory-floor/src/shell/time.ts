/**
 * Time in words for the shell: the time base (scenario or wall clock), time codes, dates and durations.
 * No grammar import, so the words are tested in plain node (test/m62-recheck-fixes.test.mjs).
 *
 * One moment format and one duration format for the whole Factory Floor, both from the shared
 * formatter (@mach/ui/datetime): a moment to the minute, with its day first ("Today 07:29 AM", "28 Nov
 * 07:29 AM", the clock in the person's own locale), to the second only in a list of records where
 * their order matters; a duration with a unit on every number ("5 h 54 min"). test/one-time-format
 * fails on a time or duration any screen prints another way.
 */
/**
 * What a time `t` means, set once by the app when it chooses its source (App.tsx):
 * - `scenario`: the simulation's ms from the scenario start, printed as a time code (mm:ss);
 * - `wall`: real history's `order_ms` (Unix ms), printed as a moment with its date, in the person's
 *   locale and time zone ("Today 14:53"; see `wallMoment`).
 * Only one source is shown at a time, so one module-wide base is enough and every caller of
 * `timecode` prints the right kind of time without being told.
 */
import { dayWords, durationWords, momentWords, spanWords, type MomentWords, type Precision } from "@mach/ui/datetime";

export type TimeBase = "scenario" | "wall";
let timeBase: TimeBase = "scenario";
export function setTimeBase(base: TimeBase): void {
  timeBase = base;
}
export function getTimeBase(): TimeBase {
  return timeBase;
}

const pad2 = (n: number) => String(n).padStart(2, "0");

/** Wall-clock UTC of a Unix ms time: HH:MM:SS (with tenths: HH:MM:SS.s). Not for a screen: tests and ids only. */
export function utcClock(t: number, tenths = false): string {
  const d = new Date(Math.max(0, t));
  const base = `${pad2(d.getUTCHours())}:${pad2(d.getUTCMinutes())}:${pad2(d.getUTCSeconds())}`;
  return tenths ? `${base}.${Math.floor(d.getUTCMilliseconds() / 100)}` : base;
}

/** The UTC date of a Unix ms time, in words: 12 Nov 2026. Not for a screen: tests and ids only. */
export function utcDate(t: number): string {
  const d = new Date(Math.max(0, t));
  return `${d.getUTCDate()} ${["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"][d.getUTCMonth()]} ${d.getUTCFullYear()}`;
}

/**
 * A real-history moment in words, with its date, in the person's locale and time zone (the shared
 * formatter, @mach/ui/datetime), the day first: "Today 14:53", "Yesterday 08:02 PM", "24 Nov 20:02",
 * with the full moment and zone in `exact` and its age when older (`age`, "3 d ago"). To the minute;
 * to the second only in a list of records, where their order matters.
 */
export function wallMoment(t: number, precision: Precision = "minute", now?: number): MomentWords {
  return momentWords(t, { precision, dayFirst: true, ...(now !== undefined ? { now } : {}) });
}

/** A day alone, the day first, in the person's zone: "24 Nov" ("24 Nov 2025" in another year). */
export function wallDay(t: number): string {
  return dayWords(t, { dayFirst: true });
}

/**
 * A moment: for real history, with its date ("Today 14:53"; "Today 14:53:26" with `seconds`, in a
 * list of records); in the Simulation, its scenario code, mm:ss from the scenario start.
 */
export function timecode(t: number, seconds = false): string {
  if (timeBase === "wall") return wallMoment(t, seconds ? "second" : "minute").text;
  return scenarioCode(t);
}

/** As `timecode`, worded for inside a sentence: "since today 14:53". */
export function timecodeInline(t: number, seconds = false): string {
  if (timeBase === "wall") return wallMoment(t, seconds ? "second" : "minute").inline;
  return scenarioCode(t);
}

/**
 * A span of two moments, the second one without its day when it is the same day ("Today 14:53 to
 * 14:55"); the Simulation's two time codes. `toPrefix` goes before the second ("at most ").
 */
export function spanCode(from: number, to: number, toPrefix = "", seconds = false): string {
  if (timeBase !== "wall") return `${scenarioCode(from)} to ${toPrefix}${scenarioCode(to)}`;
  const precision: Precision = seconds ? "second" : "minute";
  const words = spanWords(from, to, { precision, dayFirst: true });
  const head = `${wallMoment(from, precision).text} to `;
  return `${head}${toPrefix}${words.slice(head.length)}`;
}

/** The Simulation's moment: mm:ss from the scenario start ("04:12"), the one form it has. */
function scenarioCode(t: number): string {
  const total = Math.floor(Math.max(0, t) / 1000);
  return `${pad2(Math.floor(total / 60))}:${pad2(total % 60)}`;
}

/**
 * A duration in plain words, the one format of the Factory Floor (the shared formatter,
 * @mach/ui/datetime `durationWords`): 48 s, 4 min 12 s, 1 h 3 min, 1 h, 1 d 15 h, 2 d. Two units at
 * most, each with its unit, the smaller left out when it is zero.
 */
export function duration(ms: number): string {
  return durationWords(ms);
}

/** Whether a real-history time is a moment at all (Unix ms below a day is none: nothing is known yet, never 1970). */
export function isMoment(t: number | null | undefined): t is number {
  return typeof t === "number" && t > 86_400_000;
}
