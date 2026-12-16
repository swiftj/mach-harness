/**
 * The plan shared with the team before anything is ready (0.53.0), in the app: what the home screen says about it and
 * which acts it offers for the project, an epic and a slice. Pure: the unit tests import this file directly.
 *
 * MACH decides everything here: what is only on this computer (`status.not_shared`), what a slice's shared draft is
 * (`github.shared`), who is refining it (`assigned_to`), and every sentence (a note, a warning, a problem). This file
 * only maps what MACH reported to words and buttons; the sentences MACH wrote are shown as written.
 */
import type { OperationArgs, Refresh, SharePreview, ShareResult, SliceGithub, Status, StatusEpicRow, StatusSliceRow } from "@mach/ui/api";
import type { GlyphShape, Tone } from "@mach/ui";

/* ── Words ─────────────────────────────────────────────────────────────── */

export const SHARE_LABEL = "Share with your team";
export const SHARE_AGAIN_LABEL = "Share again";
export const SHARE_EPIC_LABEL = "Share this epic";
export const UNSHARE_LABEL = "Take off GitHub";
export const ASSIGN_ME_LABEL = "Assign to me";
export const ASSIGN_SOMEONE_LABEL = "Assign to someone";
export const UNASSIGN_LABEL = "Unassign";
export const PLACEHOLDERS_LABEL = "Make placeholders from reserved numbers";
export const EPIC_SHARED = "Shared with your team";
export const EPIC_NOT_SHARED = "Only on this computer";

/** A state of a slice's shared draft, shown as a pill: a word, a shape and a tone, as every state is. */
export interface SharedState {
  label: string;
  description: string;
  tone: Tone;
  glyph: GlyphShape;
  /** Dashed: unsettled. A shared draft is not approved, and the builders leave it alone. */
  dashed: boolean;
}

export const sharedStates = {
  shared: {
    label: "Shared as a draft",
    description: "On GitHub for your team to see and refine. It is not ready, and the builders leave it alone.",
    tone: "info",
    glyph: "open",
    dashed: true,
  },
  changed: {
    label: "Changed since shared",
    description: "You changed it here after you shared it. Share it again so your team sees this version.",
    tone: "neutral",
    glyph: "superseded",
    dashed: false,
  },
} as const satisfies Record<string, SharedState>;

export type SharedStateKey = keyof typeof sharedStates;

/* ── The project ───────────────────────────────────────────────────────── */

/** MACH's one sentence about what is only on this computer, when anything is; null otherwise. */
export function notSharedLine(status: Pick<Status, "not_shared">): string | null {
  const found = status.not_shared;
  if (!found || (!found.epics.length && !found.slices.length)) return null;
  return found.note ?? null;
}

/* ── An epic ───────────────────────────────────────────────────────────── */

export interface EpicSharing {
  /** Whether the epic is on GitHub, in words; null for an older MACH that does not say. */
  label: string | null;
  shared: boolean;
  /** "Share this epic": the epic, or one of its slices, is only on this computer (MACH's list). */
  offerShare: boolean;
  /** Who its slices are assigned to, by GitHub login: data, shown plain. */
  assigned: Array<{ login: string; count: number }>;
}

export function epicSharing(epic: StatusEpicRow, status: Pick<Status, "not_shared" | "slices">): EpicSharing {
  const found = status.not_shared;
  const slicesHere = new Set(status.slices.filter((s) => s.epic_id === epic.epic_id).map((s) => s.slice_id));
  const offerShare = Boolean(found && (found.epics.includes(epic.epic_id) || found.slices.some((id) => slicesHere.has(id))));
  const assigned = Object.entries(epic.assigned ?? {})
    .filter(([, count]) => count > 0)
    .map(([login, count]) => ({ login, count }))
    .sort((a, b) => a.login.localeCompare(b.login));
  const shared = epic.shared === true;
  return { label: epic.shared === undefined ? null : shared ? EPIC_SHARED : EPIC_NOT_SHARED, shared, offerShare, assigned };
}

