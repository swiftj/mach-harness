/**
 * The contextual inspector (spec f.9): follows the store's selection. A header (glyph, name, ID with
 * a link back to the ticket that owns it, state now), why it looks like this, one anatomy per entity
 * type (each linking what it relates to where that reads naturally), the record behind it and its
 * evidence. With nothing selected: the run now.
 */
import { Crosshair, X } from "lucide-react";
import { useMemo, type ReactNode } from "react";
import type { FactoryMarkShape, FactoryState, StationKind } from "@mach/ui";
import {
  ACTOR_KINDS,
  eventTitle,
  executionStatusOf,
  finalScene,
  isKnown,
  occurredMs,
  plainWords,
  visitStatusOf,
  whyOf,
  refId,
  SCENARIO,
  type ActorState,
  type AgentState,
  type AnyRef,
  type ArtifactState,
  type CellState,
  type DependencyState,
  type ExecutionState,
  type FindingState,
  type GateState,
  type ProjectEntity,
  type Scene,
  type SeatEntity,
  type SliceState,
  type ToolCallState,
  type VisitEntity,
  type WorkflowEntity,
  executionEndedAt,
  holdOf,
  type SupervisorState,
  ticketNow,
  ticketOfEntity,
  quietAt,
  type TicketNow,
} from "../../sim";
import { historyEndedAt, useScene, useSceneStore, useStore } from "../../scene";
import { ActorGlyph, AgentGlyph, ArtifactGlyph, CellGlyph, DependencyGlyph, ExecutionGlyph, GateGlyphSmall, SliceGlyph, StateWord, StationGlyph, ToolGlyph, ProjectGlyph } from "../glyphs";
import { IconButton } from "../IconButton";
import { artifactOf, selectable, gateOf, kindOf, gateState, outcomeState, roleOf, runState, schedulerLook, ticketLook, tierOf, toolFamily, getTimeBase } from "../vocab";
import {
  ActorAnatomy,
  AgentAnatomy,
  ArtifactAnatomy,
  CellAnatomy,
  DependencyAnatomy,
  ExecutionAnatomy,
  FindingAnatomy,
  GateAnatomy,
  ProjectAnatomy,
  dependencyNow,
  SeatAnatomy,
  SliceAnatomy,
  StationAnatomy,
  ToolAnatomy,
  VisitAnatomy,
  WorkflowAnatomy,
} from "./anatomies";
import { identityOf, parseStation, pickedVisitOf, selectEntity } from "./entity";
import { ownerOfId, ownerRefOf } from "./owner";
import { When } from "../When";
import { Elapsed, EntityLink, StationHistoryLink, timeCaveatWords, useEntityEvents } from "./parts";
import { analyticsStationOf } from "../../scene/analytics";
import { Provenance } from "./Provenance";
import { stationAcrossWords } from "./words";
import { RunNow } from "./RunNow";
import { EventWords, FreeText } from "./FreeText";
import { gatePositionWords, visitStateWords } from "./outcomes";
import { cellTiming, stationAcrossTiming, stationTiming, timingWords, type Timing } from "./timing";

interface Look extends Timing {
  glyph: ReactNode;
  state: FactoryState;
  mark?: FactoryMarkShape;
  word: string;
  /** An open gate: how long it has been open is said after its "since" time ("Waiting since 08:23, for 28 min"). */
  openFor?: boolean;
  /** Its ticket's records are quiet (sim/now.ts quietAt): an open span is measured to this last record, never to the clock. */
  until?: number;
}

/**
 * What a look says when its ticket's records have gone quiet (sim/now.ts quietAt): something still
 * open at the last record is "open at the last record", never at work or in progress, and how long it
 * was open stops at that record. A person's wait stays a person's wait.
 */
function settled(look: Look, quiet: number | null): Look {
  if (quiet === null || look.phase !== "running" || look.state === "human") return look;
  const atWork = look.state === "active" || look.word === "Checking" || look.word === "Running" || look.word === "Working";
  return {
    ...look,
    state: atWork ? "idle" : look.state,
    word: atWork ? "Open at the last record" : look.word,
    sinceWord: !look.sinceWord || /^(In progress|Latest visit began)/.test(look.sinceWord) ? "Open since" : look.sinceWord,
    until: quiet,
  };
}

