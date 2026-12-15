/**
 * One construction cell as a place (spec b.3): the bay, its line console and wall panel (the
 * Dynamic Workflow's phases), the artifact shelf, the red-before-green task board, the machines on
 * the rail, the verification results rack, the tool ticker, the feature branch with its commits, the
 * agents at work, the verification gate outside the door and the retry loop over the line.
 * Before the slice is dispatched the bay stands reserved and empty.
 */
import { Fragment, memo, useMemo, type ReactNode } from "react";
import {
  AgentMarker,
  ArtifactCard,
  CellPlate,
  GateGlyph,
  Prism,
  RetryLoop,
  StateMark,
  StationMachine,
  ToolTick,
  agentRoles,
  depthOf,
  dimmedOpacity,
  dimmedTextOpacity,
  fc,
  liftedArc,
  modelTiers,
  planeStroke,
  planeTransform,
  pointAlong,
  prismFaces,
  project,
  reviewerWords,
  seatLook,
  round,
  segment,
  toPoints,
  uprightTransform,
  type CellStage as UiStage,
  type FactoryState,
  type Lod,
  type PlanBox,
  type Vec3,
} from "@mach/ui";
import { AgentHead, FloorLettering, PlanDimension, StationSymbol, TaskBoard as TaskBoardMark, cellAnatomy, cellStages, factoryTokens, lampPool, markLook, useFactoryIds, type MarkState, type StationKind, type TaskCell } from "@mach/ui";
import { humanizeCodes, inThisRun, nextRoundAfter, roundAt, roundNow, roundShown, roundWords, gateWords, reasonWords, BELT_PHASES, ticketNow, quietAt, type TicketNow, activityOf, capacityWaitOf, type CapacityWaitState, type GateRefusal, type ActivityState, agentTimingAt, isKnown, ref, visitTimingAt, type CellState, type EntityRef, type ExecutionState, type GateState, type SceneLog } from "../sim";
import { useScene, useSceneStore } from "../scene";
import { Hit, isDimmed, useAtlas, useHighlight, useNowKeyed } from "./context";
import { machineStateOf, ticketMark, type MachineState, animating, anim, callsOf, countedToolsOf, idOf, secondOf, lampLevel, gateView, gateWord, latestGate, placeAgents, q, toolFamily, uiArtifact, uiRole, uiTier, type PadName, type PlacedAgent, type ViewMode, signsOf, RATE, LAND_MS, type Sign } from "./derive";
import { FLOOR_Z, PLATE_Z, boxAt, type BaySlot, type PlantLayout } from "./layout";
import { Card } from "./reduced";
import { duration, wallMoment } from "../shell/time";
import { fileName, lastToolWords, toolTargetWords } from "../text/files";

const CELL_W = 216;
const CELL_D = 148;

function uiStage(stage: CellState["stage"]): UiStage {
  return stage === "spec-open" ? "interview" : stage;
}

/**
 * A machine's state, from the visits to the station it is named for (D3). Passed only once a visit to
 * that station has exited with a passing outcome; a station not yet visited is not reached (idle,
 * drawn planned) whatever the cell's stage says and whatever its pad's other station did (a groom
 * that passed does not pass Plan; an audit does not pass Build). A visit that ended without an exit
 * record is interrupted, never working. While the cell is at one of the pad's stations the machine
 * works; live and replay, it shows what is known of the cell's activity when that is not "executing".
 * A cell with no recorded visits at all (its lifecycle log was not received) whose stage is past the
 * station is drawn "unknown": reconstructed from the stage, never a recorded pass.
 */
/** The bay's three machines, read with `ticketNow` (atlas/derive.ts machineStateOf). */
function machinesOf(cell: CellState, now: TicketNow | null, activity: ActivityState | null): Record<"intent" | "build" | "verify", MachineState> {
  const idle: MachineState = { state: "idle", word: "not reached yet" };
  if (!now) return { intent: idle, build: idle, verify: idle };
  return { intent: machineStateOf(cell, now, ["groom", "plan"], "plan", activity), build: machineStateOf(cell, now, ["build", "audit"], "build", activity), verify: machineStateOf(cell, now, ["verify"], "verify", activity) };
}

/** The verdict gate of this run only: one decided before a person carried the work on is not reached yet (null). */
function thisRunGate(gate: GateState | null, cell: CellState | undefined): GateState | null {
  if (!gate || !cell || gate.round === null || gate.round === undefined) return gate;
  return roundShown(cell, gate.round) === null ? null : gate;
}


export interface BayProps {
  bay: BaySlot;
  visible: boolean;
  /**
   * M6.2, a dense plant (more than six bays): this bay is drawn as its summary (plate, mast, machines
   * by symbol, agents as posts and heads) because it is at far zoom, or at mid zoom away from the
   * centre of the view while more than six bays are in it (spec b.6 and b.7; the element budgets).
   */
  summary?: boolean;
}

/** A bay subscribes to its own cell and the moment shown; other bays do not re-render with it. */
export const Bay = memo(function Bay({ bay, visible, summary = false }: BayProps) {
  const cell = useScene((s) => s.cells[bay.ticketId]);
  const slice = useScene((s) => s.slices[bay.sliceId]);
  if (!cell) return <ReservedBay bay={bay} waiting={slice?.scheduler === "waiting-on-dependency"} known={Boolean(slice)} />;
  if (summary) return <SummaryBay bay={bay} cell={cell} visible={visible} />;
  return <LiveBay bay={bay} cell={cell} visible={visible} />;
});

/**
 * A bay at a dense plant's summary level of detail: the floor, the back walls as one line, the lamp,
 * the ticket, the mast with what is known of the cell's activity, the three machines as tinted
 * footprints with their symbols, the verdict gate's state, and the agents as posts and heads (no
 * emblems, no ticks, no shelf, no ticker). Everything stays where the full bay draws it, so zooming
 * in or bringing it to the centre only adds detail. Hit targets: the cell, its machines and agents
 * when on screen; the cell alone when off screen (so the arrows can still reach it).
 */
