// Unit tests for an epic's scope in the app (0.52.0, src/features/vision/scope.ts): the epic form's two optional
// questions (`for` and `demo`), moving a slice to another epic with MACH's warning first, and splitting an epic, on the
// fixtures in web/fixtures (status.epic-scope, slice.move.to-epic, epic.split, epic.add.scope, epic.set.scope).
// Run: pnpm --filter @mach/product-studio test
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  DEMO_LABEL,
  FOR_LABEL,
  actWords,
  epicAddArgs,
  epicSetArgs,
  isMoveToEpic,
  moveTargets,
  moveToEpicArgs,
  moveWarningOf,
  scopeFacts,
  scopeNotesOf,
  scopeValuesOf,
  slicesOfEpic,
  splitArgs,
  splitProblems,
  splitTitle,
  splitWarnings,
} from "../src/features/vision/scope.ts";

const run = (name) => JSON.parse(readFileSync(new URL(`../../../fixtures/${name}.json`, import.meta.url), "utf8"));
const fixture = (name) => run(name).data;
const source = (path) => readFileSync(new URL(`../src/${path}`, import.meta.url), "utf8");
const status = fixture("status.epic-scope");
const epic = (id) => status.epics.find((e) => e.epic_id === id);
const slice = (id) => status.slices.find((s) => s.slice_id === id);

/* ── The epic form ─────────────────────────────────────────────────────── */

test("the two questions keep their exact labels, on the form and wherever the epic shows them", () => {
  assert.equal(FOR_LABEL, "Who sees a difference when this is done?");
  assert.equal(DEMO_LABEL, "What would you show when it is done?");
  const fields = source("features/vision/EpicFields.tsx");
  assert.match(fields, /label=\{FOR_LABEL\}/);
  assert.match(fields, /label=\{DEMO_LABEL\}/);
  assert.deepEqual(scopeFacts(epic("EPIC-001")).map((f) => f.label), [FOR_LABEL, DEMO_LABEL]);
  assert.deepEqual(scopeFacts(epic("EPIC-002")), [], "an epic without them shows neither");
});

test("adding an epic sends for and demo only when written, trimmed", () => {
  assert.deepEqual(epicAddArgs(" Define refund policies as rules ", ["A refund policy is a rule", " "], { for: "", demo: "  " }), {
    title: "Define refund policies as rules",
    criterion: ["A refund policy is a rule"],
  });
  assert.deepEqual(epicAddArgs("Define refund policies as rules", ["A refund policy is a rule"], { for: " Operations leads ", demo: "A reg checked as a rule" }), {
    title: "Define refund policies as rules",
    criterion: ["A refund policy is a rule"],
    for: "Operations leads",
    demo: "A reg checked as a rule",
  });
});

test("editing starts from the epic's values, sends only what changed, and an emptied field clears it", () => {
  const row = epic("EPIC-001");
  const start = scopeValuesOf(row);
  assert.deepEqual(start, { for: row.for, demo: row.demo });
  assert.deepEqual(scopeValuesOf(epic("EPIC-002")), { for: "", demo: "" }, "null is an empty field");
  assert.deepEqual(scopeValuesOf({}), { for: "", demo: "" }, "an older engine's row has neither");

  const form = (scope) => ({ title: row.title, criteria: null, scope });
  assert.deepEqual(epicSetArgs(row, form(start)), { epic_id: "EPIC-001" }, "nothing changed, nothing sent");
  assert.deepEqual(epicSetArgs(row, form({ ...start, for: "" })), { epic_id: "EPIC-001", for: "" }, "cleared: sent as an empty string");
  assert.deepEqual(epicSetArgs(row, form({ ...start, demo: " A new demo " })), { epic_id: "EPIC-001", demo: "A new demo" });
  assert.deepEqual(epicSetArgs(epic("EPIC-002"), { title: epic("EPIC-002").title, criteria: null, scope: { for: "Admins", demo: "" } }), { epic_id: "EPIC-002", for: "Admins" });
  assert.deepEqual(epicSetArgs(row, { title: "Team membership", criteria: ["A", ""], scope: start }), { epic_id: "EPIC-001", criterion: ["A"] });
});

