// The Floor's signs of work (style guide 5.3) follow the records and nothing else: the status line's
// words, and the rings a ticket's own records give at a moment.
import { test } from "node:test";
import assert from "node:assert/strict";
import "./_load.mjs";

const { plantStatus } = await import("../src/atlas/status.ts");

const at = (over) => plantStatus({ working: 0, needPerson: 0, running: null, held: false, lastRecordAt: 1_000_000, wallNow: 1_012_000, ...over });

test("the status line says what is at work and when the newest record was", () => {
  assert.deepEqual(at({ working: 2, running: true }), { lit: true, text: "2 tickets at work. Last record 12 s ago." });
  assert.deepEqual(at({ working: 1 }), { lit: true, text: "1 ticket at work. Last record 12 s ago." });
});

test("a running Factory with no ticket at work is lit and says so", () => {
  assert.deepEqual(at({ running: true }), { lit: true, text: "A Factory is running, no ticket at work. Last record 12 s ago." });
});

test("an idle line is never lit, and says nothing is running only when factory status says so", () => {
  assert.deepEqual(at({ running: false, wallNow: 1_000_000 + 3 * 3_600_000 }), { lit: false, text: "Nothing is running. Last record 3 h ago." });
  assert.deepEqual(at({}), { lit: false, text: "No ticket at work. Last record 12 s ago." });
});

test("tickets waiting for a person are counted, and do not light the line", () => {
  assert.deepEqual(at({ running: false, needPerson: 1 }), { lit: false, text: "Nothing is running. 1 ticket waits for a person. Last record 12 s ago." });
  assert.equal(at({ needPerson: 3 }).text, "No ticket at work. 3 tickets wait for a person. Last record 12 s ago.");
});

test("a held frame (a stale connection, quiet records) is never lit, whatever was at work", () => {
  assert.deepEqual(at({ working: 4, running: true, held: true }), { lit: false, text: "Last record 12 s ago." });
  assert.equal(at({ working: 4, running: false, held: true }).lit, false);
});

test("with no record yet it says so", () => {
  assert.deepEqual(at({ lastRecordAt: null }), { lit: false, text: "Nothing is recorded yet." });
  assert.deepEqual(at({ lastRecordAt: null, running: true }), { lit: true, text: "A Factory is running. Nothing is recorded yet." });
});
