/**
 * Where what is shown comes from, said so it cannot be mistaken (spec: a simulation must never be
 * indistinguishable from real execution):
 *
 * - the **source badge**: Live Factory or Simulation, each with its own word, glyph and tone (never
 *   colour alone). It opens the source menu (switch to the simulation, and back);
 * - the **connection badge** (live only): connecting, live, reconnecting, stale since hh:mm:ss,
 *   disconnected; its popover gives the observer's lag, the Factory Supervisor's heartbeat age and
 *   what has been received;
 * - the **completeness badge**: shown only when history is not complete (partial since, reconstructed);
 * - the **stage notice**: the honest empty and failure states (no observer, no Factory state, the
 *   observer gone quiet), over the stage only while it is empty or its contents may be out of date;
 * - the **Factory state chip**: the steady states that leave the stage full and correct (the Factory
 *   with unattended runs off on this machine, or paused), as a compact chip in the top bar whose popover holds the
 *   whole notice, so it never covers the Line or the Floor.
 *
 * Nothing here starts, pauses, schedules or approves anything; the menu chooses what to read, and,
 * where the observer allows it, offers "Stop the Factory Floor" (the page's own server; the Factory's
 * work goes on).
 */
import { Check, ChevronDown } from "lucide-react";
import { useEffect, useId, useMemo, useState, type ReactNode } from "react";
import { cn, Popover, PopoverContent, PopoverTrigger } from "@mach/ui";
import { useSceneStore, type ConnectionStatus } from "../scene";
import { refId, refKind, sourceRuntimeOf, streamObservationOf, type Completeness, type SceneSource } from "../sim";
import { completenessWords, receivedWords, runtimeStateWords, runtimeSummaryWords } from "./inspector/words";
import { useSource } from "./source/context";
import { connectionLook, noticesFor, unavailableSourceWords, unpushedNotice, type ConnectionLook, type Notice } from "./notices";

export { connectionLook, noticesFor, type ConnectionLook, type Notice } from "./notices";
import type { SourceChoice } from "./source/boot";
import { duration as durationWords, isMoment, timecodeInline } from "./vocab";
import { When } from "./When";
import { LOST_RANGES_ACTION, lostRangeGroups, lostRangeLines, lostRangeWhere } from "./gaps";
import { StopFloorButton, StopFloorDialog } from "./StopFloor";

// ---------------------------------------------------------------- the two sources

export const SOURCE_WORDS: Record<SceneSource, { label: string; short: string; description: string }> = {
  live: { label: "Live Factory", short: "Live", description: "Real execution, as the observer reads it from this project's Factory files, arriving as it happens." },
  simulation: { label: "Simulation", short: "Simulation", description: "A recorded scenario of invented work, running on its own. It reads no Factory state and is never real execution." },
};

/** The source's own glyph: a broadcast dot (live), a dashed ring (simulation). */
export function SourceGlyph({ source, size = 10 }: { source: SceneSource; size?: number }) {
  return (
    <svg aria-hidden="true" width={size} height={size} viewBox="0 0 10 10" className="shrink-0">
      {source === "live" ? (
        <>
          <circle cx="5" cy="5" r="2.4" style={{ fill: "currentColor" }} />
          <circle cx="5" cy="5" r="4.3" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.1 }} />
        </>
      ) : (
        <circle cx="5" cy="5" r="4" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.4, strokeDasharray: "2 1.6" }} />
      )}
    </svg>
  );
}

const TONE: Record<SceneSource, string> = {
  // Live: the factory's live ink on its soft ground, solid line.
  live: "border-factory-live bg-factory-live-soft text-factory-live",
  // Simulation: the warning tone, dashed: the M6.0 stamp.
  simulation: "border-dashed border-warning-line bg-warning-soft text-warning-ink",
};