/** "@ada-pm (1 slice), @ben-pm (2 slices)". */
export function assignedWords(assigned: EpicSharing["assigned"]): string {
  return assigned.map((a) => `@${a.login} (${a.count} ${a.count === 1 ? "slice" : "slices"})`).join(", ");
}

/* ── A slice ───────────────────────────────────────────────────────────── */

/** Saved for the builders, or replaced: neither is shared as a draft nor taken off GitHub from here. */
export function isPastDraft(slice: Pick<StatusSliceRow, "status" | "github">): boolean {
  return (
    slice.status === "approved_for_engineering" ||
    slice.status === "superseded" ||
    slice.github.saved !== null ||
    slice.github.state_label !== null
  );
}

/** A draft on GitHub now: shared, not taken off, and a draft (not a slice brought in from before Product Studio). */
export function isSharedDraft(github: Pick<SliceGithub, "shared">): boolean {
  const shared = github.shared;
  return Boolean(shared && shared.issue !== null && !shared.withdrawn && shared.stage === "proposed");
}

export interface SliceMenu {
  /** "Share with your team" for one only on this computer, "Share again" for one changed since shared; null otherwise. */
  share: typeof SHARE_LABEL | typeof SHARE_AGAIN_LABEL | null;
  unshare: boolean;
  assignMe: boolean;
  assignSomeone: boolean;
  unassign: boolean;
  /** Assigning a slice only on this computer shares it first: said beside "Assign to me". */
  assignShares: boolean;
}

export interface SliceSharing {
  pills: SharedStateKey[];
  /** Who is refining it, in words ("Assigned to @ben-pm"); null for nobody. The login is data, shown plain. */
  assigned: string | null;
  /** Quiet notes: a draft taken off GitHub, and MACH's sentence when GitHub would not take an assignment. */
  notes: string[];
  menu: SliceMenu;
}

/**
 * What the slice row shows and offers. `me` is the account signed in, when known (status with mine says it); `refresh`
 * holds MACH's own sentences for drafts taken off GitHub in this visit.
 */
export function sliceSharing(slice: StatusSliceRow, opts: { me?: string | null; refresh?: Refresh | null } = {}): SliceSharing {
  const github = slice.github;
  const shared = github.shared ?? null;
  const onGithub = isSharedDraft(github);
  const pills: SharedStateKey[] = [];
  if (onGithub) pills.push("shared");
  if (onGithub && shared?.unshared_changes) pills.push("changed");

  const login = slice.assigned_to ?? github.assigned_to ?? null;
  const me = opts.me ?? null;
  const assigned = login ? (me && login === me ? `Assigned to you (@${login})` : `Assigned to @${login}`) : null;

  const notes: string[] = [];
  if (shared?.withdrawn) notes.push(withdrawnWords(slice.slice_id, shared.withdrawn, opts.refresh ?? null));
  const problem = github.assignment?.problem;
  if (problem) notes.push(problem);

  const past = isPastDraft(slice);
  const share = past ? null : !onGithub ? SHARE_LABEL : shared?.unshared_changes ? SHARE_AGAIN_LABEL : null;
  const live = slice.status !== "superseded";
  return {
    pills,
    assigned,
    notes,
    menu: {
      share,
      unshare: onGithub && !past,
      assignMe: live && !(me && login === me),
      assignSomeone: live,
      unassign: live && login !== null,
      assignShares: !past && !onGithub,
    },
  };
}

/** MACH's sentence from this visit's refresh when it gave one; otherwise what the record says, in the app's words. */
export function withdrawnWords(sliceId: string, withdrawn: NonNullable<NonNullable<SliceGithub["shared"]>["withdrawn"]>, refresh: Refresh | null): string {
  const said = refresh?.joined?.withdrawn?.find((w) => w.slice_id === sliceId)?.words;
  if (said) return said;
  return withdrawn.by_you
    ? "You took this draft off GitHub. It stays here, only on this computer."
    : "The person who shared this draft took it off GitHub. Your copy stays here, only on this computer.";
}

/**
 * The slice's GitHub record as its pills should read it. A shared draft has never been approved, so MACH's
 * `changed_on_github` ("changed on GitHub after you approved it") cannot apply to it: MACH 0.53.0 sets it on every shared
 * draft after a refresh, and it is left out here until MACH stops doing so.
 */
