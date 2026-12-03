/**
 * The Line workspace (the Factory Floor's default): a "Needs you" strip on top, the board of
 * stations and tickets, and a side panel. Everything is read from the one store at the moment it
 * holds now; the selection is the store's, so the Floor and Analytics see the same ticket picked.
 *
 * M23: where the observer can reach MACH's run.py, "Needs you" is MACH's own list (src/needs) and the side
 * panel of a ticket in it is where the person decides; MACH records the decision. Elsewhere (the
 * Simulation, or no run.py) the panel offers a `/mach` command to copy and run in Claude Code.
 */
import { useCallback, useId, useMemo, useState } from "react";
import { cn } from "@mach/ui";
import { approverName, newestMoment, PersonWords, refId, refKind, type CellState, type EntityRef } from "../sim";
import { showOnFloor, useScene, useSceneStore, useStore } from "../scene";
import { indexFor, lastAtOrBefore } from "../shell/history";
import { ticketOfRef } from "../atlas/derive";
import { duration, timecodeInline } from "../shell/time";
import { useStageNotice } from "../shell/SourceBadge";
import { Board } from "./Board";
import { feedOf, LINE_STATIONS, lineModel, needVerbOf, rowOfCell, rowWithNeed, stationStats, STATE_WORDS, type LineRow } from "./model";
import { StateShape, STATE_TONE } from "./Marks";
import { Feed, StationPanel, TicketPanel } from "./Panels";
import { TicketRecord } from "./Record";
import { useSource } from "../shell/source/context";
import { commandsPanel, laneLine, lanesPanel, withLaneMarker, type LaneLine } from "./lanesModel";
import { lanesKey, useCellLanes } from "./useLanes";
import "./line.css";
import { TriangleAlert } from "lucide-react";
import { useNeeds, type Outcome, type Waiting } from "../needs/context";
import { DecidePanel, OutcomeLine } from "../needs/Decide";
import { notRunningWords, parkedSaid, WAITING_WORDS, type NeedTicket } from "../needs/model";
import { ticketsUnderWay } from "../shell/freshness";
import { Back } from "./Panels";
import { StoppedPanel } from "../stopped/StoppedPanel";
import { usePeopleVersion } from "../live/people";
import { UncheckedText } from "../text/UncheckedText";
import { uncheckedView } from "../text/unchecked";

/** After a stopped ticket is opened: focus "What stopped it" once its panel is drawn. */
export function focusStopped(ticket: string): void {
  if (typeof window === "undefined") return;
  window.requestAnimationFrame(() =>
    window.requestAnimationFrame(() => {
      const panel = document.querySelector<HTMLElement>(`[data-stopped-panel="${CSS.escape(ticket)}"] [data-stopped-heading]`);
      panel?.focus();
      panel?.scrollIntoView({ block: "start" });
    }),
  );
}

/**
 * The panel a selection shows: a ticket's row, a station's column, or nothing (the feed). A ticket the
 * board does not list (one of the older landed ones) still gets its panel, from its cell.
 */
function panelOf(selection: EntityRef | null, rows: readonly LineRow[], ticketOf: (ref: EntityRef) => string | null, unlisted: (ticket: string) => LineRow | null): { row: LineRow | null; column: number | null } {
  if (!selection) return { row: null, column: null };
  const kind = refKind(selection);
  const id = refId(selection);
  if (kind === "station" && !id.includes("/")) {
    const column = LINE_STATIONS.findIndex((s) => s.key === id || s.visits.includes(id as never));
    return { row: null, column: column < 0 ? null : column };
  }
  const ticket = kind === "cell" ? id : kind === "slice" ? (rows.find((r) => r.sliceId === id)?.ticketId ?? null) : ticketOf(selection);
  return { row: rows.find((r) => r.ticketId === ticket) ?? (ticket ? unlisted(ticket) : null), column: null };
}

