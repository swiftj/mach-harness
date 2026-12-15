/**
 * The regions' working parts outside the cells: intake (dock, manifest, hopper, supervisor console,
 * scheduler, holding pads, audit), the review chamber (seats, fan-out, findings, votes, consensus
 * gate), the approval gatehouse, integration (revalidation gate, merge machine, merge commits on
 * the main line) and the archive corner (cleanup, observe, the archive stack). Each reads the scene
 * and the moment shown; nothing here keeps state.
 */
import {
  AgentMarker,
  Branches,
  FindingsFlag,
  PlanDimension,
  GateGlyph,
  StationMachine,
  Prism,
  StateMark,
  StationSymbol,
  depthOf,
  fc,
  planeStroke,
  planeTransform,
  prismFaces,
  project,
  round,
  toPoints,
  type FactoryState,
  type GateLamp,
  type Lod,
  type Vec3,
} from "@mach/ui";
import { chamberGate } from "./consensus";
import { DRAWN_SEATS, extraSeatsOf, seatAt, seatLetter, seatWords } from "./seats";
import { FloorLettering } from "@mach/ui";
import { usePeopleVersion } from "../live/people";
import { schedulerLook } from "../shell/vocab";
import { fileName } from "../text/files";
import { PANELS, STATION_NAMES, outcomeWords, approverName, personWords, finishedAt, finishedCells, finishedOutcomeWords, capacityWaitOf, capacityWaits, epicsInArrivalOrder, eventsInWindow, sliceHoldOf, type CapacityWaitState, type SliceHold, ref, type Risk, type CellState, type EntityRef, type GateState, type LogEntry, type Scene, type SceneLog, type SliceState } from "../sim";
import { useScene, useSceneStore } from "../scene";
import { Hit, isDimmed, useAtlas, useHighlight, useNowKeyed } from "./context";
import { AFTERGLOW, LAND_MS, RATE, agentsElapsedKey, animating, anim, chamberOccupant, gateView, gateWord, latestGate, panelsSitting, placeAgents, q, ticketOfRef, type PlacedAgent } from "./derive";
import { PLATE_Z, SHELF_SLOTS, shelfAt, type BaySlot, type PlantLayout } from "./layout";
import { AgentFigure, AgentPost, agentLabel, onShelf } from "./Bay";
import { Card } from "./reduced";

/** The moment shown, keyed to a part's own animations (see useNowKeyed), with the scene and flags. */
function useFrame(key: (log: SceneLog, t: number) => string | number) {
  const t = useNowKeyed((s) => key(s.log, s.now));
  const reduced = useSceneStore((s) => s.reducedMotion);
  const scene = useScene();
  const log = useSceneStore((s) => s.log);
  return { t, reduced, scene, log };
}

const has = (...kinds: string[]) => (e: LogEntry) => kinds.includes(e.event.type);
const recentOf = (log: SceneLog, t: number, kinds: readonly string[], ms: number) => eventsInWindow(log, t, ms, kinds).length > 0;

// ---------------------------------------------------------------- intake

/** Whether each actor's last act is within the afterglow: part of the intake's render key. */
type Actors = Partial<Record<"scheduler" | "supervisor", { lastActedAt: number | null }>>;
function actorsOf(scene: Scene): Actors | undefined {
  return (scene as Scene & { actors?: Actors }).actors;
}
function actorKey(log: SceneLog, t: number): string {
  const a = actorsOf(log.sceneAt(t));
  if (!a) return "";
  return Object.values(a)
    .map((x) => (x && x.lastActedAt !== null && t - x.lastActedAt < AFTERGLOW ? 1 : 0))
    .join("");
}

const INTAKE_KINDS: readonly string[] = ["slice.materialized", "intake.validated"];
const DECISION_KINDS: readonly string[] = ["scheduling.decided", "dependency.blocked", "dependency.resolved", "work.scheduled"];
const GATE_KINDS: readonly string[] = ["gate.checked", "gate.evaluated"];

/** The most sheets the dock's manifest stacks (the simulation's epic has five slices). */
const MAX_SHEETS = 5;