/** The kinds named by free text (I-05): an agent by its label, a slice or cell by its title. */
function proseName(kind: string): "agentLabel" | "sliceTitle" | null {
  return kind === "agent" ? "agentLabel" : kind === "slice" || kind === "cell" ? "sliceTitle" : null;
}

/** Glyph, state and phase of an entity that exists now. */
function lookOf(entity: AnyRef, value: unknown, historyEnd: number | null = null, holds: SupervisorState["holds"] = undefined, now: TicketNow | null = null): Look {
  const id = refId(entity);
  switch (kindOf(entity)) {
    case "actor": {
      const a = value as ActorState;
      // No act in the history held: said as a fact of the records, never as if it had refused or failed to act.
      return { glyph: <ActorGlyph actor={a.id} size={28} />, state: "idle", word: a.acts ? `${a.acts.toLocaleString("en-GB")} acts recorded` : "No act recorded here yet", phase: "running", since: a.lastActedAt, sinceWord: "Last acted" };
    }
    case "slice": {
      const s = value as SliceState;
      // M6.6 D2: held by the line supervisor (its words are in the Scheduler section), since that decision.
      const hold = holdOf(holds, s);
      const l = hold ? { label: "Eligible, held by the supervisor", state: "waiting" as const, mark: undefined } : schedulerLook(s.scheduler);
      // A slice seeded from the observer's summary has no recorded moment until a record of the window
      // moves it: none is made up. "Since", for every state: a slice waiting is not "in progress".
      const since = hold ? hold.since : isKnown(s.meta, "since") ? s.since : (s.history.at(-1)?.at ?? null);
      return { glyph: <SliceGlyph size={28} state={l.state} mark={l.mark} />, state: l.state, mark: l.mark, word: l.label, phase: s.scheduler === "integrated" ? "finished" : "running", since, sinceWord: "Since" };
    }
    case "cell": {
      const c = value as CellState;
      // Abandoned (cleanup's run record): finished, its work deleted; never "in progress" at the stage it was at.
      if (c.runRecord?.outcome === "abandoned") return { glyph: <CellGlyph size={28} state="idle" />, state: "idle", word: "Abandoned: its work was deleted", phase: "finished", since: c.runRecord.at, sinceWord: "Abandoned" };
      // Where the ticket is and what is happening to it: the one reading every view says (sim/now.ts).
      const l = now ? ticketLook(now) : { label: "", state: "idle" as const, mark: undefined };
      return { glyph: <CellGlyph size={28} state={l.state} />, state: l.state, mark: l.mark, word: l.label, ...cellTiming(c) };
    }
    case "station": {
      const { station, ticketId } = parseStation(id);
      if (!ticketId) {
        // The station on its own: its visits across every cell (I-22), never "Not visited" when a cell has been there.
        const across = stationAcrossWords(value as Readonly<Record<string, CellState>>, station);
        const waiting = across.working > 0 && station === "human-approval";
        return { glyph: <StationGlyph kind={station as StationKind} size={28} state={waiting ? "human" : across.working ? "active" : "idle"} />, state: waiting ? "human" : across.working ? "active" : "idle", word: across.word, ...stationAcrossTiming(across.working, across.last) };
      }
      const cell = (value as CellState).visits ? (value as CellState) : null;
      const visits = cell ? cell.visits.filter((v) => v.station === station) : [];
      const last = visits[visits.length - 1];
      const status = last ? visitStatusOf(last, ticketId) : null;
      const state: FactoryState = !last || !status ? "idle" : status.state === "working" ? "active" : status.state === "waiting-person" ? "human" : status.state === "ended-unrecorded" || status.state === "quiet" ? "idle" : outcomeState(last.outcome);
      // The build station's refusal of another round is a refusal, not where the ticket stopped (the drawing says the same).
      if (last && last.station === "build" && last.outcomeWord === "escalated") return { glyph: <StationGlyph kind={station as StationKind} size={28} state="idle" />, state: "idle", word: "Refused another round", ...stationTiming(last) };
      return { glyph: <StationGlyph kind={station as StationKind} size={28} state={state} />, state, word: last ? visitStateWords(last, ticketId) : "Not visited", ...stationTiming(last) };
    }
    case "agent": {
      const a = value as AgentState;
      // The honest lifecycle: queued, running, done, error, or ended with no record of how.
      const state: FactoryState = a.lifecycle === "queued" ? "waiting" : a.lifecycle === "unknown" ? "idle" : runState(a.status);
      const word = a.lifecycle === "queued" ? "Queued in its workflow" : a.lifecycle === "unknown" ? "Ended; how is not recorded" : a.status === "running" ? "Working" : a.status === "error" ? "Failed" : "Finished";
      return { glyph: <AgentGlyph tier={tierOf(a.model)} agentRole={roleOf(a.role)} size={28} state={state} />, state, word, phase: a.status === "running" || a.lifecycle === "queued" ? "running" : "finished", since: a.status === "running" ? a.startedAt : a.finishedAt };
    }
    case "tool": {
      const c = value as ToolCallState;
      const state = runState(c.status);
      return { glyph: <ToolGlyph family={toolFamily(c.tool, c.target)} size={28} state={state} />, state, word: c.status === "running" ? "Running" : c.status === "ok" ? "Returned" : "Failed", phase: c.status === "running" ? "running" : "finished", since: c.status === "running" ? c.startedAt : c.finishedAt };
    }
    case "artifact": {
      const a = value as ArtifactState;
      return { glyph: <ArtifactGlyph kind={artifactOf(a.kind)} size={28} failed={/findings/.test(a.kind)} />, state: "succeeded", word: `Version ${a.version}`, phase: "finished", since: a.writtenAt, sinceWord: "Written" };
    }
    case "gate": {
      const g = value as GateState;
      const state = gateState(g.state);
      // The verdict alone: the Decision section below says the reason, once.
      // An open gate is waiting (a person's approval) or open, never "in progress": since when, and for how long, said once here.
      const open = g.decidedAt === null;
      // A verification's failure says how it failed ("Failed, with evidence"); any other verdict stands alone.
      return { glyph: <GateGlyphSmall kind={gateOf(g.gate)} size={28} state={state} />, state, word: gatePositionWords(g.gate === "verification" ? g : { ...g, reasonCode: null }), phase: open ? "running" : "finished", since: g.decidedAt ?? g.openedAt, ...(open ? { sinceWord: g.gate === "human-approval" ? "Waiting since" : "Open since", openFor: true } : {}) };
    }
    case "dependency": {
      const d = value as DependencyState;
      return { glyph: <DependencyGlyph size={28} satisfied={d.state === "satisfied"} />, state: d.state === "satisfied" ? "succeeded" : "waiting", word: d.state === "satisfied" ? "Satisfied" : "Blocking", phase: d.state === "satisfied" ? "finished" : "running", since: d.satisfiedAt, sinceWord: "Since" };
    }
    case "finding": {
      const f = value as FindingState;
      // An advisory seat's finding is marked so in words, and never drawn as a failure (it never stops the ticket).
      return { glyph: <ArtifactGlyph kind="findings" size={28} failed={f.severity === "blocker" && !f.advisory} />, state: f.severity === "blocker" && !f.advisory ? "failed" : "idle", word: f.advisory ? (f.severity === "blocker" ? "Advisory blocker" : "Advisory note") : f.severity === "blocker" ? (f.outvoted ? "Blocker, outvoted" : "Blocker") : "Note", phase: "finished", since: f.at, sinceWord: "Recorded" };
    }
    case "execution": {
      const x = value as ExecutionState;
      // Its process may have ended before the supervisor recorded it (R6): ended, outcome not recorded yet.
      const status = executionStatusOf(x, historyEnd);
      const state: FactoryState = status.running ? "active" : x.state === "failed" ? "failed" : x.state === "completed" ? "succeeded" : "idle";
      // No end recorded on a history that is no longer live: started then, nothing says it finished.
      if (historyEnd !== null && status.word === "No end recorded") return { glyph: <ExecutionGlyph size={28} state={state} />, state, mark: "ring-query", word: status.word, phase: "finished", since: x.startedAt ?? x.claimedAt, sinceWord: "Started at" };
      // A run that is over "ended" (an interrupted run did not finish); one running started.
      const ended = executionEndedAt(x);
      return { glyph: <ExecutionGlyph size={28} state={state} />, state, word: status.word, phase: status.running ? "running" : "finished", since: ended ?? x.startedAt, sinceWord: status.running ? "Started at" : ended !== null ? "Ended at" : "Started at" };
    }
    case "visit": {
      const v = value as VisitEntity;
      const status = visitStatusOf(v, v.ticketId);
      const state: FactoryState = status.state === "working" ? "active" : status.state === "waiting-person" ? "human" : status.state === "ended-unrecorded" || status.state === "quiet" ? "idle" : outcomeState(v.outcome);
      // A visit that recorded no exit ended by a bound, not at a moment: "Ended by", never "Finished".
      return { glyph: <StationGlyph kind={v.station as StationKind} size={28} state={state} />, state, word: visitStateWords(v, v.ticketId), phase: v.leftAt === null ? "running" : "finished", since: v.leftAt ?? v.enteredAt, ...(status.state === "ended-unrecorded" ? { sinceWord: "Ended by" } : {}) };
    }
    case "seat": {
      const v = value as SeatEntity;
      const state: FactoryState = v.vote === "APPROVE" ? "succeeded" : v.vote === "REJECT" ? "failed" : "waiting";
      // A seat with no vote once its review is decided did not vote: never "No vote yet, in progress" after the decision.
      const closed = !v.vote && v.reviewDecidedAt != null;
      if (closed) return { glyph: <GateGlyphSmall kind={gateOf("review")} size={28} state="idle" />, state: "idle", word: "No vote recorded", phase: "finished", since: v.reviewDecidedAt ?? null, sinceWord: "Review decided" };
      return { glyph: <GateGlyphSmall kind={gateOf("review")} size={28} state={state} />, state, word: v.vote === "APPROVE" ? "Voted to approve" : v.vote === "REJECT" ? "Voted to reject" : "No vote yet", phase: v.vote ? "finished" : "running", since: v.votedAt, ...(v.vote ? { sinceWord: "Voted" } : {}) };
    }
    case "workflow": {
      const v = value as WorkflowEntity;
      const state: FactoryState = v.status === "running" ? "active" : v.status === "completed" ? "succeeded" : v.status === "killed" ? "failed" : "idle";
      return { glyph: <ExecutionGlyph size={28} state={state} />, state, word: v.status === "running" ? "Running" : v.status === "completed" ? "Completed" : v.status === "killed" ? "Stopped before it finished" : "How it ended is not recorded", phase: v.status === "running" ? "running" : "finished", since: v.finishedAt };
    }
    case "project":
      // The word is the Factory's state (Selected fills it in from the observer's status).
      return { glyph: <ProjectGlyph size={28} />, state: "idle", word: "", phase: "running", since: null };
  }
}

