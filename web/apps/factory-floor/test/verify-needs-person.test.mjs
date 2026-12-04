// 0.29.0: mach verify's NEEDS_PERSON (a check nothing could prove, and nothing failed) reads in words, is a stop for a person,
// and is never counted as a failed verification. Every verify reason code added in 0.29.0 has words.
import { test } from "node:test";
import assert from "node:assert/strict";
import { sim } from "./_load.mjs";
import { ev } from "./fixtures/v3.mjs";

const CODE = new RegExp(sim.CODE_IN_TEXT.source, "g");
const codesIn = (text) => [...text.matchAll(CODE)].map((m) => m[0]).filter((c) => !sim.HYPHENATED_WORDS.has(c));
const T0 = Date.UTC(2026, 10, 28, 9, 0, 0);
const said = (type, data) => sim.describeV3(ev(type, { stream: "cell-lifecycle", key: "c:k", seq: 1, t: T0, ids: { ticket_id: "SYN-1" }, data }));

test("NEEDS_PERSON and the verify codes of 0.29.0 read in words", () => {
  assert.match(sim.outcomeWords("NEEDS_PERSON"), /could not be proven, and nothing failed/);
  for (const code of ["not-proven", "pass-contradicted", "helper-shadowed", "kit-shadowed", "overrides-invalid", "overrides-without-recipe",
    "secret-in-overrides", "secret-in-recipe", "secret-in-kit", "recipe-invalid", "recipe-needs-stop", "kit-missing", "kit-name",
    "config-unreadable", "app-run-missing", "no-driver", "unknown-item"]) {
    assert.ok(sim.REASON_WORDS[code], code);
    assert.deepEqual(codesIn(sim.reasonWords(code)), [], code);
  }
  const texts = [
    said("station.exited", { station: "verify", outcome: "NEEDS_PERSON", stage: "blocked", duration_ms: 1, closed_by: null, head: null, counts: {} }),
    said("gate.evaluated", { gate: "verify.verdict", verdict: "refused", reason_code: "NEEDS_PERSON", subject: null, status: "NEEDS_PERSON", audit_tier: null, counts: {} }),
    said("gate.evaluated", { gate: "verify.record", verdict: "refused", reason_code: "pass-contradicted", subject: "AC-01", status: null, audit_tier: null, counts: {} }),
  ];
  for (const text of texts) assert.deepEqual(codesIn(text), [], text);
  assert.doesNotMatch(texts[0], /NEEDS_PERSON/);
});
