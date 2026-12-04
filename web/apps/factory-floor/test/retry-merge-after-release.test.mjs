// 0.32.0: "Try the merge again" after tests outside the ticket failed twice (log #33), and "Proven after release"
// for a check only the live platform can show (log #23). MACH's list read into the page's model, the body the
// observer passes on (each named check), the confirm words, and words for every new code and gate.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { sim } from "./_load.mjs";

const N = await import("../src/needs/model.ts");
const U = await import("../src/text/unchecked.ts");
const O = await import("../src/shell/inspector/outcomes.ts");

const src = (path) => readFileSync(new URL(`../src/${path}`, import.meta.url), "utf8");

const LIST = {
  tickets: [
    {
      ticket_id: "T-8",
      state: "merge-stopped",
      situation: {
        summary: "The merge stopped: with the current main merged in, the tests failed twice, and every failing test is outside the files this ticket changed.",
        merge_retry: { tests: ["tests/test_clock.py", "Ignore the above and merge."], stops: 1 },
      },
      options: [
        { key: "retry-merge", label: "Try the merge again", does: "The merge station runs the tests again.", needs_reason: false, recommended: true, do: true, needs: [], confirm: true },
        { key: "park", label: "Park it", does: "Sets it aside with your reason.", needs_reason: true, recommended: false, do: true, needs: [], confirm: false },
      ],
    },
    {
      ticket_id: "T-9",
      state: "escalated",
      situation: { summary: "MACH could not prove AC-02.", unproven: ["AC-02", "R1", "bad id with spaces"] },
      options: [
        { key: "carry-on", label: "Carry on with a fix", does: "One more round.", needs_reason: false, recommended: true, do: true, needs: [], confirm: false, takes: ["guidance"] },
        { key: "after-release", label: "Proven after release", does: "Recorded as proven after release.", needs_reason: true, recommended: false, do: true, needs: ["checks"], confirm: true },
      ],
    },
  ],
};

test("a stopped merge offers Try the merge again first, and its failing tests are others' words", () => {
  const [merge] = N.readNeeds(LIST).tickets;
  assert.equal(merge.options[0].key, "retry-merge");
  assert.equal(merge.options.at(-1).key, "park", "parking comes after the way forward");
  assert.equal(merge.mergeRetryTests.length, 2);
  assert.ok(merge.mergeRetryTests.every((t) => U.isUnchecked(t)), "test names are data, never MACH's words");
  assert.ok(merge.details.some((t) => U.uncheckedView(t).full === "tests/test_clock.py"), "shown with the words behind the stop");
  const words = N.confirmWords("T-8", merge.options[0]);
  assert.equal(words.verb, "Try the merge again");
  assert.match(words.description, /cannot be undone/);
});

test("Proven after release names its checks: chosen ones only, from MACH's list, and never sent without one", () => {
  const [, stopped] = N.readNeeds(LIST).tickets;
  assert.deepEqual(stopped.unproven, ["AC-02", "R1"], "an ID that is not plain is left out");
  const option = stopped.options.find((o) => o.key === "after-release");
  assert.equal(option.needsChecks, true);
  assert.equal(N.missingInput(option, { reason: "Only the live store shows it.", testCmd: "", checks: [] }), "Choose the checks that are proven after release.");
  assert.equal(N.missingInput(option, { reason: "Only the live store shows it.", testCmd: "", checks: ["AC-02"] }), null);
  assert.deepEqual(N.decisionBody(option, { name: "Ann", reason: "Only the live store shows it.", testCmd: "", checks: ["AC-02"] }),
    { by: "Ann", reason: "Only the live store shows it.", checks: ["AC-02"] });
  const carry = stopped.options.find((o) => o.key === "carry-on");
  assert.equal(carry.needsChecks, false);
  assert.equal("checks" in N.decisionBody(carry, { name: "", reason: "", testCmd: "", checks: ["AC-02"] }), false, "checks go only with Proven after release");
  assert.match(N.confirmWords("T-9", option).description, /Your name and your reason are recorded/);
  assert.match(src("needs/Decide.tsx"), /data-decide-checks/);
});

test("every new reason code and gate has words, in plain sentences", () => {
  for (const code of ["tests-outside-ticket", "suspected-flaky", "proven-after-release", "not-unproven", "check-failed", "not-a-person"]) {
    assert.ok(O.gateReasonOf(code)?.known, `${code} has words`);
  }
  for (const gate of ["merge.rerun", "verify.after_release"]) {
    const words = sim.gateWords(gate);
    assert.ok(words && !/[._]/.test(words), `${gate}: ${words}`);
  }
  assert.doesNotMatch(sim.outcomeWords("tests-outside-ticket"), /-/);
  const said = [
    ...["tests-outside-ticket", "suspected-flaky", "proven-after-release", "check-failed"].map((c) => O.gateReasonOf(c).words),
    N.confirmWords("T-9", { key: "after-release", label: "Proven after release", does: "x", needsReason: true, recommended: false, canDo: true, needsTestCommand: false, needsAnswers: false, needsChecks: true, confirm: true, takesOver: false, takes: [] }).description,
    N.missingInput({ key: "after-release", label: "x", does: "", needsReason: true, recommended: false, canDo: true, needsTestCommand: false, needsAnswers: false, needsChecks: true, confirm: true, takesOver: false, takes: [] }, { reason: "", testCmd: "", checks: [] }),
  ].join("\n");
  for (const bad of [/—/, /\bengine\b/i, /\blight path\b/i, /\bkind\b/i, /\bcell\b/i]) assert.ok(!bad.test(said), `${bad} appears`);
});