/** A note whose first sentence alone is shown on a phone (the rest is read out, and shown from 700 px): the Line keeps the page. */
function FirstSentenceOnPhone({ text }: { text: string }) {
  const cut = text.indexOf(". ");
  if (cut < 0) return <>{text}</>;
  return (
    <>
      {text.slice(0, cut + 1)}
      <span className="max-[699px]:sr-only">{text.slice(cut + 1)}</span>
    </>
  );
}


/** One item in the strip: a Line row, MACH's list entry for it, or both. */
interface NeedItem {
  readonly ticketId: string;
  readonly row: LineRow | null;
  readonly need: NeedTicket | null;
}

/**
 * The strip of tickets waiting for a person or stopped, longest waiting first. Where MACH's own list is read
 * (M23) it is that list, in MACH's order; an item shows what a decision made here answered until the event
 * stream catches up. With nothing running here and something waiting, it says how the work carries on.
 */
function NeedsYou({
  items,
  now,
  onPick,
  outcomes,
  waiting,
  notRunning,
  worked = 0,
}: {
  items: readonly NeedItem[];
  now: number;
  onPick: (item: NeedItem) => void;
  outcomes: Readonly<Record<string, Outcome>>;
  waiting: Readonly<Record<string, Waiting>>;
  notRunning: boolean;
  /** Tickets under way with no supervisor (shell/freshness.ts ticketsUnderWay): said, so the footer never contradicts a run at work. */
  worked?: number;
}) {
  // On a phone the band is one line with its count, opened on a tap: the Line keeps the page.
  const [open, setOpen] = useState(false);
  const listId = useId();
  return (
    // Each card says what you must do, whole (never cut): the reason is in the ticket's panel. At most two
    // rows show; more tickets scroll inside, from the top. The line on how the work carries on
    // stands under them, never half in view.
    <>
    {items.length > 0 ? (
      <button
        type="button"
        aria-expanded={open}
        aria-controls={listId}
        onClick={() => setOpen((o) => !o)}
        className="flex shrink-0 items-center gap-2 border-b border-line bg-canvas px-4 py-2 text-left text-body-sm font-semibold text-ink min-[700px]:hidden"
        data-needs-toggle=""
      >
        <span className="text-warning-ink">Needs you</span>
        <span className="tabular">{items.length === 1 ? "1 ticket" : `${items.length} tickets`}</span>
        <span className="ml-auto text-caption font-normal text-ink-muted">{open ? "Hide" : "Show"}</span>
      </button>
    ) : null}
    <section
      id={listId}
      aria-labelledby="needs-you"
      className={cn(
        "max-h-[148px] shrink-0 flex-wrap items-stretch gap-2 overflow-y-auto overscroll-contain border-b border-line bg-canvas px-4 py-2 min-[700px]:flex min-[700px]:max-h-[160px] min-[700px]:py-2.5",
        items.length > 0 && !open ? "hidden" : "flex",
      )}
      data-needs-you={items.length}
    >
      <h2 id="needs-you" tabIndex={-1} className="self-center text-label text-ink outline-none max-[699px]:sr-only min-[700px]:min-w-[88px]">
        Needs you{items.length > 2 ? <span className="ml-1 font-normal text-ink-muted tabular">({items.length})</span> : null}
      </h2>
      {items.length === 0 ? (
        <p className="self-center text-body-sm text-ink-muted" data-needs-none="">
          Nothing is waiting for a person.
        </p>
      ) : (
        items.map((item) => {
          const row = item.row;
          const state = row?.state ?? "person";
          const outcome = outcomes[item.ticketId];
          const said = waiting[item.ticketId]
            ? `${WAITING_WORDS}.`
            : (outcome?.refusal ?? outcome?.decided?.now ?? (outcome?.decided?.inConversation ? outcome.decided.why : null));
          // MACH's warning (another worker may be on it) in the warning tone, under the line: never in place of the choice.
          const warning = item.need?.warnings[0] ?? null;
          return (
            <button
              key={item.ticketId}
              type="button"
              onClick={() => (onPick(item), setOpen(false))}
              data-need={item.ticketId}
              className={cn("flex min-h-[44px] min-w-0 flex-[1_1_260px] items-center gap-2.5 rounded-md border px-3 py-1.5 text-left", STATE_TONE[state], state === "stopped" && "rounded-xs")}
            >
              <StateShape state={state} size={14} />
              <span className="min-w-0 flex-1">
                {/* What you must do, and the ticket, whole: it wraps rather than being cut. How long it has waited sits beside it. */}
                <span className="flex flex-wrap items-baseline gap-x-2">
                  <span className="text-body-sm font-semibold text-ink">
                    {needVerbOf(row, item.need)} <span className="whitespace-nowrap font-mono text-[13px]">{item.ticketId}</span>
                  </span>
                  <span className="ml-auto whitespace-nowrap text-caption text-ink-muted">{row && row.since !== null ? `waiting ${duration(Math.max(0, now - row.since))}` : STATE_WORDS[state]}</span>
                </span>
                {/* What a decision made here answered, until the records catch up: the only sentence a card adds. */}
                {said ? (
                  <span className="block text-caption text-ink-muted" data-need-said="">
                    {said}
                  </span>
                ) : null}
                {warning ? (
                  <span className="mt-0.5 flex items-start gap-1.5 text-caption text-warning-ink" data-need-warning="">
                    <TriangleAlert aria-hidden="true" className="mt-[2px] size-3.5 shrink-0" />
                    <span>{warning}</span>
                  </span>
                ) : null}
              </span>
            </button>
          );
        })
      )}
    </section>
    {notRunning && items.length > 0 ? (
      <p className="shrink-0 border-b border-line bg-canvas px-4 py-1.5 text-caption text-ink-muted" data-needs-not-running="">
        <FirstSentenceOnPhone text={notRunningWords(items.some((i) => i.row?.state === "stopped" || i.need?.state === "escalated"), worked)} />
      </p>
    ) : null}
    </>
  );
}

