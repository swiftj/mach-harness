/**
 * Building blocks of the inspector: sections, facts, links to related entities, and provenance (who
 * stands behind a value, how its time is known). The records behind an entity are listed in the
 * Evidence Tracker (src/evidence/Recorded.tsx), never in the pane.
 */
import { useMemo, useRef, type ReactNode } from "react";
import { cn } from "@mach/ui";
import { entriesBehind, eventsFor, isSceneLog, timingAt, type AnyRef, type EntityRef, type Authority, type LogEntry, type Telemetry } from "../../sim";
import { analyticsStationOf, showInAnalytics, useNowEffect, useSceneStore, useStore, type AnalyticsTarget } from "../../scene";
import { visitAnalyticsWindow } from "../../scene/analytics";
import { duration as durationWords, selectable, TELEMETRY_WORDS } from "../vocab";
import { formatHash } from "../source/hash";
import { elapsedWords } from "./words";

export function Section({ title, children, aside, id }: { title: string; children: ReactNode; aside?: ReactNode; id?: string }) {
  return (
    <section className="border-t border-line px-4 py-3" aria-labelledby={id}>
      <div className="mb-2 flex items-baseline justify-between gap-3">
        <h3 id={id} className="text-label text-ink">
          {title}
        </h3>
        {aside}
      </div>
      {children}
    </section>
  );
}

export type Fact = [string, ReactNode] | null | false | undefined;

export function Facts({ facts }: { facts: Fact[] }) {
  const shown = facts.filter((f): f is [string, ReactNode] => Boolean(f));
  return (
    <dl className="grid grid-cols-[minmax(88px,auto)_1fr] gap-x-4 gap-y-1 text-body-sm">
      {shown.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-ink-subtle">{k}</dt>
          <dd className="min-w-0 break-words text-ink">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

/** A value that applies but no record says: never 0, never blank. */
export function NotRecorded({ what }: { what?: string }) {
  return (
    <span className="text-ink-subtle italic" data-not-recorded="">
      Not recorded{what ? `: ${what}` : ""}
    </span>
  );
}

export function Mono({ children, muted }: { children: ReactNode; muted?: boolean }) {
  return <span className={cn("font-mono text-[12px] tabular", muted ? "text-ink-muted" : "text-ink")}>{children}</span>;
}

/** Select an entity from inside the inspector and keep focus there: the link unmounts with the old entity's panel, so focus goes to the new heading. */
function follow(select: (ref: EntityRef) => void, target: EntityRef): void {
  select(target);
  requestAnimationFrame(() => document.querySelector<HTMLElement>("[data-inspector-heading]")?.focus({ preventScroll: true }));
}

/**
 * A link to another entity inside a sentence or a fact: a real link (its address selects the entity,
 * so it can be opened in a new tab or copied) that, followed here, selects it and puts focus on the
 * new panel's heading. `label` is its accessible name when the words alone do not say where it goes.
 */
export function EntityLink({ to, children, label, className }: { to: EntityRef; children: ReactNode; label?: string; className?: string }) {
  const store = useStore();
  const href = useSceneStore((s) => formatHash({ route: s.workspace, sel: to, analytics: s.analytics, decision: s.decision }));
  return (
    <a
      href={href}
      aria-label={label}
      onClick={(e) => {
        // A modified click opens the address elsewhere, as any link does.
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        follow(store.select, to);
      }}
      className={cn("rounded-xs text-accent-ink underline decoration-1 underline-offset-[3px] hover:decoration-2", className)}
    >
      {children}
    </a>
  );
}

/** A related entity: a link that selects it (and asks the view to focus it). */
export function RefLink({ to, glyph, children, detail }: { to: AnyRef; glyph?: ReactNode; children: ReactNode; detail?: ReactNode }) {
  const { select } = useStore();
  const target = selectable(to);
  if (!target) {
    // Not a selection the store can hold: plain text.
    return (
      <span className="flex w-full min-w-0 items-center gap-2 px-1.5 py-1 text-body-sm">
        {glyph ? <span className="inline-flex shrink-0">{glyph}</span> : null}
        {/* The name wraps, never cut: it may be the only statement of its fact ("Review approved, and a person must approve too"). */}
        <span className="min-w-0 flex-1 text-ink [overflow-wrap:anywhere]">{children}</span>
        {/* A long detail wraps inside at most 55% of the row: it never pushes the name out of sight. */}
        {detail ? <span className="max-w-[42%] shrink-0 text-right text-caption text-ink-subtle">{detail}</span> : null}
      </span>
    );
  }
  return (
    <button
      type="button"
      data-ref={target}
      onClick={() => follow(select, target)}
      className="group flex w-full min-w-0 items-center gap-2 rounded-sm px-1.5 py-1 text-left text-body-sm hover:bg-surface-sunken"
    >
      {glyph ? <span className="inline-flex shrink-0">{glyph}</span> : null}
      <span className="min-w-0 flex-1 text-ink [overflow-wrap:anywhere] group-hover:underline group-hover:underline-offset-2">{children}</span>
      {detail ? <span className="max-w-[42%] shrink-0 text-right text-caption text-ink-subtle">{detail}</span> : null}
    </button>
  );
}

export function RefList({ children }: { children: ReactNode }) {
  return <div className="-mx-1.5 flex flex-col">{children}</div>;
}

export function TelemetryBadge({ telemetry }: { telemetry: Telemetry }) {
  const words = TELEMETRY_WORDS[telemetry];
  return (
    <span
      title={`Telemetry: ${words.label}. ${words.description}`}
      className={cn(
        "inline-flex h-[18px] shrink-0 items-center gap-1 rounded-xs border px-1.5 text-[11px] font-semibold",
        telemetry === "exists" && "border-success-line bg-success-soft text-success-ink",
        telemetry === "derivable" && "border-info-line bg-info-soft text-info-ink",
        telemetry === "missing" && "border-dashed border-warning-line bg-transparent text-warning-ink",
      )}
    >
      <svg aria-hidden="true" width="8" height="8" viewBox="0 0 8 8">
        {telemetry === "exists" ? <circle cx="4" cy="4" r="3.4" style={{ fill: "currentColor" }} /> : null}
        {telemetry === "derivable" ? (
          <>
            <circle cx="4" cy="4" r="3" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.2 }} />
            <path d="M4 1A3 3 0 0 1 4 7Z" style={{ fill: "currentColor" }} />
          </>
        ) : null}
        {telemetry === "missing" ? <circle cx="4" cy="4" r="3" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.2, strokeDasharray: "1.6 1.4" }} /> : null}
      </svg>
      {words.label}
    </span>
  );
}

