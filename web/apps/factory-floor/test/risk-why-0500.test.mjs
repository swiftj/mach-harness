// MACH 0.50.0: the Factory Floor says why a ticket is High risk. The observer serves `risk_reason` and
// `risk_by_person` from the ticket's cell.json; the page reads them tolerantly (sim/people.ts readRiskWhy), and the
// High-risk note says, after what High risk means, the rule's reason and the person who set the tier with their
// words. The reason and the words are free text: never in the note's string (a title), only beside it. A ticket with
// no reason recorded (every 0.38.x ticket) reads exactly as before.
import "./_render.mjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { sim } from "./_load.mjs";

const L = await import("../src/line/model.ts");

test("the reader takes what it can vouch for and nothing else", () => {
  assert.equal(sim.readRiskWhy(undefined, undefined), null, "an observer or a ticket from before 0.50.0");
  assert.equal(sim.readRiskWhy(null, []), null);
  const why = sim.readRiskWhy(
    { tier: "High", code: "database-schema", reason: "  It changes a database migration.  ", set_by: "plan", file: "db/migrations/0003.sql", at: "2026-12-02T09:15:00+00:00" },
    [
      { from: "High", to: "Medium", by: "Ana Silva", why: "first", lapsed: true },
      { from: "Medium", to: "High", by: "Dana Smith", why: "Payments are involved.", lapsed: false },
    ],
  );
  assert.deepEqual(why, {
    tier: "High",
    reason: "It changes a database migration.",
    setBy: "plan",
    file: "db/migrations/0003.sql",
    person: { by: "Dana Smith", from: "Medium", to: "High", why: "Payments are involved.", lapsed: false },
  });
  const odd = sim.readRiskWhy({ tier: "Very high", reason: 7, set_by: "someone", file: null }, "not a list");
  assert.deepEqual(odd, { tier: null, reason: null, setBy: null, file: null, person: null });
});

test("a rule's reason is said in its own words, with the file that decided", () => {
  const w = L.highRiskWhy({ tier: "High", reason: "It changes a database migration.", setBy: "plan", file: "db/migrations/0003.sql", person: null });
  assert.deepEqual(w, { reason: "It changes a database migration.", file: "db/migrations/0003.sql", person: null });
  // Grooming's reason, with no file.
  assert.deepEqual(L.highRiskWhy({ tier: "High", reason: "Sign-in changes.", setBy: "grooming", file: null, person: null }), { reason: "Sign-in changes.", file: null, person: null });
  // A reason for another tier (the tier changed since) says nothing.
  assert.equal(L.highRiskWhy({ tier: "Medium", reason: "x", setBy: "plan", file: null, person: null }), null);
  assert.equal(L.highRiskWhy(null), null);
  assert.equal(L.highRiskWhy(undefined), null);
});

test("a person who set the tier is named, and their words are kept apart as theirs", () => {
  const set = L.highRiskWhy({ tier: "High", reason: "Dana Smith set the tier from Medium to High: Payments are involved.", setBy: "person", file: null,
    person: { by: "Dana Smith", from: "Medium", to: "High", why: "Payments are involved.", lapsed: false } });
  assert.deepEqual(set, { reason: null, file: null, person: { lead: "Dana Smith set it to High from Medium, saying:", words: "Payments are involved." } });
  const noName = L.highRiskWhy({ tier: "High", reason: null, setBy: "person", file: null, person: { by: null, from: "Low", to: "High", why: null, lapsed: false } });
  assert.deepEqual(noName.person, { lead: "A person set it to High from Low.", words: null });
});

test("a person's lower tier that gave way to a later raise says so, beside the rule that raised it", () => {
  const w = L.highRiskWhy({ tier: "High", reason: "It changes a database migration.", setBy: "plan", file: null,
    person: { by: "Ana Silva", from: "High", to: "Medium", why: "Only a label changes.", lapsed: true } });
  assert.equal(w.reason, "It changes a database migration.");
  assert.deepEqual(w.person, { lead: "Ana Silva had lowered it to Medium; it was raised to High after that, so their decision no longer holds. They said:", words: "Only a label changes." });
});

test("the note's own words are MACH's only, and a ticket with no reason reads as before", () => {
  const before = L.highRiskWords({ risk: "High", state: "working" }, { ask: null, decision: null });
  assert.equal(before, "High risk: a person must approve it after review, before it can merge. MACH stops it there and lists it under Needs you.");
  const scene = sim.fixtureLog(sim.SCENARIO).sceneAt(1_000_000);
  sim.clearRiskWhy();
  const plain = L.rowOfCell(scene, scene.cells["132"], 1_000_000);
  assert.ok(plain.riskNote?.startsWith("High risk:"));
  assert.equal(plain.riskWhy, null, "nothing recorded: nothing more is said");
  sim.setRiskWhy("132", { tier: "High", reason: "It changes a database migration.", setBy: "plan", file: null, person: null });
  const told = L.rowOfCell(scene, scene.cells["132"], 1_000_000);
  assert.equal(told.riskNote, plain.riskNote, "the note itself is unchanged: the reason is free text and never in it");
  assert.deepEqual(told.riskWhy, { reason: "It changes a database migration.", file: null, person: null });
  // Not High: no note and no why, whatever is recorded.
  const medium = L.rowOfCell(scene, { ...scene.cells["132"], risk: "Medium" }, 1_000_000);
  assert.equal(medium.riskNote, null);
  assert.equal(medium.riskWhy, null);
  sim.clearRiskWhy();
});