/** The badge itself, without the menu (Theater Mode, anywhere that only labels). */
export function SourceStamp({ source, size = "md", className }: { source: SceneSource; size?: "md" | "lg"; className?: string }) {
  const words = SOURCE_WORDS[source];
  return (
    <span
      data-source-badge={source}
      // The M6.0 hook stays on the simulation's stamp.
      data-simulation-stamp={source === "simulation" ? "" : undefined}
      title={words.description}
      className={cn(
        "inline-flex shrink-0 select-none items-center gap-1.5 rounded-xs border font-sans font-bold",
        size === "md" ? "h-6 px-2 text-caption" : "h-7 px-2.5 text-label",
        TONE[source],
        className,
      )}
    >
      <SourceGlyph source={source} size={size === "md" ? 10 : 12} />
      {words.label}
    </span>
  );
}

function MenuItem({ choice, current, available, onPick, children }: { choice: SourceChoice; current: SceneSource; available: boolean; onPick: (c: SourceChoice) => void; children: ReactNode }) {
  const on = current === choice;
  return (
    <button
      type="button"
      role="menuitemradio"
      aria-checked={on}
      disabled={!available && !on}
      onClick={() => onPick(choice)}
      className="flex w-full items-start gap-2.5 rounded-sm px-2 py-2 text-left hover:bg-surface-sunken disabled:cursor-not-allowed disabled:opacity-60"
    >
      <span className="mt-0.5 inline-flex size-4 shrink-0 items-center justify-center">{on ? <Check aria-hidden="true" className="size-4 text-ink" /> : null}</span>
      <span className="min-w-0 flex-1">{children}</span>
    </button>
  );
}

/** The source badge in the top bar: what is shown, and the menu to read something else. */
export function SourceBadge({ open: openProp, onOpenChange }: { open?: boolean; onOpenChange?: (open: boolean) => void } = {}) {
  const source = useSceneStore((s) => s.source);
  const { observer, switchTo } = useSource();
  const [openOwn, setOpenOwn] = useState(false);
  const open = openProp ?? openOwn;
  const setOpen = onOpenChange ?? setOpenOwn;
  const words = SOURCE_WORDS[source];
  const real = observer === "answered";
  const pick = (choice: SourceChoice) => {
    setOpen(false);
    if (choice !== source) switchTo(choice);
  };
  const [stopping, setStopping] = useState(false);
  return (
    <>
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-label={`Source: ${words.label}. Choose what to show`}
          aria-keyshortcuts="S"
          aria-haspopup="menu"
          data-source-menu=""
          className={cn("inline-flex h-6 shrink-0 items-center gap-1.5 rounded-xs border px-2 font-sans text-caption font-bold outline-offset-2", TONE[source])}
        >
          <SourceGlyph source={source} />
          {words.label}
          <ChevronDown aria-hidden="true" className="size-3.5 opacity-80" />
        </button>
      </PopoverTrigger>
      <PopoverContent className="w-80 p-2" aria-label="What to show">
        <div role="menu" aria-label="Source" className="mt-1 flex flex-col">
          <MenuItem choice="live" current={source} available={real} onPick={pick}>
            <span className="flex items-center gap-1.5 text-body-sm font-semibold text-ink">
              <SourceGlyph source="live" /> Live Factory
            </span>
            <span className="block text-caption text-ink-muted">{real ? SOURCE_WORDS.live.description : "Needs the observer: open the link /mach floor printed in Claude Code."}</span>
          </MenuItem>
          <MenuItem choice="simulation" current={source} available onPick={pick}>
            <span className="flex items-center gap-1.5 text-body-sm font-semibold text-ink">
              <SourceGlyph source="simulation" /> Simulation
            </span>
            <span className="block text-caption text-ink-muted">{SOURCE_WORDS.simulation.description}</span>
          </MenuItem>
        </div>
        <StopFloorButton
          onClick={() => {
            setOpen(false);
            setStopping(true);
          }}
        />
      </PopoverContent>
    </Popover>
    <StopFloorDialog open={stopping} onOpenChange={setStopping} />
    </>
  );
}

// ---------------------------------------------------------------- the connection

