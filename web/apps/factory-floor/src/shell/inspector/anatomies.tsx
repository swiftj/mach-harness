/**
 * One anatomy per entity type (spec f.9, item 3 and 5): the facts that matter for that kind of
 * thing now, each related entity a link where it is named (no "Related" list: the ticket that owns
 * the entity is the link in the header's id). Each reads its entity's own object from
 * the scene, so it re-renders when that entity changes, not on every tick.
 */
import { useMemo, type ReactNode } from "react";
import { CopyPath, type StationKind } from "@mach/ui";
import {
  ACTOR_KINDS,
  activityOf,
  quietAt,
  holdOf,

  costCompletenessOf,
  cellGateList,
  executionEndedAt,
  executionStatusOf,
  isKnown,
  sourceRuntimeOf,
  streamObservationOf,
  ticketStages,
  ticketNow,
  visitStatusOf,
  type Scene,
  carriedOnTitle,
  carriedOnWords,
  roundAt,
  roundGroups,
  roundNow,
  roundShown,
  eventTitle,
  stoppedForPerson,
  whyOf,
  ref,
  type ActorState,
  type AgentState,
  type ArtifactState,
  type CellState,
  type DependencyState,
  type EntityRef,
  type ExecutionState,
  type FindingState,
  type GateState,
  type ProjectEntity,
  type SeatEntity,
  type SliceState,
  type ToolCallState,
  type VisitEntity,
  type WorkflowEntity,

  approverName,
  appTypeWords,
  RECOVERY_WORDS,
  personWords,
  eventTypeWords as kindWords,
  plainWords,
  stageWords,
  outcomeWords,
  stationNameWords,
  INTEGRITY_WORDS,
  isMachSeat,
} from "../../sim";
import { useScene } from "../../scene";
import { AgentGlyph, ArtifactGlyph, DependencyGlyph, ExecutionGlyph, GateGlyphSmall, StateGlyph, StationGlyph, ToolGlyph } from "../glyphs";
import {
  ACTOR_WORDS,
  artifactOf,
  ticketLook,
  gateName,
  gateOf,
  gateState,
  modelName,
  outcomeState,
  roleOf,
  ROLE_WORDS,
  runState,
  schedulerLook,
  tierOf,
  spanCode,
  timecode,
  timecodeInline,
  toolFamily,
  duration as durationWords,
} from "../vocab";
import { When } from "../When";
import { Elapsed, EntityLink, Facts, Mono, NotRecorded, RecurrenceLink, RefLink, RefList, Section, StationHistoryLink, useEntityEvents, VisitHistoryLink, type Fact } from "./parts";
import { parseStation } from "./entity";
import { reviewTally } from "./timing";
import { activityNote, agentsWords, interruptionWords, modelCostsOf, planWords, runtimeStateWords, runtimeWords, seatModelName, visitLeftWords } from "./words";
import { EventWords, FreeText } from "./FreeText";
import { ApproverPart } from "./Approver";
import { useApprovers } from "../../live/people";
import { ParkedPart } from "../../parked/ParkedPart";
import { evaluationWords, gateDecisionOf, gatePositionWords, NO_REASON_WORDS, outcomeWordsOf, visitStateWords } from "./outcomes";
import { OpenEvidence } from "../../evidence/OpenEvidence";
import { agentTypeWords, fileName, fileNameInline, lastToolWords, toolCallWords, workflowNameWords } from "../../text/files";
import { checkCitingPath } from "../../evidence/model";
import { useSource } from "../source/context";
import { landedCommitOf, type CommitLink } from "../../line/lanesModel";
import { lanesKey, useCellLanes } from "../../line/useLanes";
import { rowOfCell } from "../../line/model";
import { StoppedPanel } from "../../stopped/StoppedPanel";
import { verificationWords } from "../../stopped/model";
import { useNeeds } from "../../needs/context";
import { DecidePanel } from "../../needs/Decide";
import { parkedSaid } from "../../needs/model";
import { LandedPart } from "../../needs/LandedPart";
import { historyEndedAt, useSceneStore } from "../../scene";
import { isStale, type FactoryStatus } from "../../scene/connection";
import { dollars } from "../../text/money";

/**
 * How a live agent's activity was read (observer M6.2 runtime states): a phrase when its stream's
 * runtime is not proven (unproven, not stated yet, some records refused), else null. A string, so the
 * selector stays stable.
 */
function useAgentNote(agent: AgentState): string | null {
  const status = useSceneStore((s) => s.factoryStatus);
  return useScene((s) => {
    const x = agent.executionId ? s.executions[agent.executionId] : undefined;
    if (!x || agent.meta.authority === "simulated") return null;
    return activityNote(streamObservationOf(s, x.id, sourceRuntimeOf(status?.sources, x.id)));
  });
}

/** An execution's agents in words (D7): a count when its stream was read, "Not observed" with the reason otherwise. Strings, so selectors stay stable. */
function agentsOf(scene: Scene, status: FactoryStatus | null, executionId: string | null, started: number, working?: number): string {
  if (!executionId || !scene.executions[executionId]) return agentsWords(null, started, working);
  const observation = streamObservationOf(scene, executionId, sourceRuntimeOf(status?.sources, executionId));
  // The simulation records every agent: its count stands as it is.
  if (scene.executions[executionId]?.meta.authority === "simulated") return agentsWords(null, started, working);
  return agentsWords(observation, started, working);
}

const at = (t: number | null | undefined) => (t === null || t === undefined ? "not yet" : <Mono><When t={t} /></Mono>);

/** The one answer to "is this live" for a ticket and what is under it (sim/now.ts quietAt): the last record's time when its records are quiet, else null. */
const useQuiet = (ticketId: string | null | undefined): number | null => useScene(() => quietAt(ticketId));

/** An agent by its role (and seat), never by its opaque id. */
const agentWord = (agent: Pick<AgentState, "role" | "seat">): string => (agent.role === "reviewer" && agent.seat ? `Reviewer, ${agent.seat}` : ROLE_WORDS[agent.role]);

/**
 * An agent's label as it adds to its role: without the ticket it names (the pane is that ticket's),
 * and nothing when it only repeats the role ("SYN-3: architecture reviewer" beside "Reviewer,
 * architecture"; "merge" beside "Merge worker").
 */
export function labelBeyondRole(label: string, ticketId: string, role: string): string {
  const own = label.startsWith(`${ticketId}: `) ? label.slice(ticketId.length + 2) : label;
  const words = (s: string) => s.toLowerCase().split(/[^a-z0-9]+/).filter(Boolean);
  const roleWords = words(role);
  const said = words(own).every((w) => roleWords.some((r) => r.startsWith(w) || w.startsWith(r)));
  return said ? "" : own.trim();
}

function AgentLink({ agent }: { agent: AgentState }) {
  const quiet = useQuiet(agent.ticketId);
  const running = agent.status === "running";
  // A workflow agent is named by its label alone, as its own pane is.
  const byLabel = agent.observation === "count-only" && Boolean(agent.label);
  const word = byLabel ? "" : agentWord(agent);
  const label = byLabel ? labelBeyondRole(agent.label, agent.ticketId, "") : labelBeyondRole(agent.label ?? "", agent.ticketId, word);
  // Standing alone, it starts a line: its first letter upper case.
  const more = !word && label ? label[0]!.toUpperCase() + label.slice(1) : label;
  return (
    <RefLink to={ref.agent(agent.id)} glyph={<AgentGlyph tier={tierOf(agent.model)} agentRole={roleOf(agent.role)} size={20} state={running && quiet !== null ? "idle" : runState(agent.status)} />} detail={running ? (quiet !== null ? "open at the last record" : "at work") : <When t={agent.startedAt} />}>
      {word}
      {more ? (
        <>
          {word ? ": " : null}
          <FreeText field="agentLabel" text={more} expandable={false} {...(word ? { className: "text-ink-subtle" } : {})} />
        </>
      ) : null}
    </RefLink>
  );
}

/**
 * What the inspector shows of an artifact (I-45, M6.4): its recorded facts. Its content is never read
 * here; a file a verification check cites opens in the Evidence Tracker (src/evidence), through the
 * observer's guarded content route by catalog id, beside the check it proves.
 */
export const ARTIFACT_CONTENT_NOTE = "A file a verification check cites opens in the Evidence Tracker, beside the check it proves; any other file is listed here with its facts only.";

/** A file by what it is ("Review decision, round 2"); where it is, in its tooltip and its own pane. */
export function ArtifactLink({ artifact }: { artifact: ArtifactState }) {
  const cell = useScene((s) => s.cells[artifact.ticketId] ?? null);
  const named = fileName({ ...artifact, round: artifact.round !== null && cell ? roundAt(cell, artifact.round, artifact.writtenAt) : artifact.round });
  return (
    <RefLink to={ref.artifact(artifact.id)} glyph={<ArtifactGlyph kind={artifactOf(artifact.kind)} size={18} failed={/findings/.test(artifact.kind)} />} detail={<When t={artifact.writtenAt} />}>
      {named.name}
    </RefLink>
  );
}

function GateLink({ gate, to }: { gate: GateState; to?: EntityRef }) {
  const cell = useScene((s) => s.cells[gate.ticketId] ?? null);
  return (
    <RefLink to={to ?? ref.gate(gate.id)} glyph={<GateGlyphSmall kind={gateOf(gate.gate)} size={18} state={gateState(gate.state)} />} detail={gatePositionWords(gate)}>
      {gateName(gate)}
      {gate.round ? `, round ${cell ? roundAt(cell, gate.round, gate.openedAt) : gate.round}` : ""}
      {gate.recorded && gate.recorded.evaluations.at(-1)?.subject ? <span className="text-ink-subtle">, {gate.recorded.evaluations.at(-1)?.subject}</span> : null}
    </RefLink>
  );
}

/**
 * An id, in a fact, that is a link to its entity. There is no "Related" list: a panel links what it
 * relates to where it is named, and the ticket that owns it in the header's id.
 */
function IdLink({ to, id, label }: { to: EntityRef; id: string; label?: string }) {
  return (
    <EntityLink to={to} label={label} className="font-mono text-[12px] [overflow-wrap:anywhere]">
      {id}
    </EntityLink>
  );
}

/** Refused requests as the supervisor recorded them (`refused_tools[]`, free text): each contained. */
function RefusedTools({ tools }: { tools: readonly string[] }) {
  return (
    <span>
      {tools.map((t, i) => (
        <span key={i}>
          {i ? ", " : null}
          <FreeText field="refusedTool" text={t} />
        </span>
      ))}
    </span>
  );
}

function Empty({ children }: { children: ReactNode }) {
  return <p className="text-body-sm text-ink-muted">{children}</p>;
}

/** A workflow's declared phase titles (`workflow.phases_declared`, prose): each contained. */
function DeclaredPhases({ phases }: { phases: readonly string[] }) {
  return (
    <span>
      {phases.map((p, i) => (
        <span key={`${i}-${p.length}`}>
          {i ? ", " : null}
          <FreeText field="declaredPhase" text={p} />
        </span>
      ))}
    </span>
  );
}

/** A recorded code in plain words, first letter upper case ("Needs review" for needs-review). */
const said = (code: string | null | undefined): string => plainWords(String(code ?? "")) || "Not recorded";

/** A recorded round as a person reads it now, when the ticket is held; as recorded otherwise. */
const roundShownOf = (cell: CellState | null, round: number, at?: number | null): number => (cell ? roundAt(cell, round, at ?? undefined) : round);

