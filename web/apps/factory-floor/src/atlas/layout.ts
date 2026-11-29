/**
 * The plant's layout: where every region, bay, machine, gate, pad and track stands, in plan units
 * (M6_0_VISUAL_SPEC.md b.2 and b.3). Pure; no React.
 *
 * Laid out from what is known so far, never from the end of the run (M6.2). The working floor holds
 * the tickets in the line at the moment shown, each in its place (sim/places.ts: a place is assigned
 * once and never changes while its ticket is at work; a finished ticket leaves the floor for the
 * Finished shelf in the archive, and its place stays free until the next ticket takes it). A bay's
 * position is a function of its place and the floor's columns alone (spatial memory): the first nine
 * fill columns of three, the next ones a fourth row across the three columns. The floor's size is the
 * number of places (the most tickets in the line at once over the history: a workspace each, whether or not
 * a Factory run is at work on it; `max_parallel` limits runs, not this), never the number of tickets
 * now, so nothing downstream moves when one leaves. It is always at least three rows deep, so the
 * intake's centre line does not move as the first slices arrive. What grows is the floor's width (a new
 * column) or depth (the fourth row), and with it the regions downstream.
 *
 * A large floor is laid out near square (`floorColumns`): the plan is drawn at 45 degrees, so its
 * projected size, and the zoom at which Fit frames the whole plant, follow the floor's width plus its
 * depth; three columns of 134 rows would need a plant many screens tall. Then the bays fill the rows,
 * left to right. Its columns change only when the places grow past a step, never as tickets come and go.
 */
import { cellAnatomy, factoryTokens, type PlanBox, type Vec3 } from "@mach/ui";

const SIZE = factoryTokens.size;
export const PLATE_Z: number = factoryTokens.elevation.regionPlate; // 8
export const FLOOR_Z = PLATE_Z + 4; // a cell's floor top
const GAP = SIZE.regionGap; // 56

export interface Rect {
  x: number;
  y: number;
  w: number;
  d: number;
}

export interface BaySlot {
  sliceId: string;
  ticketId: string;
  index: number;
  col: number;
  row: number;
  origin: { x: number; y: number };
  /** Plan y of the bay's conveyor rail. */
  railY: number;
  /** Where the dispatch spur reaches the bay (its entrance, left end of the rail). */
  entrance: Vec3;
  /** Exit door and the verification gate standing just outside it. */
  door: Vec3;
  gate: Vec3;
  /** The aisle track the door opens onto. */
  aisleX: number;
  pads: { intent: Vec3; build: Vec3; verify: Vec3 };
  /** The line console at the entrance where the belt's clerk stands. */
  console: Vec3;
  clerkSpot: Vec3;
  /** Holding pad in intake, before dispatch. */
  pad: Vec3;
}

export interface PlantLayout {
  D: number;
  W: number;
  /** Plan y of the intake's centre line (dock, hopper, outbound track). */
  mid: number;
  /** Plan y of the review chamber's centre line; x of the column that drops through the gatehouse to the yard. */
  ry: number;
  cx: number;
  regions: { intake: Rect; floor: Rect; review: Rect; human: Rect; integration: Rect; archive: Rect };
  dock: Rect;
  bays: readonly BaySlot[];
  /** The places on the floor (sim/places.ts capacity): bays in use and free ones. */
  places: number;
  /** Bay slots on the floor no ticket uses now: free places, and the rest of the last column. */
  freeBays: readonly { x: number; y: number; index: number }[];
  bayByTicket: ReadonlyMap<string, BaySlot>;
  bayBySlice: ReadonlyMap<string, BaySlot>;
  intake: {
    hopper: Vec3;
    dockEdge: Vec3;
    manifest: Vec3;
    supervisor: Vec3;
    scheduler: Vec3;
    schedulerDesk: Vec3;
    audit: Vec3;
    auditGate: Vec3;
  };
  /** lastRowY: the plan y of the deepest row of places (in use or free); firstPadY: the first holding pad's, so lettering placed by them never moves as tickets come and go. */
  floor: { spineX: number; transferY: number; riserX: number; conduitX: number; lastRowY: number; firstPadY: number };
  review: { entry: Vec3; seats: Record<"architecture" | "security" | "product", Vec3>; gate: Vec3; exit: Vec3; packetTable: Vec3 };
  human: { gate: Vec3; booth: Vec3; parked: Vec3 };
  /** The yard: revalidation gate and merge machine on the column; the main line runs along x across the plant's front. */
  integration: { entry: Vec3; gate: Vec3; merge: Vec3; mergeSpot: Vec3; trunkY: number; trunkFrom: number; trunkTo: number };
  archive: { cleanup: Vec3; cleanupSpot: Vec3; observe: Vec3; stack: Vec3 };
  /** Every track, named, in plan coordinates on plate tops. */
  tracks: Record<string, Vec3[]>;
  /** Bridges across the 56 pu aisles between regions. */
  bridges: PlanBox[];
  /** Overall plan extent (for the ground and camera fit). */
  extent: Rect;
}