function ConnectionGlyph({ state }: { state: ConnectionLook["state"] }) {
  return (
    <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" className="shrink-0">
      {state === "live" ? <circle cx="5" cy="5" r="3.6" style={{ fill: "currentColor" }} /> : null}
      {state === "connecting" || state === "reconnecting" ? (
        <>
          <circle cx="5" cy="5" r="3.6" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.3 }} />
          <path d="M5 1.4A3.6 3.6 0 0 1 8.6 5H5Z" style={{ fill: "currentColor" }} />
        </>
      ) : null}
      {state === "stale" ? (
        <>
          <circle cx="5" cy="5" r="3.6" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.3 }} />
          <path d="M5 2.8V5.2L6.6 6.2" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.2, strokeLinecap: "round" }} />
        </>
      ) : null}
      {state === "disconnected" ? <path d="M2 2L8 8M8 2L2 8" style={{ stroke: "currentColor", strokeWidth: 1.6, strokeLinecap: "round" }} /> : null}
    </svg>
  );
}

const CONNECTION_TONE: Record<ConnectionLook["state"], string> = {
  connecting: "border-line-strong text-ink-muted",
  live: "border-factory-live text-factory-live",
  reconnecting: "border-dashed border-warning-line text-warning-ink",
  stale: "border-warning-line bg-warning-soft text-warning-ink",
  disconnected: "border-danger-line bg-danger-soft text-danger-ink",
};

/** Seconds, in words. */
const ageWords = (seconds: number) => (seconds < 1 ? "under a second" : durationWords(seconds * 1000));

const maxOf = (a: number | null, b: number | null): number | null => (a === null ? b : b === null ? a : Math.max(a, b));

/** The last value that was not null: a fact once reported is not taken back between two reports. */
function useLastKnown(value: number | null): number | null {
  const [kept, setKept] = useState<number | null>(value);
  if (value !== null && value !== kept) setKept(value);
  return value ?? kept;
}