export function pillsGithub(github: SliceGithub): SliceGithub {
  if (isSharedDraft(github) && !github.approved_by && github.changed_on_github) return { ...github, changed_on_github: false };
  return github;
}

/* ── Sharing ───────────────────────────────────────────────────────────── */

/** What one act of sharing covers: the whole plan, one epic or one slice. */
export type ShareScope = { kind: "plan" } | { kind: "epic"; epicId: string; title: string } | { kind: "slice"; sliceId: string; title: string; again: boolean };

export function shareArgs(scope: ShareScope): OperationArgs<"share.preview"> {
  if (scope.kind === "epic") return { epic_id: scope.epicId };
  if (scope.kind === "slice") return { slice_id: scope.sliceId };
  return {};
}

export function shareTitle(scope: ShareScope): string {
  if (scope.kind === "epic") return `Share ${scope.epicId}: ${scope.title} with your team?`;
  if (scope.kind === "slice") return scope.again ? `Share ${scope.sliceId} again?` : `Share ${scope.sliceId}: ${scope.title} with your team?`;
  return "Share your plan with your team?";
}

export const SHARE_DESCRIPTION =
  "What is not ready goes to GitHub as drafts your team can see and refine. Nothing is marked ready, and the builders leave the drafts alone.";

/** The preview's counts, one line each, from MACH's figures; nothing is counted here. */
export function previewCounts(preview: SharePreview): string[] {
  const lines: string[] = [];
  if (preview.project_made) lines.push("The project");
  if (preview.epics_made) lines.push(count(preview.epics_made, "epic", "epics"));
  if (preview.slices_made) lines.push(count(preview.slices_made, "slice", "slices"));
  if (preview.changed) lines.push(`${count(preview.changed, "shared draft", "shared drafts")} brought up to date`);
  return lines;
}

/** Nothing to write: the preview makes and changes nothing. */
export const nothingToShare = (preview: SharePreview) => preview.made === 0 && preview.changed === 0;

/**
 * The person's word to make more than 20 issues is their confirm in the dialog, after the preview said how many. Sent only
 * when MACH asked for it.
 */
export const confirmNeeded = (preview: SharePreview) => preview.needs_confirm || preview.made > 20;

/** What MACH said after sharing, for the dialog's last step or a toast: its note, then each warning and skipped slice. */
export function shareWords(result: ShareResult): { note: string; warned: string[]; more: boolean } {
  const warned = [...(result.shared ? (result.warned ?? []) : []), ...result.skipped.map((s) => `${s.slice_id}: ${s.reason}`)];
  return { note: result.note, warned, more: warned.length > 0 };
}

/* ── Assigning ─────────────────────────────────────────────────────────── */

/** The login as typed, without a leading "@" and spaces. Whether it is a login is MACH's to say. */
export function loginOf(typed: string): string {
  return typed.trim().replace(/^@+/, "").trim();
}

/* ── Placeholder slices ────────────────────────────────────────────────── */

/** "Reserved by SLICE-001, goes into EPIC-001": the spec named by its slice's ID (its file name starts with it). */
export function reservedByWords(row: { reserved_by: string; epic_id: string | null }): string {
  const by = /^(SLICE-\d{3,})/.exec(row.reserved_by)?.[1] ?? row.reserved_by;
  return `Reserved by ${by}${row.epic_id ? `, goes into ${row.epic_id}` : ""}`;
}

/* ── Mine ──────────────────────────────────────────────────────────────── */

/** The epics that hold one of the slices status with mine listed, each with those slices, in the home's order. */
export function mineByEpic(status: Pick<Status, "epics" | "slices">, mine: Pick<Status, "slices">): Array<{ epic: StatusEpicRow; slices: StatusSliceRow[] }> {
  const ids = new Set(mine.slices.map((s) => s.slice_id));
  return status.epics
    .map((epic) => ({ epic, slices: status.slices.filter((s) => s.epic_id === epic.epic_id && ids.has(s.slice_id)) }))
    .filter((group) => group.slices.length > 0);
}

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