/**
 * The Factory on this project, as a status: the observer's current reading of its policy when there is
 * one, else what the history received says.
 */
export function factoryWords(status: { readonly enabled: boolean | null; readonly paused: boolean | null; readonly autonomy: string | null } | null, history: ProjectEntity["factory"]): string {
  // The observer's reading is this machine's own Factory setting (its machine-local policy), not what the
  // history recorded elsewhere: said as such, so a history of the Factory at work never reads as a contradiction.
  const mine = status && status.enabled !== null;
  const enabled = mine ? status.enabled : history.enabled || null;
  const paused = mine ? status.paused : history.paused;
  const autonomy = (mine ? status.autonomy : history.autonomy) ?? null;
  const where = mine ? "On this machine: the Factory is" : "The records show the Factory";
  if (enabled === null) return "Whether the Factory is enabled is not known";
  if (!enabled) return mine ? `${where} not enabled` : "The records do not show the Factory enabled";
  return `${where} ${paused ? "paused" : "enabled"}${autonomy ? `, ${plainWords(autonomy).toLowerCase()}` : ""}`;
}

function Anatomy({ entity, value }: { entity: AnyRef; value: unknown }) {
  switch (kindOf(entity)) {
    case "actor":
      return <ActorAnatomy actor={value as ActorState} />;
    case "slice":
      return <SliceAnatomy slice={value as SliceState} />;
    case "cell":
      return <CellAnatomy cell={value as CellState} />;
    case "station":
      return parseStation(refId(entity)).ticketId ? <StationAnatomy id={refId(entity)} cell={value as CellState} /> : <GlobalStation id={refId(entity)} />;
    case "agent":
      return <AgentAnatomy agent={value as AgentState} />;
    case "tool":
      return <ToolAnatomy call={value as ToolCallState} />;
    case "artifact":
      return <ArtifactAnatomy artifact={value as ArtifactState} />;
    case "gate":
      return <GateAnatomy gate={value as GateState} />;
    case "dependency":
      return <DependencyAnatomy dependency={value as DependencyState} />;
    case "finding":
      return <FindingAnatomy finding={value as FindingState} />;
    case "execution":
      return <ExecutionAnatomy execution={value as ExecutionState} />;
    case "visit":
      return <VisitAnatomy visit={value as VisitEntity} />;
    case "seat":
      return <SeatAnatomy seat={value as SeatEntity} />;
    case "workflow":
      return <WorkflowAnatomy workflow={value as WorkflowEntity} />;
    case "project":
      return <ProjectAnatomy project={value as ProjectEntity} />;
  }
}