/** "Approved by Dana Reyes, 12 Nov 12:40 AM.": the person's approval the ticket's records hold, latest first; null when none is recorded. */
function approvedByWords(cell: CellState | null): string | null {
  const review = cell ? [...cell.reviews].reverse().find((r) => r.humanApproval) : undefined;
  if (!cell || !review?.humanApproval) return null;
  const name = approverName(cell.ticketId, review.round, "approved", review.humanApproval.by);
  return name ? `Approved by ${PersonWords(name)}, ${timecodeInline(review.humanApproval.at)}.` : null;
}

export function LineWorkspace() {
  const store = useStore();
  const scene = useScene();
  const source = useSceneStore((s) => s.source);
  // Durations are read to the second (the simulation's to ten scenario seconds, one of the wall clock): no render per frame.
  const now = useSceneStore((s) => (s.source === "simulation" ? Math.floor(s.now / 10_000) * 10_000 : Math.floor(s.now / 1000) * 1000));
  const selection = useSceneStore((s) => s.selection);
  const moments = useSceneStore((s) => indexFor(s).moments);
  // The feed's clock: the time of the last moment at or before now, so the feed changes only when a
  // moment is reached (not every frame) and never lists one later than the clock.
  const feedNow = useSceneStore((s) => lastAtOrBefore(indexFor(s).moments, s.now)?.t ?? Number.NEGATIVE_INFINITY);
  // A person's name arriving (src/live/people.ts) changes what a row says.
  const people = usePeopleVersion();
  // M23: MACH's own "Needs you" list, where it can be read: the rows read it through ticketNow (sim/now.ts).
  const needs = useNeeds();
  const model = useMemo(() => lineModel(scene, now), [scene, now, people, needs.list]); // eslint-disable-line react-hooks/exhaustive-deps
  const needOf = useMemo(() => new Map((needs.list?.tickets ?? []).map((t) => [t.ticketId, t] as const)), [needs.list]);
  const rows = useMemo(() => (needOf.size ? model.rows.map((r) => rowWithNeed(r, needOf.get(r.ticketId))) : model.rows), [model.rows, needOf]);
  const stats = useMemo(() => stationStats(scene, rows), [scene, rows]);
  // The newest record the page holds (real history): it leads the feed, as it is the top bar's "last record".
  const newest = useSceneStore((s) => (s.source === "simulation" ? null : newestMoment(s.log)));
  const feed = useMemo(() => feedOf(moments, feedNow, 12, newest), [moments, feedNow, newest]);
  const notice = useStageNotice();
  // While the page connects and reads the history: said as such, never "Connected and waiting" (scene/connection.ts loading).
  const connecting = useSceneStore((s) => s.source !== "simulation" && s.connection?.state === "connecting");
  const loadingWords = useSceneStore((s) => (s.connection?.loading && s.connection.loading.read > 0 ? `${s.connection.loading.read.toLocaleString("en-GB")}${s.connection.loading.of !== null ? ` of ${s.connection.loading.of.toLocaleString("en-GB")}` : ""} records read.` : null));
  const [record, setRecord] = useState<string | null>(null);

  const { row, column } = useMemo(
    () =>
      panelOf(
        selection,
        rows,
        (ref) => ticketOfRef(scene, ref),
        (ticket) => (scene.cells[ticket] ? rowWithNeed(rowOfCell(scene, scene.cells[ticket], now), needOf.get(ticket)) : null),
      ),
    [selection, rows, scene, now, needOf],
  );
  // M22: the lanes of each ticket at Build, and of the ticket in the side panel, read from the observer
  // and read again as their events arrive. The Simulation has no observer and shows no lanes.
  const { client } = useSource();
  const live = source !== "simulation";
  const buildColumn = LINE_STATIONS.findIndex((s) => s.key === "build");
  const wanted = useMemo(() => {
    const m = new Map<string, string>();
    if (!live) return m;
    for (const r of rows) if (r.column === buildColumn && scene.cells[r.ticketId]) m.set(r.ticketId, lanesKey(scene.cells[r.ticketId]));
    if (row && scene.cells[row.ticketId]) m.set(row.ticketId, lanesKey(scene.cells[row.ticketId]));
    return m;
  }, [live, rows, row, scene, buildColumn]);
  const replies = useCellLanes(live ? client : null, wanted);
  const lineLanes = useMemo(() => {
    const m = new Map<string, LaneLine>();
    for (const r of rows) {
      const line = r.column === buildColumn ? laneLine(replies.get(r.ticketId)?.lanes ?? null, scene.cells[r.ticketId] ?? null) : null;
      if (line) m.set(r.ticketId, line);
    }
    return m;
  }, [rows, replies, scene, buildColumn]);
  const boardRows = useMemo(() => rows.map((r) => withLaneMarker(r, lineLanes.get(r.ticketId) ?? null)), [rows, lineLanes]);
  const panelLanes = useMemo(() => (row ? lanesPanel(replies.get(row.ticketId)?.lanes ?? null, scene.cells[row.ticketId] ?? null) : null), [row, replies, scene]);
  const panelCommands = useMemo(() => (row ? commandsPanel(replies.get(row.ticketId)?.commands) : null), [row, replies]);

  const pickRow = useCallback((r: LineRow) => store.select(r.sliceId && !scene.cells[r.ticketId] ? (`slice:${r.sliceId}` as EntityRef) : (`cell:${r.ticketId}` as EntityRef), { focus: false }), [store, scene]);
  // "Needs you": MACH's own list where it can be read; else the Line's own reading of the records.
  const running = useSceneStore((s) => s.factoryStatus?.running ?? null);
  const worked = useSceneStore(ticketsUnderWay);
  const items = useMemo<NeedItem[]>(() => {
    if (!needs.list) return model.needs.map((r) => ({ ticketId: r.ticketId, row: r, need: null }));
    // MACH's list as it is now: a ticket that has left it (decided, here or elsewhere) leaves the strip. What a
    // decision made here answered stays in the ticket's side panel.
    // One list with the count (sim/now.ts waitingForPerson): MACH's, then what the records say waits for a person that MACH does not list.
    const listed = new Set(needs.list.tickets.map((t) => t.ticketId));
    return [...needs.list.tickets.map((t) => ({ ticketId: t.ticketId, row: rows.find((r) => r.ticketId === t.ticketId) ?? null, need: t })), ...model.needs.filter((r) => !listed.has(r.ticketId)).map((r) => ({ ticketId: r.ticketId, row: r, need: null }))];
  }, [needs.list, model.needs, rows]);
  // A ticket MACH lists that no record on this page shows yet is opened here, not through the store's selection.
  const [picked, setPicked] = useState<{ readonly ticket: string; readonly selection: EntityRef | null } | null>(null);
  const pickItem = useCallback(
    (item: NeedItem) => {
      if (item.row) {
        setPicked(null);
        pickRow(item.row);
      } else {
        setPicked({ ticket: item.ticketId, selection });
      }
      // "Unblock 6" opens what stopped it.
      if (item.row?.state === "stopped" || item.need?.state === "escalated") focusStopped(item.ticketId);
    },
    [pickRow, selection],
  );
  const pickedTicket = picked && picked.selection === selection ? picked.ticket : null;
  const selectedTicket = selection && refKind(selection) === "cell" ? refId(selection) : null;
  const panelTicket = pickedTicket ?? row?.ticketId ?? selectedTicket;
  const need = needs.find(panelTicket);
  const outcome = !need && panelTicket ? (needs.outcomes[panelTicket] ?? null) : null;
  // "Why it is here": MACH's own reason where its list gives one (said once; the decision part below does not
  // repeat it, nor the ticket's title); else the row's own reading of the records.
  // A ticket a person parked: the row's own reading (who, when, their words as a quotation); MACH's list gives its decisions only.
  const parkedRow = row?.state === "parked" ? row : null;
  const whyText = need && !parkedRow ? (need.reason ? uncheckedView(need.reason).full : need.summary) : (row?.why ?? null);
  // Approved and waiting to merge: who approved it, as MACH recorded it (the name learned from the observer), said beside MACH's reason.
  const approvedBy = need?.state === "merge" && panelTicket ? approvedByWords(scene.cells[panelTicket] ?? null) : null;
  const whyNode = need && !parkedRow ? (
    <>
      {need.reason ? <UncheckedText text={need.reason} /> : need.summary}
      {approvedBy ? <span className="block text-ink-muted" data-why-approver="">{approvedBy}</span> : null}
    </>
  ) : undefined;
  const decidePart = need ? (
    <DecidePanel key={need.ticketId} ticket={need} said={[whyText, row?.title ?? null, ...(parkedRow ? parkedSaid(need) : [])]} />
  ) : outcome && panelTicket ? (
    <section aria-label={`What was decided on ${panelTicket}`}>
      <h4 className="mb-1.5 text-label text-ink-muted">What it needs from you</h4>
      <OutcomeLine outcome={outcome} ticket={panelTicket} />
    </section>
  ) : undefined;
  const shownRow = pickedTicket && pickedTicket !== row?.ticketId ? null : row;
  // A ticket stopped for a person: the one panel that says what stopped it, with its decision (src/stopped).
  const stoppedPart =
    panelTicket && (row?.state === "stopped" || need?.state === "escalated") ? (
      <StoppedPanel
        key={`stopped-${panelTicket}`}
        ticketId={panelTicket}
        cell={scene.cells[panelTicket] ?? null}
        sentence={row?.why ?? need?.summary ?? "The line stopped work on it."}
        at={row?.since ?? null}
        need={need}
        live={live}
      />
    ) : undefined;
  const pickStation = useCallback((c: number) => store.select(`station:${LINE_STATIONS[c]!.key}` as EntityRef, { focus: false }), [store]);
  const back = useCallback(() => store.select(null), [store]);
  const recordRow = record ? (rows.find((r) => r.ticketId === record) ?? null) : null;

  const empty =
    source === "simulation"
      ? { title: "No ticket has started yet", body: "The simulated run is starting: its tickets appear here in a moment." }
      : notice
        ? { title: notice.title, body: notice.body }
        : connecting
          ? { title: "Loading the history", body: loadingWords ?? "Connecting to the observer; the tickets appear here once the history is read." }
          : { title: "No tickets on the line yet", body: "Connected and waiting: each ticket appears here as the Factory records it." };

  return (
    <div className="flex h-full min-h-0 flex-col" data-line-workspace="" data-line-rows={rows.length}>
      <NeedsYou items={items} now={now} onPick={pickItem} outcomes={needs.outcomes} waiting={needs.waiting} notRunning={needs.enabled && running?.running === false} worked={worked} />
      <div className="grid min-h-0 flex-1 grid-cols-[minmax(0,1fr)_360px] max-[899px]:grid-cols-1 max-[899px]:grid-rows-[minmax(0,1fr)_minmax(0,45%)] max-[699px]:grid-rows-[minmax(0,1fr)_minmax(0,36%)]">
        <div className="flex min-h-0 min-w-0 flex-col" data-line-home="" tabIndex={-1}>
          <Board
            rows={boardRows}
            lanes={lineLanes}
            stats={stats}
            now={now}
            landedHidden={model.landedHidden}
            selectedTicket={row?.ticketId ?? null}
            selectedColumn={column}
            onTicket={pickRow}
            onStation={pickStation}
            onRecord={(r) => setRecord(r.ticketId)}
            onStopped={(r) => {
              setPicked(null);
              pickRow(r);
              focusStopped(r.ticketId);
            }}
            empty={empty}
          />
        </div>
        <aside aria-label="Details" className="min-h-0 overflow-y-auto border-l border-line bg-surface px-5 py-4 max-[899px]:border-l-0 max-[899px]:border-t">
          {shownRow && row ? (
            <TicketPanel
              key={row.ticketId}
              row={row}
              now={now}
              lanes={panelLanes}
              commands={panelCommands}
              onBack={back}
              onRecord={() => setRecord(row.ticketId)}
              onFloor={() => showOnFloor(store, { ref: `cell:${row.ticketId}` as EntityRef })}
              decide={decidePart}
              why={whyNode}
              stopped={stoppedPart}
            />
          ) : stoppedPart ? (
            <div data-line-panel="ticket" data-ticket={panelTicket ?? ""}>
              <Back onBack={() => (setPicked(null), back())} />
              <p className="mt-4 font-mono text-[13px] text-ink-muted">{panelTicket}</p>
              <h3 tabIndex={-1} data-inspector-heading="" className="mb-4 font-sans text-title-3 font-bold leading-snug text-ink outline-none">
                {panelTicket} is stopped
              </h3>
              {stoppedPart}
            </div>
          ) : need || (outcome && panelTicket) ? (
            <div data-line-panel="ticket" data-ticket={panelTicket ?? ""}>
              <Back onBack={() => (setPicked(null), back())} />
              <p className="mt-4 font-mono text-[13px] text-ink-muted">{panelTicket}</p>
              <h3 tabIndex={-1} data-inspector-heading="" className="mb-4 font-sans text-title-3 font-bold leading-snug text-ink outline-none">
                {need ? `${panelTicket} waits for you` : `${panelTicket}: decided here`}
              </h3>
              {decidePart}
            </div>
          ) : column !== null ? (
            <StationPanel key={column} column={column} stat={stats[column]} onBack={back} />
          ) : (
            <Feed moments={feed} onTicket={(ref) => store.select(ref, { focus: false })} />
          )}
        </aside>
      </div>
      {/* On a phone the board keeps the page: how decisions are made is said in Help. */}
      <p className="border-t border-line bg-canvas px-4 py-2 text-caption text-ink-subtle max-[699px]:hidden" data-line-footer="">
        {needs.enabled
          ? "A decision made here is recorded by MACH, as in Claude Code. Anything else: copy the command a ticket shows and run it in Claude Code."
          : "To change anything, copy the command a ticket shows and run it in Claude Code."}
      </p>
      <TicketRecord row={recordRow} now={now} onClose={() => setRecord(null)} />
    </div>
  );
}
