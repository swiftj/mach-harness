// "Needs you" and the Line agree with MACH's own list, and say each thing once (the owner, 2026-11-29):
// a ticket MACH lists as waiting for a person never reads "Held, next: Merge" on the Line; its verb never
// offers "Approve" when MACH does not offer approving; MACH's note says why; and a cause that repeats the
// reason is not shown twice.
import { test } from "node:test";
import assert from "node:assert/strict";
import "./_load.mjs";

const N = await import("../src/needs/model.ts");
const L = await import("../src/line/model.ts");
const U = await import("../src/text/unchecked.ts");

const words = (t) => (t ? U.uncheckedView(t).full : null);
const option = (key) => ({ key, label: key, do: true, needs: [], needs_reason: false, recommended: false, takes: [] });

test("a cause that repeats MACH's reason is said once", () => {
  const list = N.readNeeds({
    tickets: [
      {
        ticket_id: "SYN-1",
        options: [option("send-back"), option("abandon")],
        situation: {
          summary: "The review panel approved this change, and a person must approve it before it can merge.",
          reason: "The review panel approved, and a person must approve before merge.",
          causes: [{ detail: "The review panel approved, and a person must approve before merge." }, { detail: "Another cause." }, { detail: "Another cause" }],
          note: "This round's findings file is missing, so approval is not offered: a person sees the findings before approving.",
        },
      },
    ],
  });
  const t = list.tickets[0];
  assert.equal(words(t.reason), "The review panel approved, and a person must approve before merge.");
  assert.deepEqual(t.details.map(words), ["Another cause."]);
  assert.equal(t.note, "This round's findings file is missing, so approval is not offered: a person sees the findings before approving.");
});

test("a reason that only repeats the summary is not shown", () => {
  const t = N.readNeeds({ tickets: [{ ticket_id: "SYN-2", options: [option("abandon")], situation: { summary: "It waits.", reason: "it waits" } }] }).tickets[0];
  assert.equal(t.reason, null);
});

test("the verb follows what MACH offers", () => {
  const before = { state: "person", beforeMerge: true, stop: null };
  assert.equal(L.needVerbOf(before, { options: [option("approve"), option("send-back")] }), "Approve or send back");
  // Approving not offered: the title says what is ("Send back SYN-011"), never a promise of a decision MACH does not offer.
  assert.equal(L.needVerbOf(before, { options: [option("send-back"), option("abandon")] }), "Send back");
  assert.equal(L.needVerbOf({ state: "held", beforeMerge: false, stop: null }, { state: "merge", options: [option("merge"), option("abandon")] }), "Merge");
  assert.equal(L.needVerbOf(null, null), "Decide on");
});

test("a ticket MACH lists as waiting for a person to merge it waits for a person, on the Line and everywhere else", async () => {
  const { sim, live } = await import("./_load.mjs");
  const { ev, finalize } = await import("./fixtures/v3.mjs");
  const T0 = Date.UTC(2026, 10, 24, 9, 0, 0);
  const life = (seq, type, station, t, data) => ev(type, { stream: "cell-lifecycle", key: `c:SYN-3:${seq}`, seq, t, ids: { ticket_id: "SYN-3", station, round: 1 }, data: { station, ...data } });
  const log = sim.createSceneLog({ definitions: live.LIVE_DEFINITIONS, provenance: sim.provenance("live") });
  log.ingest(finalize([
    life(1, "station.entered", "review", T0, { stage: "verified", action: "review", resumed: false, unclosed_visit: null, head: null, counts: {} }),
    life(2, "station.exited", "review", T0 + 60_000, { stage: "approved", outcome: "APPROVED", duration_ms: 60_000, counts: {} }),
  ]));
  const scene = log.head();
  sim.setMachAnswers(null);
  const before = L.rowOfCell(scene, scene.cells["SYN-3"], T0 + 120_000);
  assert.equal(before.state, "held", "approved, and nothing says who merges: held at Merge");
  assert.equal(sim.ticketNow(scene, scene.cells["SYN-3"]).word, "Approved, not merged yet");
  sim.setMachAnswers([{ ticketId: "SYN-3", state: "merge", options: [{ key: "merge" }, { key: "abandon" }] }]);
  const row = L.rowOfCell(scene, scene.cells["SYN-3"], T0 + 120_000);
  assert.equal(row.state, "person");
  assert.equal(row.held, null);
  assert.equal(L.LINE_STATIONS[row.column].name, "Merge");
  assert.match(row.why, /The project's settings leave merging it to a person\.$/);
  assert.equal(row.command, "/mach decide SYN-3");
  const now = sim.ticketNow(scene, scene.cells["SYN-3"]);
  assert.equal(now.word, "Approved, waiting for a person to merge it");
  assert.equal(now.merges, "person");
  assert.equal(sim.activityOf(scene, "cell:SYN-3").label, now.word, "the drawing says the same");
  sim.setMachAnswers(null);
});

test("abandoning stands apart from the ways forward and is always confirmed (the owner, 2026-11-29)", async () => {
  const { readFileSync } = await import("node:fs");
  const src = readFileSync(new URL("../src/needs/Decide.tsx", import.meta.url), "utf8");
  // The group of ways forward never holds it.
  assert.match(src, /ticket\.options\.filter\(\(o\) => o\.key !== ABANDON\)\.map/);
  // It has a line of its own, as a quiet control, never the primary or the danger button in the list.
  const apart = src.slice(src.indexOf("data-decide-apart"));
  assert.match(apart.slice(0, 700), /variant="ghost"/);
  // A slip of the hand deletes nothing: the dialog opens whatever MACH's list says about confirming.
  assert.match(src, /chosen\.confirm \|\| chosen\.key === ABANDON/);
  // MACH's order still puts it last, never first or recommended.
  const ordered = N.orderedOptions([{ key: "abandon", recommended: true }, { key: "carry-on", recommended: true }, { key: "send-back", recommended: false }]);
  assert.deepEqual(ordered.map((o) => o.key), ["carry-on", "send-back", "abandon"]);
  assert.equal(N.confirmWords("SYN-1", { key: "abandon", does: "" }).tone, "danger");
  assert.match(N.confirmWords("SYN-1", { key: "abandon", does: "" }).description, /cannot be undone/);
});
