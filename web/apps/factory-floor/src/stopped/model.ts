/**
 * What stopped a ticket, for the one panel a person opens from a "Stopped" box on the Line, the "Needs
 * you" strip, or the stopped cell in the Floor's inspector. Pure: no React, so tests read it directly.
 *
 * Where MACH's own list is read (M23), its facts lead (`situation.stopped`: the station, the rounds,
 * each failed item with the verifier's or reviewer's note, the findings file) and its options are the
 * decision. Elsewhere the page reads the same facts from the records it holds: the last failed
 * verification's checks, the last rejected review's blocking findings, the findings file it wrote. A
 * figure no record carries is left out, never guessed.
 */
import { roundGroups, roundNow, roundShown, stationNameWords, stopStationOf, type CellState, type RoundGroup, type VerificationState, type ReviewRoundState } from "../sim";
import type { NeedTicket, StoppedFacts } from "../needs/model";
import type { UncheckedText } from "../text/unchecked";

/** One failed item: from MACH's list (its words, free text) or from the records (the IDs and the reviewers' titles). */
export type FailedItem =
  | { readonly from: "mach"; readonly id: string; readonly text: UncheckedText | null; readonly note: UncheckedText | null }
  | { readonly from: "verifier"; readonly id: string; readonly round: number; readonly title?: string | null; readonly note?: string | null }
  | { readonly from: "reviewer"; readonly id: string; readonly round: number; readonly seat: string; readonly title: string };

export interface StoppedView {
  readonly ticketId: string;
  /** What stopped it, in one sentence: MACH's own when its list is read, else the Line's. */
  readonly sentence: string;
  /** When it stopped (source time), or null when no record says. */
  readonly at: number | null;
  /** The station that stopped it, in words ("Verification", "Review"), or null. */
  readonly station: string | null;
  /** The round it stopped in, as a person reads it (counted from the last time a person carried it on); null when not known. */
  readonly round: number | null;
  readonly failed: readonly FailedItem[];
  /** The findings file, project-relative; never a link. */
  readonly findingsFile: string | null;
  /** Every round so far and each time a person carried it on, oldest first. */
  readonly rounds: readonly RoundGroup<VerificationState, ReviewRoundState>[];
}


/** The last judging round that failed, and the station that judged it, from the records. */
function lastFailure(cell: CellState): { station: "verify" | "review"; round: number } | null {
  const v = [...cell.verifications].reverse().find((x) => x.status === "FAIL_WITH_EVIDENCE" && x.decidedAt !== null) ?? null;
  const r = [...cell.reviews].reverse().find((x) => (x.outcome === "REJECTED" || x.outcome === "ESCALATE") && x.decidedAt !== null) ?? null;
  if (!v && !r) return null;
  if (v && (!r || (v.decidedAt ?? 0) >= (r.decidedAt ?? 0))) return { station: "verify", round: v.round };
  return { station: "review", round: (r as ReviewRoundState).round };
}

function failedFromRecords(cell: CellState): FailedItem[] {
  const last = lastFailure(cell);
  if (!last) return [];
  if (last.station === "verify") {
    const v = [...cell.verifications].reverse().find((x) => x.status === "FAIL_WITH_EVIDENCE" && x.round === last.round);
    // The check's own words (its title, what was found), and the round as a person reads it (sim/rounds.ts).
    const round = roundShown(cell, last.round) ?? last.round;
    return (v?.checks ?? []).filter((c) => c.result === "fail").map((c) => ({ from: "verifier" as const, id: c.targetId, round, title: c.title && c.title !== c.targetId ? c.title : null, note: c.note }));
  }
  const r = [...cell.reviews].reverse().find((x) => x.round === last.round && (x.outcome === "REJECTED" || x.outcome === "ESCALATE"));
  // An advisory seat's finding is never a cause of the stop: it is shown with its review, marked advisory.
  return (r?.findings ?? []).filter((f) => f.severity === "blocker" && !f.outvoted && !f.advisory).map((f) => ({ from: "reviewer" as const, id: f.rule ?? f.id, round: last.round, seat: f.seat, title: f.title }));
}