/** One bay's claim: the slice it is for, the ticket its cell has (the slice's ID until one is known) and its place. */
export interface PlantSlot {
  sliceId: string;
  ticketId: string;
  index: number;
}

/** A key that changes exactly when the plant's layout would. */
export function slotsKey(slots: readonly PlantSlot[], places: number): string {
  return `${places}|${slots.map((s) => `${s.index}:${s.sliceId}=${s.ticketId}`).join("|")}`;
}

/** The bays a row holds that make the near-square floor of a large plant: a bay with its aisle, against one with its gap. */
const SQUARE = (factoryTokens.size.cell.y + factoryTokens.size.cellGap) / (factoryTokens.size.cell.x + factoryTokens.size.aisle);

/**
 * The floor's columns for its places: columns of three while there are at most nine; three columns while
 * a near-square floor would have no more; then as many as make the floor near square, so the whole
 * plant fits a screen at the zoom Fit chooses (400 places: 17 columns of 24 rows, not 3 of 134).
 */
export function floorColumns(places: number): number {
  const n = Math.max(1, places);
  if (n <= 9) return Math.ceil(n / 3);
  return Math.max(3, Math.ceil(Math.sqrt(n * SQUARE)));
}

/** A bay's column and row from its index and the floor's columns (spec b.2, made stable under growth). */
export function bayCell(index: number, cols = 3): { col: number; row: number } {
  if (cols > 3) return { col: index % cols, row: Math.floor(index / cols) };
  if (index < 9) return { col: Math.floor(index / 3), row: index % 3 };
  const k = index - 9;
  return { col: k % 3, row: 3 + Math.floor(k / 3) };
}

const cache = new Map<string, PlantLayout>();

/**
 * The plant as a U (M6_0_VISUAL_SPEC.md b.2, pass 2): the back row flows along +x (intake, the
 * construction floor, the review chamber); the column drops along +y from the chamber through the
 * approval gatehouse into the integration yard, whose main line runs back along -x across the front
 * to the archive. Any plan rectangle projects to about 2:1, so a near-square plan fills the stage.
 */
