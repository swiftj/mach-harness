/**
 * The inspector's and the header's wording for facts the M6.2 acceptance run found misread (D4, D7,
 * D8, D13, D14, D17), as plain functions over the scene's own state, so they are tested
 * (test/m62-acceptance.test.mjs) rather than left inside JSX. No React here.
 */
import { appTypeWords, GAP_CLASS_WORDS, MODELS, quietAt, type Completeness, type EntityMeta, type PlanFacts, type StationVisit, type StreamObservationState, type VisitStatus } from "../../sim";
import type { ConnectionStatus, RuntimeSummary } from "../../scene/connection";

const plural = (n: number, one: string, many = `${one}s`): string => `${n.toLocaleString("en-GB")} ${n === 1 ? one : many}`;

/**
 * Agents and tools of an execution or a cell (D7): a count only when its stream was read; otherwise
 * "Not observed" with the reason, never "0". A count from a runtime the observer has not proved (or
 * whose records were partly refused) says so after the count, never silently.
 */
export function agentsWords(observation: StreamObservationState | null, started: number, working?: number): string {
  if (observation && observation.state === "not-observed") return `Not observed: ${observation.reason ?? "no stream was read for it."}`;
  // At work only while its ticket's records are live (the caller counts through sim/now.ts agentsAtWork).
  const count = working === undefined ? String(started) : working ? `${working} at work now, ${started} started` : `${started} started`;
  const note = observation ? activityNote(observation) : null;
  return note ? `${count}: ${note}` : count;
}

/**
 * How agent activity read from a stream stands, in a phrase (observer M6.2 runtime states), or null
 * when nothing needs saying (a proven runtime, or an observer that does not judge it).
 */
export function activityNote(observation: StreamObservationState): string | null {
  const v = observation.version ? ` (${observation.version})` : "";
  switch (observation.state) {
    case "unproven":
      return observation.runtime === "unknown" ? "agent activity from a Claude Code version its stream has not stated yet" : `agent activity from an unproven Claude Code version${v}`;
    case "partial":
      return `agent activity from Claude Code${v}; some of its records were refused, so some may be missing`;
    default:
      return null;
  }
}

/** The runtime's state in words, for the Record block and the connection facts (observer M6.2). */
export function runtimeStateWords(observation: StreamObservationState): string {
  const named = observation.version ? `Claude Code ${observation.version}` : "Claude Code, version not recorded";
  switch (observation.runtime) {
    case "proven":
      return `${named}: proven, a version MACH is tested with`;
    case "compatible-unproven":
      return `${named}: compatible, unproven (every record matched the known shapes)`;
    case "incompatible":
      return `${named}: some records refused for their shape${observation.recordsRefused ? ` (${observation.recordsRefused.toLocaleString("en-GB")})` : ""}; nothing of them is shown`;
    case "unknown":
      return `${named}: not stated by its stream yet`;
    default:
      return observation.state === "not-observed" ? `${named}: agents and tools not observed` : `${named}: not judged by this observer`;
  }
}

/**
 * Every execution stream's runtime, summed by the observer (`ingest.runtime`): the worst state and
 * the versions seen, e.g. "2.1.323 compatible, unproven (3 executions)". Null before any stream.
 */
export function runtimeSummaryWords(summary: RuntimeSummary): string | null {
  const known = summary.versions.filter((v) => v.version);
  if (!known.length) return summary.state === "unknown" ? null : RUNTIME_WORDS[summary.state];
  return known
    .map((v) => `${v.version} ${v.state ? RUNTIME_WORDS[v.state] : "not judged"}${v.executions ? ` (${plural(v.executions, "execution")})` : ""}${v.recordsRefused ? `, ${plural(v.recordsRefused, "record")} refused` : ""}`)
    .join("; ");
}

const RUNTIME_WORDS: Readonly<Record<RuntimeSummary["state"], string>> = {
  proven: "proven",
  "compatible-unproven": "compatible, unproven",
  incompatible: "some records refused",
  unknown: "not stated yet",
};

/** The note under an execution's runtime version: said whenever the runtime is not proven. */
export function runtimeWords(observation: StreamObservationState): string | null {
  if (observation.state === "unproven" || observation.state === "partial") return `${runtimeStateWords(observation)}. ${observation.reason ?? ""}`.trim();
  if (observation.state === "not-observed" && observation.version) return `Claude Code ${observation.version}: agents and tools not observed.`;
  return null;
}

/**
 * The plan's facts on a cell (D11, observer M6.2): app type, risk, contract and task counts, each
 * "not recorded" when the plan's exit did not say it, and where they came from.
 */
export function planWords(plan: PlanFacts): string {
  // Who stands behind the plan's facts is said once, under "How this is known"; not here.
  const parts = [
    appTypeWords(plan.appType),
    plan.risk ? `${plan.risk} risk` : "risk not recorded",
    plan.contracts !== null ? plural(plan.contracts, "contract") : "contracts not recorded",
    plan.tasks !== null ? plural(plan.tasks, "task") : "tasks not recorded",
  ];
  const words = parts.join(", ");
  return words.charAt(0).toUpperCase() + words.slice(1);
}

