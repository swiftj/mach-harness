/**
 * Layer 6 of spec b.4, things that belong to the air and to travel: dependency cables between
 * slices, the review's return-to-build loop over the plant, work in transit (packets and handed
 * artifacts, each for one named event), work parked at a station outside its bay, escalation
 * risers, and the supervisor's conduits lit for each running execution.
 */
import { ArtifactCard, DependencyLink, Escalation, Packet, RetryLoop, RoutePath, fc, pointAlong, project, round, type FactoryState, type Vec3 } from "@mach/ui";
import { nextRoundAfter, ref, roundNow, roundShown, ticketNow, type CellState } from "../sim";
import { useScene, useSceneStore } from "../scene";
import { Hit, isDimmed, useAtlas, useHighlight, useNowKeyed } from "./context";
import { animating, anim, legsInFlight, parkedPlaceOf, q } from "./derive";
import { FLOOR_Z, PLATE_Z, type PlantLayout } from "./layout";
import { conduitPath } from "./Plant";

function sliceAnchor(L: PlantLayout, cells: Readonly<Record<string, CellState>>, sliceId: string): Vec3 | null {
  const bay = L.bayBySlice.get(sliceId);
  if (!bay) return null;
  if (cells[bay.ticketId]) return { x: bay.origin.x + 30, y: bay.origin.y + 74, z: FLOOR_Z + 14 };
  return { ...bay.pad, x: bay.pad.x + 6, z: PLATE_Z + 4 };
}

export function Dependencies() {
  const { layout: L } = useAtlas();
  const t = useNowKeyed((s) => (animating(s.log, s.now, (e) => e.event.type === "dependency.resolved" || e.event.type === "slice.integrated") ? s.now : "settled"));
  const reduced = useSceneStore((s) => s.reducedMotion);
  const deps = useScene((s) => s.dependencies);
  const cells = useScene((s) => s.cells);
  const highlight = useHighlight();
  return (
    <g>
      {Object.values(deps).map((d) => {
        const from = sliceAnchor(L, cells, d.to);
        const to = sliceAnchor(L, cells, d.from);
        if (!from || !to) return null;
        const dref = ref.dependency(d.from, d.to);
        const p = d.state === "satisfied" && d.satisfiedAt !== null ? q(anim("dependencyUnlock", t - d.satisfiedAt, reduced)) : 0;
        const lift = 40 + Math.min(40, Math.hypot(from.x - to.x, from.y - to.y) * 0.08);
        return (
          <Hit key={d.id} entity={dref} label={`Dependency: ${d.from} ${d.state === "satisfied" ? `could start once ${d.to} merged` : `waits for ${d.to} to merge`}`}>
            <DependencyLink from={from} to={to} state={d.state} progress={p} lift={lift} highlighted={highlight.has(dref)} dimmed={isDimmed(highlight, dref)} />
          </Hit>
        );
      })}
    </g>
  );
}

