/**
 * A figure's definition in a person's words (the pop-up behind every number in Analytics): what it
 * measures, what it counts, over what period, and why some members were left out. Never the metric's
 * catalog code, a field name or a file name (the owner, 0.30.0). Pure: no React, so node's test
 * runner reads it (test/pages-words.test.mjs).
 */
import type { MetricRow } from "../contract";
import { AUTHORITY_WORDS, sourceName } from "./format";

const cap = (s: string) => (s ? `${s.charAt(0).toUpperCase()}${s.slice(1)}` : s);
/** The catalog's numerator without a trailing ", added up" (a sum is said by the sentence around it). */
const bare = (s: string) => s.replace(/,? added up$/, "").trim();

/**
 * What the figure measures, as one sentence. `shows` is "numerator" where the figure on screen is
 * the catalog's count or total rather than its rate or mean (the recorded total of cost, the
 * executions that completed): the sentence then describes the number the reader sees.
 */
export function measuresWords(row: Pick<MetricRow, "kind" | "unit" | "numerator" | "denominator" | "name">, shows: "value" | "numerator" = "value"): string {
  const num = bare(row.numerator ?? "");
  const den = (row.denominator ?? "").trim();
  if (!num) return `${cap(row.name)}.`;
  if (row.kind === "count" || (shows === "numerator" && row.unit !== "usd" && row.unit !== "tokens")) return `The number of ${num}.`;
  if (shows === "numerator") return `${cap(num)}, added up.`;
  switch (row.kind) {
    case "rate":
      return den ? `${cap(num)}, as a share of ${den}.` : `${cap(num)}, as a share.`;
    case "mean":
      return den ? `${cap(num)}, on average over ${den}.` : `${cap(num)}, on average.`;
    case "duration":
      return den ? `${cap(num)}, over ${den}.` : `${cap(num)}.`;
    default:
      return `${cap(num)}.`;
  }
}

/** Where a figure is read from, with how it is known when the source's name does not already say it. */
export function sourceWords(row: Pick<MetricRow, "source" | "authority">): string {
  const name = sourceName(row.source);
  const how = row.authority ? AUTHORITY_WORDS[row.authority] : undefined;
  // "MACH's work log (as Claude reported it …)" and "put together by the observer" already say how.
  if (!how || /\(|observer|Claude Code/.test(name)) return cap(name);
  return `${cap(name)}, ${how}`;
}

/**
 * Why the observer left a member out of a figure, in the reader's words. The observer's reasons are
 * written for whoever reads its replies ("no merge in the lifecycle log"); the known ones are said
 * here as the screens say them, and any other is shown as written.
 */
const EXCLUSION_WORDS: readonly (readonly [RegExp, string])[] = [
  [/^no merge in the lifecycle log$/, "merged by its finished-ticket record, with no merge in its station history"],
  [/^bounded:/, "an end known only within limits (counted apart, never averaged)"],
  [/^inferred:/, "placed by rule, not measured"],
  [/^unknown:/, "a start or an end not recorded"],
  [/^open:/, "started and not ended yet"],
  [/^source records the observer refused/, "records that could not be read"],
  [/^the event's time is not recorded/, "no recorded time, so in no period"],
  [/^dimension values not kept/, "too many different values to keep them all"],
  [/^completed with no usage record from the stream$/, "completed with no usage reported by Claude Code"],
  [/^blockers counted in the run record with no review finding/, "blockers counted in a finished-ticket record with no review finding to say which rule"],
  [/^no outcome recorded: observe counts the run as finished/, "no outcome recorded (neither merged nor abandoned)"],
];

export function exclusionWords(reason: string): string {
  for (const [re, words] of EXCLUSION_WORDS) if (re.test(reason)) return words;
  return reason;
}
