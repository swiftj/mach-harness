/**
 * An epic's scope in the app (0.52.0): the two optional things a product manager records for an epic (who sees a
 * difference, and what they would show), MACH's scope notes, moving a slice to another epic and splitting an epic.
 * Pure: the unit tests import this file directly. Whether an epic is scoped too broadly is MACH's to say; nothing here
 * judges it, and every sentence MACH gives (a scope note, a move warning, a note, a warning after the act) is shown as
 * written.
 */
import type { EpicSplit, OperationArgs, SliceMove, SliceMoveToEpic, Status, StatusEpicRow, StatusSliceRow } from "@mach/ui/api";

/** The labels of the two optional fields, the same on the form, the epic and the split. */
export const FOR_LABEL = "Who sees a difference when this is done?";
export const DEMO_LABEL = "What would you show when it is done?";

export interface ScopeValues {
  for: string;
  demo: string;
}

/** What the form starts from: the epic's values, or nothing. */
export function scopeValuesOf(epic: Pick<StatusEpicRow, "for" | "demo"> | null | undefined): ScopeValues {
  return { for: epic?.for ?? "", demo: epic?.demo ?? "" };
}

/**
 * The `for` and `demo` arguments. Adding (no `was`): each sent only when written. Editing: each sent only when it
 * changed, and an emptied field is sent as "" so MACH clears it.
 */
export function scopeArgs(values: ScopeValues, was?: ScopeValues | null): { for?: string; demo?: string } {
  const next = { for: values.for.trim(), demo: values.demo.trim() };
  const out: { for?: string; demo?: string } = {};
  for (const key of ["for", "demo"] as const) {
    if (was) {
      if (next[key] !== was[key].trim()) out[key] = next[key];
    } else if (next[key]) {
      out[key] = next[key];
    }
  }
  return out;
}

/** The arguments of epic.add from the form. */
export function epicAddArgs(title: string, criteria: string[], scope: ScopeValues): OperationArgs<"epic.add"> {
  return { title: title.trim(), criterion: cleanCriteria(criteria), ...scopeArgs(scope) };
}

/** The arguments of epic.set from the form: only what changed. */
export function epicSetArgs(
  epic: Pick<StatusEpicRow, "epic_id" | "title" | "for" | "demo">,
  form: { title: string; criteria: string[] | null; scope: ScopeValues },
): OperationArgs<"epic.set"> {
  return {
    epic_id: epic.epic_id,
    ...(form.title.trim() !== epic.title ? { title: form.title.trim() } : {}),
    ...(form.criteria ? { criterion: cleanCriteria(form.criteria) } : {}),
    ...scopeArgs(form.scope, scopeValuesOf(epic)),
  };
}

export const cleanCriteria = (criteria: string[]) => criteria.map((c) => c.trim()).filter(Boolean);

/** MACH's scope notes on an epic or a slice; none from an older engine. */
export const scopeNotesOf = (row: { scope_notes?: string[] | null } | null | undefined): string[] => row?.scope_notes?.filter(Boolean) ?? [];

/** The epic's two recorded answers, each with its label, in the form's order; only those that are set. */
export function scopeFacts(epic: Pick<StatusEpicRow, "for" | "demo">): Array<{ label: string; text: string }> {
  return [
    { label: FOR_LABEL, text: epic.for ?? "" },
    { label: DEMO_LABEL, text: epic.demo ?? "" },
  ].filter((fact) => fact.text.trim() !== "");
}

/* ── Moving a slice to another epic ─────────────────────────────────────── */

/** The epics a slice can move to: open ones other than its own, in the project's order. */
export function moveTargets(status: Pick<Status, "epics">, slice: Pick<StatusSliceRow, "epic_id">): StatusEpicRow[] {
  return status.epics.filter((epic) => epic.status === "open" && epic.epic_id !== slice.epic_id);
}

