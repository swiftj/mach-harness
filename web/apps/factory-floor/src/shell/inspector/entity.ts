/**
 * Reading the selected entity from the scene now, with selectors that return the
 * scene's own (stable) objects, so the inspector re-renders only when that entity changes.
 */
import { fileName, toolCallWords } from "../../text/files";
import {
  findAgent,
  findArtifact,
  findToolCall,
  gateOfRef,
  isKnown,
  plainWords,
  refId,
  roundAt,
  stationNameWords,
  stableEntityAt,
  type ActorId,
  type AnyRef,
  type FindingState,
  type Scene,
  type StationId,
  type VisitEntity,
} from "../../sim";
import { ACTOR_WORDS, gateName, kindOf, KIND_WORDS, ROLE_WORDS, type ShellKind } from "../vocab";

export function findFinding(scene: Scene, id: string): FindingState | null {
  const ticket = id.split("/")[0] ?? "";
  const cell = scene.cells[ticket];
  if (!cell) return null;
  for (const round of cell.reviews) {
    const f = round.findings.find((x) => x.id === id);
    if (f) return f;
  }
  return null;
}

export function parseStation(id: string): { ticketId: string | null; station: StationId } {
  return id.includes("/") ? { ticketId: id.split("/")[0] ?? null, station: id.split("/")[1] as StationId } : { ticketId: null, station: id as StationId };
}

/** One VisitEntity per scene visit object, so a React selector gets the same object while the visit does not change. */
const pickedCache = new WeakMap<object, VisitEntity>();

/**
 * A visit selected as `visit:T/s#n` (the n-th visit to station s in cell T) that the scene does not
 * hold under that id. Null for any other selection, or when that visit has not begun.
 */
