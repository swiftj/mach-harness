// 0.51.0: a person's review from outside MACH comes back to the same ticket. "Needs you" shows a ticket whose pull
// request has a review asking for changes (who asked is never named), its send-back needs no reason, and "Merge
// anyway" is confirmed first. A send-back that takes from_pr shows "Use the review on the pull request"; ticked, the
// reason is optional and the body carries from_pr: true. Tickets that landed come apart, under `landed`, offered only
// in their inspector, never counted with "Needs you".
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./_load.mjs";
import "./_render.mjs";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";

const N = await import("../src/needs/model.ts");
const { DecidePanel } = await import("../src/needs/Decide.tsx");

const src = (path) => readFileSync(new URL(`../src/${path}`, import.meta.url), "utf8");

const LIST = {
  read_at: "2026-12-15T10:00:00Z",
  order: ["T-7"],
  tickets: [
    {
      ticket_id: "T-7",
      state: "changes-requested",
      decide_command: "/mach decide T-7",
      situation: { summary: "People asked for changes on this ticket's pull request, so it is not merged.", stage: "pr-open", pull_request: "https://github.com/acme/app/pull/7", review_by_count: 2 },
      options: [
        { key: "send-back", label: "Send back with the review", does: "The review station records the review.", needs_reason: false, recommended: true, do: true, needs: [], takes: ["from_pr"], confirm: false },
        { key: "merge-anyway", label: "Merge anyway", does: "The merge station merges it as it is.", needs_reason: false, recommended: false, do: true, needs: [], takes: [], confirm: true },
      ],
    },
  ],
  parked: [],
  landed: [
    {
      ticket_id: "T-3",
      state: "landed",
      decide_command: "/mach decide T-3",
      situation: { summary: "This ticket has landed.", stage: "merged", pull_request: "javascript:alert(1)" },
      options: [{ key: "send-back", label: "Send back with a review", does: "The builder makes a targeted fix on the same branch.", needs_reason: true, recommended: false, do: true, needs: [], takes: ["from_pr"], confirm: false }],
    },
    { ticket_id: "T-4", state: "approval", situation: {}, options: [] },
  ],
};

test("changes requested: the review without names, the pull request as a plain address, a send-back without a reason", () => {
  const list = N.readNeeds(LIST);
  const t = list.tickets[0];
  assert.equal(t.reviewCount, 2);
  assert.equal(t.pullRequest, "https://github.com/acme/app/pull/7");
  assert.equal(N.reviewWords(t), "2 people asked for changes on the pull request.");
  assert.equal(N.reviewWords({ state: "changes-requested", reviewCount: null }), "A person asked for changes on the pull request.");
  assert.equal(N.reviewWords({ state: "approval", reviewCount: null }), null);
  const [sendBack, mergeAnyway] = t.options;
  assert.equal(sendBack.fromPR, true);
  assert.equal(N.missingInput(sendBack, { reason: "", testCmd: "" }), null, "the review is the finding");
  assert.deepEqual(N.decisionBody(sendBack, { name: "", reason: "", testCmd: "" }), {});
  assert.equal(mergeAnyway.confirm, true);
  const c = N.confirmWords("T-7", mergeAnyway);
  assert.equal(c.title, "Merge T-7 anyway?");
  assert.match(c.description, /review on the pull request asked for changes/);
  assert.match(c.description, /merged anyway/);
  assert.doesNotMatch(c.description + c.title, /[–—]/);
});

test("landed tickets come apart, are never in the tickets list, and their address is kept only when it is plain https", () => {
  const list = N.readNeeds(LIST);
  assert.deepEqual(list.tickets.map((t) => t.ticketId), ["T-7"]);
  assert.deepEqual(list.landed.map((t) => t.ticketId), ["T-3"], "only state landed");
  assert.equal(list.landed[0].pullRequest, null);
  assert.deepEqual(N.machListOf(list).map((t) => t.ticketId), ["T-7"], "nothing landed counts with what waits for a person");
  assert.deepEqual(N.readNeeds({ tickets: [] }).landed, [], "an observer from before 0.51.0");
});

test("from_pr: ticked, the reason is optional and the body says from_pr: true; neither, a short hint", () => {
  const o = N.readNeeds(LIST).landed[0].options[0];
  assert.equal(o.fromPR, true);
  assert.deepEqual(o.takes, [], "from_pr is not a text box");
  assert.equal(N.missingInput(o, { reason: " ", testCmd: "" }), N.FROM_PR_MISSING);
  assert.equal(N.missingInput(o, { reason: " ", testCmd: "", fromPR: true }), null);
  assert.equal(N.missingInput(o, { reason: "Totals round wrongly.", testCmd: "" }), null);
  assert.deepEqual(N.decisionBody(o, { name: "", reason: " ", testCmd: "", fromPR: true }), { from_pr: true });
  assert.deepEqual(N.decisionBody(o, { name: "Ana", reason: "Totals round wrongly.", testCmd: "", fromPR: true }), { by: "Ana", reason: "Totals round wrongly.", from_pr: true });
  assert.deepEqual(N.decisionBody(o, { name: "", reason: "Totals round wrongly.", testCmd: "" }), { reason: "Totals round wrongly." });
  // An option without from_pr never sends it.
  const approve = { ...o, key: "approve", fromPR: false, needsReason: false };
  assert.deepEqual(N.decisionBody(approve, { name: "", reason: "", testCmd: "", fromPR: true }), {});
});

test("the decide panel shows the checkbox beside the reason, and the send button waits for one of them", () => {
  const list = N.readNeeds(LIST);
  const html = renderToStaticMarkup(createElement(DecidePanel, { ticket: list.landed[0], compact: true, open: "send-back" }));
  assert.match(html, /Use the review on the pull request/);
  assert.match(html, /data-decide-from-pr-hint=""[^>]*>Write your reason, or use the review on the pull request\./);
  assert.match(html, /<button[^>]*disabled=""[^>]*data-decide-send=""/);
  // Changes requested: the review is said without names, the pull request linked as elsewhere, and no checkbox (MACH adds --from-pr).
  const cr = renderToStaticMarkup(createElement(DecidePanel, { ticket: list.tickets[0], open: "send-back" }));
  assert.match(cr, /2 people asked for changes on the pull request\./);
  assert.match(cr, /href="https:\/\/github.com\/acme\/app\/pull\/7"[^>]*>Pull request #7</);
  assert.doesNotMatch(cr, /Use the review on the pull request/);
});

test("the inspector offers a landed ticket's send-back in one quiet section, and nothing else knows of landed tickets", () => {
  const part = src("needs/LandedPart.tsx");
  assert.match(part, /A review after it landed/);
  assert.doesNotMatch(part, /Banner|tone="warning"/, "not a warning");
  assert.match(src("shell/inspector/anatomies.tsx"), /<LandedPart ticketId=\{cell\.ticketId\} \/>/);
  // "Needs you" reads list.tickets; landed tickets are found only through landed().
  const ctx = src("needs/context.tsx");
  assert.match(ctx, /landed: \(ticket\) =>/);
  assert.doesNotMatch(ctx, /\.\.\.\(list\?\.landed/);
});