function SummaryBay({ bay, cell, visible }: { bay: BaySlot; cell: CellState; visible: boolean }) {
  const { lod, layout: L, mode } = useAtlas();
  const highlight = useHighlight();
  const ids = useFactoryIds();
  const ticket = cell.ticketId;
  const t = useNowKeyed((s) => {
    const now = s.now;
    if (animating(s.log, now, (e) => idOf(e, "ticket_id") === ticket && (e.event.type === "agent.started" || e.event.type === "agent.finished" || e.event.type === "station.entered" || e.event.type === "station.exited" || e.event.type === "station.left"))) return now;
    // Settled: re-render only when an agent comes or goes or the lamp changes (no elapsed is lettered here).
    const c = s.log.sceneAt(now).cells[ticket];
    // And when a sign of work comes or goes (a record's ring, a step's afterglow, an arrival's ring).
    const signs = signsOf(s.log, ticket, now, false);
    return c ? `${c.activeAgentIds.join(",")}|${c.station ?? "-"}|${signs.pulse?.key ?? ""}|${signs.glow?.key ?? ""}` : "none";
  });
  const log = useSceneStore((s) => s.log);
  const reduced = useSceneStore((s) => s.reducedMotion);
  const activity = useScene((s) => (mode.live ? activityOf(s, ref.cell(ticket), { stale: mode.stale }).state : null));
  // Where the ticket is and what is happening to it: the one reading every view says (sim/now.ts).
  const now = useScene((s) => (s.cells[ticket] ? ticketNow(s, s.cells[ticket]!) : null));
  const said = now ? ticketMark(now, mode.live && mode.stale) : null;
  const vgate = useScene((s) => thisRunGate(latestGate(s, "verification", ticket), s.cells[ticket]));
  const { x, y } = bay.origin;
  const a = cellAnatomy(bay.origin, PLATE_Z);
  const dim = isDimmed(highlight, ref.cell(ticket));
  const lamp = q(lampLevel(cell, t, reduced));
  const completion = cell.merged ? q(anim("cellComplete", t - cell.merged.at, reduced)) : 0;
  const stage = cellStages[uiStage(cell.stage)];
  const mastState: MarkState = said?.state ?? stage.state;
  const mastMark = now?.state === "landed" && now.finished ? stage.mark : undefined;
  const floor = prismFaces({ x, y, w: CELL_W, d: CELL_D, z: PLATE_Z, h: 4 });
  const wallZ = FLOOR_Z + factoryTokens.elevation.cellRim;
  const walls = [project({ x, y: y + CELL_D, z: wallZ }), project({ x, y, z: wallZ }), project({ x: x + CELL_W, y, z: wallZ })];
  const mast = project(a.mast);
  const mastTop = project({ ...a.mast, z: a.mast.z + 20 });
  const pool = lampPool(bay.origin, PLATE_Z);
  const st = machinesOf(cell, now, activity);
  const agents = placeAgents(L, cell, t, reduced, mode).filter((p) => p.at.z === FLOOR_Z);
  const finished = Boolean(cell.merged);
  const machines: Array<[PadName, StationKind, number]> = [
    ["intent", "plan", 12],
    ["build", "build", 22],
    ["verify", "verify", 18],
  ];
  // An open verdict gate is checking only while the cell is at verify; left open when the work moved on, it is not.
  const gate: MarkState | null = vgate ? (vgate.state === "passed" || vgate.state === "skipped" || vgate.state === "overridden" ? "succeeded" : vgate.state === "failed" ? "failed" : vgate.state === "waiting" ? "human" : cell.station === "verify" ? "active" : "interrupted") : null;
  const gateTop = project({ ...bay.gate, z: (bay.gate.z ?? PLATE_Z) + 30 });
  // Signs of work, as the full bay draws them (style guide 5.3): none on a held frame.
  const held = mode.live && mode.stale;
  const working = !held && onBayFloor(cell.station) && mastState === "active";
  const { pulse, glow } = signsOf(log, ticket, t, held);
  const markR = lod === "far" ? 8 : 6;
  // Element budget (a dense plant draws nine or more of these at mid zoom): no wrapper elements that
  // carry nothing. The bay is a fragment; each machine's footprint and symbol sit directly in the
  // cell's group (both are aria-hidden, as their wrapper was).
  return (
    <>
      <g role="group" aria-label={`Ticket ${ticket}: ${said?.label ?? ""}`} style={{ opacity: dim ? dimmedOpacity : 1 }}>
        <polygon aria-hidden="true" points={toPoints(floor.top)} style={{ fill: fc("floor"), stroke: fc("plate-edge"), strokeWidth: 0.8 }} />
        <g transform={planeTransform(FLOOR_Z)} aria-hidden="true">
          {lamp > 0 ? (
            <g style={{ opacity: lamp }}>
              <ellipse className={working ? "mach-lamp" : undefined} cx={pool.cx} cy={pool.cy} rx={pool.rx} ry={pool.ry} style={{ fill: `url(#${ids.lamp})` }} />
            </g>
          ) : null}
          {completion > 0 ? <rect x={x} y={y} width={CELL_W} height={CELL_D} style={{ fill: fc("done"), opacity: completion }} /> : null}
          {/* The belt runs only while an execution is recorded as running here. */}
          {working ? <line className="mach-belt" x1={a.rail[0]!.x} y1={a.rail[0]!.y} x2={a.rail[1]!.x} y2={a.rail[1]!.y} style={{ stroke: fc("live"), strokeWidth: (lod === "far" ? 3.4 : 2.4) * planeStroke, strokeDasharray: "8 16", strokeLinecap: "round" }} /> : null}
          <text x={x + 14} y={y + CELL_D - 9} className="notranslate" style={{ fill: "var(--mach-ink-muted)", fontFamily: "var(--mach-font-mono)", fontSize: lod === "far" ? 16 : 11, fontWeight: 500 }}>
            {ticket}
          </text>
        </g>
        <polyline aria-hidden="true" points={toPoints(walls)} style={{ fill: "none", stroke: fc("plate-edge"), strokeWidth: 1.4, strokeLinejoin: "round" }} />
        <line aria-hidden="true" x1={mast.x} y1={mast.y} x2={mastTop.x} y2={mastTop.y} style={{ stroke: fc("ink-soft"), strokeWidth: 1.2 }} />
        <g transform={`translate(${round(mastTop.x)} ${round(mastTop.y - 6)})`}>
          <MastSigns state={mastState} r={markR} pulse={pulse} glow={glow} />
          <StateMark state={mastState} mark={mastMark} r={markR} />
        </g>
        {machines.map(([pad, kind, h]) => {
          const at = bay.pads[pad];
          const look = markLook(st[pad].state);
          const top = prismFaces({ x: at.x - 18, y: at.y - 18, w: 36, d: 36, z: FLOOR_Z, h }).top;
          const c = project({ ...at, z: FLOOR_Z + h });
          const idle = st[pad].state === "idle" || finished;
          return (
            <Fragment key={pad}>
              <polygon aria-hidden="true" points={toPoints(top)} className={st[pad].state === "active" && !finished && !mode.stale ? "mach-breathe" : undefined} style={{ fill: idle ? fc("machine-top") : fc(look.soft), stroke: idle ? fc("plate-edge") : fc(look.ink), strokeWidth: 1 }} />
              <StationSymbol kind={kind} x={round(c.x)} y={round(c.y)} size={lod === "far" ? 18 : 14} color={idle ? fc("ink-soft") : fc(look.ink === "live" ? "live" : "ink")} strokeWidth={1.3} />
            </Fragment>
          );
        })}
        {gate ? (
          <g aria-hidden="true" transform={`translate(${round(gateTop.x)} ${round(gateTop.y)})`}>
            <StateMark state={gate} r={lod === "far" ? 6 : 4.5} />
            {/* Overridden, not passed: the mark struck through (shape, not colour alone). */}
            {vgate?.state === "overridden" ? <path d="M-6 6L6 -6" style={{ stroke: fc("wait"), strokeWidth: 1.6, strokeLinecap: "round" }} /> : null}
          </g>
        ) : null}
        {agents.map((p) => (
          <AgentPost key={p.agent.id} placed={p} />
        ))}
      </g>
      {visible ? (
        <BayHits items={bayHits(bay, cell, agents, vgate, "far", st, said?.label).filter((it) => !it.entity.startsWith("gate:"))} />
      ) : (
        <BayHits items={bayHits(bay, cell, [], vgate, "far", st, said?.label).slice(0, 1)} />
      )}
    </>
  );
}

/** The stations that stand in a ticket's own bay: its belt runs and its lamp breathes only for work at one of them. */
function onBayFloor(station: string | null): boolean {
  return station === "plan" || station === "groom" || station === "build" || station === "audit" || station === "verify";
}

/**
 * The rings on a mast, behind its mark (the full bay's plate draws the same): an afterglow after a
 * step ends, one ring per record received, and the slow ring of a ticket waiting for a person.
 */
function MastSigns({ state, r, pulse, glow }: { state: MarkState; r: number; pulse: Sign | null; glow: Sign | null }) {
  return (
    <>
      {glow ? <circle key={`g${glow.key}`} aria-hidden="true" className="mach-afterglow" r={r + 4} style={{ stroke: fc(markLook(state).ink), strokeWidth: 1.6, ["--mach-age" as string]: `${-Math.round(glow.age)}ms` }} /> : null}
      {pulse ? <circle key={`p${pulse.key}`} aria-hidden="true" className="mach-pulse" r={r} style={{ stroke: fc("live"), strokeWidth: 1.4, ["--mach-age" as string]: `${-Math.round(pulse.age)}ms` }} /> : null}
      {state === "human" ? <circle aria-hidden="true" className="mach-beacon" r={r} style={{ stroke: fc("human"), strokeWidth: 1.4 }} /> : null}
    </>
  );
}

/** An agent at the summary level: its post and head only (spec b.6: agents drop role emblems at a dense plant). */
export function AgentPost({ placed }: { placed: PlacedAgent }) {
  const a = placed.agent;
  const tier = modelTiers[uiTier(a.model)];
  const present = (placed.reduced ? 1 : placed.arrive) * (1 - (placed.reduced ? 0 : placed.leave));
  const base = project(placed.at);
  const top = project({ ...placed.at, z: (placed.at.z ?? 0) + tier.height * (placed.reduced ? 1 : present) });
  const look = markLook(placed.state);
  const condition = placed.state === "interrupted" || placed.state === "stale" || placed.state === "unknown";
  const fill = placed.state === "active" ? fc("live") : condition || placed.open ? fc("plate-top") : fc(look.soft);
  const opacity = placed.reduced ? q(Math.max(0, Math.min(1, placed.arrive * (1 - placed.leave)))) : Math.min(1, present * 1.6);
  return (
    <g aria-hidden="true" style={{ opacity }}>
      <line x1={base.x} y1={base.y} x2={top.x} y2={top.y} style={{ stroke: fc(look.ink === "ink-soft" ? "ink" : look.ink), strokeWidth: 1.6, strokeLinecap: "round", strokeDasharray: placed.open ? "2 2" : placed.state === "stale" ? "0.1 2.6" : undefined }} />
      <g transform={`translate(${round(top.x)} ${round(top.y - 4)})`}>
        {placed.tierKnown ? <AgentHead tier={uiTier(a.model)} fill={fill} stroke={fc(look.ink)} /> : <circle r={4.4} style={{ fill, stroke: fc(look.ink), strokeWidth: 1.2, strokeDasharray: "1.6 1.4" }} />}
        {condition ? (
          <g transform="translate(7 -7)">
            <StateMark state={placed.state} r={4.2} />
          </g>
        ) : null}
      </g>
    </g>
  );
}