/** The findings file the last failed round wrote, as the records name it. */
function findingsFromRecords(cell: CellState): string | null {
  const last = lastFailure(cell);
  if (!last) return null;
  const kind = last.station === "verify" ? "verification-findings" : "review-findings";
  const a = [...cell.artifacts].reverse().find((x) => x.kind === kind && (x.round === null || x.round === last.round)) ?? null;
  return a ? a.path : null;
}

export function stoppedView(input: { readonly ticketId: string; readonly cell: CellState | null; readonly sentence: string; readonly at: number | null; readonly need: NeedTicket | null }): StoppedView {
  const { cell, need } = input;
  const facts: StoppedFacts | null = need?.stopped ?? null;
  // One station for every view: where the records say it stopped (sim/now.ts stopStationOf), as the Line, the
  // drawing and the pane say it; MACH's own word only when the page holds no record of the ticket.
  const station = cell ? stopStationOf(cell) : (facts?.station ?? null);
  return {
    ticketId: input.ticketId,
    sentence: need?.summary ?? input.sentence,
    at: input.at,
    station: station ? stationNameWords(station === "person" ? "human-approval" : station) : null,
    // The round in force, as every other view says it (sim/rounds.ts); MACH's own count when the page holds no record.
    round: cell ? roundNow(cell) : (facts?.round.used ?? null),
    // MACH's items lead; when it names none, the failed checks and blocking findings the records hold.
    failed: facts && facts.failed.length ? facts.failed.map((f) => ({ from: "mach" as const, ...f })) : cell ? failedFromRecords(cell) : [],
    findingsFile: facts?.findingsFile ?? (cell ? findingsFromRecords(cell) : null),
    rounds: cell ? roundGroups(cell) : [],
  };
}

/**
 * A verification in words, saying what its numbers are: "Verifying now" while it runs (no count yet),
 * "Verification passed: 11 of 11 checks proven", "Verification failed: 9 of 11 checks proven".
 */
export function verificationWords(v: Pick<VerificationState, "status" | "checks">, quiet = false): string {
  // Its ticket's records quiet (sim/now.ts quietAt): open at the last record, never "now".
  if (v.status === "running") return quiet ? "Verification open at the last record" : "Verifying now";
  if (v.status === "stopped") return "Verification stopped before a verdict";
  // Each check once, by the latest record of it: a check recorded again (failed, then proven) counts once, so a
  // passed verification never reads "4 of 5 checks proven".
  const last = new Map<string, string>();
  for (const c of v.checks) last.set(c.targetId, c.result);
  const total = last.size;
  const passed = [...last.values()].filter((r) => r === "pass").length;
  const of = total ? `: ${passed} of ${total} ${total === 1 ? "check" : "checks"} proven` : "";
  return v.status === "PASS" ? `Verification passed${of}` : `Verification failed${of}`;
}

/** A round's result in words: "Verification failed: 9 of 11 checks proven", "Review rejected, 2 blocking findings". */
export function roundResultWords(g: Extract<RoundGroup<VerificationState, ReviewRoundState>, { kind: "round" }>, quiet = false): string {
  const parts: string[] = [];
  const v = g.verification;
  if (v) {
    parts.push(verificationWords(v, quiet));
  }
  const r = g.review;
  if (r) {
    const blockers = r.findings.filter((f) => f.severity === "blocker" && !f.outvoted && !f.advisory).length;
    const b = blockers ? `, ${blockers} blocking finding${blockers === 1 ? "" : "s"}` : "";
    parts.push(r.outcome === null ? (quiet ? "Review open at the last record" : "Review in progress") : r.outcome === "APPROVED" ? "Review approved" : r.outcome === "AWAITING_HUMAN" ? "Review approved, waiting for a person" : `Review rejected${b}`);
  }
  return parts.join(". ") || "Nothing judged in this round yet";
}