export function IntakeWorks() {
  const { lod, layout: L, mode } = useAtlas();
  const { t, reduced, scene, log } = useFrame((f, now) =>
    animating(f, now, has("intake.validated", "slice.materialized", "gate.checked", "gate.evaluated", "work.scheduled"))
      ? now
      : `${recentOf(f, now, INTAKE_KINDS, 14_000)}${recentOf(f, now, DECISION_KINDS, AFTERGLOW)}${recentOf(f, now, GATE_KINDS, AFTERGLOW)}|${actorKey(f, now)}`,
  );
  const highlight = useHighlight();
  const I = L.intake;
  const recent = (kinds: readonly string[], ms = AFTERGLOW) => eventsInWindow(log, t, ms, kinds);
  const intakeBusy = recent(INTAKE_KINDS, 14_000).length > 0;
  // The manifest on the dock: the slices of the latest epic received (or, with no epic recorded, every
  // slice received), one sheet each, in the order they arrived.
  const epics = epicsInArrivalOrder(scene);
  const epic = epics.at(-1) ?? null;
  const manifest = Object.values(scene.slices)
    .filter((s) => (epic ? s.epicId === epic : true))
    .sort((a, b) => a.since - b.since || (a.id < b.id ? -1 : 1));
  const hopperState: FactoryState = intakeBusy ? "active" : manifest.length ? "succeeded" : "idle";
  const decided = recent(DECISION_KINDS);
  // The two actors of the record that are not agents: lit while their last act is recent.
  const actorBusy = (a: { lastActedAt: number | null } | undefined) => Boolean(a && a.lastActedAt !== null && t - a.lastActedAt < AFTERGLOW);
  const actors = actorsOf(scene);
  const schedulerBusy = actors ? actorBusy(actors.scheduler) : decided.length > 0;
  const supervisorBusy = actors ? actorBusy(actors.supervisor) : decided.length > 0;
  const lastDecision = scene.supervisor.lastDecision;
  // A Factory runs here (MACH's factory status), and the frame is not held: the console's lamp is lit.
  const factoryRuns = useSceneStore((s) => s.factoryStatus?.running?.running === true) && !(mode.live && mode.stale);
  // Recorded waits for an execution place whose ticket has no bay on the floor (no slice or cell known).
  const placed = new Set(L.bays.map((b) => b.ticketId));
  const unplacedWaits = capacityWaits(scene).filter((w) => !placed.has(w.ticketId) && !(w.sliceId && L.bayBySlice.has(w.sliceId)));
  const auditGate = latestGate(scene, "audit");
  const auditView = gateView(auditGate, t, reduced);
  const auditBusy = auditGate?.decidedAt != null && t - auditGate.decidedAt < AFTERGLOW;
  return (
    <g>
      {/* The manifest: one sheet per slice received, stacked on the dock. Decorative: each slice is selectable in its bay. */}
      {manifest.length ? (
        <g aria-hidden="true">
          <g style={{ opacity: isDimmed(highlight, ...manifest.map((s) => ref.slice(s.id))) ? 0.28 : 1 }}>
            {/* At far zoom the stack is one sheet (spec b.7: artifacts as a count only; the lettering says how many).
                Elsewhere one sheet per slice, at most MAX_SHEETS (the element budget of a dense plant; the
                simulation's epic never has more): the lettering then says how many slices. */}
            {manifest.slice(0, lod === "far" ? 1 : MAX_SHEETS).map((s, i) => (
              <Card key={s.id} reduced={reduced} kind="spec" progress={q(anim("artifactMaterialise", t - s.since, reduced))} at={{ x: I.manifest.x - i * 2.4, y: I.manifest.y - i * 2, z: PLATE_Z - 2 }} lod={lod} showLabel={false} />
            ))}
          </g>
          {lod !== "far" ? (
            <FloorLettering at={{ x: L.dock.x + 6, y: L.dock.y + L.dock.d - 16, z: PLATE_Z - 2 }} text={`${epic ?? "no epic recorded"} · ${manifest.length} slice${manifest.length === 1 ? "" : "s"}`} size={9} font="mono" tone="ink" weight={600} decorative />
          ) : null}
        </g>
      ) : null}
      {/* Supervisor console at the back of intake, its conduit running to the floor. It lights while
          the supervisor's last act is recent (actor:supervisor in the record). */}
      <Hit entity={"actor:supervisor" as EntityRef} label={`Line supervisor: ${supervisorBusy ? "acting" : "idle"}${factoryRuns ? ", a Factory is running here" : ""}${lastDecision ? `, last decision dispatched ${lastDecision.dispatched.length}, started ${lastDecision.started.length}, held ${lastDecision.held.length}` : ""}${unplacedWaits.length ? `; waiting for a place to run, with no bay yet: ${unplacedWaits.map((w) => `${w.ticketId}${w.limit !== null ? ` (at most ${w.limit} at once)` : ""}`).join(", ")}` : ""}`}>
        <Prism box={{ x: I.supervisor.x - 16, y: I.supervisor.y - 12, w: 32, d: 24, z: PLATE_Z, h: 12 }} top={supervisorBusy ? "live-soft" : "machine-top"} edge={supervisorBusy ? "live" : "plate-edge"} hatch="shade">
          <circle cx={I.supervisor.x} cy={I.supervisor.y} r={6} style={{ fill: "none", stroke: fc("ink"), strokeWidth: planeStroke }} />
          <circle cx={I.supervisor.x} cy={I.supervisor.y} r={3.4} style={{ fill: "none", stroke: fc("ink"), strokeWidth: planeStroke }} />
          {/* Its lamp: lit while MACH's factory status says a Factory runs here, dark otherwise. */}
          {factoryRuns ? <circle aria-hidden="true" data-supervisor-lamp="lit" cx={I.supervisor.x} cy={I.supervisor.y} r={3.4} style={{ fill: fc("live") }} /> : null}
        </Prism>
      </Hit>
      {lod !== "far" && lastDecision ? (
        <FloorLettering at={{ x: I.supervisor.x - 18, y: I.supervisor.y + 22, z: PLATE_Z }} text={`dispatched ${lastDecision.dispatched.length} · started ${lastDecision.started.length} · held ${lastDecision.held.length}`} size={7.5} font="mono" tone={supervisorBusy ? "live" : "subtle"} weight={500} decorative />
      ) : null}
      {unplacedWaits.length ? (
        <g aria-hidden="true">
          <g transform={`translate(${round(project({ x: I.supervisor.x - 22, y: I.supervisor.y + 32, z: PLATE_Z }).x)} ${round(project({ x: I.supervisor.x - 22, y: I.supervisor.y + 32, z: PLATE_Z }).y)})`}>
            <StateMark state="waiting" r={3.2} />
          </g>
          <FloorLettering at={{ x: I.supervisor.x - 18, y: I.supervisor.y + 32, z: PLATE_Z }} text={`${unplacedWaits.length} WAIT FOR AN EXECUTION PLACE · ${unplacedWaits.slice(0, 2).map((w) => w.ticketId).join(", ")}${unplacedWaits.length > 2 ? " …" : ""}`} size={6.5} font="mono" tone="wait" weight={600} decorative />
        </g>
      ) : null}
      {/* Inbound: the hopper where each ready slice is verified and filed as its ticket. */}
      <Hit entity={ref.station("intake")} label={`Intake: ${hopperState}`}>
        <StationMachine nameplate showLabel={false} kind="intake" state={hopperState} at={I.hopper} lod={lod} planned={!manifest.length} />
      </Hit>
      {/* The scheduler at its desk. Not an agent in the record: it lights only on scheduling events. */}
      {/* Furniture is detail: dropped at far zoom (spec b.7, the far element budget). */}
      {lod !== "far" ? (
        <Prism box={{ x: I.schedulerDesk.x - 14, y: I.schedulerDesk.y - 9, w: 28, d: 18, z: PLATE_Z, h: 8 }} hatch="shade">
          <rect x={I.schedulerDesk.x - 10} y={I.schedulerDesk.y - 5} width={20} height={10} style={{ fill: "none", stroke: fc("ink-soft"), strokeWidth: 0.8 * planeStroke }} />
          <path d={`M${I.schedulerDesk.x - 10} ${I.schedulerDesk.y}h20M${I.schedulerDesk.x} ${I.schedulerDesk.y - 5}v10`} style={{ stroke: fc("ink-soft"), strokeWidth: 0.6 * planeStroke }} />
        </Prism>
      ) : null}
      <Hit entity={"actor:scheduler" as EntityRef} label={`Scheduler: ${schedulerBusy ? "deciding" : "idle"}`}>
        <AgentMarker agentRole="scheduler" tier="haiku" state={schedulerBusy ? "active" : "idle"} at={I.scheduler} lod={lod} showLabel={false} />
      </Hit>
      {L.bays.map((b) => (
        <HoldingPad key={b.sliceId} bay={b} slice={scene.slices[b.sliceId]} cell={scene.cells[b.ticketId]} wait={scene.cells[b.ticketId] ? null : capacityWaitOf(scene, scene.slices[b.sliceId]?.ticketId ?? b.ticketId)} hold={sliceHoldOf(scene, scene.slices[b.sliceId])} t={t} reduced={reduced} lod={lod} dense={L.bays.length > 6} dimmed={isDimmed(highlight, ref.slice(b.sliceId), ref.cell(b.ticketId))} />
      ))}
      {/* Audit: the readiness gauge and the gate across intake's exit. */}
      <Hit entity={ref.station("audit")} label={`Audit: ${auditGate ? `${gateWord(auditGate)}, ${auditGate.detail}` : "not run yet"}`}>
        <StationMachine nameplate showLabel={false} kind="audit" state={auditBusy ? "active" : gateMark(auditGate)} at={I.audit} lod={lod} planned={!auditGate} />
      </Hit>
      <Hit entity={auditGate ? `gate:${auditGate.id}` : "gate:audit"} label={`Audit gate: ${gateWord(auditGate)}${auditGate ? `, ${auditGate.ticketId}` : ""}`}>
        <GateGlyph kind="audit" position={auditView.position} from={auditView.from} progress={auditView.progress} overridden={auditView.overridden} at={I.auditGate} axis="y" lod={lod} showLabel={false} floorLabel="Audit gate" planned={!auditGate} />
      </Hit>
    </g>
  );
}

