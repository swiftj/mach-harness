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
  assert.equal(L.needVerbOf(before, { options: [option("send-back"), option("abandon")] }), "Decide on");
  assert.equal(L.needVerbOf({ state: "held", beforeMerge: false, stop: null }, { state: "merge", options: [option("merge"), option("abandon")] }), "Merge");
  assert.equal(L.needVerbOf(null, null), "Decide on");
});

test("a held row MACH lists as waiting for a person waits for a person", () => {
  const held = { ticketId: "SYN-3", state: "held", held: { kind: "next", words: "Next: Merge." }, detail: "next: merge", personWords: null, why: "Next: Merge. Its last step finished; the next has not started yet.", needs: "Nothing. It moves on when the line takes it up.", command: "/mach explain SYN-3" };
  const row = L.rowWithNeed(held, { state: "merge" });
  assert.equal(row.state, "person");
  assert.equal(row.held, null);
  assert.equal(row.detail, null);
  assert.match(row.why, /MACH waits for a person before the next: merging it\.$/);
  assert.equal(row.command, "/mach decide SYN-3");
  assert.equal(L.rowWithNeed(held, null), held);
  const working = { ...held, state: "working" };
  assert.equal(L.rowWithNeed(working, { state: "merge" }), working);
});