/**
 * The header's completeness badge (D8). Partial only where history was lost; records received and
 * not interpreted (unknown-type) are said as such, never as "could not be received".
 */
export function completenessWords(c: Completeness): { state: "partial" | "reconstructed" | "not-interpreted"; why: string } | null {
  const lost = c.gaps.filter((g) => g.lost);
  let notInterpreted = 0;
  for (const n of Object.values(c.notInterpreted)) notInterpreted += n;
  const began = Object.keys(c.began).length;
  const parts: string[] = [];
  if (lost.length) parts.push(`${plural(lost.length, "range")} of history ${lost.length === 1 ? "was" : "were"} lost (${[...new Set(lost.map((g) => GAP_CLASS_WORDS[g.class] ?? g.class))].join(", ")}).`);
  if (began) parts.push(`${began} entit${began === 1 ? "y's" : "ies'"} history begins part-way.`);
  if (notInterpreted) parts.push(`Received, not interpreted (${plural(notInterpreted, "record")}).`);
  // The observer's own account (observer M6.2 `history`), received with what seeded the scene: what
  // it lost before then, by class. Records it did not interpret are not lost and are not said here.
  const observerLost = c.observer ? Object.entries(c.observer.lost).filter(([, n]) => n > 0) : [];
  if (observerLost.length) parts.push(`The observer's own history is partial (${observerLost.map(([cls, n]) => `${GAP_CLASS_WORDS[cls] ?? cls}: ${n.toLocaleString("en-GB")}`).join(", ")}).`);
  if (c.state === "reconstructed") return { state: "reconstructed", why: ["Part of what is shown was seeded from the observer's projected state, not from events.", ...parts].join(" ") };
  if (c.state === "partial") return { state: "partial", why: parts.join(" ") || "Some history is missing." };
  if (notInterpreted) return { state: "not-interpreted", why: parts.join(" ") };
  return null;
}

/**
 * The Record section's one line about an entity's start and end times, or null when both were
 * recorded. The times themselves are shown where they belong (the header, the anatomy's facts, each
 * record in the evidence); a recorded time needs no note on how it was measured. Only a time that
 * was not recorded, or that the observer placed, is said.
 */
export function recordTimesWords(meta: Pick<EntityMeta, "start" | "end">): string | null {
  const parts: string[] = [];
  if (meta.start === "unknown") parts.push("start not recorded");
  else if (meta.start === "inferred") parts.push("start placed by the observer, not measured");
  // Asked only of something that is over (the inspector passes a still-open end as shown).
  if (meta.end === "unknown") parts.push("end not recorded");
  else if (meta.end === "inferred") parts.push("end placed by the observer, not measured");
  if (!parts.length) return null;
  const text = parts.join("; ");
  return `${text[0]!.toUpperCase()}${text.slice(1)}`;
}

/** What each gap class means, for people (kept with the gap's type, in sim/provenance.ts). */
export { GAP_CLASS_WORDS } from "../../sim";

/** A visit's or a gate's elapsed-time words (D4, D14): at work, waiting for a person, or bounded. */
export function elapsedWords(status: VisitStatus["state"] | "work" | "wait" | "interrupted" | "open", started: boolean, finished: boolean, duration: string): string {
  if (!started) return "not started";
  // An open slice, cell or round (X2): open, never at work.
  if (status === "open") return finished ? `open ${duration}, then closed` : `open ${duration}`;
  // The status line says it recorded no exit: the length is only bounded.
  if (status === "ended-unrecorded") return `at most ${duration}`;
  // Open at the last record, its ticket's records quiet: measured to that record, never to the clock.
  if (status === "quiet") return `open ${duration} to the last record`;
  // Entry to exit of a visit that stopped and was taken up again: a span, never time spent working.
  if (status === "interrupted") return finished ? `open for ${duration}, not continuous` : `open for ${duration}`;
  if (finished) return `took ${duration}`;
  return status === "waiting-person" || status === "wait" ? `waiting for ${duration}` : `at work for ${duration}`;
}

/**
 * What the connection holds (D17): what arrived, what is held, and the observer's own total when only
 * part is held ("of N"). `late` is the observer's own flag; arrivals placed before what was already
 * held are reordered, not late.
 */
export function receivedWords(c: Pick<ConnectionStatus, "received" | "duplicates" | "late" | "held" | "total" | "reordered">): string {
  // One plain sentence: how much of the history this page holds, then anything unusual about what arrived.
  const n = (x: number) => x.toLocaleString("en-GB");
  const head =
    c.total !== null && c.held !== null && c.held < c.total
      ? `This page holds the newest ${n(c.held)} of the ${n(c.total)} records the observer has`
      : c.total !== null
        ? `This page holds all ${n(c.total)} records the observer has`
        : `This page has received ${plural(c.received, "record")}`;
  const more: string[] = [];
  if (c.duplicates) more.push(`${n(c.duplicates)} came twice`);
  if (c.late) more.push(`${n(c.late)} ${c.late === 1 ? "was" : "were"} marked late by the observer`);
  // Arrivals older than what was already on the page: put in their place in time, not lost or late.
  if (c.reordered) more.push(`${n(c.reordered)} arrived out of time order and ${c.reordered === 1 ? "was" : "were"} put in ${c.reordered === 1 ? "its" : "their"} place`);
  return `${head}${more.length ? `; ${more.join(", ")}` : ""}.`;
}