/**
 * A machine's state from its gate's own record (D3): passed only on a recorded pass; an override is
 * drawn passed by the machine but the gate beside it carries the override's mark and name.
 */
function gateMark(gate: GateState | null): FactoryState {
  if (!gate) return "idle";
  switch (gate.state) {
    case "open":
      return "active";
    case "waiting":
      return "human";
    case "failed":
      return "failed";
    case "passed":
    case "skipped":
    case "overridden":
      return "succeeded";
  }
}

function HoldingPad({ bay, slice, cell, wait, hold, t, reduced, lod, dense, dimmed }: { bay: BaySlot; slice: SliceState | undefined; cell: CellState | undefined; wait: CapacityWaitState | null; hold: SliceHold | null; t: number; reduced: boolean; lod: Lod; dense: boolean; dimmed: boolean }) {
  const p = bay.pad;
  const state = slice?.scheduler;
  // A recorded wait for an execution place (capacity.wait_changed) before the cell opens: the waiting mark, its own words.
  // A supervisor's hold (M6.6 D2) is also a recorded wait, but of no recorded kind: the waiting mark, "HELD"; its words are in the inspector.
  const held = !wait && Boolean(hold);
  const waiting = state === "waiting-on-dependency" || Boolean(wait) || held;
  const gone = !wait && (state === "dispatched" || state === "integrated");
  const mark: FactoryState = !slice ? "idle" : waiting ? "waiting" : gone ? "succeeded" : "idle";
  const word = !slice ? "" : wait ? `WAITS · EXECUTION PLACE${wait.limit !== null ? ` · MAX ${wait.limit}` : ""}` : held ? "HELD · SUPERVISOR" : waiting ? `WAITS · ${slice.dependsOn.map((d) => d.replace("SLICE-", "")).join(", ")}` : gone ? `→ ${cell?.ticketId ?? slice.ticketId}` : "ELIGIBLE";
  const mat = slice ? slice.history[0] : undefined;
  const cardP = mat ? q(anim("artifactMaterialise", t - mat.at - 900 * RATE, reduced)) : 0;
  const label = slice ? `Slice ${slice.id}: ${state ? schedulerLook(state).label.toLowerCase() : "state not recorded"}${wait ? `, waits for a place to run${wait.limit !== null ? ` (at most ${wait.limit} at once)` : ""}` : ""}${held ? ", held by the line supervisor; its recorded reason is shown in the inspector" : ""}${slice.reasons.length ? `. ${slice.reasons.length} reason${slice.reasons.length === 1 ? "" : "s"} recorded, shown in the inspector` : ""}` : `Holding pad ${bay.index + 1}: empty`;
  const pin = project({ x: p.x + 16, y: p.y - 16, z: PLATE_Z + 2 });
  // A pad whose slice has left for the floor is only its outline at far zoom, and at mid zoom on a
  // dense plant (more than six bays; the element budgets): its slice is drawn in its bay.
  const flat = gone && (lod === "far" || (lod === "mid" && dense));
  // The pad's lettering is drawn outside its hit target, so the target's name is the whole sentence.
  return (
    <g style={{ opacity: dimmed ? 0.28 : 1 }}>
      {/* A ticket with no slice holds its pad by its own id (`cell:<ticket>`): the pad selects the ticket, never a slice of that name. */}
      <Hit entity={bay.sliceId.startsWith("cell:") ? (bay.sliceId as EntityRef) : ref.slice(bay.sliceId)} label={slice || !bay.sliceId.startsWith("cell:") ? label : `Holding pad ${bay.index + 1}: ${bay.sliceId.slice(5)}`}>
        {/* A pad whose slice has left for the floor, at far zoom or on a dense plant at mid: its outline only. */}
        {flat ? (
          <polygon points={toPoints(prismFaces({ x: p.x - 20, y: p.y - 20, w: 40, d: 40, z: PLATE_Z + 2, h: 0 }).top)} style={{ fill: fc("floor"), stroke: fc("plate-edge"), strokeWidth: 0.8 }} />
        ) : (
          <Prism box={{ x: p.x - 20, y: p.y - 20, w: 40, d: 40, z: PLATE_Z, h: 2 }} top={waiting ? "wait-soft" : gone ? "floor" : "plate-top"} edge={waiting ? "wait" : "plate-edge"} dash={waiting ? "5 2.5" : undefined} hatch="none" shadow={false} />
        )}
      </Hit>
      <FloorLettering at={{ x: p.x - 17, y: p.y - 11, z: PLATE_Z + 2 }} text={slice ? bay.sliceId : `Pad ${bay.index + 1}`} size={lod === "far" ? 9 : 7} font="mono" tone="muted" weight={600} decorative />
      {lod !== "far" ? (
        <FloorLettering at={{ x: p.x - 17, y: p.y + 16, z: PLATE_Z + 2 }} text={word} size={6.2} font="mono" tone={waiting ? "wait" : "subtle"} weight={600} decorative />
      ) : null}
      <g aria-hidden="true" style={{ pointerEvents: "none" }}>
        {slice && !gone && lod !== "far" ? <Card reduced={reduced} kind="spec" progress={cardP} file={`The spec of ${slice.ticketId}`} at={{ x: p.x - 2, y: p.y + 2, z: PLATE_Z + 2 }} lod={lod} showLabel={false} /> : null}
        {slice && !(gone && lod === "far") ? (
          <g transform={`translate(${round(pin.x)} ${round(pin.y)})`}>
            <StateMark state={mark} r={lod === "far" ? 6 : 4.4} />
          </g>
        ) : null}
      </g>
    </g>
  );
}

// ---------------------------------------------------------------- review chamber

const SEATS = DRAWN_SEATS;

/** A panel's seats in words: "three seats", "five seats, one of them advisory". */
function seatCountWords(seats: readonly { readonly advisory?: boolean }[]): string {
  const words = ["no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"];
  const say = (n: number) => words[n] ?? String(n);
  const advisory = seats.filter((x) => x.advisory).length;
  return `${say(seats.length)} ${seats.length === 1 ? "seat" : "seats"}${advisory ? `, ${say(advisory)} of them advisory` : ""}`;
}