// ---------------------------------------------------------------- slice

/** A slice's epic: its recorded name (free text, contained) and its id; "not recorded" when neither is. */
function EpicWords({ epicId, epicTitle }: { epicId: string | null; epicTitle: string | null }) {
  if (!epicId && !epicTitle) return <NotRecorded />;
  return (
    <span>
      {epicTitle ? <FreeText field="epicTitle" text={epicTitle} /> : null}
      {epicTitle && epicId ? " · " : null}
      {epicId ? <span className="font-mono text-[12px] text-ink-muted">{epicId}</span> : null}
    </span>
  );
}

export function SliceAnatomy({ slice }: { slice: SliceState }) {
  const deps = useScene((s) => s.dependencies);
  const cell = useScene((s) => s.cells[slice.ticketId] ?? null);
  // A dependency on a slice that is integrated holds nothing (dependencyNow), whatever its record says.
  const integrated = useScene((s) => Object.values(s.slices).filter((x) => x.scheduler === "integrated").map((x) => x.id).join("\u0000"));
  const done = new Set(integrated.split("\u0000"));
  const waitsFor = Object.values(deps).filter((d) => d.from === slice.id).map((d) => dependencyNow(d, done.has(d.to)));
  const blocks = Object.values(deps).filter((d) => d.to === slice.id).map((d) => dependencyNow(d, done.has(d.to)));
  // M6.6 D2: held by the line supervisor, in its recorded words only (no wait kind is claimed).
  const hold = holdOf(useScene((s) => s.supervisor.holds), slice);
  const reasonsSaid = slice.reasons.every((r) => waitsFor.some((d) => d.state !== "satisfied" && r.includes(d.to)));
  return (
    <>
      <Section title="Details">
        <Facts
          facts={[
            isKnown(slice.meta, "risk") ? ["Risk", slice.risk] : null,
            // The ticket's cell, once it has one: a link (the only way to it from here).
            slice.ticketId ? ["Ticket", cell ? <IdLink key="t" to={ref.cell(cell.ticketId)} id={slice.ticketId} /> : <Mono key="t">{slice.ticketId}</Mono>] : null,
            // An issue or an epic no record gives is left out (a project with no issue tracker has none on any slice).
            slice.issue !== null ? ["Issue", <Mono key="i">#{slice.issue}</Mono>] : null,
            slice.epicId || slice.epicTitle?.trim() ? ["Epic", <EpicWords key="e" epicId={slice.epicId} epicTitle={slice.epicTitle} />] : null,
            slice.integratedCommit ? ["Integrated", <Mono key="c">{slice.integratedCommit.slice(0, 7)}</Mono>] : null,
          ]}
        />
        {hold ? (
          <div className="mt-3 rounded-sm border border-dashed border-factory-wait bg-factory-wait-soft px-3 py-2">
            <p className="text-caption font-semibold text-ink">Why the supervisor holds it, in its words</p>
            <p className="mt-1 text-body-sm text-ink-muted">
              <FreeText field="heldWhy" text={hold.why} />
            </p>
          </div>
        ) : null}
        {/* The scheduler's words, unless they only say what the dependency rows below say ("SLICE-006 is not integrated yet" beside "Waits for SLICE-006"): each fact once. */}
        {slice.reasons.length && !reasonsSaid ? (
          <div className="mt-3 rounded-sm border border-dashed border-factory-wait bg-factory-wait-soft px-3 py-2">
            <p className="text-caption font-semibold text-ink">Why it waits, in the scheduler's words</p>
            <ul className="mt-1 list-disc pl-4 text-body-sm text-ink-muted">
              {slice.reasons.map((r) => (
                <li key={r}>
                  <FreeText field="waitReason" text={r} />
                </li>
              ))}
            </ul>
          </div>
        ) : null}
        {slice.summary ? <p className="mt-3 text-body-sm text-ink-muted">{slice.summary}</p> : null}
        {/* What it waits for and what waits for it: the scheduler's dependencies, each a link. */}
        {waitsFor.length || blocks.length ? (
          <div className="mt-3">
            <RefList>
              {waitsFor.map((d) => (
                <RefLink key={d.id} to={ref.dependency(d.from, d.to)} glyph={<DependencyGlyph size={18} satisfied={d.state === "satisfied"} />} detail={d.state === "satisfied" ? "satisfied" : "blocking"}>
                  Waits for <span className="font-mono text-[12px]">{d.to}</span>
                </RefLink>
              ))}
              {blocks.map((d) => (
                <RefLink key={d.id} to={ref.dependency(d.from, d.to)} glyph={<DependencyGlyph size={18} satisfied={d.state === "satisfied"} />} detail={d.state === "satisfied" ? "released" : "held"}>
                  <span className="font-mono text-[12px]">{d.from}</span> waits for this
                </RefLink>
              ))}
            </RefList>
          </div>
        ) : null}
      </Section>
      {/* No empty heading: a slice seeded from the observer's summary may have no history held here. */}
      {slice.history.length === 0 ? null : (
      <Section title="History">
        <ol className="flex flex-col gap-1 text-body-sm">
          {slice.history.map((h) => {
            const l = schedulerLook(h.state);
            return (
              <li key={h.seq} className="flex items-center gap-2">
                <StateGlyph state={l.state} mark={l.mark} size={11} />
                <span className="flex-1 text-ink">{l.label}</span>
                <Mono muted><When t={h.at} /></Mono>
              </li>
            );
          })}
        </ol>
      </Section>
      )}
    </>
  );
}

// ---------------------------------------------------------------- cell

/** A cell stopped for a person: the same panel the Line opens from its "Stopped" box (src/stopped). */
function CellStopped({ cell }: { cell: CellState }) {
  const needs = useNeeds();
  const words = useScene((s) => {
    // The stop's sentence and moment do not depend on the clock: 0 is enough here.
    const row = rowOfCell(s, cell, 0);
    return `${row.since ?? ""}\u0000${row.why}`;
  });
  const [since, why] = words.split("\u0000") as [string, string];
  const need = needs.find(cell.ticketId);
  return (
    <div className="mx-4 mb-5 rounded-sm border border-factory-fail bg-factory-fail-soft/40 px-3 py-3" data-cell-stopped={cell.ticketId}>
      {/* The pane's header says where it stopped ("Stopped at Review"): the panel does not say it again. */}
      <StoppedPanel ticketId={cell.ticketId} cell={cell} sentence={why} at={since ? Number(since) : null} need={need} live={cell.meta.authority !== "simulated"} stationSaid />
    </div>
  );
}

export function CellAnatomy({ cell }: { cell: CellState }) {
  const gates = useScene((s) => s.gates);
  // A person's answer is named by the name MACH recorded (src/live/people.ts): asked for while the pane shows it.
  const { client } = useSource();
  useApprovers(client, cell.ticketId, cell.reviews.filter((r) => r.humanApproval || r.humanSentBack).length);
  const active = cell.activeAgentIds.map((id) => cell.agents[id]).filter((a): a is AgentState => Boolean(a));
  // Every gate evaluated for this cell (D6): its gate states and every evaluation no gate state
  // stands for (each override, refusal and pass), each a link.
  // (from the cell and the gate record, both stable objects: a selector returning a new array would re-render forever)
  const gateList = useMemo(() => cellGateList({ cells: { [cell.ticketId]: cell }, gates } as unknown as Scene, cell.ticketId), [cell, gates]);
  // Live: what the cell is waiting on, from what is recorded. While a station is at work the status
  // line above already says so ("Verifying for 8 min 53 s"); "Now" is said only when it says more.
  const live = cell.meta.authority !== "simulated";
  const stale = useSceneStore((s) => isStale(s.connection));
  const now = useScene((s) => (live ? nowWords(activityOf(s, ref.cell(cell.ticketId), { stale }), cell.station) : null));
  // Its records quiet (sim/now.ts quietAt): what was open at the last record is said as such, never "now".
  const quiet = useQuiet(cell.ticketId);
  // A wait on a dependency or a person quotes the record's own words (its reasons, what it waits for): contained.
  const nowQuotes = useScene((s) => (live ? ["waiting-dependency", "waiting-person"].includes(activityOf(s, ref.cell(cell.ticketId), { stale }).state) : false));
  const groups = roundGroups(cell);
  const rounds = groups.filter((g) => g.kind === "round");
  // "Now" only when it says more than the status line ("Merged." under "Merged" says nothing).
  const nowOf = useScene((s) => ticketNow(s, cell));
  const look = ticketLook(nowOf);
  // 0.37.0: a person parked it: its own section, with what can be decided on it (Unpark first), in place of the stopped panel.
  const parking = nowOf.state === "parked" ? nowOf.parking : null;
  const parkedNeed = useNeeds().find(parking ? cell.ticketId : null);
  // Stopped for a person: the stopped panel above says why and lists the rounds so far, once.
  const stopped = stoppedForPerson(cell) && !parking;
  const status = look.label.toLowerCase();
  // Nor when the status line already says it waits for a person ("A person must approve." under "Waiting for a person").
  const headerSays = look.state === "human";
  // A first sentence that only repeats the status line ("Building at the last record.") is left off: the rest is what "Now" adds.
  const nowRest = now && now.toLowerCase().startsWith(`${status}. `) ? now.slice(status.length + 2) : now;
  const nowShown = nowRest && !stopped && !headerSays && nowRest.replace(/\.$/, "").toLowerCase() !== status ? nowRest : null;
  // Since the last time a person started or carried the work on, as the Rounds list: checks of a round
  // before it, and the stages it went through before it, belong to an earlier run.
  const carriedAt = cell.carriedOn?.length ? cell.carriedOn[cell.carriedOn.length - 1]!.at : null;
  // A round's verification, review and person's approval are listed under Rounds (or the stopped panel's
  // rounds), each a link to its gate: Checks lists the other checks, so no round is named three times.
  const checks = gateList.filter((g) => (!g.gate.round || roundShown(cell, g.gate.round) !== null) && !ROUND_GATES.has(g.gate.gate));
  // The stages since then, ending with what is happening now, in the words every view says (sim/now.ts).
  // A stopped ticket's stop is said once, by the stopped panel above (where and when): not again as the last stage.
  const allStages = useScene((s) => ticketStages(s, cell));
  const stages = stopped ? allStages.filter((h) => !(h.now && h.look === "blocked")) : allStages;
  return (
    <>
      {/* 0.37.0: a person parked it: who, when and their words, first; what stopped it before, if anything, below. */}
      {parking ? (
        <Section title="Parked">
          <ParkedPart ticketId={cell.ticketId} parking={parking} />
          <p className="mt-2 text-body-sm text-ink-muted">Nothing starts it again and it takes no place to run. Unpark it, or name it in Claude Code, and it carries on from where it stopped.</p>
          {parkedNeed ? (
            <div className="mt-3">
              <DecidePanel key={parkedNeed.ticketId} ticket={parkedNeed} compact said={parkedSaid(parkedNeed)} />
            </div>
          ) : null}
        </Section>
      ) : null}
      {stopped ? <CellStopped cell={cell} /> : null}
      {/* 0.51.0: a merged or closed ticket MACH can still send back with a person's review. Quiet: nothing waits on it. */}
      {parking ? null : <LandedPart ticketId={cell.ticketId} />}
      <Section title="Details">
        <Facts
          facts={[
            nowShown ? [quiet !== null ? "At the last record" : "Now", nowQuotes ? <FreeText key="n" field="waitReason" text={nowShown} /> : nowShown] : null,
            // The round is the last one under Rounds; said here only when no Rounds list is shown.
            stopped || rounds.length === 0 ? ["Round", roundNow(cell)] : null,
            // The plan's line says its app type and risk; said once, so only without a plan line.
            live && cell.plan ? ["Plan", planWords(cell.plan)] : null,
            // A risk no record gives is left out, not shown as missing.
            live && cell.plan ? null : isKnown(cell.meta, "risk") ? ["Risk", cell.risk] : null,
            live && cell.plan ? null : isKnown(cell.meta, "appType") ? ["App type", appTypeWords(cell.appType)] : cell.plan?.appType ? ["App type", appTypeWords(cell.plan.appType)] : null,
            testsWords(cell) ? ["Tests", testsWords(cell)] : null,
            ["Branch", <Mono key="b" muted>{cell.branch}</Mono>],
            // When it merged is in the status line under the heading: the commit only here.
            cell.merged ? ["Merged", <Mono key="m">{cell.merged.commit.slice(0, 7)}</Mono>] : null,
          ]}
        />
      </Section>
      {stopped ? null : (
      <Section title="Rounds" aside={carriedAt !== null ? <span className="text-caption text-ink-subtle">Since it was last started</span> : undefined}>
        <ol className="flex flex-col gap-2">
          {groups.map((g) => {
            if (g.kind === "carried-on") {
              return (
                <li key={g.key} className="rounded-sm border border-dashed border-factory-human bg-factory-human-soft px-3 py-1.5" data-round-carried-on={g.carry.by ?? ""}>
                  <p className="text-caption font-semibold text-ink">
                    {carriedOnTitle(g.carry)}, <When t={g.carry.at} inline />
                  </p>
                  <p className="text-caption text-ink-muted">{carriedOnWords(g.carry)}</p>
                </li>
              );
            }
            const v = g.verification;
            const r = g.review;
            return (
              <li key={g.key} className="rounded-sm border border-line px-3 py-1.5">
                <p className="text-caption font-semibold text-ink">Round {g.reads}</p>
                <RefList>
                  {v ? (
                    <RefLink to={ref.gate(`${cell.ticketId}/verification#${g.round}`)} glyph={<GateGlyphSmall kind="verification" size={18} state={v.status === "running" ? (quiet !== null ? "idle" : "active") : v.status === "PASS" ? "succeeded" : v.status === "stopped" ? "idle" : "failed"} />}>
                      {verificationWords(v, quiet !== null)}
                    </RefLink>
                  ) : null}
                  {r ? (
                    <RefLink to={ref.gate(`${cell.ticketId}/review#${g.round}`)} glyph={<GateGlyphSmall kind="consensus" size={18} state={r.outcome === null ? (quiet !== null ? "idle" : "active") : r.outcome === "APPROVED" ? "succeeded" : r.outcome === "AWAITING_HUMAN" ? "human" : "failed"} />} detail={r.outcome === null ? undefined : reviewTally(r)}>
                      {r.outcome === null ? (quiet !== null ? "Review open at the last record" : "Reviewing now") : r.outcome === "APPROVED" ? "Review approved" : r.outcome === "AWAITING_HUMAN" ? "Review approved, and a person must approve too" : r.outcome === "ESCALATE" ? "Review stopped it for a person" : "Review rejected"}
                    </RefLink>
                  ) : null}
                  {r?.humanApproval || r?.humanSentBack ? (
                    <RefLink to={ref.gate(`${cell.ticketId}/human-approval`)} glyph={<GateGlyphSmall kind="human" size={18} state={r.humanApproval ? "succeeded" : "failed"} />} detail={<When t={(r.humanApproval ?? r.humanSentBack)!.at} />}>
                      {r.humanApproval
                        ? `Approved by ${personWords(approverName(cell.ticketId, r.round, "approved", r.humanApproval.by))}`
                        : `Sent back by ${personWords(approverName(cell.ticketId, r.round, "sent-back", r.humanSentBack!.by))}`}
                    </RefLink>
                  ) : null}
                </RefList>
              </li>
            );
          })}
        </ol>
        {rounds.length === 0 ? <Empty>{groups.length ? "No verification or review since then." : "No verification or review yet."}</Empty> : null}
      </Section>
      )}
      <Section title="Evidence">
        <p className="mb-2 text-body-sm text-ink-muted">What the verifier captured for each check, and everything recorded for this ticket.</p>
        <OpenEvidence ticket={cell.ticketId}>Open the Evidence Tracker</OpenEvidence>
      </Section>
      <TicketRuns ticketId={cell.ticketId} />
      {active.length ? (
        <Section title={quiet !== null ? "Agents open at the last record" : "At work now"}>
          <RefList>
            {active.map((a) => (
              <AgentLink key={a.id} agent={a} />
            ))}
          </RefList>
        </Section>
      ) : null}
      {checks.length ? (
        <Section title="Checks">
          <RefList>
            {checks.map((g) => (
              <GateLink key={g.ref} gate={g.gate} to={g.ref} />
            ))}
          </RefList>
        </Section>
      ) : null}
      {/* No empty heading: a ticket no stage is recorded for yet has no Stages section. */}
      {stages.length === 0 ? null : (
      <Section title="Stages" aside={carriedAt !== null ? <span className="text-caption text-ink-subtle">Since it was last started</span> : undefined}>
        <ol className="flex flex-col gap-1 text-body-sm">
          {stages.map((h, i) => {
            // "Stopped for a person" then "Stopped at Review" say one stop: the second, which says where, stands for both.
            const next = stages[i + 1];
            if (next && /^Stopped for a person/i.test(h.word) && /^Stopped at /i.test(next.word)) return null;
            return (
              <li key={h.key} className="flex items-start gap-2">
                <span className="mt-[5px] inline-flex shrink-0">
                  <StateGlyph state={h.look} size={11} />
                </span>
                {/* Wraps, never cut: "Waiting for a person's approval" is the stage's whole fact. */}
                <span className="min-w-0 flex-1 text-ink">{h.word}</span>
                <span className="shrink-0 text-caption text-ink-subtle">
                  <When t={h.at} />
                </span>
              </li>
            );
          })}
        </ol>
      </Section>
      )}
      {cell.artifacts.length ? (
        <Section title="Latest files" aside={<span className="text-caption text-ink-subtle">{cell.artifacts.length} in all</span>}>
          <RefList>
            {cell.artifacts.slice(-6).reverse().map((a) => (
              <ArtifactLink key={a.id} artifact={a} />
            ))}
          </RefList>
        </Section>
      ) : null}
    </>
  );
}

/** The Factory runs recorded for a ticket, newest first, each opening its own pane (where its workflow and agents are). */
function TicketRuns({ ticketId }: { ticketId: string }) {
  const executions = useScene((s) => s.executions);
  const historyEnd = useSceneStore(historyEndedAt);
  const runs = useMemo(() => Object.values(executions).filter((x) => x.ticketId === ticketId).sort((a, b) => (b.startedAt ?? b.claimedAt ?? 0) - (a.startedAt ?? a.claimedAt ?? 0)), [executions, ticketId]);
  if (!runs.length) return null;
  return (
    <Section title="Factory runs" aside={<span className="text-caption text-ink-subtle tabular">{runs.length}</span>}>
      <RefList>
        {runs.slice(0, 6).map((x) => (
          <RefLink key={x.id} to={ref.execution(x.id)} glyph={<ExecutionGlyph size={18} state={executionStatusOf(x, historyEnd).running ? "active" : x.state === "failed" ? "failed" : x.state === "completed" ? "succeeded" : "idle"} />} detail={<When t={x.startedAt ?? x.claimedAt} />}>
            {executionStatusOf(x, historyEnd).word}
          </RefLink>
        ))}
      </RefList>
      {runs.length > 6 ? <p className="mt-1 text-caption text-ink-subtle">The latest 6 of {runs.length}.</p> : null}
    </Section>
  );
}

/** The gates a ticket's Rounds list names: not listed again under Checks. */
const ROUND_GATES: ReadonlySet<string> = new Set(["verification", "review", "human-approval"]);

/** "Now" for a cell: what it waits on, or null while a station is at work (the status line says that already). */
function nowWords(activity: { readonly state: string; readonly reason: string }, station: string | null): string | null {
  const said = activity.state === "executing" && station !== null;
  // Not printed here: the caller prints it, through FreeText where it quotes a record.
  const words = said ? null : activity.reason;
  return words;
}

/** The cell's tests in words for a person: "passing, 12 tests" or "failing, 2 of 14 tests"; null when nothing is recorded. */
export function testsWords(cell: Pick<CellState, "suite" | "lastTest">): string | null {
  const t = cell.lastTest;
  if (t) {
    const all = t.passed + t.failed;
    if (t.failed > 0) return `failing, ${t.failed} of ${all} ${all === 1 ? "test" : "tests"}`;
    return `passing, ${all} ${all === 1 ? "test" : "tests"}`;
  }
  return cell.suite === "green" ? "passing" : cell.suite === "red" ? "failing" : null;
}

// ---------------------------------------------------------------- station visit

export function StationAnatomy({ id, cell }: { id: string; cell: CellState }) {
  const { station } = parseStation(id);
  const gates = useScene((s) => s.gates);
  const kind = station as StationKind;
  const visits = cell.visits.filter((v) => v.station === station);
  const agents = cell.agentOrder.map((a) => cell.agents[a]).filter((a): a is AgentState => Boolean(a && a.station === station));
  const artifacts = cell.artifacts.filter((a) => a.station === station);
  const gateKinds: Record<string, string[]> = { verify: ["verification"], review: ["review"], "human-approval": ["human-approval"], merge: ["merge-revalidation"], build: ["audit", "red-before-green"], plan: ["plan-check"] };
  const related = Object.values(gates).filter((g) => g.ticketId === cell.ticketId && (gateKinds[station] ?? []).includes(g.gate));
  const quiet = useQuiet(cell.ticketId);
  return (
    <>
      {/* The visits are listed below, so their count is not a fact of its own. */}
      {station === "merge" && cell.merged ? (
        <Section title="Details">
          <Facts facts={[["Merged", <Mono key="m">{`${cell.merged.commit.slice(0, 7)}${cell.merged.revalidated ? ", checked again first" : ""}`}</Mono>]]} />
        </Section>
      ) : null}
      <Section title="Visits" aside={<StationHistoryLink kind={station} />}>
        <ol className="flex flex-col gap-2">
          {visits.map((v) => {
            const status = visitStatusOf(v, cell.ticketId);
            const state = status.state === "working" ? "active" : status.state === "waiting-person" ? "human" : status.state === "ended-unrecorded" || status.state === "quiet" ? "idle" : outcomeState(v.outcome);
            const round = `Round ${roundAt(cell, v.round, v.enteredAt)}${v.action === "revise" ? ", a revision" : ""}`;
            return (
              <li key={v.enteredSeq} className="flex items-start gap-2.5 rounded-sm border border-line px-3 py-2">
                <StationGlyph kind={kind} size={22} state={state} />
                <div className="min-w-0 flex-1">
                  <p className="text-body-sm text-ink">
                    {/* Each visit opens its own pane, where it has one (a live visit is named by its lifecycle id). */}
                    {v.visitId ? <EntityLink to={ref.visit(v.visitId)}>{round}</EntityLink> : round}
                    <span className="text-ink-muted">
                      {" "}
                      {status.state === "ended" ? `${v.station === "build" && v.outcomeWord === "escalated" ? "refused another round" : visitStateWords(v, cell.ticketId).toLowerCase()}, ` : status.state === "ended-unrecorded" || status.state === "quiet" ? "" : `${status.word.toLowerCase()}, `}
                      <Elapsed startedAt={v.enteredAt} finishedAt={status.state === "quiet" ? quiet : v.leftAt} mode={status.state === "waiting-person" ? "wait" : status.state === "quiet" ? "quiet" : status.state === "ended-unrecorded" ? "ended-unrecorded" : v.interrupted ? "interrupted" : "work"} />
                    </span>
                  </p>
                  <p className="font-mono text-[11px] text-ink-subtle tabular">
                    {v.leftAt === null ? (status.state === "quiet" && quiet !== null ? `${spanCode(v.enteredAt, quiet, "")}, the last record` : `${timecode(v.enteredAt)} to now`) : spanCode(v.enteredAt, v.leftAt, status.state === "ended-unrecorded" ? "at most " : "")}
                  </p>
                  {v.interrupted ? <p className="text-[11px] text-ink-subtle">Not continuous: {interruptionWords(v, (t) => timecodeInline(t))}.</p> : null}
                </div>
              </li>
            );
          })}
        </ol>
      </Section>
      {related.length ? (
        <Section title="Gates">
          <RefList>
            {related.map((g) => (
              <GateLink key={g.id} gate={g} />
            ))}
          </RefList>
        </Section>
      ) : null}
      <Section title="Workers">
        {agents.length ? (
          <RefList>
            {agents.map((a) => (
              <AgentLink key={a.id} agent={a} />
            ))}
          </RefList>
        ) : (
          <Empty>{visits.some((v) => v.leftAt === null) ? "No agent is recorded at this station yet." : "No agent was recorded at this station."}</Empty>
        )}
      </Section>
      {artifacts.length ? (
        <Section title="Written here" aside={<span className="text-caption text-ink-subtle">{artifacts.length}</span>}>
          <RefList>
            {artifacts.slice(-8).reverse().map((a) => (
              <ArtifactLink key={a.id} artifact={a} />
            ))}
          </RefList>
        </Section>
      ) : null}
    </>
  );
}

// ---------------------------------------------------------------- agent

/**
 * A Dynamic Workflow agent (count-only, contract 8.1): its label, phase, model, elapsed time, token
 * total, tool-call count and last tool name. Its individual tool calls are not observable, so none is
 * listed, ticked or timed; no cost is shown for it (no per-agent cost exists).
 */
function CountOnlyAgent({ agent }: { agent: AgentState }) {
  const cell = useScene((s) => s.cells[agent.ticketId] ?? null);
  const known = (field: string) => isKnown(agent.meta, field);
  const note = useAgentNote(agent);
  return (
    <>
      <Section title="Facts">
        <Facts
          facts={[
            // The heading is its label; a field no record says is listed once, under "How this is known".
            known("phase") && agent.phase ? ["Phase", <FreeText key="p" field="agentPhase" text={agent.phase} />] : null,
            known("model") ? ["Model", modelName(agent.model)] : agent.modelName ? ["Model", <Mono key="m">{agent.modelName}</Mono>] : null,
            agentTypeWords(agent.agentType) ? ["Role", agentTypeWords(agent.agentType)] : null,
            agent.lifecycle === "queued" || !known("startedAt") ? null : ["Started", at(agent.startedAt)],
            // While it works the header says how long it has been at work: said once.
            agent.lifecycle === "queued" || agent.status === "running" ? null : ["Time taken", agent.durationMs !== null ? durationOf(agent.durationMs) : <Elapsed key="e" startedAt={agent.startedAt} finishedAt={agent.finishedAt} />],
            // A count or a tool no record gives is left out, not shown as missing.
            agent.tokens !== null ? ["Tokens", agent.tokens.toLocaleString("en-GB")] : null,
            agent.toolCallCount !== null ? ["Tool calls", agent.toolCallCount.toLocaleString("en-GB")] : null,
            lastToolWords(agent.lastTool) ? ["Last doing", lastToolWords(agent.lastTool)] : null,
            agent.refused.length ? ["Refused tools", <RefusedTools key="rt" tools={agent.refused} />] : null,
            note ? ["Read as", note] : null,
            // An agent's id does not name its ticket: the ticket and the execution are linked here.
            cell ? ["Ticket", <IdLink key="tk" to={ref.cell(cell.ticketId)} id={cell.ticketId} />] : null,
            // Its Factory run, a link in words: an execution's id is never words a person reads.
            agent.executionId ? ["Factory run", <EntityLink key="x" to={ref.execution(agent.executionId)}>Open its Factory run</EntityLink>] : null,
          ]}
        />
        <p className="mt-3 text-body-sm text-ink-muted">A workflow agent's tool calls are not seen one by one: the count and what it was last doing come from the workflow's progress reports.</p>
      </Section>
    </>
  );
}

/** A recorded length in the product's one format, two units at most ("1 h 10 min", never "70 min 4 s"). */
const durationOf = (ms: number) => (ms < 1000 ? `${ms} ms` : durationWords(ms));

export function AgentAnatomy({ agent }: { agent: AgentState }) {
  if (agent.observation === "count-only") return <CountOnlyAgent agent={agent} />;
  return <PerCallAgent agent={agent} />;
}

function PerCallAgent({ agent }: { agent: AgentState }) {
  const cell = useScene((s) => s.cells[agent.ticketId] ?? null);
  const parent = agent.parentId && cell ? (cell.agents[agent.parentId] ?? null) : null;
  const children = cell ? cell.agentOrder.map((id) => cell.agents[id]).filter((a): a is AgentState => Boolean(a && a.parentId === agent.id)) : [];
  const families = useMemo(() => {
    const c = new Map<ReturnType<typeof toolFamily>, number>();
    for (const call of agent.toolCalls) {
      const f = toolFamily(call.tool, call.target);
      c.set(f, (c.get(f) ?? 0) + 1);
    }
    return [...c.entries()];
  }, [agent.toolCalls]);
  const produced = cell ? cell.artifacts.filter((a) => a.writer.agentId === agent.id) : [];
  const note = useAgentNote(agent);
  const quiet = useQuiet(agent.ticketId);
  return (
    <>
      <Section title="Facts">
        <Facts
          facts={[
            // The heading names its role (and a reviewer's seat); a field no record says is listed once, under "How this is known".
            isKnown(agent.meta, "model") ? ["Model", `${modelName(agent.model)} (${agent.tier} tier)`] : agent.modelName ? ["Model", <Mono key="m">{agent.modelName}</Mono>] : null,
            isKnown(agent.meta, "effort") ? ["Effort", said(agent.effort)] : null,
            // Its role is the heading's word: named again only when the record's type says something else.
            agentTypeWords(agent.agentType) && agentTypeWords(agent.agentType)!.toLowerCase() !== agentWord(agent).toLowerCase() ? ["Role", agentTypeWords(agent.agentType)] : null,
            agent.label ? ["Its task", <FreeText key="w" field="agentLabel" text={agent.label} />] : null,
            isKnown(agent.meta, "phase") && agent.phase ? ["Phase", <FreeText key="ph" field="agentPhase" text={agent.phase} />] : null,
            agent.station ? ["Station", stationNameWords(agent.station)] : null,
            // The header says when it started (at work) or finished; the other one is said here.
            agent.status === "running" ? null : ["Started", at(agent.startedAt)],
            // While it works the header says for how long: said once.
            agent.status === "running" ? null : ["Time taken", <Elapsed key="e" startedAt={agent.startedAt} finishedAt={agent.finishedAt} />],
            agent.summary ? ["Reported", agent.summary] : null,
            note ? ["Read as", note] : null,
            // An agent's id does not name its ticket: the ticket, the execution and the agent that started it are linked here.
            cell ? ["Ticket", <IdLink key="tk" to={ref.cell(cell.ticketId)} id={cell.ticketId} />] : null,
            // Its Factory run, a link in words: an execution's id is never words a person reads.
            agent.executionId ? ["Factory run", <EntityLink key="x" to={ref.execution(agent.executionId)}>Open its Factory run</EntityLink>] : null,
            parent ? ["Started by", <EntityLink key="pa" to={ref.agent(parent.id)}>{agentWord(parent)}</EntityLink>] : null,
          ]}
        />
      </Section>
      <Section title="Tool calls" aside={<span className="text-caption text-ink-subtle tabular">{agent.toolCalls.length}</span>}>
        {agent.toolCalls.length ? (
          <>
            <p className="mb-2 flex flex-wrap gap-3">
              {families.map(([f, n]) => (
                <span key={f} className="inline-flex items-center gap-1 text-caption text-ink-muted">
                  <ToolGlyph family={f} size={16} />
                  {f} <span className="tabular text-ink">{n}</span>
                </span>
              ))}
            </p>
            <RefList>
              {agent.toolCalls.slice(-8).reverse().map((c) => (
                <RefLink key={c.id} to={ref.tool(c.id)} glyph={<ToolGlyph family={toolFamily(c.tool, c.target)} size={16} state={c.status === "running" && quiet !== null ? "idle" : runState(c.status)} />} detail={c.status === "running" ? (quiet !== null ? "open at the last record" : "running") : c.status === "error" ? <span className="font-semibold text-factory-fail">Failed · <When t={c.startedAt} /></span> : <When t={c.startedAt} />}>
                  {/* What it did, in words: never a path into MACH's folders or a script's flags. */}
                  <span className="text-body-sm">{toolCallWords(c.toolName || c.tool, c.target)}</span>
                </RefLink>
              ))}
            </RefList>
            {agent.toolCalls.length > 8 ? <p className="mt-1 text-caption text-ink-subtle">The latest 8 of {agent.toolCalls.length}; every call is on its timeline row.</p> : null}
          </>
        ) : (
          <Empty>No tool call yet.</Empty>
        )}
      </Section>
      {children.length ? (
        <Section title="Agents it started" aside={<span className="text-caption text-ink-subtle tabular">{children.length}</span>}>
          <RefList>
            {children.map((a) => (
              <AgentLink key={a.id} agent={a} />
            ))}
          </RefList>
        </Section>
      ) : null}
      {produced.length ? (
        <Section title="What it wrote" aside={<span className="text-caption text-ink-subtle tabular">{produced.length}</span>}>
          <RefList>
            {produced.slice(-5).map((a) => (
              <ArtifactLink key={a.id} artifact={a} />
            ))}
          </RefList>
          {produced.length > 5 ? <p className="mt-1 text-caption text-ink-subtle">The latest 5 of {produced.length}.</p> : null}
        </Section>
      ) : null}
    </>
  );
}

// ---------------------------------------------------------------- tool call

export function ToolAnatomy({ call }: { call: ToolCallState }) {
  const agent = useScene((s) => s.cells[call.ticketId]?.agents[call.agentId] ?? null);
  const cell = useScene((s) => s.cells[call.ticketId] ?? null);
  const artifacts = cell ? cell.artifacts.filter((a) => call.artifactIds.includes(a.id)) : [];
  const quiet = useQuiet(call.ticketId);
  const openQuiet = call.status === "running" && quiet !== null;
  return (
    <>
      <Section title="Facts">
        {/* The heading says what the call did, in words (entity.ts): a path into MACH's folders by what it is, a step by what it does. */}
        <Facts
          facts={[
            call.status === "running" ? null : ["Started", at(call.startedAt)],
            ["Time", <Elapsed key="e" startedAt={call.startedAt} finishedAt={openQuiet ? quiet : call.finishedAt} mode={openQuiet ? "quiet" : "work"} />],
            call.result === "unknown" ? ["Outcome", "Its run ended before it returned"] : null,
            call.summary ? ["Result", call.summary] : null,
            // A call's id does not name its ticket: the agent that made it and the ticket are linked here.
            agent ? ["Made by", <EntityLink key="ag" to={ref.agent(agent.id)}>{agentWord(agent)}</EntityLink>] : null,
            cell ? ["Ticket", <IdLink key="tk" to={ref.cell(cell.ticketId)} id={cell.ticketId} />] : null,
          ]}
        />
      </Section>
      {artifacts.length ? (
        <Section title="What it wrote">
          <RefList>
            {artifacts.map((a) => (
              <ArtifactLink key={a.id} artifact={a} />
            ))}
          </RefList>
        </Section>
      ) : null}
    </>
  );
}

// ---------------------------------------------------------------- artifact

/**
 * M22: a commit a task made in a lane. Once the lanes are joined it no longer exists on any branch:
 * the join landed a copy under another id. The observer's lanes record links the two; that link is
 * followed here, so the lane commit reads as landed (or set aside), never as missing.
 */
function useLaneCommit(artifact: ArtifactState, cell: CellState | null): CommitLink | null | undefined {
  const { client } = useSource();
  const commit = artifact.record?.commit ?? null;
  // A ticket built in lanes: a task named its lane, or a lanes gate was evaluated.
  const inLanes = Boolean(commit && cell && (cell.tasks.some((t) => t.lane) || cell.gateLog.some((g) => g.gate === "build.lanes-open" || g.gate === "build.join" || g.gate === "build.hand-back")));
  // This very commit is one an event named as a lane's.
  const known = Boolean(commit && cell?.tasks.some((t) => t.lane && t.commit && (t.commit.startsWith(commit) || commit.startsWith(t.commit))));
  const wanted = useMemo(() => (inLanes && cell ? new Map([[cell.ticketId, lanesKey(cell)]]) : new Map<string, string>()), [inLanes, cell]);
  const replies = useCellLanes(inLanes ? client : null, wanted);
  if (!inLanes || !commit) return undefined;
  const link = landedCommitOf(replies.get(artifact.ticketId)?.lanes ?? null, commit);
  return link ?? (known ? null : undefined);
}

const LANE_COMMIT_WORDS: Readonly<Record<CommitLink["state"], string>> = {
  landed: "made in a lane; the join landed it on the ticket's branch as",
  "set-aside": "made in a lane that was set aside: not landed; its task is built again in the cell",
  "not-joined": "made in a lane; on the lane's branch until the lanes are joined",
};

export function ArtifactAnatomy({ artifact }: { artifact: ArtifactState }) {
  const cell = useScene((s) => s.cells[artifact.ticketId] ?? null);
  const laneCommit = useLaneCommit(artifact, cell);
  const writer = artifact.writer.agentId && cell ? (cell.agents[artifact.writer.agentId] ?? null) : null;
  const base = artifact.path.split("/").pop() ?? artifact.path;
  // The heading names the file by what it is; where it is in the ticket's folder is a quiet second fact.
  const named = fileName({ ...artifact, round: artifact.round !== null && cell ? roundAt(cell, artifact.round, artifact.writtenAt) : artifact.round });
  const kindSaid = said(artifact.kind);
  // M6.4: a file a verification check cites opens in the Evidence Tracker at that check.
  const citing = useMemo(() => (cell ? checkCitingPath(cell, artifact.path) : null), [cell, artifact.path]);
  // Consumers: tool calls in this cell, after the write, whose target names the file. Derived from the
  // calls' short targets, so it is a lower bound.
  const readers = useMemo(() => {
    if (!cell) return [];
    const out: Array<{ call: ToolCallState; agent: AgentState }> = [];
    for (const id of cell.agentOrder) {
      const agent = cell.agents[id];
      if (!agent) continue;
      for (const call of agent.toolCalls) {
        if (call.id === artifact.writer.callId || call.startedAt < artifact.writtenAt) continue;
        if (base.length > 3 && call.target.includes(base)) out.push({ call, agent });
      }
    }
    return out;
  }, [cell, artifact, base]);
  return (
    <>
      <Section title="Facts">
        <Facts
          facts={[
            // The heading is the file's name; where it is, only behind "Copy path" below.
            // Named from its own file name ("Review decision, round 3"), the record's kind would only say it again, or say it otherwise.
            named.name !== base || named.name.toLowerCase().includes(kindSaid.toLowerCase()) ? null : ["What it is", kindSaid],
            artifact.sha && !/commit/i.test(named.name) ? ["Commit", <Mono key="s">{artifact.sha.slice(0, 7)}</Mono>] : null,
            artifact.station ? ["Station", stationNameWords(artifact.station)] : null,
            artifact.round && !/, round \d/.test(named.name) ? ["Round", cell ? roundAt(cell, artifact.round, artifact.writtenAt) : artifact.round] : null,
            // A writer no record names is listed once, under "How this is known".
            writer ? ["Written by", <span key="w">{ROLE_WORDS[writer.role]} (<FreeText field="agentLabel" text={writer.label} />)</span>] : artifact.writer.script ? ["Written by", `MACH${artifact.station ? `, at the ${stationNameWords(artifact.station).toLowerCase()} station` : ""}`] : null,
            artifact.record ? ["Checked", `${plainWords(INTEGRITY_WORDS[artifact.record.integrity] ?? said(artifact.record.integrity)).replace(/^./, (c) => c.toUpperCase())}${artifact.record.bytes !== null ? `, ${artifact.record.bytes.toLocaleString("en-GB")} bytes` : ""}`] : null,
            laneCommit !== undefined
              ? [
                  "Lane",
                  laneCommit === null ? (
                    "made in a lane; what happened to it is not recorded yet"
                  ) : (
                    <span key="lc">
                      {LANE_COMMIT_WORDS[laneCommit.state]} {laneCommit.state === "landed" && laneCommit.landed ? <Mono>{laneCommit.landed.slice(0, 10)}</Mono> : null}
                    </span>
                  ),
                ]
              : null,
          ]}
        />
        {artifact.summary && isKnown(artifact.meta, "summary") ? <p className="mt-3 text-body-sm text-ink-muted">{artifact.summary}</p> : null}
        <p className="mt-3 text-caption text-ink-subtle" data-artifact-content-note="">
          {ARTIFACT_CONTENT_NOTE}
        </p>
        {/* A person may want to open it: its path is copied, never printed. A commit has no path to open. */}
        {artifact.path && !/^commit\//.test(artifact.path) ? <CopyPath className="mt-2" path={artifact.path} what={fileNameInline(named.name)} /> : null}
        {citing ? (
          <div className="mt-2">
            <OpenEvidence ticket={artifact.ticketId} check={citing.checkId} start={{ sceneArtifactId: artifact.id, path: artifact.path }}>
              {`Open in the Evidence Tracker (${citing.checkId}, round ${citing.round})`}
            </OpenEvidence>
          </div>
        ) : null}
      </Section>
      <Section title="Writer and readers">
        <RefList>
          {writer ? <AgentLink agent={writer} /> : null}
          {artifact.writer.callId ? (
            <RefLink to={ref.tool(artifact.writer.callId)} glyph={<ToolGlyph family="write" size={16} />}>
              The tool call that wrote it
            </RefLink>
          ) : null}
          {readers.slice(0, 6).map(({ call, agent }) => (
            <RefLink key={call.id} to={ref.tool(call.id)} glyph={<ToolGlyph family={toolFamily(call.tool, call.target)} size={16} />} detail={<When t={call.startedAt} />}>
              {ROLE_WORDS[agent.role]}, with {call.toolName || call.tool}
            </RefLink>
          ))}
        </RefList>
        {readers.length === 0 ? <Empty>No later tool call names this file yet.</Empty> : <p className="mt-1 text-caption text-ink-subtle">Readers are tool calls whose target names the file: {readers.length} so far.</p>}
      </Section>
    </>
  );
}

// ---------------------------------------------------------------- gate

export function GateAnatomy({ gate }: { gate: GateState }) {
  const cell = useScene((s) => s.cells[gate.ticketId] ?? null);
  const attention = useScene((s) => s.supervisor.attention[gate.ticketId] ?? null);
  const verification = gate.gate === "verification" && cell ? cell.verifications.find((v) => v.round === gate.round) : undefined;
  const review = (gate.gate === "review" || gate.gate === "human-approval") && cell ? (gate.gate === "review" ? cell.reviews.find((r) => r.round === gate.round) : [...cell.reviews].reverse().find((r) => r.humanApprovalRequired)) : undefined;
  // A review rejection or a failed verification: how often it recurs is Analytics' Quality area.
  const recurs = gate.state === "failed" && (gate.gate === "review" || gate.gate === "verification") ? (gate.gate === "review" ? "review" : "verify") : null;
  // The lifecycle evaluation that set this gate state, if one did (the latest), for its reason and subject.
  const evaluation = useMemo(() => (gate.recorded || !cell ? null : ([...cell.gateLog].reverse().find((g) => g.gateId === gate.id) ?? null)), [gate, cell]);
  const decision = gateDecisionOf(gate, evaluation);
  // The header names the gate, shows its position and when it was decided (or reached, while open):
  // none of them is repeated here. A gate decided after it was reached says how long it was open,
  // from when: one fact, never a second time beside the header's.
  // A person's wait is the approval visit's own span, as the Line's "Where the time went" and the full record measure it: one length for one wait.
  const approvalVisit = gate.gate === "human-approval" && cell && gate.decidedAt !== null ? ([...cell.visits].reverse().find((v) => v.station === "human-approval" && v.leftAt !== null && !v.interrupted && Math.abs((v.leftAt ?? 0) - (gate.decidedAt ?? 0)) < 60_000) ?? null) : null;
  const waitFrom = approvalVisit ? approvalVisit.enteredAt : gate.openedAt;
  const openFor = approvalVisit ? (approvalVisit.durationMs ?? approvalVisit.leftAt! - approvalVisit.enteredAt) : gate.decidedAt !== null && gate.openedAt < gate.decidedAt ? gate.decidedAt - gate.openedAt : null;
  const facts: Fact[] = [
            // A failed verification's reason is its heading's verdict ("Failed, with evidence"): said once, there.
            decision.reason && !(gate.gate === "verification" && gate.state === "failed")
              ? [gate.state === "passed" ? (gate.gate === "merge-revalidation" ? "Checked because" : "Note") : "Reason", decision.reason === "none" ? NO_REASON_WORDS : <ReasonWords key="r" reason={decision.reason} />]
              : null,
            decision.subject ? ["For", <Mono key="s">{decision.subject}</Mono>] : null,
            // The round is in the heading ("Review, round 2"); how long an open gate has waited is in the header.
            openFor !== null
              ? [
                  gate.gate === "human-approval" ? "Waited" : "Decided after",
                  <span key="o">
                    {durationWords(openFor)}, from <When t={waitFrom} inline />
                  </span>,
                ]
              : null,
            // Once merged, where the merge is (its station's visits): reached from here only.
            cell?.merged && gate.gate === "merge-revalidation" ? ["Then", <EntityLink key="m" to={ref.station("merge", gate.ticketId)}>It merged: the merge station's visits</EntityLink>] : null,
  ];
  // A verification, a review and a person's approval say what happened in their own sections below.
  // The gate's own sentence, once: not when the reason line above already says it word for word.
  const { all: gateEvents, happened } = useEntityEvents(ref.gate(gate.id));
  const latest = whyOf(gateEvents, happened);
  const whySays = (latest?.event as { data?: { detail?: unknown } } | undefined)?.data?.detail;
  const own = decision.detail && gate.gate !== "verification" && gate.gate !== "review" && gate.gate !== "human-approval" && whySays !== decision.detail ? decision.detail : null;
  const detail = own ? `${own[0]!.toUpperCase()}${own.slice(1)}` : null;
  // Nothing to say beyond the header (an open gate): no empty "Decision".
  const decided = facts.some(Boolean) || decision.evaluations.length > 0 || detail !== null || recurs !== null;
  return (
    <>
      {decided ? (
      <Section title="Decision" aside={recurs ? <RecurrenceLink kind={recurs} /> : undefined}>
        <Facts facts={facts} />
        {decision.evaluations.length ? (
          <div className="mt-3">
            <p className="text-caption text-ink-subtle">Evaluated {decision.evaluations.length} times, oldest first</p>
            <ol className="mt-1 flex flex-col gap-1 text-body-sm">
              {decision.evaluations.map((e, i) => (
                <li key={`${e.at}-${i}`} className="flex items-baseline gap-2">
                  <span className="min-w-0 flex-1 text-ink">{evaluationWords(e)}</span>
                  <Mono muted><When t={e.at} /></Mono>
                </li>
              ))}
            </ol>
          </div>
        ) : null}
        {detail ? <p className="mt-3 text-body-sm text-ink-muted">{detail}</p> : null}
      </Section>
      ) : null}
      {verification ? (
        <Section title="What it checked" aside={<span className="text-caption text-ink-subtle">{verification.checks.filter((c) => c.result === "pass").length} of {verification.checks.length} proven</span>}>
          <ul className="flex flex-col gap-1.5">
            {verification.checks.map((c) => (
              <li key={c.targetId} className="flex items-start gap-2 text-body-sm">
                <span className="mt-0.5">
                  <StateGlyph state={c.result === "pass" ? "succeeded" : c.result === "fail" ? "failed" : "idle"} size={12} />
                </span>
                <span className="w-9 shrink-0 font-mono text-[12px] text-ink-muted">{c.targetId}</span>
                <span className="min-w-0 flex-1 text-ink">
                  {/* A check recorded without a title is named by its id, shown once. */}
                  {c.title && c.title !== c.targetId ? c.title : null}
                  {c.note ? <span className="block text-caption text-factory-fail">{c.note}</span> : null}
                </span>
                {c.result !== "pending" && c.evidence.length === 0 ? <span className="shrink-0 text-caption text-ink-subtle">No file recorded</span> : null}
                {c.result === "pending" && gate.decidedAt !== null ? <span className="shrink-0 text-caption text-ink-subtle">Not checked</span> : null}
                {c.result !== "pending" && c.evidence.length > 0 ? (
                  <OpenEvidence ticket={gate.ticketId} check={c.targetId} variant="ghost" className="shrink-0">
                    {`Evidence for ${c.targetId}, ${c.evidence.length} ${c.evidence.length === 1 ? "file" : "files"}`}
                  </OpenEvidence>
                ) : null}
              </li>
            ))}
          </ul>
          {verification.requiredEvidence.length ? <p className="mt-2 text-caption text-ink-subtle">Evidence asked for: {verification.requiredEvidence.map((e) => plainWords(e.replace(/\s*\([^)]*\)\s*$/, "")).toLowerCase()).join(", ")}.</p> : null}
        </Section>
      ) : null}
      {review && gate.gate === "review" ? (
        <Section title="Votes" aside={<span className="text-caption text-ink-subtle">{review.approvalsNeeded} approvals needed</span>}>
          <ul className="flex flex-col gap-1">
            {review.seats.map((seat) => (
              <li key={seat.seat} className="flex items-center gap-2 text-body-sm">
                <StateGlyph state={seat.vote === null ? "active" : seat.vote === "APPROVE" ? "succeeded" : "failed"} size={12} />
                <span className="flex-1 text-ink">
                  {seatName(seat.seat)}
                  {seat.advisory ? <AdvisoryMark /> : null}
                </span>
                <span className="text-caption text-ink-muted">{modelName(seat.model)}</span>
                {/* A seat with no vote on a decided review did not vote as far as the record says: never "voting" after the decision. */}
                <span className="w-20 text-right text-caption font-semibold text-ink">{seat.vote === "APPROVE" ? "approved" : seat.vote === "REJECT" ? "rejected" : seat.vote ? outcomeWords(seat.vote) : gate.decidedAt !== null ? "no vote" : "voting"}</span>
              </li>
            ))}
          </ul>
          {review.findings.length ? (
            <div className="mt-3">
              <p className="mb-1 text-caption font-semibold text-ink">Findings</p>
              <RefList>
                {review.findings.map((f) => (
                  <FindingLink key={f.id} finding={f} seat />
                ))}
              </RefList>
            </div>
          ) : null}
          {review.delta ? <p className="mt-2 text-caption text-ink-subtle">A review of what changed since {review.delta.sinceCommit.slice(0, 7)}: {review.delta.filesChanged.length} {review.delta.filesChanged.length === 1 ? "file" : "files"}.</p> : null}
        </Section>
      ) : null}
      {gate.gate === "human-approval" ? <ApproverPart gate={gate} review={review ?? null} attention={attention} /> : null}
    </>
  );
}

/** A recorded reason in plain words; a code the table does not know is read as words too (sim/human.ts), never shown raw. */
function ReasonWords({ reason }: { reason: { readonly words: string; readonly code: string; readonly known: boolean } }) {
  return <span>{`${reason.words[0]!.toUpperCase()}${reason.words.slice(1)}`}</span>;
}

/** A seat's name: MACH's own capitalised ("Security"); a project's own seat by its own name ("team-panel"). */
export function seatName(seat: string): string {
  return isMachSeat(seat) ? `${seat.charAt(0).toUpperCase()}${seat.slice(1)}` : seat;
}

/** A finding's kind in words: "blocker", "blocker, outvoted", "note"; an advisory seat's "advisory blocker", "advisory note". */
export function findingDetailWords(finding: Pick<FindingState, "severity" | "outvoted" | "advisory">): string {
  if (finding.advisory) return finding.severity === "blocker" ? "advisory blocker" : "advisory note";
  return finding.severity === "blocker" ? (finding.outvoted ? "blocker, outvoted" : "blocker") : "note";
}

/** The mark of an advisory seat: in words, beside its name (never colour alone). */
function AdvisoryMark() {
  return <span className="ml-2 rounded-xs border border-dashed border-line-strong px-1 text-caption font-semibold text-ink-muted">advisory</span>;
}

/** A finding as a link; `seat` names its seat first, where the list mixes seats (a review's findings). */
function FindingLink({ finding, seat = false }: { finding: FindingState; seat?: boolean }) {
  return (
    <RefLink to={ref.finding(finding.id)} glyph={<ArtifactGlyph kind="findings" size={16} failed={finding.severity === "blocker" && !finding.advisory} />} detail={findingDetailWords(finding)}>
      {seat ? <span className="text-ink-muted">{`${seatName(finding.seat)}:`} </span> : null}
      <FreeText field="findingTitle" text={finding.title} expandable={false} />
    </RefLink>
  );
}

// ---------------------------------------------------------------- finding

export function FindingAnatomy({ finding }: { finding: FindingState }) {
  const ticketId = finding.id.split("/")[0] ?? "";
  const round = useScene((s) => s.cells[ticketId]?.reviews.find((r) => r.round === finding.round) ?? null);
  const cellOfFinding = useScene((s) => s.cells[ticketId] ?? null);
  const seat = round?.seats.find((x) => x.seat === finding.seat);
  return (
    <>
      <Section title="The finding">
        <figure className="mb-3 border-l-2 border-line-strong pl-3">
          <blockquote className="text-body text-ink">
            <FreeText field="findingTitle" text={finding.title} />
          </blockquote>
          {/* The quote, then the facts: the heading names its seat, the status line its severity. */}
        </figure>
        <Facts
          facts={[
            finding.advisory ? ["Advisory", "From an advisory seat: shown here, and it never stops the ticket"] : null,
            finding.rule ? ["Rule broken", <Mono key="r">{finding.rule}</Mono>] : null,
            finding.file ? ["File", <Mono key="f">{finding.file}</Mono>] : null,
            // The seat's own vote: a link to the seat. The round's review: a link, with how it ended.
            seat ? ["Seat's vote", <EntityLink key="v" to={ref.seat(ticketId, finding.round, finding.seat)}>{seat.vote === "APPROVE" ? "Approved" : seat.vote === "REJECT" ? "Rejected" : round?.decidedAt != null ? "No vote recorded" : "Not yet"}</EntityLink>] : null,
            round
              ? [
                  "Review",
                  <EntityLink key="g" to={ref.gate(`${ticketId}/review#${finding.round}`)}>
                    {`Round ${roundShownOf(cellOfFinding, finding.round, round.startedAt)}, ${round.outcome === "APPROVED" || round.outcome === "AWAITING_HUMAN" ? "approved" : round.outcome === "REJECTED" ? "rejected" : round.outcome ? outcomeWordsOf(round.outcome).words : "in progress"}`}
                  </EntityLink>,
                ]
              : null,
            seat?.agentId ? ["Reviewer", <EntityLink key="a" to={ref.agent(seat.agentId)}>{seatModelName(seat.model) ? `The reviewer agent, on ${seatModelName(seat.model)}` : "The reviewer agent"}</EntityLink>] : null,
          ]}
        />
      </Section>
    </>
  );
}

// ---------------------------------------------------------------- dependency

/**
 * A dependency as it stands: one whose slice is integrated holds nothing, even when no record of its
 * release reached this page (its slice was integrated before the history held here).
 */
export function dependencyNow(dependency: DependencyState, toIntegrated: boolean): DependencyState {
  return toIntegrated && dependency.state !== "satisfied" ? { ...dependency, state: "satisfied", satisfiedAt: null, satisfiedSeq: null } : dependency;
}

export function DependencyAnatomy({ dependency }: { dependency: DependencyState }) {
  const from = useScene((s) => Boolean(s.slices[dependency.from]));
  const to = useScene((s) => Boolean(s.slices[dependency.to]));
  const satisfied = dependency.state === "satisfied";
  // Each slice is a link to it where the sentence names it; the heading names both, so no facts repeat them.
  const slice = (id: string, known: boolean) => (known ? <IdLink to={ref.slice(id)} id={id} /> : <Mono>{id}</Mono>);
  return (
    <>
      <Section title="What it holds">
        <div className={satisfied ? "rounded-sm border border-factory-pass bg-factory-pass-soft px-3 py-2" : "rounded-sm border border-dashed border-factory-wait bg-factory-wait-soft px-3 py-2"}>
          <p className="text-body-sm text-ink">
            {satisfied ? (
              <>
                {slice(dependency.to, to)} is integrated, so {slice(dependency.from, from)} is no longer held by it.
              </>
            ) : (
              <>
                {slice(dependency.from, from)} cannot be dispatched until {slice(dependency.to, to)} is integrated on main.
              </>
            )}
          </p>
        </div>
      </Section>
    </>
  );
}

// ---------------------------------------------------------------- execution

/** Recorded spend per model, from the execution's own usage record (never per agent). */
/** Cost by model: the last usage record received so far. */
function useModelCosts(executionId: string): Array<[string, number | null]> {
  const { all, happened } = useEntityEvents(ref.execution(executionId));
  return useMemo(() => modelCostsOf(all.slice(0, happened)), [all, happened]);
}


const COST_REASON_WORDS: Readonly<Record<string, string>> = {
  "budget-stop": "a budget stop ended the run",
  "agents-killed-in-flight": "agents were stopped with work in flight",
};

/** A cost the record itself says may be low (execution.usage.cost_complete: false). Never guessed. */
export function mayBeUnderReported(x: ExecutionState): boolean {
  return costCompletenessOf(x).complete === false;
}

/** Why the record says the cost may be low, in words. */
export function underReportedWhy(x: ExecutionState): string {
  const reasons = costCompletenessOf(x).reasons.map((r) => COST_REASON_WORDS[r] ?? r);
  return reasons.length ? reasons.join("; ") : "the record does not say why";
}

/** The execution's recorded cost, or null when none is recorded (never 0 for "not recorded"). */
export function recordedCost(x: ExecutionState): number | null {
  if (x.usage && x.usage.costUsd !== null) return x.usage.costUsd;
  if (x.outcome && isKnown(x.meta, "costUsd")) return x.outcome.costUsd;
  return null;
}

const usd = (n: number) => dollars(n);

export function ExecutionAnatomy({ execution }: { execution: ExecutionState }) {
  const agents = useScene((s) => s.cells);
  const strays = useScene((s) => s.strayAgents);
  const count = useMemo(() => allAgentsOf(agents, execution.id) + Object.values(strays).filter((a) => a.executionId === execution.id).length, [agents, strays, execution.id]);
  const factory = useSceneStore((s) => s.factoryStatus);
  const historyEnd = useSceneStore(historyEndedAt);
  const agentsLine = useScene((s) => agentsOf(s, factory, execution.id, count));
  const runtimeLine = useScene((s) => (execution.meta.authority === "simulated" ? null : runtimeWords(streamObservationOf(s, execution.id, sourceRuntimeOf(factory?.sources, execution.id)))));
  const real = execution.meta.authority !== "simulated";
  const cost = recordedCost(execution);
  const models = useModelCosts(execution.id);
  const under = mayBeUnderReported(execution);
  const ticketCell = useScene((s) => Boolean(s.cells[execution.ticketId]));
  const status = executionStatusOf(execution, historyEnd);
  // Seen by the observer: the Claude Code version is said with its runtime under "How this is known".
  const runtimeSaid = useScene((s) => (execution.meta.authority === "simulated" ? false : runtimeStateWords(streamObservationOf(s, execution.id, sourceRuntimeOf(factory?.sources, execution.id))) !== null));
  // Moments a minute apart or less read the same in this pane: one is said, not both.
  const apart = (a: number | null, b: number | null): boolean => a !== null && b !== null && Math.abs(a - b) >= 60_000;
  const processEnd = execution.processEndedAt;
  const processWords =
    real && execution.processStartedAt !== null
      ? [
          // Its times only where they are not the start and end said above.
          apart(execution.processStartedAt, execution.startedAt) || (processEnd !== null && apart(processEnd, executionEndedAt(execution)))
            ? processEnd !== null
              ? spanCode(execution.processStartedAt, processEnd)
              : `${timecode(execution.processStartedAt)} onwards`
            : null,
          processEnd === null ? (status.running ? "still running" : historyEnd !== null ? `no end recorded (the history ends ${timecodeInline(historyEnd)})` : null) : null,
          // How the process ended, unless the status line already says it ("Interrupted").
          execution.ended && plainWords(execution.ended).toLowerCase() !== status.word.toLowerCase() ? plainWords(execution.ended).toLowerCase() : null,
          execution.exitCode !== null ? `exit code ${execution.exitCode}` : null,
        ].filter((x): x is string => Boolean(x))
      : [];
  // The workflow's own end: "still running" only while the run is; a run that ended without the
  // workflow recording its end says so.
  const workflowEnd = execution.workflowStatus === "running" ? (status.running ? "running" : "no end recorded") : execution.workflowStatus ? said(execution.workflowStatus).toLowerCase() : null;
  return (
    <>
      <Section title="Facts">
        <Facts
          facts={[
            // An execution's id does not name its ticket: the ticket is linked here.
            ["Ticket", ticketCell ? <IdLink key="t" to={ref.cell(execution.ticketId)} id={execution.ticketId} /> : <Mono key="t">{execution.ticketId}</Mono>],
            isKnown(execution.meta, "attempt") ? ["Attempt", execution.attempt] : null,
            isKnown(execution.meta, "next") ? ["Asked to", plainWords(String(execution.next)).toLowerCase()] : null,
            execution.workflow || workflowEnd
              ? [
                  "Workflow",
                  <span key="w">
                    {/* Its workflow opens its own pane, where one is recorded. */}
                    {execution.workflow ? execution.workflowId ? <EntityLink to={ref.workflow(execution.workflowId)}>{workflowNameWords(execution.workflow)}</EntityLink> : workflowNameWords(execution.workflow) : null}
                    {workflowEnd ? (execution.workflow ? `, ${workflowEnd}` : workflowEnd.charAt(0).toUpperCase() + workflowEnd.slice(1)) : ""}
                  </span>,
                ]
              : null,
            execution.phase ? ["Belt phase", <FreeText key="ph" field="agentPhase" text={execution.phase} />] : null,
            execution.phases.length ? ["Declared phases", <DeclaredPhases key="dp" phases={execution.phases} />] : null,
            // Claimed and started within a minute read as one moment: said once. A time no record gives is left out.
            ...(isKnown(execution.meta, "claimedAt") && execution.startedAt !== null && !apart(execution.claimedAt, execution.startedAt)
              ? [["Claimed and started", at(execution.startedAt)] as [string, ReactNode]]
              : [
                  isKnown(execution.meta, "claimedAt") ? (["Claimed", at(execution.claimedAt)] as [string, ReactNode]) : null,
                  // A run that is over and never recorded its start: not "not yet".
                  execution.startedAt === null && !status.running ? null : (["Started", at(execution.startedAt)] as [string, ReactNode]),
                ]),
            // The execution ended when its process ended (measured, from the process record); the
            // supervisor's record of its end, when later, is said on its own line (one rule everywhere).
            // The header shows the end of an execution that ended: not repeated here.
            real && processEnd !== null && execution.endedAt !== null && apart(execution.endedAt, processEnd)
              ? ["End recorded by the supervisor", at(execution.endedAt)]
              : null,
            // Without a process record, the supervisor's end is the header's: said once, there.
            processWords.length ? ["Process", processWords.join(", ")] : null,
            execution.recovery ? ["Recovery", RECOVERY_WORDS[execution.recovery] ?? said(execution.recovery)] : null,
            execution.outcome
              ? [
                  "Outcome",
                  <span key="o">
                    {execution.outcome.stage ? `It ended ${stageWords(execution.outcome.stage)}` : "Its stage at the end is not recorded"}
                    {execution.outcome.next && execution.outcome.next !== "stop" ? `; next step: ${plainWords(String(execution.outcome.next)).toLowerCase()}` : ""}
                    {execution.outcome.waitingFor && !/person/.test(execution.outcome.stage ? stageWords(execution.outcome.stage) : "") ? (
                      <>
                        , waiting for <FreeText field="waitingFor" text={execution.outcome.waitingFor} />
                      </>
                    ) : null}
                  </span>,
                ]
              : null,
            // A cost no record gives is left out ("How this is known" says it once), never a bare "Not recorded".
            cost === null
              ? null
              : [
                  "Cost",
                  <span key="cost">
                    {usd(cost)}
                    {real ? "" : " (simulated)"}
                    {under ? <span className="block text-caption text-warning-ink">May be under-reported: {underReportedWhy(execution)}.</span> : null}
                  </span>,
                ],
            ["Agents", agentsLine],
            (execution.claudeCodeVersion || runtimeLine) && !runtimeSaid
              ? [
                  "Claude Code",
                  <span key="v">
                    {execution.claudeCodeVersion ? <Mono>{execution.claudeCodeVersion}</Mono> : null}
                    {runtimeLine ? <span className="block text-caption text-ink-subtle">{runtimeLine}</span> : null}
                  </span>,
                ]
              : null,
            execution.refused.length ? ["Refused tools", <RefusedTools key="rt" tools={execution.refused.map((r) => r.tool)} />] : null,
          ]}
        />
      </Section>
      {models.length ? (
        <Section title="Cost by model">
          <Facts facts={models.map(([name, cost]): [string, ReactNode] => [seatModelName(name) ?? name, cost === null ? "no cost recorded" : usd(cost)])} />
          {under ? <p className="mt-2 text-caption text-warning-ink">These may be under-reported: {underReportedWhy(execution)}.</p> : null}
        </Section>
      ) : null}
      <RunAgents execution={execution} />
    </>
  );
}

/**
 * A run's agents, each opening its own pane (where its tool calls are, a failed one marked): the agents
 * whose tool calls are seen one by one first, then any with a failed call, then the latest.
 */
function RunAgents({ execution }: { execution: ExecutionState }) {
  const cell = useScene((s) => s.cells[execution.ticketId] ?? null);
  const agents = useMemo(() => {
    if (!cell) return [];
    const all = cell.agentOrder.map((id) => cell.agents[id]).filter((a): a is AgentState => Boolean(a && a.executionId === execution.id));
    const rank = (a: AgentState) => (a.observation !== "count-only" ? 0 : a.toolCalls.some((c) => c.status === "error") ? 1 : 2);
    return [...all].sort((a, b) => rank(a) - rank(b) || b.startedAt - a.startedAt);
  }, [cell, execution.id]);
  if (!agents.length) return null;
  return (
    <Section title="Agents" aside={<span className="text-caption text-ink-subtle tabular">{agents.length}</span>}>
      <RefList>
        {agents.slice(0, 8).map((a) => (
          <AgentLink key={a.id} agent={a} />
        ))}
      </RefList>
      {agents.length > 8 ? <p className="mt-1 text-caption text-ink-subtle">8 of {agents.length}; each opens its own pane.</p> : null}
    </Section>
  );
}

function allAgentsOf(cells: Readonly<Record<string, CellState>>, executionId: string): number {
  let n = 0;
  for (const cell of Object.values(cells)) for (const id of cell.agentOrder) if (cell.agents[id]?.executionId === executionId) n += 1;
  return n;
}

// ---------------------------------------------------------------- actor

/**
 * The supervisor and the tickets stopped for a person: it takes no step on them until a person decides,
 * and says who carries each on once decided (a Factory running here, or the next /mach pull).
 */
function SupervisorWaits() {
  // A ticket a person parked waits for nobody (0.37.0): not among them.
  const stopped = useScene((s) => Object.values(s.cells).filter((c) => c.stage === "blocked" && ticketNow(s, c).state !== "parked").map((c) => c.ticketId).sort().join(" "));
  const running = useSceneStore((s) => s.factoryStatus?.running?.running ?? null);
  const tickets = stopped ? stopped.split(" ") : [];
  return (
    <Section title="What it does">
      <p className="text-body-sm text-ink" data-supervisor-running={running === null ? "unknown" : running ? "yes" : "no"}>
        {running === true ? "A Factory runs here, so the supervisor ticks once a minute." : running === false ? "No Factory runs here, so the supervisor is not running. /mach pull in Claude Code starts it." : "Whether a Factory runs here is not known on this page."}
      </p>
      {tickets.length ? (
        // Said once for every stopped ticket, never the same sentence per ticket.
        <p className="mt-2 text-body-sm text-ink" data-supervisor-waits={tickets.length}>
          Stopped, waiting for a person:{" "}
          {tickets.map((t, i) => (
            <span key={t}>
              {i ? ", " : null}
              <EntityLink to={ref.cell(t)}>{t}</EntityLink>
            </span>
          ))}
          . The supervisor takes no step on {tickets.length === 1 ? "it" : "them"}. A person carries one on with a fix (here or with /mach decide), or starts the Factory with /mach pull, which gives a ticket stopped for its rounds a fresh set of rounds. {running === true ? "The supervisor" : "The Factory"} then takes it up again at the build step.
        </p>
      ) : null}
    </Section>
  );
}

/** The line supervisor or the scheduler: who it is, the real code that acts, its acts so far, its last decision. */
export function ActorAnatomy({ actor }: { actor: ActorState }) {
  const entity = ref.actor(actor.id);
  const { all, happened } = useEntityEvents(entity);
  const past = useMemo(() => all.slice(0, happened), [all, happened]);
  const byKind = useMemo(() => {
    const counts = new Map<string, number>();
    for (const e of past) counts.set(e.event.type, (counts.get(e.event.type) ?? 0) + 1);
    return ACTOR_KINDS[actor.id].map((k) => [k, counts.get(k) ?? 0] as const);
  }, [past, actor.id]);
  const decisionKinds = actor.id === "supervisor" ? ["scheduling.decided"] : ["work.scheduled", "dependency.resolved", "dependency.blocked"];
  const decision = [...past].reverse().find((e) => decisionKinds.includes(e.event.type)) ?? null;
  // The reason line's record: its own latest act (Inspector's Why), so a decision that is it is not said twice.
  const ownActs = useMemo(() => past.filter((e) => (ACTOR_KINDS[actor.id] as readonly string[]).includes(e.event.type)), [past, actor.id]);
  const latest = whyOf(ownActs, ownActs.length);
  const held = decision?.event.type === "scheduling.decided" ? ((decision.event as { data?: { held?: Array<{ slice_id?: string | null; ticket_id?: string | null; why: string }> } }).data?.held ?? []) : [];
  const words = ACTOR_WORDS[actor.id];
  return (
    <>
      <Section title="Who it is">
        {/* Its latest record is the reason line above, so it is not a fact again. */}
        <p className="text-body-sm text-ink-muted">{words.does}</p>
        <p className="mt-3 text-caption text-ink-subtle">Not a Claude agent: part of MACH itself, which records what it does.</p>
      </Section>
      {actor.id === "supervisor" ? <SupervisorWaits /> : null}
      <Section title="Last decision">
        {decision ? (
          <div className="border-l-2 border-factory-select pl-3">
            {/* The reason line above already says the latest record; a decision that is that record is not said twice. */}
            {decision === latest ? (
              <p className="text-body-sm text-ink-muted">Its latest record, above, is its last decision.</p>
            ) : (
              <>
                <p className="text-caption text-ink-subtle">
                  {eventTitle(decision.event as { type: string; data?: unknown })} <When t={decision.t} inline />
                </p>
                <p className="mt-0.5 text-body-sm text-ink">
                  <EventWords entry={decision} />
                </p>
              </>
            )}
            {held.length ? (
              <>
                <ul className="mt-1 list-disc pl-4 text-caption text-ink-muted">
                  {held.map((h) => (
                    <li key={`${h.slice_id ?? h.ticket_id}`}>
                      <span className="font-mono">{h.slice_id ?? h.ticket_id}</span>: <FreeText field="heldWhy" text={h.why} />
                    </li>
                  ))}
                </ul>
              </>
            ) : null}
          </div>
        ) : (
          <Empty>No decision yet.</Empty>
        )}
      </Section>
      <Section title="What it writes">
        <ul className="flex flex-col gap-1">
          {byKind.map(([kind, n]) => (
            <li key={kind} className="flex items-center justify-between gap-3 text-body-sm">
              <span className="text-ink">{kindWords(kind)}</span>
              <span className="tabular text-ink-muted">{n}</span>
            </li>
          ))}
        </ul>
      </Section>
    </>
  );
}

// ---------------------------------------------------------------- the kinds real history adds (contract 5.2)

/** One station visit: when it began and ended, what the station said, and its round. */
export function VisitAnatomy({ visit }: { visit: VisitEntity }) {
  const status = visitStatusOf(visit, visit.ticketId);
  const quiet = useQuiet(visit.ticketId);
  const cellOfVisit = useScene((s) => s.cells[visit.ticketId] ?? null);
  const recurs = (visit.station === "review" || visit.station === "verify") && status.state === "ended" && outcomeState(visit.outcome) === "failed" ? visit.station : null;
  return (
    <>
      <Section
        title="Facts"
        aside={
          <span className="flex flex-col items-end gap-1">
            <VisitHistoryLink visit={visit} />
            {recurs ? <RecurrenceLink kind={recurs} /> : null}
          </span>
        }
      >
        <Facts
          facts={[
            // The station is a link to every visit of this ticket to it (the ticket is the header's link).
            ["Station", <EntityLink key="st" to={ref.station(visit.station, visit.ticketId)} label={`Every visit to ${stationNameWords(visit.station)} in ${visit.ticketId}`}>{stationNameWords(visit.station)}</EntityLink>],
            ["Round", roundAt(cellOfVisit ?? { round: visit.round, stage: "building" }, visit.round, visit.enteredAt)],
            // The step only when it says more than the station ("Revise" at the build station; not "Groom" at groom).
            !isKnown(visit.meta, "action") ? null : plainWords(String(visit.action)).toLowerCase() === stationNameWords(visit.station).toLowerCase() ? null : ["Step", plainWords(String(visit.action))],
            visit.leftAt === null ? null : ["Entered", at(visit.enteredAt)],
            // An ended visit's end is the header's ("Finished", or "Ended by" when it recorded no exit).
            status.state === "ended" || status.state === "ended-unrecorded" ? null : ["Left", visitLeftWords(visit, status, (t) => timecodeInline(t))],
            visit.interrupted ? ["Not continuous", interruptionWords(visit, (t) => timecodeInline(t))] : null,
            [
              "Duration",
              visit.durationMs !== null ? (
                // The recorded length, as it is: a length that is not measured says so (the branches below).
                durationOf(visit.durationMs)
              ) : visit.leftAt === null ? (
                <Elapsed key="e" startedAt={visit.enteredAt} finishedAt={status.state === "quiet" ? quiet : null} mode={status.state === "waiting-person" ? "wait" : status.state === "quiet" ? "quiet" : "work"} />
              ) : status.state === "ended-unrecorded" ? (
                <Elapsed key="e" startedAt={visit.enteredAt} finishedAt={visit.leftAt} mode="ended-unrecorded" />
              ) : visit.interrupted ? (
                <Elapsed key="e" startedAt={visit.enteredAt} finishedAt={visit.leftAt} mode="interrupted" />
              ) : (
                // Entered and left are both recorded: the length is theirs, in the words "In time" uses (one source of truth).
                <Elapsed key="e" startedAt={visit.enteredAt} finishedAt={visit.leftAt} mode="work" />
              ),
            ],
            status.detail ? ["Why", status.detail] : null,
          ]}
        />
      </Section>
    </>
  );
}

/** One review seat: it exists from its round's start, whether or not its reviewer is seen. */
/**
 * The reviewer as the record names it: its seat and model, the agent's id only as a quiet second line
 * (an opaque hex id is not a name).
 */
function ReviewerWords({ seat }: { seat: SeatEntity }) {
  return (
    <span className="flex min-w-0 flex-col">
      {/* A link to the reviewer agent, by its model (the heading names the seat): never by its id. */}
      <span>{seat.agentId ? <EntityLink to={ref.agent(seat.agentId)}>{seatModelName(seat.model) ? `The reviewer agent, on ${seatModelName(seat.model)}` : "The reviewer agent"}</EntityLink> : null}</span>
      <span className="font-mono text-[11px] text-ink-subtle [overflow-wrap:anywhere]" title="The reviewer agent's id">
        <span className="sr-only">Agent id: </span>
        {seat.agentId}
      </span>
    </span>
  );
}

export function SeatAnatomy({ seat }: { seat: SeatEntity }) {
  const cellOfSeat = useScene((s) => s.cells[seat.ticketId] ?? null);
  const findings = cellOfSeat?.reviews.find((r) => r.round === seat.round)?.findings.filter((f) => f.seat === seat.seat) ?? [];
  return (
    <>
      {/* The heading names the seat and its round; each fact below is said once. */}
      <Section title="Details">
        <Facts
          facts={[
            ["Review", <EntityLink key="g" to={ref.gate(`${seat.ticketId}/review#${seat.round}`)}>Every seat's vote and the decision</EntityLink>],
            seat.advisory ? ["Advisory", "Its vote and findings are shown, and never change the outcome"] : null,
            // The model once: in the reviewer's link when the agent is seen, else on its own.
            seat.agentId ? ["Reviewer", <ReviewerWords key="r" seat={seat} />] : seatModelName(seat.model) ? ["Model", seatModelName(seat.model)] : null,
            seat.votedLate ? ["Arrived", "late: recorded after events that come after it"] : null,
            ["Findings", findings.length ? `${findings.length}` : "None"],
          ]}
        />
        {findings.length ? (
          <div className="mt-2">
            <RefList>
              {findings.map((f) => (
                <FindingLink key={f.id} finding={f} />
              ))}
            </RefList>
          </div>
        ) : null}
      </Section>
    </>
  );
}

/** A Dynamic Workflow: its recorded status, declared phases and agents. Its agents' tool calls are counts only. */
export function WorkflowAnatomy({ workflow }: { workflow: WorkflowEntity }) {
  return (
    <>
      <Section title="Facts">
        <Facts
          facts={[
            workflow.name ? ["Workflow", workflowNameWords(workflow.name)] : null,
            // A workflow's id does not name its ticket: the execution and the ticket are linked here.
            // The run by what it is, as its own pane is headed, never by its opaque id.
            ["Run", <EntityLink key="x" to={ref.execution(workflow.executionId)}>{workflow.ticketId ? `Run of ${workflow.ticketId}` : "Its run"}</EntityLink>],
            workflow.ticketId ? ["Ticket", <IdLink key="t" to={ref.cell(workflow.ticketId)} id={workflow.ticketId} />] : null,
            workflow.stopReason ? ["Stopped by", said(workflow.stopReason)] : null,
            workflow.phases.length ? ["Declared phases", <DeclaredPhases key="p" phases={workflow.phases} />] : null,
            ["Agents started", workflow.agentIds.length],
            workflow.queued ? ["Queued, not started", workflow.queued] : null,
          ]}
        />
        <p className="mt-3 text-caption text-ink-subtle">The phases are the workflow's plan; which phase it was in at any moment is not recorded.</p>
      </Section>
    </>
  );
}

/** The project: what the history holds about it. */
export function ProjectAnatomy({ project }: { project: ProjectEntity }) {
  // Its id is the heading and the Factory's state the status line: neither is repeated here.
  return (
    <Section title="Facts">
      <Facts
        facts={[
          project.name ? ["Name", project.name] : null,
          project.integrationBranch ? ["Integration branch", <Mono key="b">{project.integrationBranch}</Mono>] : null,
          ["Slices", project.slices],
          ["Tickets", project.cells],
          ["Runs", project.executions],
        ]}
      />
    </Section>
  );
}