function ReservedBay({ bay, waiting, known }: { bay: BaySlot; waiting: boolean; known: boolean }) {
  const { lod } = useAtlas();
  const highlight = useHighlight();
  const { x, y } = bay.origin;
  const dim = isDimmed(highlight, ref.slice(bay.sliceId), ref.cell(bay.ticketId));
  const mast = project({ x: x + 10, y: y + 10, z: PLATE_Z + 2 });
  // Spec b.2: a reserved bay is the cell outline only, dashed, with "Reserved" lettered, at dimmed
  // opacity, never heavier than a working bay. Its slice's wait is still marked, at the mast corner.
  return (
    <g aria-hidden="true" style={{ opacity: dim ? dimmedOpacity * 0.6 : 1 }}>
      <g style={{ opacity: dimmedOpacity + 0.17 }}>
        <BayOutline x={x} y={y} />
      </g>
      <g style={{ opacity: dimmedTextOpacity + 0.1 }}>
        <FloorLettering at={{ x: x + 14, y: y + CELL_D - 12, z: PLATE_Z }} text={known ? bay.ticketId : `Bay ${bay.index + 1}`} size={lod === "far" ? 14 : 10} font={known ? "mono" : "sans"} tone="subtle" weight={500} decorative />
        {lod !== "far" ? (
          <FloorLettering at={{ x: x + 14, y: y + CELL_D - 28, z: PLATE_Z }} text={known ? (waiting ? `Reserved · ${bay.sliceId} waits on a dependency` : `Reserved · ${bay.sliceId}`) : "Reserved"} size={8.5} font="sans" tone={waiting ? "wait" : "subtle"} weight={600} decorative />
        ) : null}
      </g>
      {known ? (
        <g transform={`translate(${round(mast.x)} ${round(mast.y)})`}>
          <StateMark state={waiting ? "waiting" : "idle"} r={lod === "far" ? 6 : 4.5} />
        </g>
      ) : null}
    </g>
  );
}

function BayOutline({ x, y }: { x: number; y: number }) {
  return (
    <g transform={planeTransform(PLATE_Z)}>
      <rect x={x} y={y} width={CELL_W} height={CELL_D} style={{ fill: "none", stroke: fc("plate-edge"), strokeWidth: planeStroke, strokeDasharray: "6 4" }} />
      <path
        d={`M${x} ${y + 12}V${y}H${x + 12}M${x + CELL_W - 12} ${y}H${x + CELL_W}V${y + 12}M${x + CELL_W} ${y + CELL_D - 12}V${y + CELL_D}H${x + CELL_W - 12}M${x + 12} ${y + CELL_D}H${x}V${y + CELL_D - 12}`}
        style={{ fill: "none", stroke: fc("ink-soft"), strokeWidth: 1.2 * planeStroke }}
      />
    </g>
  );
}

/** A bay slot no slice uses: marked out on the floor, with the factory's capacity painted in it. */
export function FreeBay({ slot, maxParallel }: { slot: { x: number; y: number; index: number }; maxParallel: number | null }) {
  const { lod } = useAtlas();
  const { x, y } = slot;
  return (
    <g aria-hidden="true">
      <g style={{ opacity: dimmedOpacity + 0.17 }}>
        <BayOutline x={x} y={y} />
      </g>
      {lod !== "far" ? (
        <g style={{ opacity: dimmedTextOpacity + 0.1 }}>
          <FloorLettering at={{ x: x + 14, y: y + 26, z: PLATE_Z }} text={`Bay ${slot.index + 1} · free`} size={9} font="sans" tone="subtle" weight={600} decorative />
          {maxParallel !== null ? <FloorLettering at={{ x: x + 14, y: y + 40, z: PLATE_Z }} text={`At most ${maxParallel} Factory runs at once`} size={8} font="sans" tone="subtle" weight={500} decorative /> : null}
          <PlanDimension from={{ x, y: y + CELL_D, z: PLATE_Z }} to={{ x: x + CELL_W, y: y + CELL_D, z: PLATE_Z }} offset={14} label="one workspace per ticket" />
        </g>
      ) : null}
    </g>
  );
}

/** Whether the scene log records the round's list of targets (the verification dial's denominator). */
function targetsListed(log: SceneLog, ticket: string, round: number): boolean {
  return log.entriesFor(ref.cell(ticket)).some((e) => e.event.type === "verify.targets_listed" && ((e.event as unknown as { ids?: { round?: number | null } }).ids?.round ?? round) === round);
}