/** The facts behind the connection badge: also shown in the inspector's "the run now". */
export function ConnectionFacts({ connection }: { connection: ConnectionStatus }) {
  const factory = useSceneStore((s) => s.factoryStatus);
  const unavailable = unavailableSourceWords(factory?.sources);
  const look = connectionLook(connection, unavailable);
  const heartbeat = connection.supervisor?.heartbeatAgeSeconds ?? factory?.supervisor.heartbeatAgeSeconds ?? null;
  const leasePresent = connection.supervisor?.present || factory?.supervisor.leasePresent;
  const fresh = factory?.supervisor.heartbeatFresh ?? connection.supervisor?.live ?? null;
  // The runtime version's state for the selected execution, when one is selected (observer M6.2).
  const runtime = useSceneStore((s) => {
    const sel = s.selection;
    if (!sel || refKind(sel) !== "execution") return null;
    const id = refId(sel);
    return runtimeStateWords(streamObservationOf(s.log.head(), id, sourceRuntimeOf(s.factoryStatus?.sources, id)));
  });
  // Every stream's runtime, summed by the observer (`/health` `ingest.runtime`, observer M6.2).
  const runtimes = factory?.runtime ? runtimeSummaryWords(factory.runtime) : null;
  // How far behind the Factory this page is: the observer's settled history and how long it held the
  // newest record, said once. The last value reported is kept, so the line never flips to nothing
  // between two reports.
  // Where the history this page holds begins: said here, once, after the first read is over (so it does not change under the reader while it loads).
  const lastRecord = useSceneStore((s) => s.log.headTime());
  const heldFrom = useSceneStore((s) => (s.log.size() > 0 && s.connection !== null && s.connection.state !== "connecting" && isMoment(s.extent.start) ? s.extent.start : null));
  const behind = useLastKnown(maxOf(connection.sourceLagMs, connection.deliveryLagMs ?? factory?.delivery?.lastHoldMs ?? null));
  const rows: Array<[string, ReactNode]> = [
    // Under the "Connection" heading: its state, not a second "Connection".
    ["State", look.sentence],
    ...(unavailable ? ([["Sources", `Unavailable: ${unavailable}`]] as Array<[string, ReactNode]>) : []),
    // Two facts, two labels: when the observer last answered (now, while connected), and when the newest record was written.
    ["Connection confirmed", isMoment(connection.heardAt) ? <When key="c" t={connection.heardAt} /> : "Not yet"],
    ["Last record", isMoment(lastRecord) ? <When key="r" t={lastRecord} /> : "None received yet"],
    ...(heldFrom !== null ? ([["History held from", <When key="h" t={heldFrom} />]] as Array<[string, ReactNode]>) : []),
    ...(behind !== null ? ([["Behind the Factory", behind < 1000 ? "under a second" : durationWords(behind)]] as Array<[string, ReactNode]>) : []),
    // A heartbeat no record gives is left out, not said to be missing.
    ...(leasePresent === false
      ? ([["Supervisor", "No Factory Supervisor is running here."]] as Array<[string, ReactNode]>)
      : heartbeat !== null
        ? ([["Supervisor heartbeat", `${ageWords(heartbeat)} ago${fresh === false ? ", not fresh" : fresh ? ", fresh" : ""}`]] as Array<[string, ReactNode]>)
        : []),
    ["Records", receivedWords(connection)],
  ];
  if (runtimes) rows.push(["Claude Code streams", runtimes]);
  if (runtime) rows.push(["Selected execution", runtime]);
  if (connection.gaps || connection.resets) rows.push(["Recovered", `${connection.gaps} gap${connection.gaps === 1 ? "" : "s"}, ${connection.resets} index rebuild${connection.resets === 1 ? "" : "s"}`]);
  if (connection.refused) rows.push(["Not understood", `${connection.refused} line${connection.refused === 1 ? "" : "s"} were not version 3 events and were left out`]);
  if (connection.reason && connection.state !== "live") rows.push(["Why", connection.reason]);
  return (
    <dl className="grid grid-cols-[minmax(96px,auto)_1fr] gap-x-3 gap-y-1.5 text-body-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-ink-subtle">{k}</dt>
          <dd className="min-w-0 break-words text-ink">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

/** The connection badge (live only). */
export function ConnectionBadge() {
  const connection = useSceneStore((s) => s.connection);
  // M6.6 (reliability defect 4): a source gone or unreadable is said here, on every workspace.
  const unavailable = useSceneStore((s) => unavailableSourceWords(s.factoryStatus?.sources));
  if (!connection) return null;
  const look = connectionLook(connection, unavailable);
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          data-connection={look.state}
          data-source-unavailable={look.unavailable ?? undefined}
          aria-label={`Connection: ${look.label}. Details`}
          className={cn("inline-flex h-6 min-w-0 shrink items-center gap-1.5 rounded-full border px-2 text-caption font-semibold tabular", look.unavailable ? CONNECTION_TONE.stale : CONNECTION_TONE[look.state])}
        >
          <ConnectionGlyph state={look.state} />
          {/* "Live" is always said beside its dot; a longer label ("Stale since 18:50", "Disconnected, retrying") folds to its glyph below 1280 px, so the top bar never clips (M6.6); the name keeps it. */}
          <span className={cn("truncate", look.unavailable ? "max-[1279px]:sr-only" : look.state === "live" || look.state === "connecting" ? "" : "max-[1279px]:sr-only")}>{look.label}</span>
        </button>
      </PopoverTrigger>
      <PopoverContent className="w-96" aria-label="Connection">
        <p className="mb-2 text-label text-ink">The observer connection</p>
        <ConnectionFacts connection={connection} />
        <p className="mt-3 text-caption text-ink-subtle">The Factory Floor never starts, pauses or schedules work. A decision made in "Needs you", and the Stop, are carried out by MACH, as in Claude Code.</p>
      </PopoverContent>
    </Popover>
  );
}

// ---------------------------------------------------------------- completeness

/**
 * The completeness of the scene now in words, as one string so the badge re-renders only when it
 * changes.
 */
export function completenessKey(s: { log: { sceneAt(t: number): { completeness: Completeness } }; source: SceneSource; now: number }): string {
  if (s.source === "simulation") return "";
  const c = s.log.sceneAt(s.now).completeness;
  const words = completenessWords(c);
  return words ? `${words.state}|${c.since ?? ""}|${words.why}` : "";
}

/**
 * History completeness next to the badge, only when it is not complete (D8): partial only where
 * history was lost; records received and not interpreted are said as such, quietly.
 */
export function CompletenessBadge() {
  const key = useSceneStore(completenessKey);
  // Each lost range, the page's and the observer's (gaps.ts): read for the popover, the same objects until they change.
  const gaps = useSceneStore((s) => (s.source === "simulation" ? null : s.log.sceneAt(s.now).completeness.gaps));
  const observerRanges = useSceneStore((s) => s.factoryStatus?.history?.lostRanges ?? null);
  const ranges = useMemo(() => lostRangeLines(gaps ?? [], observerRanges ?? []), [gaps, observerRanges]);
  const groups = useMemo(() => lostRangeGroups(ranges), [ranges]);
  if (!key) return null;
  const [state, sinceText, ...rest] = key.split("|");
  const why = rest.join("|");
  const since = sinceText ? Number(sinceText) : null;
  // The label is the state alone: how far back the history goes is said once, in the top bar ("History held from"); since when it is partial, in the popover.
  const label = state === "reconstructed" ? "Reconstructed" : state === "partial" ? "Partial" : "Not all interpreted";
  const sinceWords = since !== null && state !== "not-interpreted" ? ` Since ${timecodeInline(since)}.` : "";
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          data-completeness={state}
          title={why}
          aria-label={`${label}. ${why} Details`}
          className="inline-flex h-6 shrink-0 items-center gap-1.5 rounded-xs border border-dashed border-line-strong px-2 text-caption font-semibold text-ink-muted outline-offset-2 hover:bg-surface-sunken"
        >
          <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10">
            <path d="M1 5H3.4M6.6 5H9" style={{ stroke: "currentColor", strokeWidth: 1.4 }} />
            <path d="M4.2 2.5L5.8 7.5" style={{ stroke: "currentColor", strokeWidth: 1.2 }} />
          </svg>
          {label}
        </button>
      </PopoverTrigger>
      <PopoverContent className="w-[28rem] max-w-[calc(100vw-2rem)]" aria-label="History not complete">
        <p className="text-label text-ink">History not complete</p>
        <p className="mt-1 text-body-sm text-ink-muted">{why}{sinceWords}</p>
        {ranges.length ? (
          <>
            <p className="mt-3 text-label text-ink-muted">What was lost</p>
            {/* Each reason said once, in words, above the ranges it explains. */}
            <div className="mt-1 flex max-h-64 flex-col gap-2 overflow-y-auto text-body-sm text-ink" data-lost-ranges={ranges.length}>
              {groups.map((g) => (
                <div key={g.reason}>
                  <p className="text-ink">{g.reason}.</p>
                  <ul className="mt-0.5 flex flex-col gap-1">
                    {g.lines.map((r) => (
                      <li key={r.id} className="border-l-2 border-line-strong pl-2 text-ink-muted">
                        {lostRangeWhere(r)}
                        {r.noticed ? `; noticed ${r.noticed}` : ""}
                      </li>
                    ))}
                  </ul>
                </div>
              ))}
            </div>
          </>
        ) : state === "partial" ? (
          <p className="mt-3 text-body-sm text-ink-muted">The ranges themselves are not listed: this page and the observer hold only how many were lost.</p>
        ) : null}
        <p className="mt-3 border-t border-line pt-2 text-caption text-ink-muted">{LOST_RANGES_ACTION}</p>
      </PopoverContent>
    </Popover>
  );
}

