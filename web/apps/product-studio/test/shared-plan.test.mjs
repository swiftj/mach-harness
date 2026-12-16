// Unit tests for the plan shared with the team before anything is ready (0.53.0, src/features/home/sharing.ts): what the
// home screen says about what is only on this computer, each epic and each slice, which acts it offers, the share
// preview, assigning and Mine, against the real `mach studio` answers in web/fixtures/scenarios/share.mjs.
// Run: pnpm --filter @mach/product-studio test
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  ASSIGN_ME_LABEL,
  ASSIGN_SOMEONE_LABEL,
  EPIC_NOT_SHARED,
  EPIC_SHARED,
  PLACEHOLDERS_LABEL,
  SHARE_AGAIN_LABEL,
  SHARE_DESCRIPTION,
  SHARE_EPIC_LABEL,
  SHARE_LABEL,
  UNASSIGN_LABEL,
  UNSHARE_LABEL,
  assignedWords,
  confirmNeeded,
  epicSharing,
  isPastDraft,
  loginOf,
  mineByEpic,
  notSharedLine,
  nothingToShare,
  previewCounts,
  reservedByWords,
  shareArgs,
  shareTitle,
  shareWords,
  sharedStates,
  sliceSharing,
  withdrawnWords,
} from "../src/features/home/sharing.ts";
import { routeFor, routeForHint } from "../src/api/nextActions.ts";

const run = (name) => JSON.parse(readFileSync(new URL(`../../../fixtures/${name}.json`, import.meta.url), "utf8"));
const fixture = (name) => run(name).data;
const source = (path) => readFileSync(new URL(`../src/${path}`, import.meta.url), "utf8");
const status = fixture("status.shared-plan");
const refresh = fixture("refresh.shared-withdrawn");
const epic = (id) => status.epics.find((e) => e.epic_id === id);
const slice = (id) => status.slices.find((s) => s.slice_id === id);

/* ── The project ───────────────────────────────────────────────────────── */

test("the line says MACH's own sentence while anything is only on this computer, and nothing otherwise", () => {
  assert.equal(notSharedLine(status), status.not_shared.note);
  assert.match(notSharedLine(status), /only on this computer/);
  assert.equal(notSharedLine(fixture("status.shared-nothing")), fixture("status.shared-nothing").not_shared.note);
  assert.equal(notSharedLine({ not_shared: { epics: [], slices: [], note: null } }), null);
  assert.equal(notSharedLine(fixture("status.on-github")), null, "an older MACH says nothing about sharing");
});

test("MACH's next step to share leads to the project home, where the dialog opens in place", () => {
  const action = status.next_actions.find((a) => a.kind === "share_plan");
  assert.ok(action, "MACH offers share_plan");
  assert.deepEqual(routeFor(action), { type: "navigate", to: "/", label: SHARE_LABEL });
  assert.match(source("features/home/HomeScreen.tsx"), /action\.kind === "share_plan"/);
});

test("a share that stopped part way carries the hint to share again", () => {
  const stopped = run("share.stopped");
  assert.equal(stopped.data, null);
  assert.deepEqual(stopped.hint, { kind: "share_stopped", target: null });
  assert.match(stopped.refused, /Share again to finish/);
  assert.deepEqual(routeForHint(stopped.hint), { type: "navigate", to: "/", label: SHARE_AGAIN_LABEL });
  assert.match(source("features/home/ShareDialog.tsx"), /hint\?\.kind === "share_stopped"/);
});

/* ── An epic ───────────────────────────────────────────────────────────── */

test("each epic says whether it is shared, and offers sharing while it or one of its slices is only here", () => {
  const shared = epicSharing(epic("EPIC-001"), status);
  assert.equal(shared.label, EPIC_SHARED);
  assert.equal(shared.offerShare, true, "SLICE-005, taken off GitHub by its author, is only on this computer again");
  const local = epicSharing(epic("EPIC-002"), status);
  assert.equal(local.label, EPIC_NOT_SHARED);
  assert.equal(local.offerShare, true);
  const after = { ...status, not_shared: { epics: ["EPIC-002"], slices: ["SLICE-006"], note: "x" } };
  assert.equal(epicSharing(epic("EPIC-001"), after).offerShare, false, "nothing of EPIC-001 left to share");
  assert.equal(epicSharing({ ...epic("EPIC-001"), shared: undefined }, status).label, null, "an older MACH says nothing");
});

test("who an epic's slices are assigned to is MACH's count, by login, shown plain", () => {
  const { assigned } = epicSharing(epic("EPIC-001"), status);
  assert.deepEqual(assigned, [
    { login: "ada-pm", count: 1 },
    { login: "ben-pm", count: 1 },
  ]);
  assert.equal(assignedWords(assigned), "@ada-pm (1 slice), @ben-pm (1 slice)");
  assert.equal(assignedWords([{ login: "ben-pm", count: 2 }]), "@ben-pm (2 slices)");
});

/* ── A slice ───────────────────────────────────────────────────────────── */