export function ChamberWorks() {
  const { lod, layout: L, visibleBays } = useAtlas();
  const { t, reduced, scene } = useFrame((f, now) => {
    if (animating(f, now, (e) => e.event.type.startsWith("review.") || e.event.type === "artifact.written" || e.event.type === "artifact.recorded" || e.event.type === "station.entered")) return now;
    return panelsSitting(f.sceneAt(now), now).map((p) => `${p.cell.ticketId}/${p.roundIndex}`).join(",") || "empty";
  });
  const highlight = useHighlight();
  // Several panels can sit at once (live, replay): the chamber shows the selected cell's panel when it
  // sits, else the latest to start. Each sitting panel has a plaque; selecting one steps to it.
  const selection = useSceneStore((s) => s.selection);
  const prefer = ticketOfRef(scene, selection);
  const sitting = panelsSitting(scene, t);
  const R = L.review;
  const occ = chamberOccupant(scene, t, prefer);
  const round_ = occ ? occ.cell.reviews[occ.roundIndex] : undefined;
  const gate = occ ? scene.gates[`${occ.cell.ticketId}/review#${round_?.round ?? 1}`] : null;
  // What the chamber's gate names and selects: one gate, in the inspector's words (D10).
  const named = chamberGate(scene, occ, prefer, sitting.length);
  const v = gateView(gate, t, reduced);
  const lamps: GateLamp[] = SEATS.map((s) => {
    const seat = round_?.seats.find((x) => x.seat === s);
    if (!round_ || !seat) return "off";
    if (seat.vote === "APPROVE") return "pass";
    if (seat.vote === "REJECT") return "fail";
    return "pending";
  });
  // A project's own seats (seats.ts): in the row along the chamber's front, after MACH's three.
  const extras = round_ ? extraSeatsOf(round_.seats) : [];
  const extraChairs = extras.map((s) => ({ seat: s, at: seatAt(L, s, extras)!, advisory: round_?.seats.some((x) => x.seat === s && x.advisory) === true }));
  const allSeats: string[] = [...SEATS, ...extras];
  const targets = allSeats.map((s) => seatAt(L, s, extras)!);
  const fan = round_ ? allSeats.map((_, i) => q(anim("fanOut", t - round_.startedAt - i * 90 * RATE, reduced))) : allSeats.map(() => 0);
  const voteState = (s: string): FactoryState => {
    const seat = round_?.seats.find((x) => x.seat === s);
    if (!round_) return "idle";
    return seat?.vote === "APPROVE" ? "succeeded" : seat?.vote === "REJECT" ? "failed" : "active";
  };
  // The votes that join at the consensus gate: MACH's three and a project's counting seats. An advisory
  // seat's vote is shown on its own chair and never joins the gate (it never changes the outcome).
  const joining = [...SEATS, ...extraChairs.filter((c) => !c.advisory).map((c) => c.seat)];
  const joinTargets = joining.map((s) => seatAt(L, s, extras)!);
  const joinP = round_ ? joining.map((s) => {
    const seat = round_.seats.find((x) => x.seat === s);
    return seat?.votedAt != null ? q(anim("voteConverge", t - seat.votedAt, reduced)) : 0;
  }) : joining.map(() => 0);
  const joinStates: FactoryState[] = joining.map(voteState);
  const fanStates: FactoryState[] = allSeats.map((s) => (round_?.decidedAt != null ? voteState(s) : "active"));
  const dim = occ ? isDimmed(highlight, ref.cell(occ.cell.ticketId)) : false;
  const packet = occ ? occ.cell.artifacts.find((a) => a.kind === "review-packet" && a.round === round_?.round) : undefined;
  const gateRef: EntityRef = named.ref;
  const anyReview = Object.values(scene.cells).some((c) => c.reviews.length > 0);
  const consensusText = round_?.outcome ? `Consensus · ${round_.outcome === "AWAITING_HUMAN" ? "needs a person" : outcomeWords(round_.outcome)}` : "Consensus";
  return (
    <g style={{ opacity: dim ? 0.28 : 1 }}>
      {/* Seats inlaid in the chamber floor, each lettered. */}
      <g transform={planeTransform(PLATE_Z)} aria-hidden="true">
        {SEATS.map((s) => (
          <g key={s}>
            <circle cx={R.seats[s].x} cy={R.seats[s].y} r={13} style={{ fill: fc("floor"), stroke: fc("plate-edge"), strokeWidth: planeStroke }} />
            {lod !== "far" ? <circle cx={R.seats[s].x} cy={R.seats[s].y} r={9.5} style={{ fill: "none", stroke: fc("grid-major"), strokeWidth: 0.7 * planeStroke, strokeDasharray: "2 2" }} /> : null}
          </g>
        ))}
        {/* A project's own seats: the same chair; an advisory seat's ring is dashed (its vote never counts). */}
        {extraChairs.map((c) => (
          <circle key={`extra-${c.seat}`} cx={c.at.x} cy={c.at.y} r={13} style={{ fill: fc("floor"), stroke: fc("plate-edge"), strokeWidth: planeStroke, strokeDasharray: c.advisory ? "3 2" : undefined }} />
        ))}
        {/* The panel's dashed triangle between the seats: the review symbol, inlaid. */}
        <path d={`M${R.seats.architecture.x} ${R.seats.architecture.y}L${R.seats.security.x} ${R.seats.security.y}L${R.seats.product.x} ${R.seats.product.y}Z`} style={{ fill: "none", stroke: fc("grid-major"), strokeWidth: planeStroke, strokeDasharray: "3 3" }} />
      </g>
      {lod !== "far"
        ? SEATS.map((s) => (
            <FloorLettering key={s} at={{ x: R.seats[s].x - 30, y: R.seats[s].y + 4, z: PLATE_Z }} text={seatLetter(s)} size={8} font="mono" tone="subtle" weight={600} decorative />
          ))
        : null}
      {/* A project's own seat, lettered with its own first letter and named in full (its hit target). */}
      {lod !== "far"
        ? extraChairs.map((c) => (
            <FloorLettering key={`extra-letter-${c.seat}`} at={{ x: c.at.x - 22, y: c.at.y + 4, z: PLATE_Z }} text={seatLetter(c.seat)} size={8} font="mono" tone="subtle" weight={600} decorative />
          ))
        : null}
      {lod === "near"
        ? extraChairs.map((c) => (
            <FloorLettering key={`extra-name-${c.seat}`} at={{ x: c.at.x - 13, y: c.at.y + 20, z: PLATE_Z }} text={c.advisory ? `${c.seat}, advisory` : c.seat} size={5.6} font="mono" tone="muted" weight={500} decorative />
          ))
        : null}
      {occ && round_
        ? extraChairs.map((c) => {
            const seat = round_.seats.find((x) => x.seat === c.seat);
            const vote = seat?.vote === "APPROVE" ? "approved" : seat?.vote === "REJECT" ? "rejected" : round_.decidedAt !== null ? "no vote recorded" : "voting";
            return (
              <Hit key={`extra-hit-${c.seat}`} entity={ref.seat(occ.cell.ticketId, round_.round, c.seat)} label={`${seatWords(c.seat, c.advisory).replace(/^t/, "T")}, round ${round_.round}: ${vote}`}>
                <circle cx={round(project(c.at).x)} cy={round(project(c.at).y)} r={10} style={{ fill: "transparent" }} />
              </Hit>
            );
          })
        : null}
      {/* A reading desk beside each seat, facing the consensus gate (furniture: not at far zoom). */}
      {(lod === "far" ? [] : SEATS).map((s) => (
        <Prism key={`desk-${s}`} box={{ x: R.seats[s].x + 16, y: R.seats[s].y - 11, w: 9, d: 22, z: PLATE_Z, h: 7 }} hatch="shade" top={round_ ? "plate-top" : "plate-lit"}>
          <path d={`M${R.seats[s].x + 18} ${R.seats[s].y - 7}h5M${R.seats[s].x + 18} ${R.seats[s].y - 3}h5M${R.seats[s].x + 18} ${R.seats[s].y + 1}h3`} style={{ stroke: fc("ink-soft"), strokeWidth: 0.6 * planeStroke }} />
        </Prism>
      ))}
      {/* The rule board: the panel thresholds by risk tier, as mach review sets them. */}
      <RuleBoard L={L} lod={lod} risk={round_?.risk ?? null} />
      {/* The packet table at the entry: the review packet stands on it while the panel sits. */}
      <Prism box={{ x: R.packetTable.x - 12, y: R.packetTable.y - 8, w: 24, d: 16, z: PLATE_Z, h: 6 }} hatch="shade" />
      {packet && lod !== "far" ? (
        <Hit entity={ref.artifact(packet.id)} label={fileName(packet).name} alias={onShelf(L, visibleBays, lod, occ!.cell, packet.id)}>
          <Card reduced={reduced} kind="review-packet" progress={q(anim("artifactMaterialise", t - packet.writtenAt, reduced))} at={{ ...R.packetTable, z: PLATE_Z + 6 }} lod={lod} showLabel={false} />
        </Hit>
      ) : null}
      {/* Reduced motion: fanOut "fades" (spec e): the branches are drawn whole and only their opacity ramps. */}
      {round_ ? (
        <g style={{ opacity: reduced ? q(Math.min(...fan)) : 1 }}>
          <Branches origin={R.entry} targets={targets} mode="fan-out" progress={reduced ? fan.map((p) => (p > 0 ? 1 : 0)) : fan} states={fanStates} label={`Review panel, ${occ?.cell.ticketId} round ${round_.round}: ${seatCountWords(round_.seats)}`} />
        </g>
      ) : null}
      {round_ ? <Branches origin={R.gate} targets={joinTargets} mode="join" progress={joinP} states={joinStates} label={`Votes, ${occ?.cell.ticketId} round ${round_.round}`} /> : null}
      {round_ ? <Findings occ={occ!.cell} roundIndex={occ!.roundIndex} L={L} t={t} reduced={reduced} lod={lod} /> : null}
      {/* The chamber's plaque: two short lines at the back-left corner, clear of the rule board at x + 132
          (one long line ran into it and overprinted "High · 3 of 3 + a person", findings D7). */}
      {round_ && lod !== "far" ? (
        <>
          <FloorLettering at={{ x: L.regions.review.x + 16, y: L.regions.review.y + 20, z: PLATE_Z }} text={`${occ!.cell.ticketId} · R${round_.round}`} size={8.5} font="mono" tone={round_.delta ? "live" : "muted"} weight={600} decorative />
          <FloorLettering at={{ x: L.regions.review.x + 16, y: L.regions.review.y + 31, z: PLATE_Z }} text={`${round_.approvalsNeeded} OF ${round_.seats.filter((x) => !x.advisory).length} NEEDED`} size={7.5} font="mono" tone={round_.delta ? "live" : "muted"} weight={600} decorative />
        </>
      ) : null}
      {sitting.length > 1 && lod !== "far" ? (
        lod === "near" || L.bays.length <= 6 ? (
          <PanelPlaques L={L} sitting={sitting} shown={occ} />
        ) : (
          // A dense plant at mid zoom: one line (the element budget); zoom in for a plaque per panel.
          <FloorLettering at={{ x: L.regions.review.x + 16, y: L.regions.review.y + 52, z: PLATE_Z }} text={`${sitting.length} PANELS SITTING · SHOWN ${occ ? `${occ.cell.ticketId} R${round_?.round ?? "?"}` : ""} · SELECT A CELL TO SHOW ITS PANEL`} size={6.5} font="mono" tone="muted" weight={600} decorative />
        )
      ) : null}
      {round_?.delta && lod !== "far" ? (
        <FloorLettering at={{ x: L.regions.review.x + 16, y: L.regions.review.y + 41, z: PLATE_Z }} text={`DELTA ${round_.delta.sinceCommit.slice(0, 7)} · ${round_.delta.filesChanged.length} FILES`} size={7} font="mono" tone="live" weight={500} decorative />
      ) : null}
      <Hit entity={gateRef} label={named.label}>
        {/* The drawing's own name (its arm's position) is not the gate's state: the hit target's name is (D10). */}
        <g aria-hidden="true">
          <GateGlyph kind="consensus" position={v.position} from={v.from} progress={v.progress} overridden={v.overridden} lamps={lamps} at={R.gate} axis="y" lod={lod} showLabel={false} floorLabel={consensusText} planned={!anyReview} />
        </g>
      </Hit>
    </g>
  );
}