function LiveBay({ bay, cell, visible }: { bay: BaySlot; cell: CellState; visible: boolean }) {
  const { lod, layout: L, mode } = useAtlas();
  const highlight = useHighlight();
  const ticket = cell.ticketId;
  // Re-render with the moment shown only while one of this cell's animations runs.
  const t = useNowKeyed((s) => {
    const now = s.now;
    if (animating(s.log, now, (e) => idOf(e, "ticket_id") === ticket)) return now;
    const c = s.log.sceneAt(now).cells[ticket];
    if (!c) return "none";
    // Settled: the picture changes only at the next event, or when the elapsed time of a working
    // agent or of the current station passes another second. The ticks change once a minute, but the
    // elapsed time is also lettered and in the accessible names ("Build: Working, for 6 min 56 s"),
    // so it is re-rendered at every second it shows; otherwise the name would depend on how the
    // moment shown got here (findings D8). Keyed on what is shown, so this is still a pure function of t.
    const visit = c.station ? c.visits[c.visits.length - 1] : undefined;
    let k = visit && visit.leftAt === null ? String(secondOf(visitTimingAt(visit, now).elapsed)) : "-";
    for (const id of c.activeAgentIds) k += `,${secondOf(agentTimingAt(c.agents[id]!, now).elapsed)}`;
    // The signs of work (a record's ring, a step's afterglow) come and go with the records and the clock.
    const signs = signsOf(s.log, ticket, now, false);
    return `${k}|${signs.pulse?.key ?? ""}|${signs.glow?.key ?? ""}`;
  });
  const reduced = useSceneStore((s) => s.reducedMotion);
  const exec = useScene((s) => {
    const c = s.cells[ticket];
    return c?.executionId ? s.executions[c.executionId] : undefined;
  });
  const vgate = useScene((s) => thisRunGate(latestGate(s, "verification", ticket), s.cells[ticket]));
  // Live and replay: what is known about the cell's activity (the nine states; stale on a stale connection).
  const activity = useScene((s) => (mode.live ? activityOf(s, ref.cell(ticket), { stale: mode.stale }).state : null));
  // Where the ticket is and what is happening to it: the one reading every view says (sim/now.ts).
  const now = useScene((s) => (s.cells[ticket] ? ticketNow(s, s.cells[ticket]!) : null));
  const queued = useScene((s) => (mode.live && cell.executionId ? Object.values(s.executions[cell.executionId]?.queued ?? {}).length : 0));
  const log = useSceneStore((s) => s.log);
  // Recorded facts no gate state or stage stands for: a wait for an execution place, and gate
  // refusals with no matching gate (build.start, verify.start, merge.run...). Drawn, never folded away.
  const wait = useScene((s) => capacityWaitOf(s, ticket));
  // From the cell's own gate log (the same object until the cell changes): never a new array per read.
  // This run's only: a refusal from before a person carried the work on says nothing of now.
  const refusals = useMemo(() => cell.gateLog.filter((g) => g.verdict === "refused" && g.gateId === null && inThisRun(cell, g.at)).map((g) => ({ ...g, ticketId: ticket })), [cell, ticket]);
  const { x, y } = bay.origin;
  const cellRef = ref.cell(cell.ticketId);
  const dimCell = isDimmed(highlight, cellRef);
  const picked = useSceneStore((s) => s.selection === cellRef);
  const lamp = q(lampLevel(cell, t, reduced));
  // Work in flight is "working, for this long" (spec principle 7): elapsed, never a fill.
  const visit = cell.station ? cell.visits[cell.visits.length - 1] : undefined;
  const stationElapsed = visit && visit.leftAt === null && isKnown(visit.meta, "enteredAt") ? visitTimingAt(visit, t).elapsed : undefined;
  const elapsedInferred = visit?.meta.start === "inferred";
  const finished = Boolean(cell.merged);
  const completion = cell.merged ? q(anim("cellComplete", t - cell.merged.at, reduced)) : 0;
  const agents = placeAgents(L, cell, t, reduced, mode);
  const inBay = agents.filter((a) => a.at.z === FLOOR_Z).sort((a, b) => depthOf(a.at) - depthOf(b.at));
  // The mast shows what is known about the cell's activity (live, replay); a merged cell cleanup has not closed yet says so (once closed, it leaves for the Finished shelf).
  // While a station is at work on the cell, the mast says what it is doing ("Verifying"), never the last stage finished.
  const mast = now ? ticketMark(now, mode.live && mode.stale) : undefined;

  // Signs of work, each from a record (style guide 5.3): the belt and lamp while an execution runs at
  // one of this bay's stations, a ring per record, an afterglow after a step ends, a ring where the
  // ticket arrives. None on a held frame (a stale connection, quiet records).
  const held = mode.live && mode.stale;
  const onFloor = onBayFloor(cell.station);
  const working = !held && onFloor && mast?.state === "active";
  const { pulse, glow } = signsOf(log, ticket, t, held);
  const landAge = !held && onFloor && cell.stationSince !== null ? (t - cell.stationSince) / RATE : null;
  const landAt = landAge !== null && landAge >= 0 && landAge < LAND_MS ? project(cell.station === "verify" ? bay.pads.verify : cell.station === "build" || cell.station === "audit" ? bay.pads.build : bay.pads.intent) : null;
  const signs = { working, pulse: pulse ?? undefined, glow: glow ?? undefined };

  if (!visible) {
    return <CellPlate origin={bay.origin} ticket={cell.ticketId} stage={uiStage(cell.stage)} activity={mast} mastLabel={!dimCell && !picked} lampIntensity={lamp} completion={completion} lod={lod} dimmed={dimCell} />;
  }

  const { intent, build, verify } = machinesOf(cell, now, activity);

  // At far zoom a finished bay, once settled, is its plate alone: the calm done floor, its ticket and
  // the mast's double ring say all there is to say from that distance (spec b.3, "finished work is
  // calm"; the far element budget). Its parts stay selectable and keep their names.
  if (lod === "far" && finished && completion >= 1) {
    return (
      <g>
        <CellPlate origin={bay.origin} ticket={cell.ticketId} slice={cell.sliceId} stage={uiStage(cell.stage)} activity={mast} mastLabel={!dimCell && !picked} lampIntensity={lamp} completion={completion} lod={lod} dimmed={dimCell} rail {...signs} />
        <BayHits items={bayHits(bay, cell, inBay, vgate, lod, { intent, build, verify }, mast?.label, noticesWords(wait, refusals))} />
      </g>
    );
  }
  const ver = cell.verifications[cell.verifications.length - 1];
  // A real denominator: checks proven of checks declared. Live and replay: only when the round's
  // list of targets is recorded (verify.targets_listed); otherwise the dial shows no fraction.
  const verifyFraction = ver && (!mode.live || targetsListed(log, ticket, ver.round)) ? { done: ver.checks.filter((c) => c.result === "pass").length, of: ver.checks.length } : undefined;

  // Children in painter's order: things at the back (shelf, panel) first, then machines, agents.
  const kids: { depth: number; node: ReactNode }[] = [];
  // The line console and its phase panel are detail: not at far zoom (spec b.7; the far element budget).
  if (lod !== "far") kids.push({ depth: depthOf({ x: x + 16, y: y + 26 }), node: <Console key="console" bay={bay} cell={cell} exec={exec} t={t} reduced={reduced} lod={lod} queued={queued} stale={mode.stale} /> });
  kids.push({ depth: depthOf({ x, y: y + 18 }), node: <Shelf key="shelf" bay={bay} cell={cell} t={t} reduced={reduced} lod={lod} highlight={highlight} /> });
  kids.push({ depth: depthOf({ x: x + 62, y: y + 82 }), node: <TaskBoard key="tasks" bay={bay} cell={cell} lod={lod} /> });
  kids.push({ depth: depthOf({ x: x + 168, y: y + 24 }), node: <ResultsRack key="results" bay={bay} cell={cell} lod={lod} t={t} reduced={reduced} /> });
  const machine = (key: string, kind: "plan" | "build" | "verify", at: Vec3, st: MachineState, station: "plan" | "build" | "verify", fraction?: { done: number; of: number }) => {
    const sref = ref.station(station, cell.ticketId);
    const here = cell.station === station || (station === "plan" && cell.station === "groom") || (station === "build" && cell.station === "audit");
    return {
      depth: depthOf(at),
      node: (
        <StationMachine
          key={key}
          nameplate
          showLabel={false}
          label={kind === "plan" ? "Plan" : kind === "build" ? "Build" : "Verify"}
          kind={kind}
          state={st.state}
          elapsed={here ? stationElapsed : undefined}
          fraction={fraction}
          settled={finished}
          planned={st.state === "idle"}
          round={st.round}
          at={at}
          lod={lod}
          dimmed={!dimCell && isDimmed(highlight, cellRef, sref)}
        />
      ),
    };
  };
  kids.push(machine("m-intent", "plan", bay.pads.intent, intent, "plan"));
  kids.push(machine("m-build", "build", bay.pads.build, build, "build"));
  kids.push(machine("m-verify", "verify", bay.pads.verify, verify, "verify", verifyFraction));
  kids.push({ depth: depthOf({ x, y: y + 118 }), node: <Ticker key="ticker" bay={bay} cell={cell} t={t} reduced={reduced} lod={lod} mode={mode} /> });
  kids.push({ depth: depthOf({ x, y: y + 128 }), node: <Branch key="branch" bay={bay} cell={cell} t={t} reduced={reduced} lod={lod} /> });
  for (const a of inBay) kids.push({ depth: depthOf(a.at) + 0.5, node: <AgentFigure key={a.agent.id} placed={a} lod={lod} dimmed={!dimCell && isDimmed(highlight, cellRef, ref.agent(a.agent.id))} proxied /> });
  kids.sort((a, b) => a.depth - b.depth);

  return (
    <g>
      <CellPlate origin={bay.origin} ticket={cell.ticketId} slice={cell.sliceId} stage={uiStage(cell.stage)} activity={mast} mastLabel={!dimCell && !picked} lampIntensity={lamp} completion={completion} elapsed={stationElapsed} elapsedInferred={elapsedInferred} lod={lod} dimmed={dimCell} rail {...signs}>
        {kids.map((k) => k.node)}
        {cell.historyBegan && lod !== "far" ? (
          // History begins part-way (history.began): said on the floor, beside the ticket.
          <FloorLettering at={{ x: x + 14, y: y + CELL_D - 24, z: FLOOR_Z }} text={`history from ${clock(cell.historyBegan.at)} · reconstructed`} size={6.5} font="mono" tone="subtle" weight={500} decorative />
        ) : null}
        {lod !== "far" ? <Notices x={x} y={y} wait={wait} refusals={refusals} overrides={overridesOf(cell)} lines={lod === "near" || L.bays.length <= 6 ? 3 : 1} /> : null}
      </CellPlate>
      {/* An unbuilt verdict gate (the cell has not reached verification) is not drawn at far zoom. */}
      {vgate || lod !== "far" ? <VerificationGate bay={bay} gate={vgate} t={t} reduced={reduced} lod={lod} dimmed={dimCell} /> : null}
      <VerifyLoop bay={bay} cell={cell} t={t} reduced={reduced} lod={lod} dimmed={dimCell} />
      {/* The ticket has just reached this station: one ring where it arrived. */}
      {landAt && landAge !== null ? <circle key={`land${cell.stationSince}`} aria-hidden="true" className="mach-land" cx={round(landAt.x)} cy={round(landAt.y)} r={lod === "far" ? 16 : 12} style={{ stroke: fc("live"), strokeWidth: 1.6, ["--mach-age" as string]: `${-Math.round(landAge)}ms` }} /> : null}
      <BayHits items={bayHits(bay, cell, inBay, vgate, lod, { intent, build, verify }, mast?.label, noticesWords(wait, refusals))} />
    </g>
  );
}

/** A recorded moment with its date, to the minute, in the person's locale and time zone ("today 22:02:36"). */
function clockS(t: number): string {
  return wallMoment(t).inline;
}