export function plantLayout(list: readonly PlantSlot[], places: number = list.length): PlantLayout {
  const n = Math.max(1, places, ...list.map((s) => s.index + 1));
  const key = slotsKey(list, n);
  const hit = cache.get(key);
  if (hit) return hit;
  // Columns of three (up to nine bays), then a fourth row across three columns, and so on, until a
  // near-square floor needs more columns (floorColumns); at least three rows, so nothing upstream moves
  // while the first slices arrive.
  const cols = floorColumns(n);
  const rows = cols > 3 ? Math.max(3, Math.ceil(n / cols)) : n <= 9 ? 3 : 3 + Math.ceil((n - 9) / 3);
  const cellOf = (index: number) => bayCell(index, cols);
  const C = SIZE.cell;
  const W = 48 + cols * C.x + (cols - 1) * SIZE.aisle;
  const D = 48 + 40 + rows * C.y + (rows - 1) * SIZE.cellGap; // the extra 40 is the lettering strip
  const mid = D / 2;

  const intake: Rect = { x: 0, y: 0, w: 240, d: D };
  const floor: Rect = { x: intake.x + intake.w + GAP, y: 0, w: W, d: D };
  const review: Rect = { x: floor.x + W + GAP, y: 0, w: 220, d: 232 };
  const ry = review.y + 116;
  const cx = review.x + review.w - 30;
  const human: Rect = { x: review.x + 40, y: review.d + GAP, w: 180, d: 180 };
  const yardY = Math.max(D, human.y + human.d) + GAP;
  const integration: Rect = { x: floor.x + 120, y: yardY, w: review.x + review.w - floor.x - 120, d: 132 };
  const archive: Rect = { x: integration.x - 256, y: yardY, w: 200, d: 132 };
  const dock: Rect = { x: -72, y: mid - 40, w: 72, d: 80 };

  const spineX = floor.x + 12;
  const transferY = 24 + rows * C.y + (rows - 1) * SIZE.cellGap + 12;
  const riserX = floor.x + W - 12;
  const conduitX = floor.x + 4;

  // The holding pads stay within the intake, however many places there are.
  const padStep = Math.min(56, Math.max(4, (D - 96) / n));
  const padY = (i: number) => mid + (i - (n - 1) / 2) * padStep;
  const bays: BaySlot[] = list.map((s) => {
    const index = s.index;
    const { col, row } = cellOf(index);
    const origin = { x: floor.x + 24 + col * (C.x + SIZE.aisle), y: 24 + row * (C.y + SIZE.cellGap) };
    const a = cellAnatomy(origin, PLATE_Z);
    const railY = origin.y + 58;
    const aisleX = col < cols - 1 ? origin.x + C.x + SIZE.aisle / 2 : riserX;
    return {
      sliceId: s.sliceId,
      ticketId: s.ticketId,
      index,
      col,
      row,
      origin,
      railY,
      entrance: { x: origin.x + 6, y: railY, z: FLOOR_Z },
      door: { ...a.door },
      gate: { x: origin.x + C.x + (col < cols - 1 ? 14 : 6), y: railY, z: PLATE_Z },
      aisleX,
      pads: a.pads,
      console: { x: origin.x + 16, y: origin.y + 26, z: FLOOR_Z },
      clerkSpot: { x: origin.x + 16, y: origin.y + 42, z: FLOOR_Z },
      pad: { x: 150, y: padY(index), z: PLATE_Z },
    };
  });

  const hopper = { x: 70, y: mid, z: PLATE_Z };
  const auditGate = { x: 226, y: mid, z: PLATE_Z };
  const entry = { x: review.x + 4, y: ry, z: PLATE_Z };
  const consensus = { x: review.x + 166, y: ry, z: PLATE_Z };
  const humanGate = { x: cx, y: human.y + human.d / 2, z: PLATE_Z };
  const mainY = yardY + 48;
  const ig = { x: cx, y: yardY + 14, z: PLATE_Z };
  const merge = { x: cx, y: mainY, z: PLATE_Z };
  const cleanup = { x: archive.x + 140, y: mainY, z: PLATE_Z };
  const observe = { x: archive.x + 60, y: mainY, z: PLATE_Z };

  const tracks: Record<string, Vec3[]> = {};
  const P = (x: number, y: number, z = PLATE_Z): Vec3 => ({ x, y, z });
  tracks.inbound = [P(dock.x + 6, mid), P(hopper.x - 22, mid)];
  tracks.outbound = [P(186, mid), P(floor.x + 12, mid)];
  tracks.collector = [P(186, padY(0)), P(186, padY(n - 1))];
  // The spine and aisles run to every place, in use or free, so a ticket leaving or arriving moves no track.
  const railOf = (index: number) => 24 + cellOf(index).row * (C.y + SIZE.cellGap) + 58;
  const placeList = Array.from({ length: n }, (_, i) => i);
  const firstRail = railOf(0);
  const lastRail = Math.max(...placeList.filter((i) => cellOf(i).col === 0).map(railOf));
  tracks.spine = [P(spineX, Math.min(firstRail, mid)), P(spineX, Math.max(lastRail, mid))];
  for (const b of bays) {
    if (b.col === 0) tracks[`spur:${b.ticketId}`] = [P(spineX, b.railY), P(b.entrance.x, b.railY)];
    else {
      const prevAisle = b.origin.x - SIZE.aisle / 2;
      tracks[`spur:${b.ticketId}`] = [P(spineX, firstRail), P(spineX, 12), P(prevAisle, 12), P(prevAisle, b.railY), P(b.entrance.x, b.railY)];
    }
    tracks[`exit:${b.ticketId}`] = [P(b.door.x, b.railY), P(b.aisleX, b.railY)];
  }
  const aisleOf = (col: number) => (col < cols - 1 ? floor.x + 24 + col * (C.x + SIZE.aisle) + C.x + SIZE.aisle / 2 : riserX);
  const aisles =[...new Set(placeList.map((i) => aisleOf(cellOf(i).col)))];
  for (const x of aisles) {
    const top = Math.min(...placeList.filter((i) => aisleOf(cellOf(i).col) === x).map(railOf));
    tracks[`aisle:${x}`] = [P(x, top), P(x, transferY)];
  }
  // No bays yet (a live plant before its first slice): the transfer starts at the riser, never at Math.min() of nothing.
  tracks.transfer = [P(aisles.length ? Math.min(...aisles) : riserX, transferY), P(riserX, transferY), P(riserX, ry), P(entry.x, ry)];
  // The column: out of the chamber, down through the gatehouse, into the yard to the merge machine.
  tracks.column = [P(consensus.x, ry), P(cx, ry), P(cx, human.y), P(cx, human.y + human.d), P(cx, merge.y - 22)];
  // The main line runs back along the front, over the bridge, and on through the archive.
  tracks.trunk = [P(cx - 22, mainY, PLATE_Z), P(integration.x + 10, mainY, PLATE_Z)];
  tracks.toArchive = [P(integration.x + 10, mainY), P(cleanup.x + 22, mainY)];

  const bridge = (x0: number, x1: number, y: number): PlanBox => ({ x: x0, y: y - 10, w: x1 - x0, d: 20, z: 0, h: PLATE_Z });
  const bridgeY = (x: number, y0: number, y1: number): PlanBox => ({ x: x - 10, y: y0, w: 20, d: y1 - y0, z: 0, h: PLATE_Z });
  const bridges: PlanBox[] = [
    bridge(intake.x + intake.w, floor.x, mid),
    bridge(floor.x + W, review.x, ry),
    bridgeY(cx, review.y + review.d, human.y),
    bridgeY(cx, human.y + human.d, yardY),
    bridge(archive.x + archive.w, integration.x, mainY),
    // The catwalk carrying the supervisor's conduit from intake to the floor.
    { x: intake.x + intake.w, y: 2, w: GAP, d: 10, z: 0, h: PLATE_Z },
  ];

  const layout: PlantLayout = {
    D,
    W,
    mid,
    ry,
    cx,
    regions: { intake, floor, review, human, integration, archive },
    dock,
    bays,
    places: n,
    freeBays: Array.from({ length: rows * cols }, (_, index) => index)
      .filter((index) => !bays.some((b) => b.index === index))
      .map((index) => {
        const { col, row } = cellOf(index);
        return { x: floor.x + 24 + col * (C.x + SIZE.aisle), y: 24 + row * (C.y + SIZE.cellGap), index };
      }),
    bayByTicket: new Map(bays.map((b) => [b.ticketId, b])),
    bayBySlice: new Map(bays.map((b) => [b.sliceId, b])),
    intake: {
      hopper,
      dockEdge: P(dock.x + 6, mid),
      manifest: P(dock.x + 30, mid + 4),
      supervisor: P(60, mid - 150),
      scheduler: P(70, mid + 50),
      schedulerDesk: P(40, mid + 50),
      audit: P(170, mid - 90),
      auditGate,
    },
    floor: { spineX, transferY, riserX, conduitX, lastRowY: 24 + Math.max(...placeList.map((i) => cellOf(i).row)) * (C.y + SIZE.cellGap), firstPadY: padY(0) },
    review: {
      entry,
      // Spec b.2: the seats in a row on one screen line, S + k·(30, −30) for k = −1, 0, 1, S = entry + (96, 0).
      seats: { architecture: P(entry.x + 66, ry + 30), security: P(entry.x + 96, ry), product: P(entry.x + 126, ry - 30) },
      gate: consensus,
      exit: P(cx, ry),
      packetTable: P(review.x + 40, ry - 56),
    },
    human: { gate: humanGate, booth: P(human.x + 60, humanGate.y), parked: P(cx, humanGate.y - 44) },
    integration: { entry: P(cx, yardY + 4), gate: ig, merge, mergeSpot: P(cx - 30, mainY + 30), trunkY: mainY, trunkFrom: cx - 22, trunkTo: integration.x + 10 },
    archive: { cleanup, cleanupSpot: P(cleanup.x - 6, mainY + 34), observe, stack: P(archive.x + 104, mainY + 44) },
    tracks,
    bridges,
    extent: { x: dock.x - 96, y: -96, w: review.x + review.w + 96 - (dock.x - 96), d: yardY + 132 + 192 },
  };
  // Layouts are few (one per growth step) and immutable; keep the recent ones.
  if (cache.size > 64) cache.delete(cache.keys().next().value as string);
  cache.set(key, layout);
  return layout;
}

/** How many finished tickets the Finished shelf in the archive draws; the Floor's Finished list holds every one. */
export const SHELF_SLOTS = 5;

/** Slot i of the Finished shelf (0: the latest finished). */
export function shelfAt(L: Pick<PlantLayout, "regions" | "archive">, i: number): Vec3 {
  return { x: L.regions.archive.x + 26 + i * 30, y: L.archive.stack.y, z: PLATE_Z };
}

/** Plan box for a point thing of a given footprint and height (for framing and brackets). */
export function boxAt(p: Vec3, w: number, d: number, h: number): PlanBox {
  return { x: p.x - w / 2, y: p.y - d / 2, w, d, z: p.z ?? 0, h };
}