test("the epic form sends for and demo through the arguments above, and shows MACH's scope notes as information", () => {
  const sheet = source("features/vision/EpicSheet.tsx");
  assert.match(sheet, /act\.run\("epic\.add", epicAddArgs\(title, criteria, scope\)\)/);
  assert.match(sheet, /act\.run\("epic\.set", epicSetArgs\(editing, \{ title, criteria: replaceCriteria \? criteria : null, scope \}\)\)/);
  assert.match(sheet, /useState<ScopeValues>\(scopeValuesOf\(editing\)\)/, "prefilled from the row");
  assert.match(sheet, /<ScopeFields values=\{scope\} onChange=\{setScope\} \/>/);
  assert.match(sheet, /tone: "success", title: `Added \$\{result\.epic\.epic_id\}`, description: said\(result\.scope_notes/, "saved either way; the notes are the description");
  const added = fixture("epic.add.scope");
  assert.ok(added.scope_notes.length, "the fixture carries a scope note");
  assert.deepEqual(fixture("epic.set.scope").scope_notes, []);
});

test("scope notes are MACH's, shown as written, and none from an older engine", () => {
  assert.deepEqual(scopeNotesOf(epic("EPIC-002")), epic("EPIC-002").scope_notes);
  assert.equal(scopeNotesOf(epic("EPIC-002")).length, 1);
  assert.deepEqual(scopeNotesOf(slice("SLICE-002")), slice("SLICE-002").scope_notes);
  assert.equal(scopeNotesOf(slice("SLICE-002")).length, 1);
  assert.deepEqual(scopeNotesOf(epic("EPIC-001")), [], "an epic MACH has nothing to say about");
  assert.deepEqual(scopeNotesOf({}), []);
  assert.deepEqual(scopeNotesOf(undefined), []);
  // Quiet: an information line, never a danger or warning tone, never a dialog.
  const notes = source("shared/ScopeNotes.tsx");
  assert.match(notes, /text-info-ink/);
  assert.doesNotMatch(notes, /danger|warning|Dialog/);
  for (const path of ["features/vision/VisionScreen.tsx", "features/home/HomeScreen.tsx", "features/roadmap/NodeSheet.tsx"]) {
    assert.match(source(path), /<ScopeNotes notes=\{scopeNotesOf\(epic\)\} \/>/, path);
  }
  assert.match(source("shared/SliceContextRow.tsx"), /<ScopeNotes notes=\{notes\}/, "a slice's header shows its notes");
});

/* ── Moving a slice to another epic ────────────────────────────────────── */

test("a slice can move to an open epic other than its own", () => {
  assert.deepEqual(moveTargets(status, slice("SLICE-001")).map((e) => e.epic_id), ["EPIC-002"]);
  assert.deepEqual(moveTargets(status, { ...slice("SLICE-003"), epic_id: "EPIC-002" }).map((e) => e.epic_id), ["EPIC-001"]);
  const deferred = { epics: [...status.epics, { ...epic("EPIC-002"), epic_id: "EPIC-009", status: "deferred" }] };
  assert.deepEqual(moveTargets(deferred, slice("SLICE-001")).map((e) => e.epic_id), ["EPIC-002"], "a deferred epic is not offered");
});

test("MACH's move warning is shown before confirming; without one, one click moves the slice", () => {
  assert.equal(moveWarningOf(slice("SLICE-001")), slice("SLICE-001").move_warning);
  assert.ok(moveWarningOf(slice("SLICE-001")), "a slice marked ready has one");
  assert.equal(moveWarningOf(slice("SLICE-002")), null, "a slice not yet ready has none");
  assert.equal(moveWarningOf(slice("SLICE-003")), null, "nor a draft");
  assert.equal(moveWarningOf({}), null, "an older engine's row has none");

  const dialog = source("shared/MoveSliceDialog.tsx");
  const confirmStep = dialog.slice(dialog.indexOf("title={`Move ${sliceId} to another epic?`}"));
  assert.ok(confirmStep.length < dialog.length, "the confirm step is there");
  assert.match(confirmStep, /\{warning && targets\.length \? \(\s*<Banner tone="warning" title="Before you move it">/, "the warning is in the confirm step");
  assert.match(confirmStep, /onClick=\{\(\) => void move\(\)\}/, "the confirming button moves at once");
  assert.doesNotMatch(dialog, /disabled=\{[^}]*warning/, "a warning never stops the move");
});

test("the move calls slice.move with to_epic, and says what MACH said afterwards", () => {
  assert.deepEqual(moveToEpicArgs("SLICE-001", "EPIC-002"), { slice_id: "SLICE-001", to_epic: "EPIC-002" });
  const dialog = source("shared/MoveSliceDialog.tsx");
  assert.match(dialog, /act\.run\("slice\.move", moveToEpicArgs\(sliceId, chosen\)\)/);

  const moved = fixture("slice.move.to-epic");
  assert.ok(isMoveToEpic(moved));
  assert.equal(isMoveToEpic(fixture("slice.move")), false, "a move within the epic is the older answer");
  const words = actWords(moved);
  assert.equal(words.note, moved.note);
  assert.deepEqual(words.warned, moved.warned);
  assert.equal(words.jira, null);
  assert.equal(words.more, true, "a warning keeps the dialog's last step, so it stays readable");
  assert.equal(actWords({ ...moved, warned: [] }).more, false, "the note alone is a toast");
  const withJira = actWords({ ...moved, warned: [], jira: { before: "TEAM-1", after: "TEAM-2", note: "Jira note." } });
  assert.equal(withJira.jira, "Jira note.");
  assert.equal(withJira.more, true);
});

/* ── Splitting an epic ─────────────────────────────────────────────────── */

test("a split needs a title and at least one slice, and says what to do", () => {
  const empty = { title: " ", criteria: [""], scope: { for: "", demo: "" }, slices: [] };
  assert.deepEqual(splitProblems(empty), {
    title: "Give the new epic a title a stakeholder would recognise.",
    slices: "Tick at least one slice to move to the new epic.",
  });
  assert.deepEqual(splitProblems({ ...empty, title: "Invite by link", slices: ["SLICE-002"] }), {});
});

test("the split sends the ticked slices in the epic's order, and criteria, for and demo only when written", () => {
  const slices = slicesOfEpic(status, "EPIC-001").map((s) => s.slice_id);
  assert.deepEqual(slices, status.order.find((o) => o.epic_id === "EPIC-001").slices.map((s) => s.slice_id));
  const form = { title: " Invite by link or email ", criteria: ["", " By link "], scope: { for: "Team admins", demo: "" }, slices: ["SLICE-002", "SLICE-003"] };
  assert.deepEqual(splitArgs("EPIC-001", form), {
    epic_id: "EPIC-001",
    title: "Invite by link or email",
    criterion: ["By link"],
    for: "Team admins",
    slice: ["SLICE-002", "SLICE-003"],
  });
  assert.deepEqual(splitArgs("EPIC-001", { ...form, criteria: [""], scope: { for: "", demo: "" } }), {
    epic_id: "EPIC-001",
    title: "Invite by link or email",
    slice: ["SLICE-002", "SLICE-003"],
  });
  const dialog = source("features/vision/SplitEpicDialog.tsx");
  assert.match(dialog, /act\.run\("epic\.split", splitArgs\(epic\.epic_id, form\)\)/);
  assert.match(dialog, /const form = \{ title, criteria, scope, slices: ticked \}/, "the ticked slices are what is sent");
});

test("the split shows MACH's warning for each ticked slice that has one, before confirming", () => {
  const slices = slicesOfEpic(status, "EPIC-001");
  const warnings = splitWarnings(slices, ["SLICE-001", "SLICE-002"]);
  assert.deepEqual(warnings.map((w) => w.sliceId), ["SLICE-001"]);
  assert.equal(warnings[0].warning, slice("SLICE-001").move_warning);
  assert.deepEqual(splitWarnings(slices, ["SLICE-002", "SLICE-003"]), [], "the slices the real split moved have none");
  const dialog = source("features/vision/SplitEpicDialog.tsx");
  const confirmStep = dialog.slice(dialog.indexOf("title={`Split ${epic.epic_id}: ${epic.title}?`}"));
  assert.match(confirmStep, /\{warnings\.length \? \(\s*<Banner tone="warning"/);
});

test("after a split: the act's own words, and what MACH said", () => {
  const split = fixture("epic.split");
  assert.equal(splitTitle(split), "Split EPIC-001 into EPIC-003");
  const words = actWords(split);
  assert.equal(words.note, split.note);
  assert.deepEqual(words.warned, split.warned);
  assert.deepEqual(words.scopeNotes, split.scope_notes);
  assert.deepEqual(split.moved, ["SLICE-002", "SLICE-003"]);
  assert.equal(words.more, split.warned.length > 0 || split.scope_notes.length > 0, "the note alone is a toast; more keeps the dialog's last step");
});

/* ── Fixtures and wording ──────────────────────────────────────────────── */

test("the fixtures cover what the screens show", () => {
  assert.ok(epic("EPIC-001").for && epic("EPIC-001").demo, "an epic with for and demo");
  assert.ok(epic("EPIC-002").scope_notes.length, "an epic with a scope note");
  assert.ok(slice("SLICE-002").scope_notes.length, "a slice with a scope note");
  assert.ok(status.slices.some((s) => s.move_warning), "a slice with a move warning");
  for (const e of status.epics) for (const key of ["for", "demo", "scope_notes"]) assert.ok(key in e, `${e.epic_id} ${key}`);
  for (const s of status.slices) for (const key of ["scope_notes", "move_warning"]) assert.ok(key in s, `${s.slice_id} ${key}`);
});

test("the words written here have no dashes, are sentence case and never ask one person to ask another", () => {
  for (const path of [
    "features/vision/scope.ts",
    "features/vision/EpicFields.tsx",
    "features/vision/SplitEpicDialog.tsx",
    "shared/MoveSliceDialog.tsx",
    "shared/ScopeNotes.tsx",
    "shared/ActWords.tsx",
  ]) {
    const text = source(path);
    assert.doesNotMatch(text, /[–—]/, `${path}: no en or em dash`);
    assert.doesNotMatch(text, /\bask (your|the|an?) (admin|owner|engineer|product manager)/i, path);
  }
  assert.match(source("shared/MoveSliceDialog.tsx"), />\s*Move to another epic\s*</);
  assert.match(source("features/vision/SplitEpicDialog.tsx"), />\s*Split this epic\s*</);
});