/** A refused gate in words (sim/human.ts): the round limit says what it refused. */
function refusedGateWords(gate: string): string {
  return gate === "round-limit" ? "another round: its rounds are used" : gateWords(gate).toLowerCase();
}

/** Refusals grouped by gate and reason, newest last: "starting verification (the evidence is incomplete) ×2". */

function refusalGroups(refusals: readonly GateRefusal[]): { key: string; gate: string; reason: string | null; count: number; last: number }[] {
  const groups = new Map<string, { key: string; gate: string; reason: string | null; count: number; last: number }>();
  for (const r of refusals) {
    const key = `${r.gate}|${r.reasonCode ?? ""}`;
    const g = groups.get(key);
    if (g) {
      g.count += 1;
      g.last = Math.max(g.last, r.at);
    } else groups.set(key, { key, gate: r.gate, reason: r.reasonCode, count: 1, last: r.at });
  }
  return [...groups.values()].sort((a, b) => a.last - b.last);
}

/** The notices in words, for the cell's accessible name. */
function noticesWords(wait: CapacityWaitState | null, refusals: readonly GateRefusal[]): string {
  const out: string[] = [];
  if (wait) out.push(`waits for a place to run since ${clockS(wait.since)}${wait.limit !== null ? `, at most ${wait.limit} at once` : ""}`);
  for (const g of refusalGroups(refusals)) out.push(`refused: ${refusedGateWords(g.gate)}${g.reason && g.reason !== g.gate ? `, because ${reasonWords(g.reason)}` : ""}${g.count > 1 ? `, ${g.count} times` : ""}, last at ${clockS(g.last)}`);
  return out.join("; ");
}

/**
 * The bay's notices, lettered on the clear floor band between the task board and the tool ticker, one
 * short line each with the grammar's mark: overrides (the bypass hook), a recorded wait for an
 * execution place (the waiting mark) and gate refusals no gate state stands for (the refused mark),
 * grouped. The cell's name carries them in full. A dense plant (more than six bays) at mid zoom
 * letters the first line only, for the element budget.
 */
function Notices({ x, y, wait, refusals, overrides, lines: max }: { x: number; y: number; wait: CapacityWaitState | null; refusals: readonly GateRefusal[]; overrides: CellState["gateLog"]; lines: number }) {
  const groups = refusalGroups(refusals);
  const lines: { key: string; kind: "wait" | "refused" | "override"; text: string }[] = [];
  // Plain words, said once each: a check refused three times reads "Refused 3 times: starting the build".
  const distinct = (names: readonly string[]) => [...new Set(names)];
  if (overrides.length) lines.push({ key: "over", kind: "override", text: `Allowed past: ${distinct(overrides.map((o) => gateWords(o.gate).toLowerCase())).join(", ")}` });
  if (wait) lines.push({ key: "wait", kind: "wait", text: `Waits for a place to run${wait.limit !== null ? `, at most ${wait.limit} at once` : ""}` });
  if (groups.length) {
    const byGate = new Map<string, number>();
    for (const g of groups) byGate.set(refusedGateWords(g.gate), (byGate.get(refusedGateWords(g.gate)) ?? 0) + g.count);
    const parts = [...byGate.entries()].map(([words, n]) => `${words}${n > 1 ? ` (${n} times)` : ""}`);
    lines.push({ key: "ref", kind: "refused", text: `Refused: ${parts.join(", ")}` });
  }
  if (!lines.length) return null;
  // A dense plant at mid zoom letters only the first line (the element budget); near zoom letters all.
  const shown = lines.slice(0, max);
  return (
    <g aria-hidden="true">
      {shown.map((l, i) => {
        const at = { x: x + 24, y: y + 103 + i * 6.5, z: FLOOR_Z };
        const m = project({ x: x + 18, y: at.y - 1.6, z: FLOOR_Z });
        const text = l.text.length > 58 ? `${l.text.slice(0, 57)}…` : l.text;
        return (
          <g key={l.key}>
            {l.kind === "override" ? (
              <g transform={planeTransform(FLOOR_Z)}>
                <path d={`M${x + 15} ${at.y - 1}c1.5 -3.4 5 -3.4 6.5 0l-1.6 -0.6m1.6 0.6l0.3 -1.7`} style={{ fill: "none", stroke: fc("wait"), strokeWidth: planeStroke, strokeLinecap: "round" }} />
              </g>
            ) : (
              <g transform={`translate(${round(m.x)} ${round(m.y)})`}>
                <StateMark state={l.kind === "wait" ? "waiting" : "failed"} r={2.3} />
              </g>
            )}
            <FloorLettering at={at} text={text} size={5.2} font="mono" tone={l.kind === "refused" ? "fail" : "wait"} weight={600} decorative />
          </g>
        );
      })}
    </g>
  );
}

/** A recorded moment with its date (live and replay times are Unix ms), in the person's locale and time zone. */
function clock(t: number): string {
  return wallMoment(t).inline;
}

/** An agent's state in words, for its accessible name. */
export function agentWord(placed: PlacedAgent): string {
  // Drawn as last seen because its ticket's records are quiet (sim/now.ts quietAt), the connection live: said as such, never as a lost connection.
  if (placed.state === "stale" && quietAt(placed.agent.ticketId) !== null) return "open at the last record";
  switch (placed.state) {
    case "active":
      return "working";
    case "succeeded":
      return "done";
    case "failed":
      return "error";
    case "waiting":
      return "queued";
    case "interrupted":
      return "interrupted";
    case "stale":
      return "as last seen; the connection is not live";
    case "unknown":
      return "ended, how is not recorded";
    default:
      return placed.agent.status;
  }
}

interface HitItem {
  entity: EntityRef;
  label: string;
  box: PlanBox;
}

/**
 * The bay's hit targets, drawn after its picture as transparent proxies, in the spec's reading
 * order (f.11): the cell, its machines in belt order, the agents, the artifacts, then the task
 * board, the results rack, the verdict gate and a findings card in flight. Drawing them last also
 * puts them on top for pointing, so the picture itself can stay in painter's order.
 */
