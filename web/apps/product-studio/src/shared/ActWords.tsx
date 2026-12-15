import { TriangleAlert } from "lucide-react";
import { Text } from "@mach/ui";
import type { actWords } from "../features/vision/scope";
import { ScopeNotes } from "./ScopeNotes";

/**
 * What MACH said after moving a slice to another epic or splitting an epic, each sentence as written: its note, then
 * each warning, then the Jira note and any scope notes. Nothing here is a refusal: the act went through.
 */
export function ActWords({ words }: { words: ReturnType<typeof actWords> }) {
  return (
    <div className="flex flex-col gap-3">
      <Text size="body-sm" className="max-w-reading whitespace-pre-line">
        {words.note}
      </Text>
      {words.warned.length ? (
        <ul aria-label="Warnings from MACH" className="flex flex-col gap-1.5 rounded-md border border-warning-line bg-warning-soft px-4 py-3">
          {words.warned.map((warning) => (
            <li key={warning} className="flex items-start gap-2 text-body-sm text-ink">
              <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warning-ink" />
              <span className="min-w-0 whitespace-pre-line">{warning}</span>
            </li>
          ))}
        </ul>
      ) : null}
      {words.jira ? (
        <div className="flex flex-col gap-0.5">
          <Text size="body-sm" weight="semibold">
            Jira
          </Text>
          <Text size="body-sm" tone="muted" className="max-w-reading whitespace-pre-line">
            {words.jira}
          </Text>
        </div>
      ) : null}
      <ScopeNotes notes={words.scopeNotes} />
    </div>
  );
}