/** What MACH says before this slice moves to another epic; null when nothing applies (or the engine is older). */
export const moveWarningOf = (slice: Pick<StatusSliceRow, "move_warning"> | null | undefined): string | null => slice?.move_warning?.trim() ? slice.move_warning : null;

/** The arguments of slice.move to another epic: last in that epic. */
export function moveToEpicArgs(sliceId: string, toEpic: string): OperationArgs<"slice.move"> {
  return { slice_id: sliceId, to_epic: toEpic };
}

/** Whether a slice.move answer is a move to another epic. */
export const isMoveToEpic = (result: SliceMove | SliceMoveToEpic): result is SliceMoveToEpic => "from_epic" in result;

/**
 * What MACH said after a move or a split, in its words and in this order: the note, each warning, then (a move) the
 * Jira note. `more` is whether anything beyond the note was said, so the screen shows it where it stays readable.
 */
export function actWords(result: Pick<SliceMoveToEpic, "note" | "warned"> & { jira?: SliceMoveToEpic["jira"]; scope_notes?: string[] }): {
  note: string;
  warned: string[];
  jira: string | null;
  scopeNotes: string[];
  more: boolean;
} {
  const warned = (result.warned ?? []).filter(Boolean);
  const jira = result.jira?.note?.trim() ? result.jira.note : null;
  const scopeNotes = (result.scope_notes ?? []).filter(Boolean);
  return { note: result.note, warned, jira, scopeNotes, more: warned.length > 0 || jira !== null || scopeNotes.length > 0 };
}

/* ── Splitting an epic ──────────────────────────────────────────────────── */

export interface SplitForm {
  title: string;
  criteria: string[];
  scope: ScopeValues;
  /** The slices ticked, in the epic's order. */
  slices: string[];
}

/** What is missing before a split can be asked for, in words that say what to do. Empty when nothing is. */
export function splitProblems(form: SplitForm): { title?: string; slices?: string } {
  return {
    ...(form.title.trim() ? {} : { title: "Give the new epic a title a stakeholder would recognise." }),
    ...(form.slices.length ? {} : { slices: "Tick at least one slice to move to the new epic." }),
  };
}

/** The arguments of epic.split. Criteria, `for` and `demo` only when written. */
export function splitArgs(epicId: string, form: SplitForm): OperationArgs<"epic.split"> {
  const criteria = cleanCriteria(form.criteria);
  return {
    epic_id: epicId,
    title: form.title.trim(),
    ...(criteria.length ? { criterion: criteria } : {}),
    ...scopeArgs(form.scope),
    slice: [...form.slices],
  };
}

/** The slices of an epic that a split can move, in the epic's order where status gives one. */
export function slicesOfEpic(status: Pick<Status, "slices" | "order">, epicId: string): StatusSliceRow[] {
  const mine = status.slices.filter((s) => s.epic_id === epicId);
  const order = status.order?.find((o) => o.epic_id === epicId)?.slices.map((s) => s.slice_id) ?? [];
  const at = (id: string) => {
    const i = order.indexOf(id);
    return i < 0 ? order.length : i;
  };
  return [...mine].sort((a, b) => at(a.slice_id) - at(b.slice_id));
}

/** The warning MACH gives for each ticked slice that has one, in the order ticked slices appear. */
export function splitWarnings(slices: StatusSliceRow[], ticked: string[]): Array<{ sliceId: string; title: string; warning: string }> {
  return slices
    .filter((s) => ticked.includes(s.slice_id))
    .map((s) => ({ sliceId: s.slice_id, title: s.title, warning: moveWarningOf(s) }))
    .filter((w): w is { sliceId: string; title: string; warning: string } => w.warning !== null);
}

/** The toast's title after a split: the act's own words, past tense. */
export const splitTitle = (result: Pick<EpicSplit, "epic" | "from_epic">) => `Split ${result.from_epic.epic_id} into ${result.epic.epic_id}`;