function bayHits(bay: BaySlot, cell: CellState, agents: PlacedAgent[], gate: GateState | null, lod: Lod, st: Record<"intent" | "build" | "verify", MachineState>, activity?: string, notices = ""): HitItem[] {
  const { x, y } = bay.origin;
  const T = cell.ticketId;
  const items: HitItem[] = [{ entity: ref.cell(T), label: `Ticket ${T}: ${(activity ?? "").toLowerCase()}, ${roundWords(cell).toLowerCase()}${notices ? `; ${notices}` : ""}`, box: { x, y, w: CELL_W, d: CELL_D, z: FLOOR_Z, h: 0 } }];
  const machine = (pad: "intent" | "build" | "verify", station: "plan" | "build" | "verify", name: string, h: number) => {
    const s = st[pad];
    // A station not reached yet says only that: what another station recorded is that station's label, not this one's.
    const notReached = s.word && /^not reached yet\b/.test(s.word);
    const state = notReached ? "not reached yet" : `${markLook(s.state).label.toLowerCase()}${s.word ? ` (${humanizeCodes(s.word)})` : ""}`;
    items.push({ entity: ref.station(station, T), label: `${name} station, ${T}: ${state}${s.round ? `, round ${s.round}` : ""}`, box: boxAt(bay.pads[pad], 40, 40, h) });
  };
  machine("intent", "plan", "Plan", 12);
  machine("build", "build", "Build", 22);
  machine("verify", "verify", "Verify", 18);
  for (const a of [...agents].sort((m, n) => m.at.x - n.at.x)) {
    items.push({ entity: ref.agent(a.agent.id), label: agentLabel(a), box: boxAt(a.at, 18, 18, modelTiers[uiTier(a.agent.model)].height + 8) });
  }
  if (lod !== "far") {
    for (const { artifact: a, at } of shelfSlots(bay, cell)) {
      const by = a.meta.authority === "reconstructed" ? "found by the observer (reconstructed)" : `written ${a.writer.agentId ? "by an agent" : "by MACH"}`;
      items.push({ entity: ref.artifact(a.id), label: `${fileName(a).name}, ${by}`, box: { x: at.x - 7, y: at.y - 1.5, w: 14, d: 3, z: FLOOR_Z, h: 18 } });
    }
    if (cell.tasks.length) {
      const green = cell.tasks.filter((k) => k.status === "green" || k.status === "done").length;
      const red = cell.tasks.filter((k) => k.status === "red").length;
      const over = overridesOf(cell);
      items.push({ entity: `gate:${T}/red-before-green`, label: `${gateWords("red-before-green")}, ${T}: ${cell.tasks.length} tasks, ${red} seen failing first, ${green} passing${over.length ? `; allowed past: ${over.map((o) => `${gateWords(o.gate).toLowerCase()}${o.reasonCode ? `, because ${reasonWords(o.reasonCode)}` : ""}`).join("; ")}` : ""}`, box: { x: x + 60, y: y + 80, w: 38, d: Math.ceil(cell.tasks.length / 5) * 6.4 + 2, z: FLOOR_Z, h: 1 } });
    }
  }
  // The verdict gate and its results rack are one entity: the gate carries the checks in its name.
  // This run's verification only: one from before a person carried the work on is not this gate's (it reads "not reached yet", with no count).
  const lastVer = cell.verifications[cell.verifications.length - 1];
  const ver = lastVer && roundShown(cell, lastVer.round) !== null ? lastVer : undefined;
  // A count only where checks are recorded; a verification begun with no verdict says so, never "not reached yet, 0 of 0".
  const checks = ver && ver.checks.length ? `, ${ver.checks.filter((c) => c.result === "pass").length} of ${ver.checks.length} ${ver.checks.length === 1 ? "check" : "checks"} passed` : "";
  const verdict = !gate && ver?.status === "running" ? "no verdict yet" : gateWord(gate);
  items.push({ entity: `gate:${gate ? gate.id : `${T}/verification#1`}`, label: `Verification verdict gate, ${T}: ${verdict}${gate?.round ? `, round ${roundAt(cell, gate.round, gate.openedAt)}` : ""}${checks}`, box: boxAt(bay.gate, 8, 46, 36) });
  return items;
}

function BayHits({ items }: { items: HitItem[] }) {
  return (
    <>
      {items.map((it) => {
        const f = prismFaces(it.box);
        const pts = (it.box.h ?? 0) > 0 ? [f.top[0]!, f.top[1]!, f.shade[3]!, f.shade[2]!, f.lit[3]!, f.top[3]!] : f.top;
        return (
          <Hit key={it.entity} entity={it.entity} label={it.label} points={toPoints(pts)} />
        );
      })}
    </>
  );
}

/**
 * The artifact has its own hit target on its cell's shelf right now: the bay is drawn whole, at mid
 * or near zoom, and the artifact is among the files standing on the shelf. A station showing the
 * same artifact then draws it as an alias (Hit `alias`), so it is one keyboard stop with one name.
 */
export function onShelf(L: PlantLayout, visibleBays: ReadonlySet<string>, lod: Lod, cell: CellState, artifactId: string): boolean {
  const bay = L.bayByTicket.get(cell.ticketId);
  if (!bay || lod === "far" || !visibleBays.has(cell.ticketId)) return false;
  return shelfSlots(bay, cell).some((s) => s.artifact.id === artifactId);
}

/** The artifacts standing on the shelf and where: the most recent ones, oldest first. */
function shelfSlots(bay: BaySlot, cell: CellState): { artifact: CellState["artifacts"][number]; at: Vec3 }[] {
  const all = cell.artifacts;
  const slots = 7;
  const shown = all.length > slots ? all.slice(all.length - (slots - 1)) : all;
  const offset = all.length > shown.length ? 1 : 0;
  return shown.map((artifact, i) => ({ artifact, at: { x: bay.origin.x + 34 + (i + offset) * 19, y: bay.origin.y + 18, z: FLOOR_Z } }));
}

/** The line console at the entrance, and the wall panel showing the belt workflow's phases. */
function Console({ bay, cell, exec, t, reduced, lod, queued, stale }: { bay: BaySlot; cell: CellState; exec: ExecutionState | undefined; t: number; reduced: boolean; lod: Lod; queued: number; stale: boolean }) {
  const { x, y } = bay.origin;
  // On a stale connection the workflow is not said to be running: its panel shows the phase as last seen.
  const running = Boolean(exec && exec.workflowRunning) && !stale;
  const phaseIdx = cell.workflowPhase ? BELT_PHASES.indexOf(cell.workflowPhase) : -1;
  const lit = exec?.startedAt != null ? q(anim("pathDraw", t - exec.startedAt, reduced)) : 0;
  const c = bay.console;
  return (
    <g>
      <Prism box={{ x: c.x - 7, y: c.y - 6, w: 14, d: 12, z: FLOOR_Z, h: 9 }} top={running ? "live-soft" : "plate-top"} edge={running ? "live" : "plate-edge"} hatch="shade">
        <path d={`M${c.x - 4} ${c.y - 2}h8M${c.x - 4} ${c.y + 1}h5`} aria-hidden="true" style={{ stroke: running ? fc("live") : fc("ink-soft"), strokeWidth: planeStroke }} />
      </Prism>
      {/* The wall panel: seven phase lamps of mach:belt on the back wall's inner face. */}
      <g transform={uprightTransform({ x: x + 162, y: y + 4, z: FLOOR_Z }, 14)} aria-hidden="true">
        <rect x={0} y={2} width={50} height={9} rx={1} style={{ fill: fc("plate-top"), stroke: running ? fc("live") : fc("plate-edge"), strokeWidth: 0.8 }} />
        {BELT_PHASES.map((ph, i) => {
          const done = phaseIdx > i || (!running && exec?.workflowFinishedAt != null && phaseIdx >= i);
          const now = running && phaseIdx === i;
          const fill = now ? fc("live") : done ? fc("pass") : "transparent";
          return <rect key={ph} x={3 + i * 6.6} y={4.5} width={4} height={4} style={{ fill, stroke: now ? fc("live") : done ? fc("pass") : fc("ink-soft"), strokeWidth: 0.6, opacity: running || done ? Math.max(0.25, lit) : 0.6 }} />;
        })}
      </g>
      {lod === "near" ? (
        <FloorLettering at={{ x: x + 162, y: y + 14, z: FLOOR_Z }} text={running ? `Workflow · ${cell.workflowPhase ?? "Preflight"}` : stale && exec?.workflowRunning ? `Workflow · ${cell.workflowPhase ?? "Preflight"} · ${quietAt(cell.ticketId) !== null ? "at the last record" : "as last seen"}` : cell.stage === "blocked" ? "waits for a person" : exec ? "Workflow · idle" : "no run yet"} size={6.5} font="mono" tone={running ? "live" : "subtle"} weight={500} decorative />
      ) : null}
      {queued > 0 ? (
        // Workflow agents queued and not started (agent.queued): a count at the console, no figures.
        <FloorLettering at={{ x: c.x - 8, y: c.y + 30, z: FLOOR_Z }} text={`${queued} queued`} size={6.5} font="mono" tone="wait" weight={600} decorative />
      ) : null}
    </g>
  );
}

/** The back shelf: artifacts in the order written; older ones collapse into a counted stack. */
function Shelf({ bay, cell, t, reduced, lod, highlight }: { bay: BaySlot; cell: CellState; t: number; reduced: boolean; lod: Lod; highlight: ReadonlySet<string> }) {
  const { x, y } = bay.origin;
  const all = cell.artifacts;
  if (lod === "far") {
    return all.length ? (
      <FloorLettering at={{ x: x + 30, y: y + 22, z: FLOOR_Z }} text={`${all.length} files`} size={12} font="mono" tone="muted" weight={500} decorative />
    ) : null;
  }
  const slots = shelfSlots(bay, cell);
  const hidden = all.length - slots.length;
  const stackAt = { x: x + 34, y: y + 18, z: FLOOR_Z };
  return (
    <g>
      {hidden > 0 ? (
        <g aria-hidden="true">
          {/* Earlier files: one sheet with a drafted edge behind it, and the count. */}
          <path d={`M${round(project({ ...stackAt, x: stackAt.x - 9 }).x)} ${round(project({ ...stackAt, x: stackAt.x - 9, z: FLOOR_Z + 16 }).y)}h-2v${round(18 * 0.82)}`} style={{ fill: "none", stroke: fc("ink-soft"), strokeWidth: 0.8 }} />
          <ArtifactCard kind={uiArtifact(all[hidden - 1]?.kind ?? "plan")} at={stackAt} lod="mid" showLabel={false} />
          <FloorLettering at={{ x: stackAt.x - 8, y: stackAt.y + 9, z: FLOOR_Z }} text={`+${hidden}`} size={7.5} font="mono" tone="muted" weight={600} decorative />
        </g>
      ) : null}
      {slots.map(({ artifact: a, at }) => {
        const p = q(anim("artifactMaterialise", t - a.writtenAt, reduced));
        const aref = ref.artifact(a.id);
        const failed = a.kind === "verification-findings" || (a.kind === "review-findings" && cell.reviews.some((r) => r.outcome === "REJECTED" && r.round === a.round));
        // An artifact known from the observer's reconstruction (it found the file) stands open: dashed, unfilled.
        return <Card key={a.id} reduced={reduced} kind={uiArtifact(a.kind)} state={failed ? "failed" : "succeeded"} open={a.meta.authority === "reconstructed"} progress={p} file={fileName(a).name} at={at} lod={lod} showLabel={false} dimmed={highlight.size > 0 && !highlight.has(aref) && !highlight.has(ref.cell(cell.ticketId))} />;
      })}
    </g>
  );
}

/**
 * The build's gate evaluations let through on a recorded override (red-before-green, frozen-tests...),
 * one per gate (the latest), from the cell's own gate log: an override is never a pass.
 */
export function overridesOf(cell: CellState): CellState["gateLog"] {
  const latest = new Map<string, CellState["gateLog"][number]>();
  for (const g of cell.gateLog) if (g.verdict === "overridden" && inThisRun(cell, g.at)) latest.set(g.gate, g);
  return [...latest.values()];
}

/** Red before green: one chip per build task, a test task fills red when seen failing, an implementation green when the suite passes. */
function TaskBoard({ bay, cell, lod }: { bay: BaySlot; cell: CellState; lod: Lod }) {
  if (lod === "far" || cell.tasks.length === 0) return null;
  const { x, y } = bay.origin;
  const tasks: TaskCell[] = cell.tasks.map((k) => (k.status === "active" ? "active" : k.status === "red" ? "red" : "green"));
  // Upright on two legs on the clear floor between the plan bench and the build machine. An override
  // of its gate is lettered with the bay's notices (Notices), with the override's own mark.
  return <TaskBoardMark tasks={tasks} at={{ x: x + 58, y: y + 84, z: FLOOR_Z }} columns={6} lod={lod} />;
}

/** Verification results accumulating: one mark per check of the current round. */
function ResultsRack({ bay, cell, lod, t, reduced }: { bay: BaySlot; cell: CellState; lod: Lod; t: number; reduced: boolean }) {
  const ver = cell.verifications[cell.verifications.length - 1];
  if (!ver || lod === "far") return null;
  const { x, y } = bay.origin;
  return (
    <g aria-hidden="true">
      <g>
        {ver.checks.map((c, i) => {
          const p = project({ x: x + 172 + (i % 5) * 8.4, y: y + 22 + Math.floor(i / 5) * 8.4, z: FLOOR_Z });
          const settle = c.at !== null ? anim("testResult", t - c.at, reduced) : 1;
          const state: FactoryState = c.result === "pass" ? "succeeded" : c.result === "fail" ? "failed" : "idle";
          return (
            <g key={c.targetId} transform={`translate(${round(p.x)} ${round(p.y - 2 * settle)})`} style={{ opacity: c.result === "pending" ? 0.7 : Math.min(1, 0.3 + settle) }}>
              <StateMark state={state} r={2.9} />
            </g>
          );
        })}
      </g>
    </g>
  );
}

/**
 * Tool calls accumulate along the ticker; past 24, the oldest merge into a counted density bar. Only
 * calls observed one by one (the simulation, a main loop) are ticks. A Dynamic Workflow agent's calls
 * are not observable (contract 8.1): its count and the last tool's name are lettered under the ticker,
 * and nothing on the ticker moves for them.
 */
function Ticker({ bay, cell, t, reduced, lod, mode }: { bay: BaySlot; cell: CellState; t: number; reduced: boolean; lod: Lod; mode: ViewMode }) {
  const { x, y } = bay.origin;
  const calls = callsOf(cell);
  const counted = countedToolsOf(cell);
  if (calls.length === 0 && counted.agents === 0) return null;
  if (calls.length === 0) return <CountedTicker bay={bay} cell={cell} lod={lod} mode={mode} />;
  const tickerY = y + CELL_D - 30;
  const x0 = x + 16;
  const x1 = x + CELL_W - 24;
  const span = x1 - x0;
  const MAX = 24;
  const merged = calls.length > MAX ? calls.length - 12 : 0;
  const shown = merged > 0 ? calls.slice(merged) : calls;
  const slotX = (i: number) => x0 + ((i + (merged > 0 ? 12 : 0)) / (MAX - 1)) * span;
  const bar = merged > 0 || lod === "far";
  const barEnd = lod === "far" ? x1 : x0 + (11 / (MAX - 1)) * span;
  const running = calls.filter((c) => c.status === "running").length;
  return (
    <g role="img" aria-label={`${calls.length} tool calls in ${cell.ticketId}, ${running} running`}>
      {counted.agents > 0 ? <CountedTicker bay={bay} cell={cell} lod={lod} mode={mode} below /> : null}
      {bar ? (
        <g transform={planeTransform(FLOOR_Z)} aria-hidden="true">
          <line x1={x0} y1={tickerY} x2={barEnd} y2={tickerY} style={{ stroke: fc("ink"), strokeWidth: 1.5 * planeStroke }} />
          <path d={Array.from({ length: Math.floor((barEnd - x0) / 2) + 1 }, (_, i) => `M${x0 + i * 2} ${tickerY - 1.6}v1.6`).join("")} style={{ stroke: fc("ink-soft"), strokeWidth: 0.5 * planeStroke }} />
          <text x={x0} y={tickerY + 7} style={{ fill: "var(--mach-ink-muted)", fontSize: lod === "far" ? 10 : 6.5, fontFamily: "var(--mach-font-mono)" }} className="notranslate">
            {lod === "far" ? `${calls.length} calls` : `${merged} calls`}
          </text>
        </g>
      ) : null}
      {lod !== "far"
        ? shown.map((c, i) => {
            const newest = i === shown.length - 1;
            const p = newest ? q(anim("toolTick", t - c.startedAt, reduced)) : 1;
            const state: FactoryState = c.status === "running" ? "active" : c.status === "error" ? "failed" : "succeeded";
            return <ToolTick key={c.id} family={toolFamily(c)} state={state} progress={p} detail={toolTargetWords(c.target, c.toolName || c.tool)} at={{ x: slotX(i), y: tickerY, z: FLOOR_Z }} />;
          })
        : null}
    </g>
  );
}

/** The feature branch: a line on the floor with one node per commit, the newest rising in. */
function Branch({ bay, cell, t, reduced, lod }: { bay: BaySlot; cell: CellState; t: number; reduced: boolean; lod: Lod }) {
  if (lod === "far") return null;
  const commits = cell.artifacts.filter((a) => a.kind === "commit");
  const { x, y } = bay.origin;
  const by = y + CELL_D - 18;
  const x0 = x + 100;
  const x1 = x + CELL_W - 14;
  const step = Math.min(9, (x1 - x0 - 6) / Math.max(1, commits.length));
  return (
    <g transform={planeTransform(FLOOR_Z)} aria-hidden="true">
      <line x1={x0} y1={by} x2={x1} y2={by} style={{ stroke: cell.merged ? fc("pass") : fc("ink-soft"), strokeWidth: planeStroke }} />
      {cell.merged ? <path d={`M${x1 - 3} ${by - 2.5}L${x1} ${by}L${x1 - 3} ${by + 2.5}`} style={{ fill: "none", stroke: fc("pass"), strokeWidth: planeStroke }} /> : null}
      {/* Settled commits as one path of rings; only the newest, while it rises in, is its own element. */}
      <path
        d={commits
          .map((c, i) => ({ c, cx: x0 + 4 + i * step }))
          .filter(({ c }) => anim("artifactMaterialise", t - c.writtenAt, reduced) >= 1)
          .map(({ cx }) => `M${round(cx - 1.9)} ${by}a1.9 1.9 0 1 0 3.8 0a1.9 1.9 0 1 0 -3.8 0`)
          .join("")}
        style={{ fill: fc("plate-top"), stroke: fc("ink"), strokeWidth: 0.9 * planeStroke }}
      />
      {commits.map((c, i) => {
        const p = q(anim("artifactMaterialise", t - c.writtenAt, reduced));
        // Reduced motion: the ring appears at its size and fades in; it does not grow.
        return p < 1 ? <circle key={c.id} cx={x0 + 4 + i * step} cy={by} r={reduced ? 1.9 : 1.9 * Math.max(0.2, p)} style={{ fill: fc("plate-top"), stroke: fc("ink"), strokeWidth: 0.9 * planeStroke, opacity: reduced ? p : 1 }} /> : null;
      })}
      {/* The branch's name is not lettered here: it printed over the slice's lettering beside the ticket. The ticket's pane names it. */}
    </g>
  );
}

/** A cell's count-only agents on the ticker: a count and the last tool's name, lettered; never ticks. */
function CountedTicker({ bay, cell, lod, mode, below }: { bay: BaySlot; cell: CellState; lod: Lod; mode: ViewMode; below?: boolean }) {
  const { x, y } = bay.origin;
  const c = countedToolsOf(cell);
  const tickerY = y + CELL_D - 30;
  const calls = c.calls === null ? "no count yet" : `${c.calls} tool call${c.calls === 1 ? "" : "s"}`;
  // What the agents were last doing, in words ("editing a file"); a tool MACH does not name is left out.
  const doing = lastToolWords(c.lastTool)?.toLowerCase() ?? null;
  const last = doing ? ` · last ${doing}` : "";
  const live = c.running > 0 && !mode.stale;
  const text = lod === "far" ? (c.calls === null ? "count not reported" : `${c.calls} calls`) : `${calls} counted${last}${mode.stale && c.running > 0 ? (quietAt(cell.ticketId) !== null ? " · at the last record" : " · as last seen") : ""}`;
  return (
    <g role="img" aria-label={`${cell.ticketId}: ${calls} counted for ${c.agents} workflow agent${c.agents === 1 ? "" : "s"}${doing ? `, last ${doing}` : ""}${c.running ? `, ${c.running} running` : ""}. Individual calls are not observable.`}>
      {/* Below the ticks, and clear of the ticket's own lettering at the front edge (never printed over it). */}
      <FloorLettering at={{ x: x + 16, y: tickerY + (below ? 6 : 2), z: FLOOR_Z }} text={text} size={lod === "far" ? 10 : 6} font="mono" tone={live ? "live" : "muted"} weight={500} decorative />
    </g>
  );
}

/** The agent's accessible name: role, model (when recorded), ticket, state, and what is known of its tools. */
export function agentLabel(a: PlacedAgent): string {
  // The simulation keeps its M6.0 names.
  if (a.agent.meta.authority === "simulated") return `${agentName(a)}${a.agent.role === "reviewer" && !ownSeat(a.agent.seat) ? " reviewer" : ""}, ${modelTiers[uiTier(a.agent.model)].label}, ${a.agent.ticketId}: ${agentWord(a)}`;
  // A model no record gives is left out of the name, not said to be unknown.
  const tier = a.tierKnown ? `, ${modelTiers[uiTier(a.agent.model)].label}` : "";
  const tools = a.agent.observation === "count-only" ? `, ${a.agent.toolCallCount === null ? "tool calls not reported yet" : `${a.agent.toolCallCount} tool calls`}${lastToolWords(a.agent.lastTool) ? `, last ${lastToolWords(a.agent.lastTool)!.toLowerCase()}` : ""}` : "";
  // Its ticket's records quiet: how long it was open is measured to the last record, never to the clock.
  const quiet = a.state === "stale" ? quietAt(a.agent.ticketId) : null;
  const elapsed =
    quiet !== null
      ? a.elapsedKnown
        ? `, ${a.elapsedInferred ? "about " : ""}${duration(Math.max(0, quiet - a.agent.startedAt))} to the last record`
        : ""
      : a.state === "active" || a.state === "stale"
        ? a.elapsedKnown
          ? `, for ${a.elapsedInferred ? "about " : ""}${duration(a.elapsed)}`
          : ""
        : "";
  return `${agentName(a)}${a.agent.role === "reviewer" && !ownSeat(a.agent.seat) ? " reviewer" : ""}${tier}, ${a.agent.ticketId}: ${agentWord(a)}${elapsed}${tools}${a.open ? " (reconstructed)" : ""}`;
}

/** A seat a project added (not one of MACH's own): named by its own name, "Reviewer, team-panel seat". */
function ownSeat(seat: string | null): seat is string {
  return Boolean(seat) && seat !== "general" && !seatLook(seat ?? "").known;
}

export function agentName(placed: PlacedAgent): string {
  const a = placed.agent;
  const role = a.role === "reviewer" && a.seat && a.seat !== "general" ? (ownSeat(a.seat) ? reviewerWords(a.seat) : seatLook(a.seat).label) : a.role === "clerk" ? "Clerk" : a.role === "intent" ? "Plan worker" : a.role === "merge" ? "Merge worker" : a.role === "cleanup" ? "Clean-up worker" : agentRoles[uiRole(a)].label;
  return role;
}

export function AgentFigure({ placed, lod, dimmed, proxied }: { placed: PlacedAgent; lod: Lod; dimmed: boolean; proxied?: boolean }) {
  const a = placed.agent;
  const seat = a.seat && a.seat !== "general" ? a.seat : undefined;
  // Reduced motion (spec e: agentArrive / agentLeave "fade"): the figure stands at full height and
  // only its opacity follows arrival and departure; the post never grows or sinks.
  const marker = <AgentMarker agentRole={uiRole(a)} tier={uiTier(a.model)} tierKnown={placed.tierKnown} open={placed.open} seat={seat} state={placed.state} elapsed={placed.state === "active" && placed.elapsedKnown ? placed.elapsed : undefined} arrive={placed.reduced ? 1 : placed.arrive} leave={placed.reduced ? 0 : placed.leave} at={placed.at} lod={lod} dimmed={dimmed} showLabel={false} ariaLabel={agentLabel(placed)} />;
  const figure = placed.reduced ? <g style={{ opacity: q(Math.max(0, Math.min(1, placed.arrive * (1 - placed.leave)))) }}>{marker}</g> : marker;
  if (proxied) return figure;
  return (
    <Hit entity={ref.agent(a.id)} label={agentLabel(placed)}>
      {figure}
    </Hit>
  );
}

/** The verdict gate outside the door: closes when verification starts, opens on PASS, refuses on a failure. */
function VerificationGate({ bay, gate: g, t, reduced, lod, dimmed }: { bay: BaySlot; gate: GateState | null; t: number; reduced: boolean; lod: Lod; dimmed: boolean }) {
  const v = gateView(g, t, reduced);
  return (
      <GateGlyph kind="verification" position={v.position} from={v.from} progress={v.progress} overridden={v.overridden} at={bay.gate} axis="y" lod={lod} dimmed={dimmed} showLabel={false} planned={!g} />
  );
}

/** The return to build after a failed verification: the dashed arc over the line, pips at its crest. */
function VerifyLoop({ bay, cell, t, reduced, lod, dimmed }: { bay: BaySlot; cell: CellState; t: number; reduced: boolean; lod: Lod; dimmed: boolean }) {
  // Not drawn while another ticket is picked: its "Round 2" would print over that ticket's callout.
  if (dimmed) return null;
  const failed = [...cell.verifications].reverse().find((v) => v.status === "FAIL_WITH_EVIDENCE" && v.decidedAt !== null);
  if (!failed || failed.decidedAt === null) return null;
  // A later verification has run since: that return to build is over. A failure from before a person
  // carried the work on is not this run's: the carry-on took the work back to build.
  if (cell.verifications.at(-1) !== failed || roundShown(cell, failed.round) === null) return null;
  // No return to build when no round follows: the failed round was the last, or a person must decide.
  const next = nextRoundAfter(cell, failed.round);
  if (next === null) return null;
  const p = q(anim("verifyReturn", t - failed.decidedAt, reduced));
  const from = { ...bay.pads.verify, y: bay.pads.verify.y - 6, z: FLOOR_Z + 18 };
  const to = { ...bay.pads.build, y: bay.pads.build.y - 6, z: FLOOR_Z + 22 };
  const cardP = segment(p, 0.6, 1);
  const findings = cell.artifacts.find((a) => a.kind === "verification-findings" && a.round === failed.round);
  const ride = pointAlong(liftedArc(from, to, 34, 28), cardP).point;
  return (
    <g>
      {/* One reading on every screen: the round in force and its limit, as the Facts and the Line say it. */}

      <RetryLoop from={from} to={to} round={roundNow(cell)} progress={p} lod={lod} dimmed={dimmed} />
      {p > 0.2 && p < 1 ? (
        findings ? (
          <g aria-hidden="true">
            <ArtifactCard kind="findings" state="failed" progress={segment(p, 0, 0.4)} at={cardP > 0 ? ride : { ...from, z: FLOOR_Z + 18 }} lod={lod} showLabel={false} />
          </g>
        ) : null
      ) : null}
    </g>
  );
}