/** The observer's delivery lag (read to commit to sent), in words. */
export function deliveryLagWords(ms: number | null): string {
  if (ms === null) return "Not reported";
  if (ms < 1000) return "under a second";
  return `${(ms / 1000).toFixed(1)} s`;
}

/** Why a visit's span is not working time: where it stopped before it was taken up again. Null when it ran through. */
export function interruptionWords(visit: Pick<StationVisit, "interrupted">, clock: (t: number) => string): string | null {
  if (!visit.interrupted) return null;
  return visit.interrupted.reason === "execution-ended" ? `its execution ended by ${clock(visit.interrupted.at)} and the visit was taken up again later` : `the station was entered again at ${clock(visit.interrupted.at)} before this visit recorded its exit`;
}

/**
 * When a visit left, in words (R4): still open, waiting for a person, or ended without an exit
 * record at a bound. Plain text with the time formatted by `clock` (never an element, so it can
 * never print as "[object Object]"). An ended visit with an exit record is its own time.
 */
export function visitLeftWords(visit: Pick<StationVisit, "leftAt">, status: Pick<VisitStatus, "state">, clock: (t: number) => string): string {
  if (visit.leftAt === null) return status.state === "waiting-person" ? "not yet: waiting for a person" : status.state === "quiet" ? "no exit recorded: open at the last record" : "still open";
  if (status.state === "ended-unrecorded") return `by ${clock(visit.leftAt)} at the latest`;
  return clock(visit.leftAt);
}

/** Cost by model from the last `execution.usage` among `entries` (the caller passes only what has happened). */
export function modelCostsOf(entries: readonly { readonly event: { readonly type: string } }[]): Array<[string, number | null]> {
  const usage = [...entries].reverse().find((e) => e.event.type === "execution.usage");
  if (!usage) return [];
  const models = ((usage.event as { data?: { models?: Record<string, { cost_usd?: number | null }> } }).data?.models ?? {}) as Record<string, { cost_usd?: number | null }>;
  return Object.entries(models).map(([name, m]): [string, number | null] => [name, typeof m.cost_usd === "number" ? m.cost_usd : null]);
}

/** A slice's own title, or null when it has none but its id (the reducer names an untitled slice by its id). */
export function sliceTitle(s: { readonly id: string; readonly title: string }): string | null {
  const t = s.title.trim();
  return t && t !== s.id ? t : null;
}

/** A seat's model by its name ("Claude Opus 5.5"); a model the vocabulary does not know, as recorded; null when none is. */
export function seatModelName(model: string | null | undefined): string | null {
  if (!model) return null;
  for (const [key, m] of Object.entries(MODELS as Readonly<Record<string, { name: string; modelId?: string }>>)) if (model === key || model === m.modelId) return m.name;
  return model;
}

/** The reviewer of a review seat, by the seat and model its record carries: never by its agent's opaque id. */
export function reviewerWords(seat: string, model: string | null): string {
  return `The ${seat} seat's reviewer${model ? `, on ${model}` : ""}`;
}

/**
 * A station on its own (`station:verify`, the Factory-level station, I-22): its visits across every
 * cell, never "Not visited" when a cell has been there. `cells` is the scene's cells now.
 */
export function stationAcrossWords(
  cells: Readonly<Record<string, { readonly ticketId?: string; readonly station: string | null; readonly stage?: string; readonly merged?: unknown; readonly visits: readonly Pick<StationVisit, "station" | "enteredAt" | "leftAt">[] }>>,
  station: string,
): { word: string; visits: number; cells: number; working: number; last: Pick<StationVisit, "enteredAt" | "leftAt"> | undefined } {
  let visits = 0;
  let visited = 0;
  let working = 0;
  let last: Pick<StationVisit, "enteredAt" | "leftAt"> | undefined;
  for (const cell of Object.values(cells)) {
    const here = cell.visits.filter((v) => v.station === station);
    if (here.length) visited += 1;
    visits += here.length;
    for (const v of here) if (!last || v.enteredAt >= last.enteredAt) last = v;
    // A ticket stopped for a person, or merged, is not at work wherever its last visit was; nor is one
    // whose records are quiet (sim/now.ts quietAt), except at a person's approval, where it still waits.
    if (cell.station === station && cell.stage !== "blocked" && !cell.merged && (station === "human-approval" || quietAt(cell.ticketId) === null)) working += 1;
  }
  const word = working && station === "human-approval" ? `Waiting for a person on ${plural(working, "ticket")}` : working ? `At work on ${plural(working, "ticket")} now` : visits ? `Visited ${plural(visits, "time")} across ${plural(visited, "ticket")}` : "Not visited";
  return { word, visits, cells: visited, working, last };
}