/** Who stands behind a value, in a person's words: never "authoritative" or "reconstructed" on their own. */
export const AUTHORITY_WORDS: Record<Authority, { label: string; description: string }> = {
  authoritative: { label: "Recorded by MACH", description: "MACH wrote it down as it decided it, in a record that is never rewritten." },
  observed: { label: "Seen as it ran", description: "Seen in what Claude Code or the supervisor reported while the work ran, not decided by MACH." },
  reconstructed: { label: "Pieced together", description: "Worked out afterwards by the observer from the files and records it found." },
  simulated: { label: "Simulated", description: "Made up by the simulation. Never real work." },
};

/** Who stands behind a value: text, a glyph and a tone, never colour alone. */
export function AuthorityBadge({ authority }: { authority: Authority }) {
  const words = AUTHORITY_WORDS[authority];
  return (
    <span
      title={`${words.label}. ${words.description}`}
      data-authority={authority}
      className={cn(
        "inline-flex h-[18px] shrink-0 items-center gap-1 rounded-xs border px-1.5 text-[11px] font-semibold",
        authority === "authoritative" && "border-success-line bg-success-soft text-success-ink",
        authority === "observed" && "border-info-line bg-info-soft text-info-ink",
        authority === "reconstructed" && "border-dashed border-line-strong bg-transparent text-ink-muted",
        authority === "simulated" && "border-dashed border-warning-line bg-warning-soft text-warning-ink",
      )}
    >
      <svg aria-hidden="true" width="8" height="8" viewBox="0 0 8 8">
        {authority === "authoritative" ? <circle cx="4" cy="4" r="3.4" style={{ fill: "currentColor" }} /> : null}
        {authority === "observed" ? (
          <>
            <circle cx="4" cy="4" r="3" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.2 }} />
            <circle cx="4" cy="4" r="1.3" style={{ fill: "currentColor" }} />
          </>
        ) : null}
        {authority === "reconstructed" ? <path d="M1 7L4 1L7 7Z" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.1, strokeLinejoin: "round" }} /> : null}
        {authority === "simulated" ? <circle cx="4" cy="4" r="3" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.2, strokeDasharray: "1.6 1.4" }} /> : null}
      </svg>
      {words.label}
    </span>
  );
}

/**
 * What a reader must know about a time beyond the time itself, or null when there is nothing: a
 * time a record carried is shown as it is, with no note on how finely it was measured. Only a time
 * that is not what it looks like says so (an arrival time, a bound, one the observer placed, one no
 * record gives).
 */
export function timeCaveatWords(precision: LogEntry["precision"] | "measured" | "inferred" | "unknown"): string | null {
  switch (precision) {
    case "ms":
    case "s":
    case "measured":
    case "simulated":
      return null;
    case "arrival":
      return "Arrival time (when the observer read it)";
    case "bounded":
      return "No exact time recorded: it falls between the records before and after it";
    case "inferred":
      return "Placed by the observer, not measured";
    default:
      return "Time not recorded";
  }
}

