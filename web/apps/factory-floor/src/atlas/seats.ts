/**
 * Where a review seat sits in the chamber, and how it is lettered. Pure: no React, so tests read it.
 *
 * MACH's three drawn seats (architecture, security, product) keep their places on the chamber's
 * diagonal (layout.ts). A seat a project added (a slug such as `team-panel`, counting or advisory)
 * sits in a compact row along the chamber's front, in the panel's order, lettered with its own first
 * letter and named by its own name. The general seat has no chair (its reviewer stands at the pad), as
 * before. A seat this page does not know is never dropped and never relabelled.
 */
import type { Vec3 } from "@mach/ui";
import type { PlantLayout } from "./layout";

/** MACH's seats that have a chair on the chamber's diagonal. */
export const DRAWN_SEATS = ["architecture", "security", "product"] as const;
export type DrawnSeat = (typeof DRAWN_SEATS)[number];

export function isDrawnSeat(seat: string): seat is DrawnSeat {
  return (DRAWN_SEATS as readonly string[]).includes(seat);
}

/** A seat a project added: neither one of MACH's drawn seats nor the general seat. */
export function isExtraSeat(seat: string): boolean {
  return seat !== "" && seat !== "general" && !isDrawnSeat(seat);
}

/** The seats a project added to a panel, in the panel's order, each once. */
export function extraSeatsOf(seats: readonly { readonly seat: string }[]): string[] {
  const out: string[] = [];
  for (const s of seats) if (isExtraSeat(s.seat) && !out.includes(s.seat)) out.push(s.seat);
  return out;
}

/** How many extra seats sit in one row along the chamber's front. */
export const EXTRA_SEATS_PER_ROW = 4;
/** The spacing of the extra seats: 36 along the row (a seat's disc is 26 across), 30 between rows. */
const EXTRA_STEP_X = 36;
const EXTRA_STEP_Y = 30;

/**
 * Where a seat sits: MACH's drawn seats at their places; a project's own seat in the row along the
 * chamber's front, by its place among `extras` (the panel's extra seats, `extraSeatsOf`). Null for the
 * general seat, or an extra seat the panel does not name: the caller draws it where it would otherwise.
 */
export function seatAt(L: PlantLayout, seat: string, extras: readonly string[]): Vec3 | null {
  if (isDrawnSeat(seat)) return L.review.seats[seat];
  const i = extras.indexOf(seat);
  if (i < 0 || !isExtraSeat(seat)) return null;
  const region = L.regions.review;
  const row = Math.floor(i / EXTRA_SEATS_PER_ROW);
  const col = i % EXTRA_SEATS_PER_ROW;
  return { x: region.x + 40 + col * EXTRA_STEP_X, y: L.review.entry.y + 70 + row * EXTRA_STEP_Y, z: L.review.entry.z };
}

/** The letter on a seat's floor: A, S and P for MACH's own; a project's seat's own first letter. */
export function seatLetter(seat: string): string {
  if (seat === "architecture") return "A";
  if (seat === "security") return "S";
  if (seat === "product") return "P";
  return (seat.charAt(0) || "?").toUpperCase();
}

/** A seat named in words: "the security seat", "the team-panel seat, advisory". */
export function seatWords(seat: string, advisory = false): string {
  return `the ${seat} seat${advisory ? ", advisory" : ""}`;
}