test("a ready slice is not a draft: no shared pill, nothing to share or take off GitHub", () => {
  const ready = sliceSharing(slice("SLICE-001"));
  assert.equal(isPastDraft(slice("SLICE-001")), true);
  assert.deepEqual(ready.pills, []);
  assert.equal(ready.menu.share, null);
  assert.equal(ready.menu.unshare, false);
});

test("a shared draft changed since shows both states and offers sharing again and taking it off GitHub", () => {
  const changed = sliceSharing(slice("SLICE-002"));
  assert.deepEqual(changed.pills, ["shared", "changed"]);
  assert.equal(changed.menu.share, SHARE_AGAIN_LABEL);
  assert.equal(changed.menu.unshare, true);
  const unchanged = sliceSharing(slice("SLICE-003"));
  assert.deepEqual(unchanged.pills, ["shared"]);
  assert.equal(unchanged.menu.share, null, "nothing new to share");
});

test("the shared state reads apart from Ready to build: its own word, a dashed ring and a dashed border", () => {
  assert.equal(sharedStates.shared.label, "Shared as a draft");
  assert.notEqual(sharedStates.shared.label, "Ready to build");
  assert.equal(sharedStates.shared.glyph, "open");
  assert.equal(sharedStates.shared.dashed, true);
  assert.equal(sharedStates.changed.label, "Changed since shared");
  for (const d of Object.values(sharedStates)) assert.ok(["neutral", "info", "success", "warning", "danger", "accent"].includes(d.tone), "an existing tone");
});

test("who is refining a slice is said with the login as data; the person's own is said as theirs", () => {
  const ben = sliceSharing(slice("SLICE-003"));
  assert.equal(ben.assigned, "Assigned to @ben-pm");
  assert.equal(ben.menu.unassign, true);
  assert.equal(ben.menu.assignMe, true);
  const mine = sliceSharing(slice("SLICE-004"), { me: "ada-pm" });
  assert.equal(mine.assigned, "Assigned to you (@ada-pm)");
  assert.equal(mine.menu.assignMe, false, "already the person's");
  assert.equal(sliceSharing(slice("SLICE-004")).menu.assignMe, true, "the account is not known until Mine is read");
  assert.equal(sliceSharing(slice("SLICE-006")).assigned, null);
  assert.equal(sliceSharing(slice("SLICE-006")).menu.unassign, false);
});

test("a draft its author took off GitHub is a quiet note in MACH's words, and can be shared again from here", () => {
  const withdrawn = sliceSharing(slice("SLICE-005"), { refresh });
  assert.deepEqual(withdrawn.pills, []);
  assert.deepEqual(withdrawn.notes, [refresh.joined.withdrawn[0].words]);
  assert.match(withdrawn.notes[0], /taken off GitHub by the person who shared it/);
  assert.equal(withdrawn.menu.share, SHARE_LABEL);
  assert.equal(withdrawn.menu.unshare, false);
  // Without this visit's refresh, the record alone, in the app's words.
  const w = slice("SLICE-005").github.shared.withdrawn;
  assert.match(withdrawnWords("SLICE-005", w, null), /only on this computer/);
  assert.match(withdrawnWords("SLICE-005", { ...w, by_you: true }, null), /^You took this draft off GitHub/);
});

test("a slice only on this computer offers sharing, and says assigning it shares it first", () => {
  const local = sliceSharing(slice("SLICE-006"));
  assert.equal(local.menu.share, SHARE_LABEL);
  assert.equal(local.menu.assignShares, true);
  assert.equal(local.menu.assignSomeone, true);
  assert.equal(sliceSharing(slice("SLICE-003")).menu.assignShares, false);
});

test("GitHub not taking an assignment is MACH's sentence, kept beside the slice", () => {
  const notTaken = fixture("slice.assign.not-taken");
  assert.equal(notTaken.on_github, false);
  const row = { ...slice("SLICE-004"), github: { ...slice("SLICE-004").github, assignment: { to: "nobody-here", at: null, on_github: false, problem: notTaken.problem } } };
  assert.deepEqual(sliceSharing(row).notes, [notTaken.problem]);
});

test("a shared draft never reads as changed on GitHub after an approval it never had", () => {
  // MACH's own answer says so: only a slice marked ready can have changed after its approval.
  for (const id of ["SLICE-002", "SLICE-003", "SLICE-004"]) assert.equal(slice(id).github.changed_on_github, false, id);
});

test("a draft its author took back keeps its number and is offered no renumbering", () => {
  const withdrawn = slice("SLICE-005");
  assert.ok(withdrawn.github.shared?.withdrawn, "MACH says it was withdrawn");
  assert.notEqual(withdrawn.github.number_taken, true);
  assert.equal((fixture("status.shared-plan").next_actions ?? []).some((a) => a.action === "renumber_slice"), false);
});

/* ── Sharing ───────────────────────────────────────────────────────────── */

test("the scope of a share becomes its arguments", () => {
  assert.deepEqual(shareArgs({ kind: "plan" }), {});
  assert.deepEqual(shareArgs({ kind: "epic", epicId: "EPIC-002", title: "Billing" }), { epic_id: "EPIC-002" });
  assert.deepEqual(shareArgs({ kind: "slice", sliceId: "SLICE-006", title: "Show the seat count", again: false }), { slice_id: "SLICE-006" });
});

