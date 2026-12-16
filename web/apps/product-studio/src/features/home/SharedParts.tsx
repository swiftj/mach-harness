import { Info } from "lucide-react";
import { StateGlyph, StatusPill, cn } from "@mach/ui";
import { sharedStates, type SharedStateKey } from "./sharing";

/** A slice's shared draft, as pills: "Shared as a draft" (dashed: not approved), "Changed since shared". */
export function SharedPills({ pills, size = "sm" }: { pills: SharedStateKey[]; size?: "sm" | "md" }) {
  return (
    <>
      {pills.map((key) => {
        const d = sharedStates[key];
        return (
          <StatusPill key={key} tone={d.tone} size={size} icon={<StateGlyph shape={d.glyph} />} title={d.description} className={cn(d.dashed && "border-dashed")}>
            {d.label}
          </StatusPill>
        );
      })}
    </>
  );
}

/**
 * MACH's sentences about sharing and assigning (a draft taken off GitHub, GitHub not taking an assignment), each as
 * written: quiet lines of information, never a refusal and never a dialog. Nothing is shown when there are none.
 */
export function SharingNotes({ notes, className }: { notes: string[]; className?: string }) {
  if (!notes.length) return null;
  return (
    <ul aria-label="Notes from MACH on sharing" className={cn("flex max-w-reading flex-col gap-1", className)}>
      {notes.map((note) => (
        <li key={note} className="flex items-start gap-2 text-caption text-ink-muted">
          <Info aria-hidden="true" className="mt-px size-3.5 shrink-0 text-info-ink" />
          <span className="min-w-0 whitespace-pre-line break-words">{note}</span>
        </li>
      ))}
    </ul>
  );
}