function upperBoundByT(entries: readonly LogEntry[], t: number): number {
  let lo = 0;
  let hi = entries.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if ((entries[mid] as LogEntry).t <= t) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

/**
 * The events behind an entity (as log entries, any source), and how many of them have happened by
 * now. Re-read when the log changes (live ingest); the count is what is subscribed to, so
 * this changes when the entity's own next event happens, not on every tick.
 */
export function useEntityEvents(entity: AnyRef): { all: readonly LogEntry[]; happened: number } {
  const log = useSceneStore((s) => s.log);
  const version = useSceneStore((s) => s.logVersion);
  // With the event the entity's own record names, so the evidence never reads "0 events" beside a record that names one (D14).
  const all = useMemo(() => (isSceneLog(log) && log.provenance.source !== "simulation" ? entriesBehind(log, entity) : eventsFor(log, entity)), [log, entity, version]); // eslint-disable-line react-hooks/exhaustive-deps
  const happened = useSceneStore((s) => upperBoundByT(all, s.now));
  return { all, happened };
}

/**
 * Elapsed time of work, as known now: "for 2 min 10 s" while it runs, the whole span once
 * it has finished. Never a fraction or a time left (nobody knows how long work in flight will take).
 * Written straight to the DOM as time moves, so it never re-renders the inspector.
 */
export function Elapsed({ startedAt, finishedAt, mode = "work" }: { startedAt: number; finishedAt: number | null; mode?: "work" | "wait" | "ended-unrecorded" | "interrupted" | "open" | "for" | "quiet" }) {
  const ref = useRef<HTMLSpanElement>(null);
  useNowEffect(
    (s) => {
      const timing = timingAt(startedAt, finishedAt, s.now);
      // "for 8 min 53 s": the words after a status that already says what is happening ("Verifying").
      // A wait on a person is never "at work" (D14); a visit that never exited is bounded, not "took" (D4).
      const text = mode === "for" ? `for ${durationWords(timing.elapsed)}` : elapsedWords(mode === "ended-unrecorded" && timing.finished ? "ended-unrecorded" : mode, timing.started, timing.finished, durationWords(timing.elapsed));
      if (ref.current && ref.current.textContent !== text) ref.current.textContent = text;
    },
    [startedAt, finishedAt, mode],
  );
  return <span ref={ref} data-frame="" className="tabular" />;
}

/**
 * A link from the inspector into Factory Analytics (M6.5 design section 4): the selection stays;
 * Analytics opens on `target`.
 */
export function AnalyticsLink({ target, children }: { target: AnalyticsTarget; children: ReactNode }) {
  const store = useStore();
  return (
    <button
      type="button"
      onClick={() => showInAnalytics(store, target)}
      data-analytics-link={target.area}
      className="text-caption font-semibold text-accent-ink underline decoration-1 underline-offset-[3px] hover:decoration-2"
    >
      {children}
    </button>
  );
}

/** "Open its measured history": Analytics' Flow area for one station kind; nothing for a station Analytics does not measure. */
export function StationHistoryLink({ kind }: { kind: string }) {
  const station = analyticsStationOf(kind);
  return station ? <AnalyticsLink target={{ area: "flow", filters: { station } }}>Open its measured history</AnalyticsLink> : null;
}

/**
 * "Open its measured history" for one station visit (I-12, journey 3): Flow for
 * its station over the week the visit ended in, with the visit still selected, so Flow can say where it
 * sits among that week's measured visits. The simulation's Analytics reads its own fixture, not the
 * simulated run, so there the period is left as it is.
 */
export function VisitHistoryLink({ visit }: { visit: { readonly station: string; readonly enteredAt: number; readonly leftAt: number | null } }) {
  const station = analyticsStationOf(visit.station);
  const simulated = useSceneStore((s) => s.source === "simulation");
  if (!station) return null;
  return <AnalyticsLink target={{ area: "flow", filters: { station }, ...(simulated ? {} : { window: visitAnalyticsWindow(visit) }) }}>Open its measured history</AnalyticsLink>;
}

/**
 * "See how often this recurs": Analytics' Quality area, filtered to the station, with the rows of the
 * metric that counts this kind of outcome open (R1 review rejection rate; Q4 verification failures).
 */
export function RecurrenceLink({ kind }: { kind: "review" | "verify" }) {
  return (
    <AnalyticsLink target={{ area: "quality", filters: { station: kind }, focus: { metric: kind === "review" ? "R1" : "Q4", group: null } }}>
      See how often this recurs
    </AnalyticsLink>
  );
}