/**
 * One plaque per sitting panel along the chamber's back edge, each naming its ticket and round; the
 * one the seats show is drawn solid, the others open. Selecting a plaque (its cell) steps the chamber
 * to that panel.
 */
function PanelPlaques({ L, sitting, shown }: { L: PlantLayout; sitting: readonly { cell: CellState; roundIndex: number }[]; shown: { cell: CellState } | null }) {
  const R = L.regions.review;
  return (
    <g>
      <FloorLettering at={{ x: R.x + 16, y: R.y + 52, z: PLATE_Z }} text={`${sitting.length} PANELS SITTING · SELECT ONE TO SHOW IT`} size={6.5} font="mono" tone="muted" weight={600} decorative />
      {(shown && !sitting.slice(-3).some((p) => p.cell.ticketId === shown.cell.ticketId) ? [sitting.find((p) => p.cell.ticketId === shown.cell.ticketId)!, ...sitting.slice(-2)] : sitting.slice(-3)).map((p, i) => {
        const r = p.cell.reviews[p.roundIndex];
        const on = shown?.cell.ticketId === p.cell.ticketId;
        const at: Vec3 = { x: R.x + 18 + i * 46, y: R.y + 60, z: PLATE_Z };
        return (
          <Hit key={p.cell.ticketId} entity={ref.cell(p.cell.ticketId)} label={`Review panel for ${p.cell.ticketId}, round ${r?.round ?? "?"}${r?.outcome ? `, ${outcomeWords(r.outcome)}` : ", sitting"}${on ? ", shown on the seats" : ", select to show it on the seats"}`}>
            {/* A flat plaque (one polygon: the element budget); the shown panel's is solid in the live ink, the others dashed. */}
            <polygon points={toPoints(prismFaces({ x: at.x, y: at.y, w: 42, d: 11, z: PLATE_Z, h: 0 }).top)} style={{ fill: on ? fc("live-soft") : fc("floor"), stroke: on ? fc("live") : fc("plate-edge"), strokeWidth: 0.8, strokeDasharray: on ? undefined : "3 2" }} />
            <FloorLettering at={{ x: at.x + 3, y: at.y + 8, z: PLATE_Z + 2 }} text={`${p.cell.ticketId.replace(/^LOCAL-/, "")} · R${r?.round ?? "?"}`} size={6.2} font="mono" tone={on ? "live" : "muted"} weight={600} decorative />
          </Hit>
        );
      })}
      {sitting.length > 3 ? <FloorLettering at={{ x: R.x + 18 + 3 * 46, y: R.y + 68, z: PLATE_Z }} text={`+${sitting.length - 3} earlier`} size={6.5} font="mono" tone="muted" weight={600} decorative /> : null}
    </g>
  );
}

