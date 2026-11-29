/**
 * Prose the observer has not checked for names, in the inspector and the Line (M6.6, I-05;
 * M6_5_SECURITY.md 6 B, rules C1 and C2). Every field the session's `display_policy.free_text` names
 * (`text/fields.ts`) is printed only through these components, which hand it to the one shared
 * `UncheckedText`: plain text, cut to the field's limit, never a label, a button, a link or markup.
 * `test/free-text-inspectors.test.mjs` fails if an anatomy prints such a field any other way.
 */
import type { LogEntry } from "../../sim";
import { describeEntry } from "../../sim";
import { recordedFileSentence } from "../../text/files";
import { containField, FREE_TEXT, kindHasFreeText, valuesAt, freeTextFieldsOf, type FreeTextKind } from "../../text/fields";
import { unchecked, type DisplayPolicy } from "../../text/unchecked";
import { UncheckedText } from "../../text/UncheckedText";
import { useDisplayPolicy } from "../displayPolicy";
import { usePeopleVersion } from "../../live/people";

export { FREE_TEXT, type FreeTextKind } from "../../text/fields";

/**
 * One prose value. `expandable={false}` inside a link or button (no nested control); the full words
 * are on the entity's own inspector.
 */
export function FreeText({ field, text, expandable = true, className }: { field: FreeTextKind; text: string | null | undefined; expandable?: boolean; className?: string }) {
  const policy = useDisplayPolicy();
  const f = FREE_TEXT[field];
  const contained = containField(policy, f.kind, f.path, text);
  if (!contained) return null;
  return <UncheckedText text={contained} expandable={expandable} {...(className ? { className } : {})} />;
}

/** Characters an event's sentence keeps when it quotes prose: its longest field and room for the sentence around it. */
const SENTENCE_ROOM = 120;

/** Whether an entry's sentence (`describeEntry`) quotes a prose field: its kind has one and the event holds a value there. */
export function quotesFreeText(policy: DisplayPolicy, entry: LogEntry, words?: string): boolean {
  const kind = entry.event.type;
  if (!kindHasFreeText(policy, kind)) return false;
  // With the sentence: only when it actually carries one of those values (a sentence that counts them quotes none).
  return freeTextFieldsOf(policy).some((f) => f.kind === kind && valuesAt(entry.event, f.path).some((v) => words === undefined || words.includes(v.trim().slice(0, 24))));
}

/**
 * A sentence in a list that is all one ticket's (the Evidence Tracker's records): without "6: " in
 * front of every row, its first letter upper case. Any other sentence as it is.
 */
export function withoutTicket(words: string, ticket: string | undefined): string {
  if (!ticket || !words.startsWith(`${ticket}: `)) return words;
  const rest = words.slice(ticket.length + 2);
  // A word starts it with a capital; a file name or a label ("spec.json written") stays as it was written.
  return !rest ? words : /^[a-z]+\s/.test(rest) ? rest[0]!.toUpperCase() + rest.slice(1) : rest;
}

/**
 * An event in words. A sentence that quotes prose (a finding's title, a reason, a wait) is contained
 * as a whole, at its fields' limit plus room for the sentence; any other is MACH's own words. A
 * person's answer at the approval gate names them once their name arrives (src/live/people.ts).
 */
export function EventWords({ entry, ticket }: { entry: LogEntry; ticket?: string }) {
  const policy = useDisplayPolicy();
  usePeopleVersion();
  // A file MACH recorded is named by what it is, never by its path in the ticket's folder.
  const words = withoutTicket(recordedFileSentence(entry.event as Parameters<typeof recordedFileSentence>[0]) ?? describeEntry(entry), ticket);
  if (!quotesFreeText(policy, entry, words)) return <>{words}</>;
  const kind = entry.event.type;
  const max = Math.max(...freeTextFieldsOf(policy).filter((f) => f.kind === kind).map((f) => f.max)) + SENTENCE_ROOM;
  return <UncheckedText text={unchecked(words, `${kind} (described)`, max)} />;
}

/**
 * A sentence already made from an event of `kind` (a landmark's title, a significant moment): contained
 * when that kind carries a prose field, MACH's own words otherwise. `kind` null: the simulation's own
 * storyboard words.
 */
export function KindWords({ kind, text }: { kind: string | null; text: string }) {
  const policy = useDisplayPolicy();
  if (!kind || !kindHasFreeText(policy, kind)) return <>{text}</>;
  const max = Math.max(...freeTextFieldsOf(policy).filter((f) => f.kind === kind).map((f) => f.max)) + SENTENCE_ROOM;
  return <UncheckedText text={unchecked(text, `${kind} (described)`, max)} />;
}
