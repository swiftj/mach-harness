/**
 * The approval gate's person (the owner's decision of 2026-11-29): who approved the change or sent it
 * back, by the name MACH recorded, when, and their note ("No note" when none is recorded). The name
 * and note come from MACH's record of the decision (src/sim/people.ts, learned by src/live/people.ts);
 * "a person" only when no name is recorded or it could not be read. Earlier answers on the same
 * ticket follow, oldest first. The note is free text: plain, cut to its limit, never a label or link.
 */
import { approverFor, approverName, parkedWords, personWords, roundAt, type CellState, type GateState, type ReviewRoundState } from "../../sim";
import { useScene } from "../../scene";
import { useApprovers } from "../../live/people";
import { unchecked } from "../../text/unchecked";
import { UncheckedText } from "../../text/UncheckedText";
import { useSource } from "../source/context";
import { GateGlyphSmall } from "../glyphs";
import { When } from "../When";
import { Section } from "./parts";

/** Characters of a person's note shown before "Show all" (the observer serves at most 600). */
const NOTE_MAX = 600;

interface Answer {
  readonly round: number;
  readonly sentBack: boolean;
  readonly by: string | null;
  readonly at: number;
  readonly note: string | null;
  /** The simulation's send-back records only that a reason was given. */
  readonly noteGiven: boolean;
}

/** Every answer a person gave at this ticket's approval gate, oldest first, with the name and note MACH recorded. */
export function answersOf(cell: Pick<CellState, "ticketId" | "reviews">): Answer[] {
  const out: Answer[] = [];
  for (const r of cell.reviews) {
    if (r.humanSentBack) {
      const rec = approverFor(cell.ticketId, r.round, "sent-back");
      out.push({ round: r.round, sentBack: true, by: approverName(cell.ticketId, r.round, "sent-back", r.humanSentBack.by), at: r.humanSentBack.at, note: rec?.note ?? null, noteGiven: r.humanSentBack.noteGiven });
    }
    if (r.humanApproval) {
      const rec = approverFor(cell.ticketId, r.round, "approved");
      out.push({ round: r.round, sentBack: false, by: approverName(cell.ticketId, r.round, "approved", r.humanApproval.by), at: r.humanApproval.at, note: rec?.note ?? r.humanApproval.note, noteGiven: Boolean(rec?.note ?? r.humanApproval.note) });
    }
  }
  return out.sort((a, b) => a.at - b.at);
}

function Note({ answer }: { answer: Answer }) {
  if (answer.note) {
    return (
      <blockquote className="mt-1 border-l-2 border-line-strong pl-2 text-body-sm italic text-ink" data-approver-note="">
        <UncheckedText text={unchecked(answer.note, "approvers note", NOTE_MAX)} />
      </blockquote>
    );
  }
  // A send-back always carries a reason; when it could not be read, say so rather than "No note".
  return <p className="mt-0.5 text-body-sm text-ink-muted">{answer.sentBack && answer.noteGiven ? "Their reason is in the findings the builder works from." : "No note."}</p>;
}

export function ApproverPart({ gate, review, attention }: { gate: GateState; review: ReviewRoundState | null; attention: { readonly code?: Parameters<typeof parkedWords>[0]; readonly reason: string } | null }) {
  const cell = useScene((s) => s.cells[gate.ticketId] ?? null);
  const { client } = useSource();
  const answered = cell ? cell.reviews.filter((r) => r.humanApproval || r.humanSentBack).length : 0;
  // Re-render when a name arrives; ask the observer for them while this pane shows the gate.
  useApprovers(client, cell ? cell.ticketId : null, answered);
  const all = cell ? answersOf(cell) : [];
  // The answer this gate stands for: its round's, else (still open) none.
  const current = review ? (all.filter((a) => a.round === review.round).at(-1) ?? null) : (all.at(-1) ?? null);
  const open = gate.state === "waiting" || gate.state === "open";
  const now = open ? null : current;
  const earlier = all.filter((a) => a !== now);
  const roundOf = (round: number, at: number) => (cell ? roundAt(cell, round, at) : round);
  const parked = attention ? parkedWords(attention.code) : null;
  return (
    <Section title="The approver">
      {now ? (
        // An approval is success, never an alarm (STYLE_GUIDE 3: "A person approved it"): the person's glyph stays as the cue that a
        // person answered, on the success tone. A send-back keeps the person's tone: it is a person's word, not a failure.
        <div
          className={`flex items-start gap-3 rounded-sm border px-3 py-2 ${now.sentBack ? "border-factory-human bg-factory-human-soft" : "border-success-line bg-success-soft"}`}
          data-approver={now.sentBack ? "sent-back" : "approved"}
        >
          <GateGlyphSmall kind="human" size={24} state={now.sentBack ? "failed" : "succeeded"} />
          <div className="min-w-0">
            <p className="text-body-sm font-semibold text-ink" data-approver-name="">
              {now.sentBack ? "Sent back by " : "Approved by "}
              {personWords(now.by)}
            </p>
            {/* When is the header's "Finished" time: not repeated here. */}
            {/* Where a send-back went is the header's verdict ("Sent back to the build station"): not repeated here. */}
            <Note answer={now} />
          </div>
        </div>
      ) : (
        <p className="text-body-sm text-ink-muted">
          {/* The header already says it waits for a person, and since when: only what it adds. */}
          {parked ? `${parked[0]!.toUpperCase()}${parked.slice(1).replace(/\.$/, "")}. ` : null}
          No answer yet. Nothing moves until a person approves this change or sends it back.
        </p>
      )}
      {review?.humanApprovalReasons.length ? (
        <div className="mt-3">
          <p className="text-caption text-ink-subtle">Why a person must approve</p>
          <ul className="mt-0.5 list-disc pl-4 text-body-sm text-ink-muted">
            {review.humanApprovalReasons.map((r) => (
              <li key={r}>{r}</li>
            ))}
          </ul>
        </div>
      ) : null}
      {earlier.length ? (
        <div className="mt-3">
          <p className="text-caption text-ink-subtle">{earlier.length > 1 ? "Earlier answers, oldest first" : "Earlier answer"}</p>
          <ol className="mt-1 flex flex-col gap-2">
            {earlier.map((a) => (
              <li key={`${a.round}-${a.at}`} className="text-body-sm">
                <p className="text-ink">
                  {a.sentBack ? "Sent back by " : "Approved by "}
                  {personWords(a.by)}, round {roundOf(a.round, a.at)}, <When t={a.at} inline age={false} />
                </p>
                <Note answer={a} />
              </li>
            ))}
          </ol>
        </div>
      ) : null}
    </Section>
  );
}
