import { Info } from "lucide-react";
import { cn } from "@mach/ui";
import { scopeFacts } from "../features/vision/scope";
import type { StatusEpicRow } from "@mach/ui/api";

/**
 * MACH's scope notes on an epic or a slice (0.52.0), in its own words: a quiet line of information under the title,
 * never a refusal and never a dialog. Nothing is shown when there are none.
 */
export function ScopeNotes({ notes, className }: { notes: string[]; className?: string }) {
  if (!notes.length) return null;
  return (
    <ul aria-label="Notes from MACH on the scope" className={cn("flex max-w-reading flex-col gap-1", className)}>
      {notes.map((note) => (
        <li key={note} className="flex items-start gap-2 text-body-sm text-ink-muted">
          <Info aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-info-ink" />
          <span className="min-w-0 whitespace-pre-line">{note}</span>
        </li>
      ))}
    </ul>
  );
}

/** The epic's two recorded answers, each under its question, when set. */
export function ScopeFacts({ epic, className }: { epic: Pick<StatusEpicRow, "for" | "demo">; className?: string }) {
  const facts = scopeFacts(epic);
  if (!facts.length) return null;
  return (
    <dl className={cn("flex max-w-reading flex-col gap-2", className)}>
      {facts.map((fact) => (
        <div key={fact.label} className="flex flex-col gap-0.5">
          <dt className="text-caption text-ink-subtle">{fact.label}</dt>
          <dd className="whitespace-pre-line break-words text-body-sm text-ink">{fact.text}</dd>
        </div>
      ))}
    </dl>
  );
}
