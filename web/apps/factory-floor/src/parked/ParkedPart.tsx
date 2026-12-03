/**
 * A ticket a person parked (0.37.0), as every pane says it: who parked it, by the name MACH recorded, when,
 * and their reason in their own words, set as an attributed quotation (STYLE_GUIDE 1.3, principle 4: other
 * people's words are quotations). The name and the words come from the ticket's own reply (sim/people.ts,
 * learned by src/live/people.ts); the moment from its records. Nothing here moves: a parked ticket is still.
 */
import type { ParkingNow } from "../sim";
import { useSource } from "../shell/source/context";
import { useParked } from "../live/people";
import { personWords } from "../sim";
import { unchecked } from "../text/unchecked";
import { UncheckedText } from "../text/UncheckedText";
import { When } from "../shell/When";

/** Characters of the person's words shown before "Show all" (MACH keeps at most 2,000). */
const WHY_MAX = 600;

/** "Parked by Dana Smith", or "Parked by a person" when no name is recorded. */
export function parkedByWords(p: Pick<ParkingNow, "by">): string {
  return `Parked by ${personWords(p.by)}`;
}

export function ParkedPart({ ticketId, parking }: { ticketId: string; parking: ParkingNow }) {
  const { client } = useSource();
  // Ask the observer who parked it and why while this pane shows it; re-render when the answer arrives.
  useParked(client, ticketId, parking.at);
  const why = parking.why ? unchecked(parking.why, "parked why", 2000) : null;
  const mach = !why && parking.machSentence ? unchecked(parking.machSentence, "parked summary", 1000) : null;
  return (
    <div className="rounded-sm border border-line-strong bg-surface px-3 py-2" data-parked="">
      <p className="text-body-sm font-semibold text-ink" data-parked-by="">
        {parkedByWords(parking)}
        {parking.at !== null ? (
          <span className="font-normal text-ink-muted">
            {", "}
            <When t={parking.at} inline />
          </span>
        ) : null}
        {parking.via === "floor" ? <span className="font-normal text-ink-muted">, from the Factory Floor</span> : parking.via === "terminal" ? <span className="font-normal text-ink-muted">, in Claude Code</span> : null}
      </p>
      {why ? (
        <blockquote className="mt-1 border-l-2 border-line-strong pl-2 text-body-sm italic text-ink" data-parked-why="">
          <UncheckedText text={why} max={WHY_MAX} />
        </blockquote>
      ) : mach ? (
        // MACH's own sentence names the person and quotes their words: shown as theirs.
        <blockquote className="mt-1 border-l-2 border-line-strong pl-2 text-body-sm italic text-ink" data-parked-why="">
          <UncheckedText text={mach} />
        </blockquote>
      ) : (
        <p className="mt-0.5 text-body-sm text-ink-muted">Their reason is kept with the ticket; /mach explain in Claude Code shows it.</p>
      )}
    </div>
  );
}
