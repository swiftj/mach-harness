import { Check, Copy } from "lucide-react";
import { useEffect, useState } from "react";
import { cn } from "../lib/cn";

export interface CopyPathProps {
  /** The path, copied as it is. It is never shown unless the browser refuses the clipboard. */
  path: string;
  /** What the file is, for the button's accessible name ("the review findings, round 2"). */
  what: string;
  className?: string;
}

/**
 * A small "Copy path" control beside a file named in words. A file's path inside MACH's own folders is
 * not reader text: the screen names the file by what it is, and a person who wants to open it copies
 * the path here. The button says "Copied" for a moment, in words; when the browser refuses the
 * clipboard the path is shown, selectable, so it can still be copied by hand.
 */
export function CopyPath({ path, what, className }: CopyPathProps) {
  const [state, setState] = useState<"idle" | "copied" | "refused">("idle");
  useEffect(() => {
    if (state !== "copied") return;
    const t = window.setTimeout(() => setState("idle"), 2000);
    return () => window.clearTimeout(t);
  }, [state]);
  const copy = () => {
    const clip = typeof navigator !== "undefined" ? navigator.clipboard : undefined;
    if (!clip) {
      setState("refused");
      return;
    }
    clip.writeText(path).then(
      () => setState("copied"),
      () => setState("refused"),
    );
  };
  return (
    <span className={cn("inline-flex min-w-0 flex-wrap items-center gap-1.5 align-baseline", className)} data-copy-path="">
      <button
        type="button"
        onClick={copy}
        aria-label={`Copy the path of ${what}`}
        className="inline-flex h-6 shrink-0 items-center gap-1 rounded-xs border border-line-control bg-surface px-1.5 text-caption font-semibold text-ink hover:bg-surface-raised [&_svg]:size-3"
      >
        {state === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
        <span aria-live="polite">{state === "copied" ? "Copied" : "Copy path"}</span>
      </button>
      {state === "refused" ? (
        <code className="min-w-0 select-all break-all font-mono text-[12px] text-ink" translate="no">
          {path}
        </code>
      ) : null}
    </span>
  );
}