test("the preview shows MACH's counts and sentence before anything is written", () => {
  const epicPreview = fixture("share.preview");
  assert.equal(epicPreview.shared, false);
  assert.deepEqual(previewCounts(epicPreview), ["3 slices"]);
  assert.match(epicPreview.note, /This makes 3 issues on GitHub/);
  assert.deepEqual(previewCounts(fixture("share.everything-preview")), ["1 epic", "2 slices"]);
  assert.deepEqual(previewCounts(fixture("share.preview-again")), ["1 shared draft brought up to date"]);
  assert.equal(nothingToShare(epicPreview), false);
  assert.equal(nothingToShare({ ...epicPreview, made: 0, changed: 0 }), true);
});

test("more than 20 new issues are made only on the person's confirm after the count", () => {
  assert.equal(confirmNeeded(fixture("share.preview")), false);
  assert.equal(confirmNeeded({ ...fixture("share.preview"), made: 21 }), true);
  assert.equal(confirmNeeded({ ...fixture("share.preview"), needs_confirm: true }), true);
});

test("what MACH said after sharing is shown as written; warnings and skipped slices keep the dialog open", () => {
  const written = fixture("share.epic");
  assert.deepEqual(shareWords(written), { note: written.note, warned: [], more: false });
  assert.match(written.note, /the builders leave them alone/);
  const warned = shareWords({ ...written, warned: ["A warning."], skipped: [{ slice_id: "SLICE-009", reason: "It is set aside." }] });
  assert.deepEqual(warned.warned, ["A warning.", "SLICE-009: It is set aside."]);
  assert.equal(warned.more, true);
});

test("dialog titles are questions naming the act and its object", () => {
  assert.equal(shareTitle({ kind: "plan" }), "Share your plan with your team?");
  assert.equal(shareTitle({ kind: "epic", epicId: "EPIC-002", title: "Billing" }), "Share EPIC-002: Billing with your team?");
  assert.equal(shareTitle({ kind: "slice", sliceId: "SLICE-002", title: "Remove a teammate", again: true }), "Share SLICE-002 again?");
});

/* ── Assigning, Mine, placeholders ─────────────────────────────────────── */

test("the login is sent as typed, without a leading @; whether it is one is MACH's to say", () => {
  assert.equal(loginOf("  @ben-pm "), "ben-pm");
  assert.equal(loginOf("ben-pm"), "ben-pm");
  assert.equal(loginOf("not a login"), "not a login");
  assert.equal(loginOf(" @ "), "");
  assert.match(run("slice.assign.refused").refused, /is not a GitHub login/);
});

test("Mine shows the epics holding the slices MACH listed as the person's, with MACH's sentence", () => {
  const mine = fixture("status.shared-plan-mine");
  assert.deepEqual(mine.mine, { login: "ada-pm", note: "1 slice is assigned to you (ada-pm)." });
  const groups = mineByEpic(status, mine);
  assert.deepEqual(
    groups.map((g) => [g.epic.epic_id, g.slices.map((s) => s.slice_id)]),
    [["EPIC-001", ["SLICE-004"]]],
  );
  assert.deepEqual(mineByEpic(status, { slices: [] }), []);
});

test("placeholder slices name the spec by its slice", () => {
  const preview = fixture("slice.placeholder.preview");
  assert.equal(preview.needs_confirm, true);
  assert.equal(reservedByWords(preview.placeholders[0]), "Reserved by SLICE-001, goes into EPIC-001");
  assert.equal(reservedByWords({ reserved_by: "notes.md", epic_id: null }), "Reserved by notes.md");
  assert.equal(fixture("slice.placeholder.none").placeholders.length, 0);
});

/* ── Wording ───────────────────────────────────────────────────────────── */

test("every label is sentence case and plain, with no dash between words", () => {
  const labels = [SHARE_LABEL, SHARE_AGAIN_LABEL, SHARE_EPIC_LABEL, UNSHARE_LABEL, ASSIGN_ME_LABEL, ASSIGN_SOMEONE_LABEL, UNASSIGN_LABEL, PLACEHOLDERS_LABEL, EPIC_SHARED, EPIC_NOT_SHARED];
  for (const label of [...labels, ...Object.values(sharedStates).map((d) => d.label)]) {
    assert.match(label.replaceAll("GitHub", "github"), /^[A-Z][^A-Z]*$/, `${label} is sentence case`);
  }
  for (const file of ["features/home/sharing.ts", "features/home/ShareDialog.tsx", "features/home/SliceMenu.tsx", "features/home/PlaceholdersDialog.tsx", "features/home/SharedParts.tsx"]) {
    assert.doesNotMatch(source(file), /[–—]/, `${file} has no en or em dash`);
  }
  assert.doesNotMatch(SHARE_DESCRIPTION, /[–—]/);
  assert.match(SHARE_DESCRIPTION, /builders leave the drafts alone/);
});