export function Transit() {
  const { layout: L, lod, visibleBays, mode } = useAtlas();
  const log = useSceneStore((s) => s.log);
  const t = useNowKeyed((s) => {
    const now = s.now;
    if (legsInFlight(s.log, L, now, s.reducedMotion).length > 0) return now;
    return animating(s.log, now, (e) => e.event.type === "review.decided" || e.event.type === "build.revised") ? now : "settled";
  });
  const reduced = useSceneStore((s) => s.reducedMotion);
  const cells = useScene((s) => s.cells);
  const scene = useScene();
  const highlight = useHighlight();
  const legs = legsInFlight(log, L, t, reduced);
  const moving = new Set(legs.filter((l) => l.leg.kind === "travel" || l.leg.kind === "return" || l.leg.kind === "integrate").map((l) => l.leg.ticketId));

  // Work parked at a station outside its bay: a carriage standing still, no motion.
  const parked: { ticket: string; at: Vec3; state: FactoryState; angle: number; word: string; front: boolean }[] = [];
  // Live: several cells can wait at one station; they queue back along the track that brought them
  // (one carriage length apart), oldest arrival in front, rather than stacking on one spot.
  const queue = new Map<string, number>();
  const place = (key: string, front: Vec3, dx: number, dy: number): Vec3 => {
    const k = mode.live ? (queue.get(key) ?? 0) : 0;
    queue.set(key, k + 1);
    return { ...front, x: front.x + dx * k, y: front.y + dy * k };
  };
  const waiting = mode.live ? Object.values(cells).sort((a, b) => (a.stationSince ?? 0) - (b.stationSince ?? 0)) : Object.values(cells);
  for (const cell of waiting) {
    if (moving.has(cell.ticketId) || cell.archived) continue;
    // Where the ticket is and what is happening to it: the one reading every view says (sim/now.ts).
    const now = ticketNow(scene, cell);
    const where = parkedPlaceOf(now);
    if (!where) continue;
    const word = now.word.toLowerCase();
    // Only the carriage in front of a queue is lettered: queued ones stand a carriage apart, and their names would print over each other (each keeps its accessible name).
    if (where.station === "review") parked.push({ ticket: cell.ticketId, front: !queue.has("review"), at: place("review", { ...L.review.entry, x: L.review.entry.x + 18 }, -16, 0), state: where.state, angle: 0, word });
    else if (where.station === "human-approval") parked.push({ ticket: cell.ticketId, front: !queue.has("human"), at: place("human", L.human.parked, 0, -16), state: where.state, angle: 0, word });
    else parked.push({ ticket: cell.ticketId, front: !queue.has("merge"), at: place("merge", L.integration.entry, 0, -16), state: where.state, angle: 0, word });
  }

  // The review's return to build: one arc over the plant per rejected round, until the next review starts.
  const returns = Object.values(cells).flatMap((cell) => {
    const bay = L.bayByTicket.get(cell.ticketId);
    if (!bay) return [];
    let i = -1;
    cell.reviews.forEach((r, k) => {
      if (r.outcome === "REJECTED" && r.decidedAt !== null) i = k;
    });
    if (i < 0 || i < cell.reviews.length - 1) return [];
    const r = cell.reviews[i]!;
    // No return to build when no round follows: the rejected round was the last, or a person must decide.
    const next = nextRoundAfter(cell, r.round);
    // A rejection from before a person carried the work on is not this run's.
    if (next === null || roundShown(cell, r.round) === null) return [];
    return [{ cell, bay, r, next, p: q(anim("verifyReturn", t - (r.decidedAt as number), reduced)) }];
  });

  return (
    <g>
      {/* Another ticket's return is not drawn while one is picked: its "Round 2" would print over the picked ticket's callout. */}
      {returns.filter(({ cell }) => !isDimmed(highlight, ref.cell(cell.ticketId))).map(({ cell, bay, p }) => (
        <g key={`ret-${cell.ticketId}`}>
          <RetryLoop from={L.review.entry} to={{ ...bay.pads.build, z: FLOOR_Z }} round={roundNow(cell)} progress={p} lift={92} lod={lod} />
        </g>
      ))}
      {legs.map(({ leg, p }) => {
        const pos = pointAlong(leg.route, p);
        const dim = isDimmed(highlight, ref.cell(leg.ticketId));
        const name = `${leg.label}`;
        if (leg.card) {
          return (
            <g key={leg.id} role="img" aria-label={name} style={{ opacity: dim ? 0.28 : 1 }}>
              <RoutePath points={leg.route} kind="handoff" state="active" progress={1} />
              <ArtifactCard kind={leg.card} state="active" at={pos.point} lod={lod} showLabel={false} />
            </g>
          );
        }
        return (
          <g key={leg.id} role="img" aria-label={name} style={{ opacity: dim ? 0.28 : 1 }}>
            {leg.kind !== "return" ? <RoutePath points={leg.route} state={leg.state === "succeeded" ? "succeeded" : "active"} progress={1} lod={lod} chevrons={false} /> : null}
            {/* A short trail behind a ticket in motion, so its travel is seen from far away. */}
            {p > 0.06 && p < 1
              ? [0.06, 0.03].map((back) => {
                  const g = pointAlong(leg.route, p - back);
                  return (
                    <g key={back} aria-hidden="true" style={{ opacity: back === 0.06 ? 0.18 : 0.38 }}>
                      <Packet at={g.point} angle={g.angle} state={leg.state} lod={lod} showLabel={false} />
                    </g>
                  );
                })
              : null}
            <Packet at={pos.point} angle={pos.angle} state={leg.state} ticket={leg.ticketId} lod={lod} />
          </g>
        );
      })}
      {parked.map((k) => (
        <g key={`park-${k.ticket}`} style={{ opacity: isDimmed(highlight, ref.cell(k.ticket)) ? 0.28 : 1 }}>
          <Hit entity={ref.cell(k.ticket)} alias={visibleBays.has(k.ticket) && L.bayByTicket.has(k.ticket)} label={`${k.ticket}: ${k.word}`}>
            <Packet at={k.at} angle={k.angle} state={k.state} ticket={k.ticket} lod={lod} {...(k.front ? {} : { showLabel: false })} />
          </Hit>
        </g>
      ))}
      {Object.values(cells)
        // A ticket a person parked raises no flag: it waits for nobody (0.37.0); its bay says "parked".
        .filter((c) => c.stage === "blocked" && ticketNow(scene, c).state !== "parked")
        .map((c) => {
          const bay = L.bayByTicket.get(c.ticketId);
          const at = c.stageHistory[c.stageHistory.length - 1]?.at ?? t;
          return bay ? <Escalation key={`esc-${c.ticketId}`} from={{ x: bay.origin.x + 10, y: bay.origin.y + 10, z: FLOOR_Z + 34 }} progress={q(anim("verifyReturn", t - at, reduced))} label={`${c.ticketId} stopped for a person`} /> : null;
        })}
    </g>
  );
}