function GlobalStation({ id }: { id: string }) {
  const kind = id as StationKind;
  const cells = useScene((s) => s.cells);
  // The tickets the status line counts: here, neither stopped for a person nor merged. A ticket whose
  // records are quiet (sim/now.ts quietAt) was here at the last record, not now.
  const here = Object.values(cells).filter((c) => c.station === kind && c.stage !== "blocked" && !c.merged);
  const quiet = useScene(() => here.length > 0 && here.every((c) => quietAt(c.ticketId) !== null));
  return (
    <div className="border-t border-line px-4 py-3 text-body-sm text-ink-muted">
      <p>
        {here.length ? (
          <>
            {kind === "human-approval" ? "Waiting for a person: " : quiet ? "Here at the last record: " : "Here now: "}
            {here.map((c, i) => (
              <span key={c.ticketId}>
                {i ? ", " : null}
                <EntityLink to={`cell:${c.ticketId}`}>{c.ticketId}</EntityLink>
              </span>
            ))}
            .
          </>
        ) : (
          "No ticket is here."
        )}
      </p>
      {analyticsStationOf(kind) ? (
        <p className="mt-2">
          <StationHistoryLink kind={kind} />
        </p>
      ) : null}
    </div>
  );
}

/** The heading: a cell is the ticket ("Ticket 6"); anything else as `identityOf` names it. */
export function headingOf(entity: AnyRef, name: string): string {
  return kindOf(entity) === "cell" ? `Ticket ${refId(entity)}` : name;
}