export function pickedVisitOf(scene: Scene, entity: AnyRef): VisitEntity | null {
  // A visit selected by its own ref that the scene cannot resolve (the simulation's visits carry no
  // recorded id): read it through its station, numbered in order of entry.
  if (kindOf(entity) !== "visit") return null;
  const m = /^visit:([^/]+)\/([^#/]+)#(\d+)$/.exec(entity);
  if (!m || stableEntityAt(scene, entity)) return null;
  const ticketId = m[1] as string;
  const cell = scene.cells[ticketId];
  if (!cell) return null;
  const vid = entity.slice("visit:".length);
  const v = cell.visits.filter((x) => x.station === m[2])[Number(m[3]) - 1];
  if (!v) return null;
  let out = pickedCache.get(v);
  if (!out) pickedCache.set(v, (out = { ...v, ticketId: cell.ticketId, visitId: vid }));
  return out;
}

/** The entity's own object now (stable while it does not change), or null if it does not exist yet. */
export function selectEntity(scene: Scene, entity: AnyRef): unknown {
  const id = refId(entity);
  switch (kindOf(entity)) {
    case "actor":
      return scene.actors[id as ActorId] ?? null;
    case "slice":
      return scene.slices[id] ?? null;
    case "cell":
      return scene.cells[id] ?? null;
    case "execution":
      return scene.executions[id] ?? null;
    case "gate":
      // Either vocabulary: the scene's gate id, or the observer's own ref for an evaluation (R5).
      return gateOfRef(scene, id);
    case "dependency":
      return scene.dependencies[id] ?? null;
    case "agent":
      return findAgent(scene, id);
    case "tool":
      return findToolCall(scene, id);
    case "artifact":
      return findArtifact(scene, id);
    case "finding":
      return findFinding(scene, id);
    case "station": {
      const { ticketId } = parseStation(id);
      if (ticketId) {
        const cell = scene.cells[ticketId];
        return cell && cell.visits.length ? cell : null;
      }
      return scene.cells;
    }
    // Assembled from the scene by identity; the same object while it does not change.
    case "visit":
    case "seat":
    case "workflow":
    case "project":
      return stableEntityAt(scene, entity)?.value ?? null;
  }
}

export interface Identity {
  kind: ShellKind;
  kindWord: string;
  name: string;
  id: string;
}

/**
 * What an entity is called, read from a scene: the simulation's final scene (names are fixed for its
 * whole run), or for real history the newest scene received (a name can arrive after the entity
 * does). A name that is not recorded falls back to the entity's own id, never to an invented title.
 */
export function identityOf(entity: AnyRef, scene: Scene): Identity {
  const kind = kindOf(entity);
  const id = refId(entity);
  const base = { kind, kindWord: KIND_WORDS[kind], id };
  switch (kind) {
    case "actor":
      // An engineer or a person is named in the records by role only.
      return { ...base, name: ACTOR_WORDS[id as ActorId]?.role ?? (id === "engineer" ? "An engineer" : id === "person" ? "A person" : plainWords(id)) };
    case "slice": {
      const sl = scene.slices[id];
      return { ...base, name: sl && sl.title && isKnown(sl.meta, "title") ? sl.title : `Slice ${id}` };
    }
    case "cell": {
      const c = scene.cells[id];
      return { ...base, name: c && isKnown(c.meta, "title") ? c.title : `Ticket ${id}` };
    }
    case "execution":
      // A run, as its records say ("The run for SYN-001 ended"); its kind word is in the name.
      return { ...base, kindWord: "Run", name: `Run of ${scene.executions[id]?.ticketId ?? "a ticket"}` };
    case "gate": {
      const g = gateOfRef(scene, id);
      const owner = g ? scene.cells[g.ticketId] : undefined;
      const n = g?.round ? (owner ? roundAt(owner, g.round, g.openedAt) : g.round) : null;
      // The round-limit check is about the round asked for: "Starting round 3", never "Another round, round 3".
      if (g && n !== null && gateName(g) === "Another round") return { ...base, name: `Starting round ${n}` };
      return { ...base, name: g ? `${gateName(g)}${n !== null ? `, round ${n}` : ""}` : "A check" };
    }
    case "dependency": {
      const [from, to] = id.split("->");
      // Said the same whether it holds or is satisfied: "waits for" over "Satisfied" read as a contradiction.
      return { ...base, name: `${from} depends on ${to}` };
    }
    case "agent": {
      const a = findAgent(scene, id);
      if (a && a.observation === "count-only") return { ...base, name: a.label || id };
      return { ...base, name: a ? (a.role === "reviewer" && a.seat ? `Reviewer, ${a.seat} seat` : ROLE_WORDS[a.role]) : id };
    }
    case "tool": {
      const c = findToolCall(scene, id);
      return { ...base, name: c ? toolCallWords(c.toolName || c.tool, c.target) : id };
    }
    case "artifact": {
      const a = findArtifact(scene, id);
      return { ...base, name: a ? fileName(a).name : id };
    }
    case "finding": {
      const f = findFinding(scene, id);
      return { ...base, name: f ? `${f.advisory ? "Advisory " : ""}${f.severity === "blocker" ? (f.advisory ? "blocker" : "Blocker") : f.advisory ? "note" : "Note"} from the ${f.seat} seat` : id };
    }
    case "station": {
      const { station } = parseStation(id);
      // The ticket is the header's link back, so the name does not repeat it.
      // "Station" in the eyebrow: the pane lists the visits under its own "Visits" heading, said once.
      return { ...base, kindWord: "Station", name: stationNameWords(station) };
    }
    case "visit": {
      const v = stableEntityAt(scene, entity);
      const cell = v?.kind === "visit" ? scene.cells[v.value.ticketId] : undefined;
      return { ...base, name: v?.kind === "visit" ? `${stationNameWords(v.value.station)}, round ${cell ? roundAt(cell, v.value.round, v.value.enteredAt) : v.value.round}` : "A station visit" };
    }
    case "seat": {
      const v = stableEntityAt(scene, entity);
      const cell = v?.kind === "seat" ? scene.cells[v.value.ticketId] : undefined;
      const started = v?.kind === "seat" ? cell?.reviews.find((r) => r.round === v.value.round)?.startedAt : undefined;
      return { ...base, name: v?.kind === "seat" ? `The ${v.value.seat} seat${v.value.advisory ? ", advisory" : ""}, round ${cell ? roundAt(cell, v.value.round, started) : v.value.round}` : "A review seat" };
    }
    case "workflow": {
      const v = stableEntityAt(scene, entity);
      // Not in the scene (its start is older than the history held): named by its run's ticket when
      // that run is known (a workflow's id begins with its run's), never by the opaque id alone.
      const ticket = v?.kind === "workflow" ? v.value.ticketId : (scene.executions[id.split("/")[0] ?? ""]?.ticketId ?? null);
      return { ...base, name: v?.kind === "workflow" || ticket ? `Workflow of ${ticket || "a run"}` : id };
    }
    case "project":
      return { ...base, name: scene.project.name || `Project ${id}` };
  }
}
