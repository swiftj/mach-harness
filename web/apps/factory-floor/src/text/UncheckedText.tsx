/**
 * The one component that renders `UncheckedText` (M6_5_SECURITY.md 6 B), in Analytics and in the
 * inspector and the Line: React text nodes only (C1), truncated to the field's limit with the
 * full words on explicit expansion only (C2). It never builds a `title` or an `aria-label` from the
 * words (C1) and never puts them anywhere else (C4). Such text is never a label, a button, a link
 * or markup. It carries no visible label of its own (the owner's decision of 2026-11-29: a note
 * saying it was not checked for names told a person nothing).
 */
import { useState } from "react";
import { uncheckedView, type UncheckedText as Unchecked } from "./unchecked";

export interface UncheckedTextProps {
  readonly text: Unchecked | null;
  /** Characters to show at most (never more than the field's own limit). */
  readonly max?: number;
  /**
   * Offer "Show all" when truncated (default). Off inside a link or button, where a second control is
   * not allowed: the truncated words stand, and the full words are on the entity's own inspector.
   */
  readonly expandable?: boolean;
  readonly className?: string;
}

export function UncheckedText({ text, max, expandable = true, className }: UncheckedTextProps) {
  const [open, setOpen] = useState(false);
  if (!text) return null;
  const v = uncheckedView(text, max !== undefined ? { max } : {});
  return (
    <span className={className} data-unchecked-text="">
      <span>{open ? v.full : v.shown}</span>
      {v.truncated && expandable ? (
        <button type="button" className="ml-1 underline" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
          {open ? "Show less" : "Show all"}
        </button>
      ) : null}
    </span>
  );
}