/**
 * The one line under the heading, saying only what the heading does not. A cell: its slice and its
 * title when recorded. Anything a ticket owns: what it is ("Gate", unless its name says so) and
 * a link back to that ticket. Never a lone id.
 */
function Subtitle({ entity, kindWord, name }: { entity: AnyRef; kindWord: string; name: string }) {
  const owner = useScene((s) => ownerRefOf(s, entity));
  const parts = owner ? ownerOfId(entity) : null;
  const cell = useScene((s) => (kindOf(entity) === "cell" ? (s.cells[refId(entity)] ?? null) : null));
  if (kindOf(entity) === "cell") {
    if (!cell) return null;
    const title = isKnown(cell.meta, "title") && cell.title ? cell.title : null;
    return (
      <p className="mt-0.5 text-body-sm text-ink-muted [overflow-wrap:anywhere]" data-inspector-subtitle="">
        <span className="font-mono text-[12px]">{cell.sliceId}</span>
        {title ? (
          <>
            {" · "}
            <FreeText field="sliceTitle" text={title} />
          </>
        ) : null}
      </p>
    );
  }
  const showKind = !name.toLowerCase().startsWith(kindWord.toLowerCase());
  if (!showKind && !(owner && parts)) return null;
  return (
    <p className="mt-0.5 text-body-sm text-ink-muted" data-inspector-subtitle="">
      {showKind ? kindWord : null}
      {showKind && owner && parts ? " · " : null}
      {owner && parts ? (
        <EntityLink to={owner} label={`Back to ticket ${parts.ticketId}`}>
          Ticket {parts.ticketId}
        </EntityLink>
      ) : null}
    </p>
  );
}

/**
 * A cell's status, said once (rule: what is happening now wins). While a station is at work: what it
 * is doing and for how long this visit has run ("Verifying for 8 min 53 s"). Otherwise the last stage
 * reached ("Built"). Under it, small: when the ticket first started and when a person last carried it on.
 */
