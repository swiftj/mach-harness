/**
 * A review after a ticket landed (0.51.0). A person who looks at a merged or closed ticket and finds something
 * wrong with what landed can send it back to its builder from its inspector, with their reason, the review on its
 * pull request, or both. MACH lists such tickets apart (`landed` in `decide --json`): nothing waits for a person on
 * them, so this is a quiet section, never a warning, and it adds nothing to "Needs you". A ticket MACH does not list
 * (one cleaned up before 0.51.0, with no way back kept) shows nothing here.
 *
 * After the decision is recorded the ticket leaves MACH's list; the section stays to show MACH's own `now` sentence
 * for as long as the decision's outcome is kept.
 */
import { useState, type ReactNode } from "react";
import { Section } from "../shell/inspector/parts";
import { useNeeds } from "./context";
import { DecidePanel, OutcomeLine } from "./Decide";

/** The section's title. */
export const LANDED_TITLE = "A review after it landed";

/** `frame` draws the titled section the way the pane it sits in does (the Line's panel has its own); the inspector's by default. */
export function LandedPart({ ticketId, frame }: { ticketId: string; frame?: (title: string, children: ReactNode) => ReactNode }) {
  const framed = frame ?? ((title: string, children: ReactNode) => <Section title={title}>{children}</Section>);
  const needs = useNeeds();
  const need = needs.landed(ticketId);
  // Whether this pane has offered it: kept from an earlier render, so the outcome is shown once the list drops it.
  const [seen, setSeen] = useState(false);
  if (need && !seen) setSeen(true);
  const outcome = needs.outcomes[ticketId];
  if (!need) {
    // Sent back from here: MACH's own sentence of what happens now, until the records catch up.
    if (!seen || !outcome) return null;
    return framed(
      LANDED_TITLE,
      <div data-landed={ticketId}>
        <OutcomeLine outcome={outcome} ticket={ticketId} />
      </div>,
    );
  }
  const option = need.options.find((o) => o.canDo);
  // MACH's own sentence of what sending it back does is shown with the open choice: not said twice.
  return framed(
    LANDED_TITLE,
    <div data-landed={ticketId}>
      <DecidePanel key={need.ticketId} ticket={need} compact open={option?.key} said={[need.summary]} />
    </div>,
  );
}