/** Findings as flags planted beside the seat that raised them; an outvoted blocker keeps its flag, struck through. */
function Findings({ occ, roundIndex, L, t, reduced, lod }: { occ: CellState; roundIndex: number; L: PlantLayout; t: number; reduced: boolean; lod: Lod }) {
  const r = occ.reviews[roundIndex];
  if (!r) return null;
  const counts = new Map<string, number>();
  const extras = extraSeatsOf(r.seats);
  return (
    <g>
      {r.findings.map((f) => {
        const seat = seatAt(L, f.seat, extras);
        if (!seat) return null;
        // At far zoom only blocking findings are planted; notes are detail (the far element budget).
        if (lod === "far" && (f.severity !== "blocker" || f.advisory)) return null;
        const k = counts.get(f.seat) ?? 0;
        counts.set(f.seat, k + 1);
        const at: Vec3 = { x: seat.x - 20 - k * 8, y: seat.y - 14, z: PLATE_Z };
        const blocker = f.severity === "blocker";
        const appear = anim("artifactMaterialise", t - f.at, reduced);
        const foot = project(at);
        return (
          <Hit key={f.id} entity={ref.finding(f.id)} label={`${f.advisory ? "Advisory " : ""}${blocker ? (f.advisory ? "blocking finding" : "Blocking finding") : f.advisory ? "note" : "Note"}${f.rule ? ` citing ${f.rule}` : ""}, from ${seatWords(f.seat, f.advisory)}${f.outvoted ? ". Outvoted, reported" : ""}${f.advisory ? ". It never stops the ticket" : ""}`}>
            <g style={{ opacity: Math.min(1, appear * 1.6) }}>
              {/* An advisory seat's finding is planted as a note: it never stops the ticket (its name says advisory). */}
              <FindingsFlag at={at} severity={f.advisory ? "note" : f.severity} rule={f.rule ?? undefined} lod={lod} />
              {/* An outvoted blocker keeps its flag, struck through: reported, not hidden. */}
              {f.outvoted ? <line aria-hidden="true" x1={round(foot.x - 2)} y1={round(foot.y - 12)} x2={round(foot.x + 14)} y2={round(foot.y - 26)} style={{ stroke: fc("fail"), strokeWidth: 1.4, strokeLinecap: "round" }} /> : null}
            </g>
          </Hit>
        );
      })}
    </g>
  );
}

// ---------------------------------------------------------------- human approval gatehouse

export function GatehouseWorks() {
  const { lod, layout: L } = useAtlas();
  // The register names each approver once their name arrives (src/live/people.ts).
  usePeopleVersion();
  const { t, reduced, scene } = useFrame((f, now) => (animating(f, now, has("human.approval_recorded", "review.decided", "station.entered", "station.exited", "human.required")) ? now : "settled"));
  const highlight = useHighlight();
  const gate = latestGate(scene, "human-approval");
  const v = gateView(gate, t, reduced);
  const H = L.human;
  const waiting = gate?.state === "waiting";
  const approvals = Object.values(scene.cells).flatMap((c) => c.reviews.filter((r) => r.humanApproval).map((r) => ({ ticket: c.ticketId, by: personWords(approverName(c.ticketId, r.round, "approved", r.humanApproval!.by)), at: r.humanApproval!.at }))).sort((a, b) => a.at - b.at);
  // Send-backs are a person's answer too, never counted as approvals (M9).
  const sentBack = Object.values(scene.cells).reduce((n, c) => n + c.reviews.filter((r) => r.humanSentBack).length, 0);
  const dim = gate ? isDimmed(highlight, ref.cell(gate.ticketId)) : false;
  return (
    <g style={{ opacity: dim ? 0.28 : 1 }}>
      {/* The booth where a person signs; its top carries the person symbol. */}
      <Prism box={{ x: H.booth.x - 16, y: H.booth.y - 14, w: 32, d: 26, z: PLATE_Z, h: 22 }} top={waiting ? "human-soft" : "plate-top"} edge={waiting ? "human" : "plate-edge"} hatch="shade">
        <g transform={`translate(${H.booth.x} ${H.booth.y - 1}) rotate(-45) translate(${-H.booth.x} ${-H.booth.y + 1})`}>
          <StationSymbol kind="human-approval" x={H.booth.x} y={H.booth.y - 1} size={16} color={waiting ? fc("human") : fc("ink-soft")} strokeWidth={1.3 * planeStroke} />
        </g>
      </Prism>
      {lod !== "far" ? (
        <FloorLettering at={{ x: L.regions.human.x + 12, y: L.regions.human.y + 18, z: PLATE_Z }} text={waiting ? `HITL APPROVAL · ${gate?.ticketId ?? ""}` : "HIGH RISK STOPS HERE"} size={7.5} font="mono" tone={waiting ? "human" : "subtle"} weight={600} decorative />
      ) : null}
      {/* The register: who approved what, as mach review approve-human records it. */}
      {lod !== "far" ? (
        <>
          <Prism box={{ x: L.regions.human.x + 16, y: L.regions.human.y + 26, w: 46, d: 16, z: PLATE_Z, h: 4 }} top="machine-top" hatch="shade" rim={false} />
          <FloorLettering at={{ x: L.regions.human.x + 19, y: L.regions.human.y + 33, z: PLATE_Z + 4 }} text={`Register · ${approvals.length} approval${approvals.length === 1 ? "" : "s"}${sentBack ? ` · ${sentBack} sent back` : ""}`} size={5.6} font="sans" tone="muted" weight={600} decorative />
          {approvals.slice(-1).map((a) => (
            <FloorLettering key={a.ticket} at={{ x: L.regions.human.x + 19, y: L.regions.human.y + 39, z: PLATE_Z + 4 }} text={`${a.ticket} · ${a.by}`} size={5.2} font="sans" tone="human" weight={600} decorative />
          ))}
        </>
      ) : null}
      <Hit entity={gate ? `gate:${gate.id}` : "gate:human-approval"} label={`Approval Gate${gate ? `, ${gate.ticketId}` : ""}: ${gateWord(gate)}`}>
        <GateGlyph kind="human" position={v.position} from={v.from} progress={v.progress} overridden={v.overridden} at={H.gate} axis="x" lod={lod} showLabel={false} floorLabel="Approval Gate" planned={!gate} />
      </Hit>
    </g>
  );
}

// ---------------------------------------------------------------- integration