/**
 * A ticket no stage is recorded for yet, whose slice waits on another slice: it waits, it is not at a
 * stage (the scene's default stage is not a fact). Otherwise as everywhere else.
 */
export function cellHeaderLook(now: TicketNow): ReturnType<typeof ticketLook> {
  return ticketLook(now);
}

function CellStatus({ cell }: { cell: CellState }) {
  const now = useScene((s) => ticketNow(s, s.cells[cell.ticketId] ?? cell));
  const look = cellHeaderLook(now);
  const working = now.state === "working";
  const carry = cell.carriedOn?.length ? cell.carriedOn[cell.carriedOn.length - 1]! : null;
  // A start no record gives is not shown (the scene's placeholder is not a time).
  const started = isKnown(cell.meta, "openedAt");
  // Stopped for a person: the stopped panel below says when it stopped, once.
  return (
    <div className="mt-2" data-inspector-status="">
      <p className="flex flex-wrap items-baseline gap-x-1.5">
        <StateWord state={look.state} mark={look.mark} label={look.label} className="text-body-sm" />
        {working && now.since !== null ? (
          <span className="text-body-sm text-ink-muted">
            <Elapsed startedAt={now.since} finishedAt={null} mode="for" />
          </span>
        ) : null}
      </p>
      <p className="mt-0.5 text-caption text-ink-subtle empty:hidden">
        {started ? (
          <>
            Started <When t={cell.openedAt} inline />.
          </>
        ) : null}
        {carry ? (
          <>
            {" "}
            Carried on <When t={carry.at} inline />.
          </>
        ) : null}
        {cell.merged ? (
          <>
            {" "}
            Merged <When t={cell.merged.at} inline />.
          </>
        ) : null}
      </p>
    </div>
  );
}

/** Where anything other than a cell stands now: not seen yet, in progress, or finished. */
function TimeStatus({ look, records = false, named = 0 }: { look: Look | null; records?: boolean; named?: number }) {
  if (!look && named) {
    // Named in records without a state of its own (an engineer or a person, by role): how often, not "nothing".
    return <p className="mt-2 text-body-sm text-ink-muted">{named === 1 ? "Named in 1 record." : `Named in ${named.toLocaleString("en-GB")} records.`}</p>;
  }
  if (!look) {
    return (
      <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 rounded-sm border border-dashed border-line-strong px-3 py-2 text-body-sm">
        {/* Some of its records are here, but not the ones that say where it stands: never "nothing recorded". */}
        <span className="text-ink">{records ? "Where it stands is in records older than the history this page holds." : "Nothing recorded for it yet."}</span>
      </div>
    );
  }
  return (
    <div className="mt-2">
      <StateWord state={look.state} mark={look.mark} label={look.word} className="text-body-sm" />
      {/* No time recorded: nothing under the state ("In progress." under "Blocking" says nothing). */}
      {look.since !== null ? (
        <p className="mt-0.5 text-caption text-ink-subtle">
          {getTimeBase() === "wall" ? timingWords(look).replace(/ at$/, "") : timingWords(look)} <When t={look.since} inline />
          {look.openFor && look.phase === "running" ? (
            look.until !== undefined ? (
              <>
                , <Elapsed startedAt={look.since} finishedAt={look.until} mode="for" /> to the last record
              </>
            ) : (
              <>
                , <Elapsed startedAt={look.since} finishedAt={null} mode="for" />
              </>
            )
          ) : null}
          .
        </p>
      ) : null}
    </div>
  );
}

/**
 * The reason line: the latest record behind what is shown, as a sentence, and under it, small, what
 * happened and when ("Verify station started today 09:46:06"). Never a raw event type.
 */