/**
 * The supervisor's conduit lit, from its console to each bay with a running execution. On a stale
 * connection it is not lit: drawn dotted in the stale ink, as last seen.
 */
export function LiveConduits() {
  const { layout: L, mode } = useAtlas();
  const executions = useScene((s) => s.executions);
  const running = new Set(Object.values(executions).filter((e) => e.state === "running" || e.state === "claimed").map((e) => e.ticketId));
  if (running.size === 0) return null;
  const base = conduitPath(L);
  return (
    <g aria-hidden="true">
      {[...running].map((ticket) => {
        const bay = L.bayByTicket.get(ticket);
        if (!bay) return null;
        const tapY = bay.origin.y + 10;
        // Along the back catwalk to the bay's column, then down its left wall to the mast.
        const pts: Vec3[] =
          bay.col === 0
            ? [...base.slice(0, 3), { x: L.floor.conduitX, y: tapY, z: PLATE_Z + 1 }, { x: bay.origin.x + 2, y: tapY, z: FLOOR_Z + 2 }]
            : [...base.slice(0, 2), { x: bay.origin.x - 6, y: 7, z: PLATE_Z + 1 }, { x: bay.origin.x - 6, y: tapY, z: PLATE_Z + 1 }, { x: bay.origin.x + 2, y: tapY, z: FLOOR_Z + 2 }];
        const d = pts.map((p, i) => `${i === 0 ? "M" : "L"}${round(project(p).x)} ${round(project(p).y)}`).join("");
        return (
          <g key={ticket}>
            <path d={d} style={{ fill: "none", stroke: mode.stale ? fc("stale") : fc("live"), strokeWidth: 0.9, strokeLinejoin: "round", strokeDasharray: mode.stale ? "1 3" : undefined, opacity: 0.85 }} />
            {/* The running execution's line carries a flow, from the supervisor to its bay. */}
            {mode.stale ? null : <path className="mach-flow" d={d} style={{ stroke: fc("live"), strokeWidth: 2.2, strokeLinejoin: "round", strokeLinecap: "round", strokeDasharray: "5 19" }} />}
          </g>
        );
      })}
    </g>
  );
}
