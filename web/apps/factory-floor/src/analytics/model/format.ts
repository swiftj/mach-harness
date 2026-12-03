/**
 * Words and numbers for Factory Analytics. Pure; no clock, no locale surprises (fixed en-GB style
 * grouping so captures are stable).
 *
 * Rules: a null value is never printed as 0; a rate over fewer than five members is shown as
 * "k of n", never as a percentage (the observe station refuses reports on fewer than five tickets);
 * durations read as people say them; costs are recorded dollars, never estimates.
 */
import type { Basis, MetricGroup, MetricRow } from "../contract";
import { NO_VALUE, percentOf, recordedUsd, tokenWords } from "../data/format";
import { duration, wallMoment } from "../../shell/time";

const S = 1000;
const MIN = 60 * S;
const H = 60 * MIN;
const D = 24 * H;

/** Fewer members than this and a rate is "k of n", and no trend or comparison is claimed. */
export const SMALL_SAMPLE = 5;

const group3 = (n: number) => String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ",");

/**
 * A duration in the shell's words (`shell/time.ts duration`, I-09): 48 s, 4 min 12 s,
 * 1 h 3 min, 1 d 15 h; under a second in ms; "–" when there is none. One formatter, so a visit reads the
 * same in Analytics as in the floor's inspector.
 */
export function durationText(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return "–";
  if (ms < S) return `${Math.max(0, Math.round(ms))} ms`;
  return duration(ms);
}


/** Short form for axes: 30 s, 5 min, 2 h, 3 d. */
export function durationTick(ms: number): string {
  if (ms < MIN) return `${Math.round(ms / S)} s`;
  if (ms < H) return `${Math.round(ms / MIN)} min`;
  if (ms < D) return `${Math.round(ms / H)} h`;
  return `${Math.round(ms / D)} d`;
}

/** A recorded cost: data/format.ts `recordedUsd` (the one cost wording of Analytics); "–" when not recorded. */
export function usd(v: number | null | undefined): string {
  return recordedUsd(v)?.text ?? NO_VALUE;
}

/** Tokens: data/format.ts `tokenWords` (812, 34.2k, 1.27M); "–" when not recorded. */
export function tokens(n: number | null | undefined): string {
  return tokenWords(n)?.text ?? NO_VALUE;
}

/** A share as a percentage: data/format.ts `percentOf` (under 10% one decimal); `digits` fixes the decimals. "–" when there is none. */
export function pct(share: number | null | undefined, digits?: number): string {
  if (share === null || share === undefined || !Number.isFinite(share)) return NO_VALUE;
  if (digits !== undefined) return `${(share * 100).toFixed(digits)}%`;
  return percentOf(share, 1) ?? NO_VALUE;
}

export function count(n: number | null | undefined): string {
  if (n === null || n === undefined || !Number.isFinite(n)) return "–";
  return Number.isInteger(n) ? group3(n) : n.toFixed(2);
}

export function plural(n: number, one: string, many = `${one}s`): string {
  return `${count(n)} ${n === 1 ? one : many}`;
}

type ValueLike = Pick<MetricRow, "kind" | "unit" | "value" | "numerator_value" | "denominator_value"> | (Pick<MetricGroup, "value" | "numerator" | "denominator"> & Pick<MetricRow, "kind" | "unit">);
const num = (r: ValueLike) => ("numerator_value" in r ? r.numerator_value : r.numerator);
const den = (r: ValueLike) => ("denominator_value" in r ? r.denominator_value : r.denominator);

/** A row's value in its unit, or null when there is no value (the caller says why). */
export function valueText(r: ValueLike): string | null {
  if (r.value === null) return null;
  if (r.kind === "rate") {
    const d = den(r);
    if (d !== null && d < SMALL_SAMPLE) return `${count(num(r))} of ${count(d)}`;
    // From the counts where both are served, so a share reads the same wherever it is shown (a served value may be rounded).
    const n = num(r);
    return pct(n !== null && d ? n / d : r.value);
  }
  if (r.kind === "duration" || r.unit === "ms") return durationText(r.value);
  if (r.unit === "usd") return usd(r.value);
  if (r.unit === "tokens") return tokens(r.value);
  if (r.kind === "mean") return r.value.toFixed(r.value >= 10 ? 1 : 2);
  return count(r.value);
}

const UNIT_NOUN: Readonly<Record<string, readonly [string, string]>> = {
  tickets: ["ticket", "tickets"], slices: ["slice", "slices"], visits: ["visit", "visits"], rounds: ["round", "rounds"], checks: ["failed check", "failed checks"],
  // "events" is the catalog's unit for a count of times something happened (a ticket stopped for a person): "38 times".
  findings: ["finding", "findings"], events: ["time", "times"], refusals: ["refusal", "refusals"], calls: ["call", "calls"], deviations: ["deviation", "deviations"],
};

/** What the sample is, from the catalog's denominator words: "54 merged tickets", "432 visits". */
export function sampleText(r: Pick<MetricRow, "kind" | "unit" | "denominator" | "numerator_value" | "denominator_value">): string {
  if (r.kind === "count") {
    const n = r.numerator_value ?? 0;
    const [one, many] = UNIT_NOUN[r.unit] ?? ["event", "events"];
    return plural(n, one, many);
  }
  const n = r.denominator_value;
  if (n === null) return "no sample";
  // A per-model figure's denominator counts each model an execution used: pairs, not executions.
  if (/\bused the model\b/.test(r.denominator)) return `${count(n)} ${n === 1 ? "pair" : "pairs"} of an execution and a model`;
  const noun = r.denominator.replace(/^(tickets|visits|executions|rounds|slices|agents|epics)\b/, "$1");
  return `${count(n)} ${shortNoun(noun, n)}`;
}