function Why({ entity, headerAt = null }: { entity: AnyRef; /** The moment the header already shows ("Finished at …"): not said again under the sentence. */ headerAt?: number | null }) {
  const { all, happened } = useEntityEvents(entity);
  // The supervisor or the scheduler: its own latest act, never another's record that names it.
  const own = kindOf(entity) === "actor" ? (ACTOR_KINDS as Readonly<Record<string, readonly string[]>>)[refId(entity)] : undefined;
  const past = own ? all.slice(0, happened).filter((e) => own.includes(e.event.type)) : null;
  // Among records at the same moment, the deciding one explains it: authoritative > observed > reconstructed (D24).
  const latest = past ? whyOf(past, past.length) : whyOf(all, happened);
  if (!latest) return null;
  const caveat = latest.event.schema_version === 3 ? timeCaveatWords(latest.precision) : null;
  // The moment the record says it happened, as the header and the facts read it; its place in the
  // history's order only when it says none (else one pane shows two times for one record).
  const timed = latest.event as Partial<Parameters<typeof occurredMs>[0]>;
  const shownAt = latest.event.schema_version === 3 && timed.time ? (occurredMs(timed as Parameters<typeof occurredMs>[0]) ?? latest.t) : latest.t;
  // The record's own title and time only when the header does not already say that moment (each fact once).
  const headerSaysIt = headerAt !== null && Math.abs(headerAt - shownAt) < 60_000;
  return (
    <div className="mx-4 mb-3 rounded-sm bg-surface-sunken px-3 py-2" data-inspector-why="">
      <p className="text-body-sm text-ink">
        <EventWords entry={latest} />
      </p>
      {headerSaysIt && !caveat ? null : (
        <p className="mt-0.5 text-caption text-ink-subtle">
          {headerSaysIt ? caveat : (
            <>
              {eventTitle(latest.event as { type: string; data?: unknown })} <When t={shownAt} inline />
              {caveat ? `. ${caveat}` : ""}
            </>
          )}
        </p>
      )}
    </div>
  );
}

/** The scene names are read from: the simulation's final scene, or the newest scene received. */
function namingScene(s: { source: string; log: { head(): Scene } }): Scene {
  return s.source === "simulation" ? finalScene(SCENARIO) : s.log.head();
}