export function IntegrationWorks() {
  const { lod, layout: L, visibleBays, mode } = useAtlas();
  const { t, reduced, scene } = useFrame((f, now) => (animating(f, now, has("merge.completed", "merge.revalidated", "station.entered", "station.exited", "gate.evaluated", "slice.integrated")) ? now : "settled"));
  const highlight = useHighlight();
  const I = L.integration;
  const gate = latestGate(scene, "merge-revalidation");
  const v = gateView(gate, t, reduced);
  const revalText = gate ? `Revalidation · ${gate.state === "skipped" ? "not needed" : gate.state}` : "Revalidation";
  const revalWord = gate ? (gate.state === "skipped" ? "skipped, main had not moved" : gateWord(gate)) : "idle";
  const merging = Object.values(scene.cells).filter((c) => c.station === "merge");
  const lastMerge = Object.values(scene.cells).reduce((m, c) => Math.max(m, c.merged?.at ?? -1), -1);
  const mergeAge = lastMerge >= 0 ? (t - lastMerge) / RATE : null;
  const mergeLanded = mergeAge !== null && mergeAge >= 0 && mergeAge < LAND_MS && !(mode.live && mode.stale) ? mergeAge : null;
  const state: FactoryState = merging.length ? "active" : lastMerge >= 0 && t - lastMerge < AFTERGLOW ? "succeeded" : lastMerge >= 0 ? "succeeded" : "idle";
  // Merged tickets still on the working floor (merged, waiting for cleanup) stand at their place's
  // berth; once cleanup closes them they leave for the Finished shelf with their bay.
  const merged = Object.values(scene.cells).filter((c) => c.merged && L.bayByTicket.has(c.ticketId)).sort((a, b) => (a.merged!.at - b.merged!.at));
  const slicesKnown = Object.keys(scene.slices).length > 0;
  const berth = (index: number): Vec3 => ({ x: I.merge.x - 130 - index * 120, y: I.trunkY, z: PLATE_Z });
  const places = Array.from({ length: L.places }, (_, i) => i);
  const atPlace = new Map(L.bays.map((b) => [b.index, b]));
  return (
    <g>
      {/* Berths on the main line, one per place on the working floor, drawn dashed until the
          ticket in that place lands its merge commit; lettered only once intake knows the slices. */}
      <g aria-hidden="true">
        <g transform={planeTransform(PLATE_Z)}>
          {/* A dense plant draws every open berth as one path (the element budget); otherwise one rect each. */}
          <DashedRects merge={L.places > 6} rects={places.filter((i) => !scene.cells[atPlace.get(i)?.ticketId ?? ""]?.merged).map((i) => ({ x: berth(i).x - 11, y: berth(i).y - 9, w: 22, h: 18, r: 1.5 }))} dash="3 2.5" />
        </g>
        {lod !== "far"
          ? places.map((i) => {
              const at = berth(i);
              const b = atPlace.get(i);
              const known = Boolean(b && scene.slices[b.sliceId]);
              if (b && scene.cells[b.ticketId]?.merged) return null;
              return <FloorLettering key={i} at={{ x: at.x - 10, y: at.y + 18, z: PLATE_Z }} text={b && known ? `${b.ticketId} · berth` : `Berth ${i + 1}`} size={7.5} font={b && known ? "mono" : "sans"} tone="subtle" weight={500} decorative />;
            })
          : null}
        {lod !== "far" && slicesKnown ? (
          // Behind the main line, clear of the berths' lettering in front of it.
          <PlanDimension from={{ ...berth(L.places - 1), x: berth(L.places - 1).x - 11, y: I.trunkY - 14 }} to={{ ...berth(0), x: berth(0).x + 11, y: I.trunkY - 14 }} offset={8} label={`${L.places} berth${L.places === 1 ? "" : "s"} · one per place on the floor`} />
        ) : null}
      </g>
      <Hit entity={gate ? `gate:${gate.id}` : "gate:merge-revalidation"} label={`${revalText}: merge revalidation gate${gate ? `, ${gate.ticketId}` : ""}: ${revalWord}`}>
        <GateGlyph kind="revalidation" position={v.position} from={v.from} progress={v.progress} overridden={v.overridden} at={I.gate} axis="x" lod={lod} dimmed={gate ? isDimmed(highlight, ref.cell(gate.ticketId)) : false} showLabel={false} floorLabel={revalText} planned={!gate} />
      </Hit>
      <Hit entity={ref.station("merge")} label={`Merge: ${merging.length ? `merging ${merging.map((c) => c.ticketId).join(", ")}` : state}`}>
        <StationMachine nameplate showLabel={false} kind="merge" state={state} at={I.merge} lod={lod} planned={state === "idle"} />
        {/* A merge has just landed: one ring at the merge station (none on a held frame). */}
        {mergeLanded !== null ? <circle key={`merge${lastMerge}`} aria-hidden="true" className="mach-land" cx={round(project(I.merge).x)} cy={round(project(I.merge).y)} r={lod === "far" ? 18 : 14} style={{ stroke: fc("pass"), strokeWidth: 1.8, ["--mach-age" as string]: `${-Math.round(mergeLanded)}ms` }} /> : null}
      </Hit>
      {/* The merge commits on the main line are artifacts: at far zoom only their count, in the yard's caption (spec b.7). */}
      {(lod === "far" ? [] : merged).map((c) => {
        const art = c.artifacts.find((a) => a.kind === "merge-commit");
        const at: Vec3 = berth(L.bayByTicket.get(c.ticketId)?.index ?? 0);
        const p = q(anim("artifactMaterialise", t - c.merged!.at - 1100 * RATE, reduced));
        const sl = scene.slices[c.sliceId];
        return (
          <g key={c.ticketId} style={{ opacity: isDimmed(highlight, ref.cell(c.ticketId)) ? 0.28 : 1 }}>
            {art ? (
              <Hit alias={onShelf(L, visibleBays, lod, c, art.id)} entity={ref.artifact(art.id)} label={`Merge commit for ${c.ticketId} on main: ${c.merged!.commit.slice(0, 7)}${c.merged!.revalidated ? ", revalidated" : ""}`}>
                <Card reduced={reduced} kind="merge-commit" progress={p} at={at} lod={lod} showLabel={false} />
              </Hit>
            ) : null}
            {lod !== "far" ? (
              // Two lines, so the lettering stays within its own berth (berths are 120 apart).
              <>
                <FloorLettering at={{ x: at.x - 10, y: at.y + 18, z: PLATE_Z }} text={`${c.ticketId} · ${c.merged!.commit.slice(0, 7)}`} size={7.5} font="mono" tone={sl?.scheduler === "integrated" ? "pass" : "muted"} weight={500} decorative />
                {sl?.scheduler === "integrated" ? <FloorLettering at={{ x: at.x - 10, y: at.y + 27, z: PLATE_Z }} text="integrated" size={7.5} font="mono" tone="pass" weight={500} decorative /> : null}
              </>
            ) : null}
          </g>
        );
      })}
    </g>
  );
}

// ---------------------------------------------------------------- archive and observe