function shortNoun(denominator: string, n: number): string {
  const words = denominator
    .replace(/ with a measured duration$/, "")
    .replace(/ plus .*$/, "")
    .replace(/^execution\.completed$/, "executions")
    .replace(/^tests_seen_failing_first$/, "tests");
  if (n === 1) return words.replace(/^(\w+?)s\b/, "$1");
  return words;
}

/** "29 of 33 (88%)" or the reason coverage is not tracked. */
export function coverageText(c: MetricRow["coverage"]): string {
  if (c.share === null || c.of === null || c.covered === null) return c.reason === "no value" ? "no value" : "not tracked";
  // A share short of whole never reads as 100% ("274 of 275 (100%)"), nor one above nothing as 0%.
  const shown = c.covered < c.of && pct(c.share) === "100%" ? "over 99%" : c.covered > 0 && pct(c.share) === "0%" ? "under 1%" : pct(c.share);
  return `${count(c.covered)} of ${count(c.of)} (${shown})`;
}

/** How a value is known, in the Floor's words (I-10): measured, bounded, inferred (placed by rule), open, unknown, not recorded. */
export const BASIS_WORDS: Readonly<Record<Basis, string>> = {
  measured: "measured",
  open: "open",
  inferred: "inferred (placed by rule)",
  bounded: "bounded",
  unknown: "unknown",
  "not-recorded": "not recorded",
};

/** The sample beside a figure, as a sentence says it: "over 274 merged tickets", or a count's own words ("38 events"). */
export function sampleWords(r: Pick<MetricRow, "kind" | "unit" | "denominator" | "numerator_value" | "denominator_value">): string {
  const t = sampleText(r);
  return r.kind === "count" || t === "no sample" ? t : `over ${t}`;
}

/** The sources the observer reads, by the names a person knows them by (the data keeps its own keys). */
export const SOURCE_NAMES: Readonly<Record<string, string>> = {
  "intake log": "MACH's work log",
  "cell lifecycle": "Station histories",
  "execution stream": "Claude Code's reports",
  "run records": "Finished-ticket records",
  "execution records": "The supervisor's records",
};

/** A model as people name it: "opus" is "Opus", "claude-sonnet-5-5" is "Sonnet 5.5". */
export function modelName(m: string): string {
  const x = /^claude-([a-z]+)-(\d+)-(\d+)/.exec(m);
  const words = x ? `${x[1]} ${x[2]}.${x[3]}` : m.replace(/[-_]/g, " ");
  return words ? words.charAt(0).toUpperCase() + words.slice(1) : m;
}

/** The station an agent's label names, in words; an agent with none (a clerk) is "No station". */
export function agentStationName(key: string): string {
  if (key === "unknown" || key === "") return "No station";
  const known: Readonly<Record<string, string>> = { groom: "Groom", plan: "Plan", audit: "Audit", build: "Build", verify: "Verify", review: "Review", "human-approval": "Person's approval", human: "Person's approval", merge: "Merge", cleanup: "Clean-up", intake: "Intake", observe: "Observe" };
  return known[key] ?? key.charAt(0).toUpperCase() + key.slice(1).replace(/[-_]/g, " ");
}

/** A source in words; one this table does not know reads as itself. */
export const sourceName = (source: string): string => SOURCE_NAMES[source] ?? source;

/** How a figure's source knows it, in words (never the catalog's word "authoritative"). */
export const AUTHORITY_WORDS: Readonly<Record<string, string>> = {
  authoritative: "recorded by MACH as it happened",
  observed: "as Claude Code reported it",
  reconstructed: "put together afterwards by the observer",
  simulated: "invented by the simulation",
};

/** "28 d", "14 d" and dates: "16 Oct – 13 Nov". */
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
export function dayText(t: number): string {
  const d = new Date(t);
  return `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]}`;
}
export function windowText(from: number, to: number): string {
  return `${dayText(from)} – ${dayText(to - 1)}`;
}
/** A moment in the Floor's one format (shell/time.ts `wallMoment`), the day first, to the minute: "Today 09:29", "4 Nov 09:29". */
export function clockText(t: number): string {
  return wallMoment(t).text;
}
/** As `clockText`, worded for inside a sentence: "As of today 09:29". */
export function clockInline(t: number): string {
  return wallMoment(t).inline;
}
/** A moment in a list of records, where their order matters: to the second ("4 Nov 09:29:43"). */
export function clockRecord(t: number): string {
  return wallMoment(t, "second").text;
}

/** The catalog's target in words: "> 0.85" → "above 85%", "< 1.3" → "below 1.3". */
export function targetText(target: string | undefined, kind: MetricRow["kind"]): string | null {
  if (!target) return null;
  const [op, lim] = target.split(" ");
  const v = Number(lim);
  const shown = kind === "rate" ? pct(v) : String(v);
  return `${op === "<" ? "below" : "above"} ${shown}`;
}

type Percentiled = { readonly p50_ms?: number; readonly p90_ms?: number; readonly percentile_basis?: "exact" | "histogram" } | null | undefined;
/**
 * A median or 90th percentile in words. Exact when the observer computed it over every value; read
 * inside a histogram bucket otherwise, said "about" (the bucket's bounds are in the definition), never
 * printed as if exact. Missing: "–".
 */
export function percentileText(f: Percentiled, which: "p50" | "p90"): string {
  const v = which === "p50" ? f?.p50_ms : f?.p90_ms;
  if (v === undefined || v === null) return "–";
  return f?.percentile_basis === "histogram" ? `about ${durationText(v)}` : durationText(v);
}
export const p50Text = (f: Percentiled): string => percentileText(f, "p50");
export const p90Text = (f: Percentiled): string => percentileText(f, "p90");
