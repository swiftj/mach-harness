/**
 * "Everything recorded for this ticket": every record behind a ticket, newest first, inside the
 * Evidence Tracker as one section closed by default. Each row says what happened in words (sim/human.ts:
 * never a raw event type, gate or code) and when. Only the rows in view are drawn, so a ticket with
 * hundreds of records opens at once.
 */
import { useId, useMemo, useState, type UIEvent } from "react";
import { ChevronRight } from "lucide-react";
import { cn } from "@mach/ui";
import { eventTitle, ref, type LogEntry } from "../sim";
import { useEntityEvents } from "../shell/inspector/parts";
import { EventWords } from "../shell/inspector/FreeText";
import { When } from "../shell/When";

/** One row's height in CSS px, and the list's own height: rows outside it are not drawn. */
export const RECORDED_ROW = 56;
const RECORDED_VIEW = 392;
/** Rows drawn above and below the visible ones, so a quick scroll never shows a gap. */
const OVERSCAN = 6;

/** The rows to draw for a list scrolled to `top`: first and last index (exclusive). */
export function windowOf(count: number, top: number, row = RECORDED_ROW, view = RECORDED_VIEW, overscan = OVERSCAN): { readonly first: number; readonly last: number } {
  const first = Math.max(0, Math.floor(top / row) - overscan);
  const last = Math.min(count, Math.ceil((top + view) / row) + overscan);
  return { first, last: Math.max(first, last) };
}

export function RecordedForTicket({ ticket }: { ticket: string }) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const entity = useMemo(() => ref.cell(ticket), [ticket]);
  const { all, happened } = useEntityEvents(entity);
  return (
    <section className="rounded-sm border border-line" data-evidence-recorded={happened}>
      <h3 className="text-body-sm">
        <button
          type="button"
          aria-expanded={open}
          aria-controls={id}
          onClick={() => setOpen((v) => !v)}
          className="flex w-full items-center gap-2 rounded-sm px-3 py-2 text-left font-semibold text-ink hover:bg-surface-sunken"
        >
          <ChevronRight aria-hidden="true" className={cn("size-4 shrink-0 text-ink-subtle transition-transform", open && "rotate-90")} />
          Everything recorded for this ticket
          <span className="ml-auto font-normal text-caption text-ink-subtle tabular">
            {happened} {happened === 1 ? "record" : "records"}
          </span>
        </button>
      </h3>
      <div id={id} hidden={!open}>
        {open ? <RecordedList entries={all} happened={happened} ticket={ticket} /> : null}
      </div>
    </section>
  );
}

function RecordedList({ entries, happened, ticket }: { entries: readonly LogEntry[]; happened: number; ticket: string }) {
  // Newest first.
  const rows = useMemo(() => entries.slice(0, happened).reverse(), [entries, happened]);
  const [top, setTop] = useState(0);
  if (rows.length === 0) return <p className="border-t border-line px-3 py-2 text-body-sm text-ink-muted">Nothing is recorded for this ticket yet.</p>;
  const { first, last } = windowOf(rows.length, top);
  const height = Math.min(RECORDED_VIEW, rows.length * RECORDED_ROW);
  return (
    <div
      className="overflow-y-auto overscroll-contain border-t border-line"
      style={{ height }}
      onScroll={(e: UIEvent<HTMLDivElement>) => setTop(e.currentTarget.scrollTop)}
      // A scrolling list must be reachable by keyboard to scroll it (WCAG 2.1.1).
      // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
      tabIndex={0}
      role="region"
      aria-label="Everything recorded for this ticket, newest first"
    >
      <ol className="relative" style={{ height: rows.length * RECORDED_ROW }}>
        {rows.slice(first, last).map((entry, i) => (
          <li
            key={entry.id}
            aria-posinset={first + i + 1}
            aria-setsize={rows.length}
            className="absolute inset-x-0 flex flex-col justify-center border-b border-line px-3"
            style={{ top: (first + i) * RECORDED_ROW, height: RECORDED_ROW }}
          >
            <p className="flex items-baseline gap-2 text-body-sm">
              <span className="min-w-0 truncate font-semibold text-ink">{eventTitle(entry.event as { type: string; data?: unknown })}</span>
              <span className="ml-auto shrink-0 text-caption text-ink-subtle">
                {/* A moment on its own, not inside a sentence: "Today 14:53:26". */}
                <When t={entry.t} precision="second" />
              </span>
            </p>
            <p className="truncate text-caption text-ink-muted">
              <EventWords entry={entry} ticket={ticket} />
            </p>
          </li>
        ))}
      </ol>
    </div>
  );
}