export function ArchiveWorks() {
  const { lod, layout: L } = useAtlas();
  const { t, reduced, scene } = useFrame((f, now) => (animating(f, now, has("cleanup.completed", "run.recorded", "artifact.written", "artifact.recorded", "station.entered")) ? now : "settled"));
  const A = L.archive;
  // The Finished shelf: tickets cleanup has closed (merged or abandoned) leave the working floor and
  // are kept here, the latest first; the Floor's Finished list holds every one of them.
  const finished = finishedCells(scene, t);
  const cleaning = Object.values(scene.cells).some((c) => c.station === "cleanup");
  const shelf = (i: number): Vec3 => shelfAt(L, i);
  const shown = finished.slice(0, SHELF_SLOTS);
  const older = finished.length - shown.length;
  return (
    <g>
      <Hit entity={ref.station("cleanup")} label={`${STATION_NAMES.cleanup}: ${cleaning ? "closing a ticket" : `${finished.length} ticket${finished.length === 1 ? "" : "s"} finished`}`}>
        <StationMachine nameplate showLabel={false} kind="cleanup" state={cleaning ? "active" : finished.length ? "succeeded" : "idle"} at={A.cleanup} lod={lod} planned={!cleaning && finished.length === 0} />
      </Hit>
      <Hit entity={ref.station("observe")} label={`Observe: next pass after 5 finished tickets, ${Math.min(finished.length, 5)} of 5`}>
        <StationMachine nameplate showLabel={false} kind="observe" state="idle" at={A.observe} lod={lod} planned />
      </Hit>
      {lod !== "far" ? (
        <FloorLettering at={{ x: A.observe.x - 40, y: A.observe.y - 28, z: PLATE_Z }} text={`Observe pass after 5 finished · ${Math.min(finished.length, 5)} of 5`} size={7.5} font="sans" tone="subtle" weight={500} decorative />
      ) : null}
      {/* The shelf's free slots, dashed until a finished ticket fills them. */}
      <g aria-hidden="true" transform={planeTransform(PLATE_Z)}>
        <DashedRects merge={false} rects={Array.from({ length: SHELF_SLOTS - shown.length }, (_, k) => shelf(shown.length + k)).map((p) => ({ x: p.x - 8, y: p.y - 2, w: 16, h: 4, r: 0 }))} dash="2 2" />
      </g>
      {lod !== "far" ? (
        <FloorLettering
          at={{ x: shelf(0).x - 8, y: shelf(0).y - 10, z: PLATE_Z }}
          text={`Finished · ${finished.length}${older > 0 ? ` (${older} more in the list)` : ""}`}
          size={7.5}
          font="sans"
          tone="subtle"
          weight={500}
          decorative
        />
      ) : null}
      {/* Each finished ticket is drawn here, not on the floor: select it to read its history. At far
          zoom only the count, in the region's caption (spec b.7). */}
      {(lod === "far" ? [] : shown).map((c, i) => {
        const p = q(anim("artifactMaterialise", t - (finishedAt(c) ?? t), reduced));
        return (
          <Hit key={c.ticketId} entity={ref.cell(c.ticketId)} label={`${c.ticketId}: finished, ${finishedOutcomeWords(c)}. On the Finished shelf`}>
            <Card reduced={reduced} kind="archive" progress={p} at={shelf(i)} lod={lod} showLabel={false} />
          </Hit>
        );
      })}
    </g>
  );
}

// ---------------------------------------------------------------- agents away from their bay

/** Reviewers at their seats, merge and cleanup workers at their machines. */
export function AwayAgents() {
  const { lod, layout: L, mode } = useAtlas();
  const { t, reduced, scene } = useFrame((f, now) => {
    if (animating(f, now, has("agent.started", "agent.finished"))) return now;
    // Each working reviewer, merge or cleanup worker names its elapsed time to the second (its
    // accessible name), so re-render at each of those seconds (findings D8).
    return agentsElapsedKey(f.sceneAt(now), now, (a) => a.station === "review" || a.station === "merge" || a.station === "cleanup");
  });
  const highlight = useHighlight();
  const placed: PlacedAgent[] = [];
  // Live and replay: several panels can sit at once. The seats show the chamber's occupant's panel
  // (the latest round to start); the others are lettered in the chamber, not stacked on its seats.
  const selection = useSceneStore((s) => s.selection);
  const occ = mode.live ? chamberOccupant(scene, t, ticketOfRef(scene, selection)) : null;
  for (const cell of Object.values(scene.cells)) {
    for (const a of placeAgents(L, cell, t, reduced, mode)) {
      if (a.at.z !== PLATE_Z) continue;
      if (occ && a.agent.role === "reviewer" && a.agent.seat && a.agent.seat !== "general" && cell.ticketId !== occ.cell.ticketId) continue;
      placed.push(a);
    }
  }
  placed.sort((a, b) => depthOf(a.at) - depthOf(b.at));
  // A dense plant at far zoom: agents as posts and heads (spec b.6), each still selectable by name.
  const posts = lod === "far" && L.bays.length > 6;
  return (
    <g>
      {placed.map((a) =>
        posts ? (
          <Hit key={a.agent.id} entity={ref.agent(a.agent.id)} label={agentLabel(a)}>
            <AgentPost placed={a} />
          </Hit>
        ) : (
          <AgentFigure key={a.agent.id} placed={a} lod={lod} dimmed={isDimmed(highlight, ref.agent(a.agent.id), ref.cell(a.agent.ticketId))} />
        ),
      )}
    </g>
  );
}

export type { Scene };

/** The chamber's rule board: what each risk tier needs to pass, lettered from mach review's panels. */
function RuleBoard({ L, lod, risk }: { L: PlantLayout; lod: Lod; risk: Risk | null }) {
  const R = L.regions.review;
  const x = R.x + 132;
  const y = R.y + 14;
  const rows: Array<[Risk, string]> = (["High", "Medium", "Low"] as const).map((r) => {
    const p = PANELS[r];
    return [r, `${r} · ${p.approvals} of ${p.reviewers}${p.human_approval ? " + a person" : ""}`];
  });
  // At far zoom its lettering is not drawn, so neither is the board (the far element budget).
  if (lod === "far") return null;
  return (
    <g aria-hidden="true">
      <Prism box={{ x, y, w: 74, d: 30, z: PLATE_Z, h: 3 }} top="machine-top" hatch="shade" rim={false} />
      <FloorLettering at={{ x: x + 4, y: y + 8, z: PLATE_Z + 3 }} text="Panel rules" size={6} font="sans" tone="subtle" weight={600} decorative />
      {rows.map(([r, text], i) => (
        <FloorLettering key={r} at={{ x: x + 4, y: y + 15 + i * 6.5, z: PLATE_Z + 3 }} text={text} size={5.6} font="sans" tone={risk === r ? "live" : "muted"} weight={risk === r ? 700 : 500} decorative />
      ))}
    </g>
  );
}

/**
 * Dashed outlines of rectangles, one per bay slot. On a dense plant (`merge`, more than six bays) they
 * are one path (the element budget): each subpath is the path SVG defines for a <rect> (corners
 * rounded by r, from the same start point, clockwise), its dashes starting afresh. Otherwise, as the
 * simulation draws them, one <rect> each.
 */
function DashedRects({ rects, dash, merge }: { rects: ReadonlyArray<{ x: number; y: number; w: number; h: number; r: number }>; dash: string; merge: boolean }) {
  const style = { fill: "none", stroke: fc("plate-edge"), strokeWidth: planeStroke, strokeDasharray: dash };
  if (!merge) return <>{rects.map(({ x, y, w, h, r }) => <rect key={`${x},${y}`} x={x} y={y} width={w} height={h} rx={r || undefined} style={style} />)}</>;
  let d = "";
  for (const { x, y, w, h, r } of rects) {
    d += r > 0
      ? `M${x + r} ${y}H${x + w - r}A${r} ${r} 0 0 1 ${x + w} ${y + r}V${y + h - r}A${r} ${r} 0 0 1 ${x + w - r} ${y + h}H${x + r}A${r} ${r} 0 0 1 ${x} ${y + h - r}V${y + r}A${r} ${r} 0 0 1 ${x + r} ${y}Z`
      : `M${x} ${y}H${x + w}V${y + h}H${x}Z`;
  }
  return d ? <path d={d} style={style} /> : null;
}