// ---------------------------------------------------------------- the stage notice

/**
 * The honest empty and failure states: at most one over the stage (the most important), and the
 * Factory's steady state on this machine (unattended runs off, paused) for the top bar's chip, each chosen
 * on its own so a chip never hides an empty or failing stage's notice.
 */
export function useNotices(): { stage: Notice | null; chip: Notice | null } {
  const source = useSceneStore((s) => s.source);
  const connection = useSceneStore((s) => s.connection);
  const empty = useSceneStore((s) => s.source !== "simulation" && s.log.size() === 0);
  const { notice, observer } = useSource();
  const factory = useSceneStore((s) => s.factoryStatus);
  // A fresh live page has received nothing yet; give history a moment before calling it empty.
  const [settled, setSettled] = useState(false);
  useEffect(() => {
    const id = window.setTimeout(() => setSettled(true), 2500);
    return () => window.clearTimeout(id);
  }, []);
  return noticesFor({ source, connection, empty, settled, notice, observer, factory });
}

/** The notice over the stage, if any (the chip's steady states are not among them). */
export function useStageNotice(): Notice | null {
  return useNotices().stage;
}

/**
 * The notice over a workspace: over the top of the floor's stage, or (`at="bottom"`) floating over the
 * foot of Analytics' sheet, clear of its header and filters (M6.6, I-02). Either way it floats, so
 * nothing moves when it appears, and it is a polite status (role="status").
 */