function Selected({ entity }: { entity: AnyRef }) {
  const store = useStore();
  // A simulated visit named by its ref is read through its station (pickedVisitOf).
  const picked = useScene((s) => pickedVisitOf(s, entity));
  const own = useScene((s) => selectEntity(s, entity));
  // A dependency whose slice is integrated holds nothing, whatever its own record last said.
  const depTo = kindOf(entity) === "dependency" && own ? (own as DependencyState).to : null;
  const depDone = useScene((s) => (depTo ? s.slices[depTo]?.scheduler === "integrated" : false));
  const factoryStatus = useSceneStore((s) => s.factoryStatus);
  const value = useMemo(() => {
    const v = picked ?? own;
    return depDone && v ? dependencyNow(v as DependencyState, true) : v;
  }, [picked, own, depDone]);
  // Strings, so a new event re-renders the header only when the name itself changes.
  const name = useSceneStore((s) => identityOf(entity, namingScene(s)).name);
  const kindWord = useSceneStore((s) => identityOf(entity, namingScene(s)).kindWord);
  const focusable = selectable(entity);
  const historyEnd = useSceneStore(historyEndedAt);
  const holds = useScene((s) => s.supervisor.holds);
  // A workflow whose run is over is not running, whatever its last record said: no end of it was recorded.
  const wfRun = kindOf(entity) === "workflow" && value ? (value as WorkflowEntity).executionId : null;
  const wfRunOver = useScene((s) => (wfRun && s.executions[wfRun] ? !executionStatusOf(s.executions[wfRun], historyEnd).running : false));
  const ticket = useScene((s) => (kindOf(entity) === "cell" && s.cells[refId(entity)] ? ticketNow(s, s.cells[refId(entity)]!) : null));
  // One answer to "is this live" for the entity's ticket (sim/now.ts quietAt): a quiet ticket's open things are open at the last record.
  const quiet = useScene((s) => quietAt(ticketOfEntity(s, kindOf(entity), refId(entity))));
  const own_look = value ? settled(lookOf(entity, value, historyEnd, holds, ticket), kindOf(entity) === "cell" ? null : quiet) : null;
  const look =
    own_look && kindOf(entity) === "project"
      ? { ...own_look, word: factoryWords(factoryStatus, (value as ProjectEntity).factory) }
      : own_look && wfRunOver && (value as WorkflowEntity).status === "running"
        ? { ...own_look, state: "idle" as const, mark: "ring-query" as const, word: "No end recorded; its run is over", phase: "finished" as const, since: null }
        : own_look;
  const { all, happened } = useEntityEvents(entity);
  const unknown = all.length === 0 && !value;
  const heading = headingOf(entity, name);
  // A ticket's status line, its stages and its rounds already say what its latest record says: no reason line.
  // A station's latest record only says again what its header says ("Passed, finished at …"): no reason line either.
  // A file's record only says it was written, which its header says ("Written …").
  const noWhy = kindOf(entity) === "finding" || kindOf(entity) === "seat" || kindOf(entity) === "cell" || kindOf(entity) === "station" || kindOf(entity) === "artifact";
  const cell = kindOf(entity) === "cell" && value && (value as CellState).runRecord?.outcome !== "abandoned" ? (value as CellState) : null;
  // The times the header shows: "How this is known" never calls one of them not recorded.
  // Something still open has no end to record: "end not recorded, or still open" says nothing a status
  // line in the present tense does not (a ticket not merged, a slice not integrated, a dependency holding).
  const shownTimes = cell ? { start: isKnown(cell.meta, "openedAt"), end: true } : { start: look?.phase === "running" && look.since !== null, end: look?.phase === "running" || (look?.phase === "finished" && look.since !== null) };
  return (
    <div>
      <header className="sticky top-0 z-10 border-b border-line bg-surface px-4 pb-3 pt-3">
        <div className="flex items-start gap-3">
          <span className="mt-0.5 inline-flex size-8 shrink-0 items-center justify-center rounded-sm border border-line bg-factory-ground">{look?.glyph ?? <span className="size-4 rounded-full border border-dashed border-line-strong" />}</span>
          <div className="min-w-0 flex-1">
            <h2 tabIndex={-1} data-inspector-heading="" className="font-sans text-title-3 font-bold leading-snug text-ink outline-none [overflow-wrap:anywhere] focus-visible:outline-2 focus-visible:outline-solid focus-visible:outline-offset-2 focus-visible:outline-[var(--mach-focus)]">
              {/* An agent is named by its label (agent.started data.label): prose, contained. */}
              {kindOf(entity) !== "cell" && proseName(kindOf(entity)) && !heading.endsWith(refId(entity)) ? <FreeText field={proseName(kindOf(entity))!} text={heading} /> : heading}
            </h2>
            <Subtitle entity={entity} kindWord={kindWord} name={heading} />
          </div>
          <div className="-mr-2 -mt-1 flex shrink-0 items-center">
            {focusable ? (
              <IconButton label="Focus in the view" shortcut="F" onClick={() => store.focusOn(focusable, "api")}>
                <Crosshair aria-hidden="true" />
              </IconButton>
            ) : null}
            <IconButton label="Clear the selection" shortcut="Escape" onClick={() => store.select(null)}>
              <X aria-hidden="true" />
            </IconButton>
          </div>
        </div>
        {/* An engineer or a person has no state of its own: how often records name it. */}
        {cell ? <CellStatus cell={cell} /> : <TimeStatus look={look} records={all.length > 0} named={kindOf(entity) === "actor" && !value ? happened : 0} />}
      </header>
      {unknown ? <p className="px-4 py-3 text-body-sm text-ink-muted">No record of that entity has been received. If it appears, this shows it.</p> : null}
      {value ? (
        // A finding's and a seat's record only repeats their heading, status and quote: no reason line,
        // and then no second rule under the header's.
        <div className={noWhy ? "[&>section:first-child]:border-t-0" : "pt-3"}>
          {noWhy ? null : <Why entity={entity} headerAt={look?.since ?? null} />}
          <Anatomy entity={entity} value={value} />
        </div>
      ) : happened ? (
        // Named in records but with no state of its own: the latest record says what it last did.
        <div className="pt-3">
          <Why entity={entity} />
        </div>
      ) : null}
      {value || all.length ? <Provenance entity={entity} value={value} shown={shownTimes} /> : null}
    </div>
  );
}

export function Inspector() {
  const selection = useSceneStore((s) => s.selection);
  return (
    <div className="h-full overflow-y-auto overscroll-contain" data-inspector={selection ?? "run"}>
      {selection ? <Selected key={selection} entity={selection} /> : <RunNow />}
    </div>
  );
}