export function StageNotice({ at = "top" }: { readonly at?: "top" | "bottom" } = {}) {
  const n = useStageNotice();
  if (!n) return null;
  const tone = n.tone === "danger" ? "border-danger-line bg-danger-soft" : n.tone === "warning" ? "border-warning-line bg-warning-soft" : "border-info-line bg-info-soft";
  const ink = n.tone === "danger" ? "text-danger-ink" : n.tone === "warning" ? "text-warning-ink" : "text-info-ink";
  return (
    <div className={cn("pointer-events-none absolute inset-x-0 z-20 flex justify-center px-4", at === "top" ? "top-3" : "bottom-4")}>
      <div key={n.key} role="status" data-stage-notice={n.key} className={cn("pointer-events-auto max-w-[560px] rounded-md border px-3.5 py-2.5 shadow-1", tone)}>
        <p className={cn("text-label", ink)}>{n.title}</p>
        <p className="mt-0.5 text-body-sm text-ink">{n.body}</p>
      </div>
    </div>
  );
}

/**
 * The Factory's steady state on this machine (unattended runs off, paused) as a chip in the top bar: one tab
 * stop, never over the stage. Its popover holds the whole notice, including that nothing in the
 * Factory Floor can change it; screen readers hear the notice from the chip itself.
 */
export function FactoryStateChip() {
  const n = useNotices().chip;
  if (!n?.chip) return null;
  return <NoticeChip n={{ ...n, chip: n.chip }} />;
}

/**
 * Merged tickets on main here and not on GitHub (merge.method "local"): a quiet chip beside the Factory's state,
 * information and not an alarm; its popover says what to do. The Factory Floor pushes nothing.
 */
export function UnpushedChip() {
  const source = useSceneStore((s) => s.source);
  const unpushed = useSceneStore((s) => s.factoryStatus?.running?.unpushed ?? null);
  const n = unpushedNotice(source, unpushed);
  if (!n?.chip) return null;
  // Its words stay in sight at every width: an icon alone is how the doctor's warning went unseen.
  return <NoticeChip n={{ ...n, chip: n.chip }} worded />;
}

/**
 * A notice as a chip in the top bar: one tab stop, the whole notice in its popover and for screen readers. `worded`
 * keeps its short label in sight on a narrow window too; otherwise the label shows from 1600px.
 */
function NoticeChip({ n, worded = false }: { readonly n: Notice & { readonly chip: string }; readonly worded?: boolean }) {
  const bodyId = useId();
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          data-factory-state={n.key}
          aria-label={n.title.startsWith(n.chip) ? `${n.title}. Details` : `${n.chip}: ${n.title}. Details`}
          aria-describedby={bodyId}
          title={n.title}
          className="inline-flex h-6 shrink-0 items-center gap-1.5 rounded-xs border border-info-line bg-info-soft px-2 text-caption font-semibold text-info-ink"
        >
          <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" className="shrink-0">
            <circle cx="5" cy="5" r="4" style={{ fill: "none", stroke: "currentColor", strokeWidth: 1.2 }} />
            <path d="M5 4.4V7.4M5 2.6V2.8" style={{ stroke: "currentColor", strokeWidth: 1.3, strokeLinecap: "round" }} />
          </svg>
          <span className={worded ? undefined : "max-[1599px]:sr-only"}>{n.chip}</span>
          <span id={bodyId} className="sr-only">
            {n.body}
          </span>
        </button>
      </PopoverTrigger>
      <PopoverContent className="w-96" aria-label={n.title}>
        <div data-stage-notice={n.key}>
          <p className="text-label text-info-ink">{n.title}</p>
          <p className="mt-1 text-body-sm text-ink">{n.body}</p>
        </div>
      </PopoverContent>
    </Popover>
  );
}
