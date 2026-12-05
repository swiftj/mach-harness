// Fixtures for M18 in the app: a small change, started, checked, widened by a rule and on the product manager's word.
//
// Run by generate.mjs (node web/fixtures/generate.mjs, or --only small to write just these). Each scenario drives MACH's
// program as the host does (--app), in the same throwaway repositories and stand-in for gh as the program's own tests,
// and saves exactly what it printed. Nothing is invented: the shipped rule a fix names is a spec committed to main; a
// slice is widened by `slice check` itself, or by `slice widen --why`.
//
// The states, with the parameter that reaches each in fixture mode, are listed in docs/mach-next/M18_APP.md.
import { repo, scenario } from "../lib/scenario.mjs";

const MEMBERSHIP = ["Team membership", "EPIC-001", null];
const EXPIRY = "The system SHALL expire an invitation after 14 days.";
/** A spec name per slice, the program's pattern. */
const nameFor = (sliceId) => `${sliceId}-expired-invitation-message.md`;

// The small change's texts (tests/test_small_change.py).
const MESSAGE = "This invitation has expired. Ask the person who invited you for a new one.";
const SPEC = `# SLICE-001: Clearer expired invitation message

## Summary

- **Actor:** Invitee
- **Trigger:** The invitee opens an invitation link that has expired
- **Outcome:** The invitee is told who to ask for a new invitation

## Scope

### In scope

- The message shown when an expired invitation link is opened

### Out of scope

- None.

## Preconditions

- The invitation link was sent more than 7 days ago

## Invariants

- **INV-01:** An expired invitation link MUST NOT add the invitee to the workspace.

## Functional requirements

- **FR-01:** [Unwanted behavior] If the invitee opens an expired invitation link, then the system SHALL display "${MESSAGE}"

## Acceptance criteria

### Decision matrix

| Rule | Link expired (Yes / No) | Expected outcome | Side effects | Covers |
|---|---|---|---|---|
| R1 | Yes | Shows "${MESSAGE}" | None | FR-01, INV-01 |
| R2 | No | Not possible: this slice covers only expired links | None | INV-01 |

### Scenarios

#### AC-01: An expired link says who to ask

- **Covers:** FR-01, INV-01
- **Given** an invitation was sent to "sam@example.com" 8 days ago
- **When** the invitee opens the invitation link
- **Then** the system displays "${MESSAGE}"
- **And** "sam@example.com" is not a member of the workspace

## Effects on shipped behaviour

None.

## Dependencies and permissions

- **External dependencies:** None.
- **Required permissions:** None.

## Assumptions

- None.

## Accepted defaults

- None.

## Open questions

- None.
`;
const intent = ({ sliceId, name, tier }) => `# Intent: Clearer expired invitation message

- **Slice:** ${sliceId} at specs/slices/${name}
- **Status:** Ready for approval

## Why

- **Problem:** An invitee with an expired link does not know who to ask.
- **Who it is for:** An invitee.
- **Success looks like:** The invitee asks the right person for a new invitation.

## Goal ancestry

- **Goal:** Teams can work together
- **Epic:** EPIC-001: Team membership
- **Slice:** ${sliceId}: An expired link says who to ask.

## Constraints

- None.

## Risk

- **Tier:** ${tier}
- **Reason:** It changes one message.

## Deferred work

- None.
`;
const EXTRA_FRS = [2, 3, 4].map((n) => `- **FR-0${n}:** [Ubiquitous] The system SHALL show line ${n} of the help text on the expired link page.\n`).join("");
const SHIPPED_HEAD = "| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n";

/** The spec with more requirements, each covered by AC-01 so the spec stays valid. */
function withFrs(text, rows = EXTRA_FRS) {
  text = text.replace(`display "${MESSAGE}"\n\n## Acceptance criteria`, `display "${MESSAGE}"\n${rows}\n## Acceptance criteria`);
  const count = rows.split("**FR-").length - 1;
  const ids = Array.from({ length: count }, (_, i) => `FR-0${i + 2}`).join(", ");
  return text.replace("- **Covers:** FR-01, INV-01\n- **Given**", `- **Covers:** FR-01, INV-01, ${ids}\n- **Given**`);
}

function withEffects(text, ...rows) {
  return text.replace("## Effects on shipped behaviour\n\nNone.\n", "## Effects on shipped behaviour\n\n" + SHIPPED_HEAD + rows.map((r) => r + "\n").join(""));
}

/** A slice spec the validator can read (tests/test_current.py): rules are [R-ID, signed-in value, outcome]. */
function makeSpec(num, title, { invs = [], frs = [], rules = [], scenarios = [["AC-01", "FR-01"]], effectsSection = null, epic = null, issue = null } = {}) {
  const sid = `SLICE-${String(num).padStart(3, "0")}`;
  const lines = [`# ${sid}: ${title}`, ""];
  if (epic) {
    const [name, epicId, epicIssue] = epic;
    const where = epicIssue ? `${epicId}, issue #${epicIssue}` : epicId;
    lines.push(`> Epic: ${name} (${where}). Slice issue: ` + (issue ? `#${issue}.` : "none."), "");
  }
  lines.push("## Summary", "", "- **Actor:** Member", "- **Trigger:** The member opens the page", "- **Outcome:** The page is shown", "",
    "## Scope", "", "### In scope", "", "- The page", "", "### Out of scope", "", "- Nothing else", "",
    "## Preconditions", "", "- The member is known", "", "## Invariants", "");
  lines.push(...invs.map(([ident, text]) => `- **${ident}:** ${text}`), "", "## Functional requirements", "");
  lines.push(...frs.map(([ident, text]) => `- **${ident}:** [Ubiquitous] ${text}`), "", "## Acceptance criteria", "");
  if (rules.length) {
    lines.push("### Decision matrix", "", "| Rule | Signed in | Expected outcome | Side effects | Covers |", "|---|---|---|---|---|");
    lines.push(...rules.map(([ident, value, outcome]) => `| ${ident} | ${value} | ${outcome} | None | ${frs.length ? frs[0][0] : "FR-01"} |`), "");
  }
  lines.push("### Scenarios", "");
  for (const [ident, covers] of scenarios) {
    lines.push(`#### ${ident}: It works`, "", `- **Covers:** ${covers}`, "- **Given** a member", "- **When** the member opens the page", "- **Then** the page is shown", "");
  }
  if (effectsSection !== null) lines.push("## Effects on shipped behaviour", "", effectsSection.replace(/\n+$/, ""), "");
  lines.push("## Open questions", "", "- None.", "");
  return lines.join("\n");
}

export function generate() {
  smallChanges();
  smallRequest();
}

/** A scenario whose saves name this checkout as /mach: slice resume names the interview method by its path in this
 * checkout, so the fixture is the same file whichever checkout generated it. */
function run(body, setUp = () => {}) {
  scenario((s) => {
    const saved = s.save.bind(s);
    s.save = (name, data) => saved(name, JSON.parse(JSON.stringify(data).replaceAll(repo, "/mach")));
    setUp(s);
    body(s);
  });
}

/** The spec and why the short interview would write, for this slice. */
function write(s, sliceId, text, tier = "Low") {
  const name = nameFor(sliceId);
  s.write(s.draft(s.a, `specs/slices/${name}`), text.replace("# SLICE-001:", `# ${sliceId}:`));
  s.write(s.draft(s.a, `product/intents/${sliceId}.md`), intent({ sliceId, name, tier }));
}

/**
 * One shipped slice on main (its rules in force), then small changes in every state the app shows: an adjustment
 * being drafted and then passing its check on the light path; a fix naming the shipped rule that is not holding; one
 * the check widened by a rule (four requirements); one widened on the product manager's word; the refusals; and one
 * marked ready on the light path.
 */
function smallChanges() {
  run((s) => {
    s.commitToMain({
      "specs/slices/SLICE-001-invite.md": makeSpec(1, "Invite by email", { invs: [["INV-01", "An invitation MUST name one email address."]],
        frs: [["FR-01", "The system SHALL send the invitation by email."], ["FR-02", EXPIRY]],
        rules: [["R1", "Yes", "Sent"], ["R2", "No", "Refused"]], effectsSection: "None.", epic: MEMBERSHIP }),
    }, "SLICE-001 shipped");
    s.projectAndEpic();
    s.capture("epic.current.small", "epic", "current", "EPIC-001", "--json");

    // An adjustment being drafted: started, nothing written yet.
    const adjustment = s.capture("slice.new.small", "slice", "new", "--epic", "EPIC-001", "--title", "Clearer expired invitation message",
      "--small", "--change", "adjustment").slice.slice_id;
    s.capture("slice.resume.small", "slice", "resume", adjustment);
    s.capture("slice.show.small-drafting", "slice", "show", adjustment);
    s.capture("status.small-drafting", "status");
    // Its spec written: the check keeps it small.
    write(s, adjustment, SPEC);
    s.capture("slice.check.small", "slice", "check", adjustment);
    s.capture("slice.show.small", "slice", "show", adjustment);

    // A fix: the shipped rule that is not holding, in force on main. Its spec keeps that rule, with the case that fails today.
    s.capture("slice.new.refused-small-not-in-force", "slice", "new", "--epic", "EPIC-001", "--title", "Expire invitations again",
      "--small", "--change", "fix", "--rule", "SLICE-001/FR-09");
    const fix = s.capture("slice.new.small-fix", "slice", "new", "--epic", "EPIC-001", "--title", "Expire invitations after 14 days again",
      "--small", "--change", "fix", "--rule", "SLICE-001/FR-02").slice.slice_id;
    write(s, fix, withEffects(SPEC, "| SLICE-001/FR-02 | kept | AC-01 | An invitation still expires after 14 days. |"));
    s.capture("slice.resume.small-fix", "slice", "resume", fix);
    s.capture("slice.check.small-fix", "slice", "check", fix);
    s.capture("slice.show.small-fix", "slice", "show", fix);

    // Widened by the check: four requirements is more than a small change has. Nothing in the spec is trimmed.
    const byRule = s.ok(s.a, "slice", "new", "--epic", "EPIC-001", "--title", "Help text on the expired invitation page",
      "--small", "--change", "adjustment").slice.slice_id;
    write(s, byRule, withFrs(SPEC));
    s.capture("slice.check.small-widened", "slice", "check", byRule);
    s.capture("slice.show.small-widened", "slice", "show", byRule);
    s.capture("slice.resume.small-widened", "slice", "resume", byRule);

    // Widened on the product manager's word, with their reason; then the refusals.
    const asked = s.ok(s.a, "slice", "new", "--epic", "EPIC-001", "--title", "Shorter reminder wording",
      "--small", "--change", "adjustment").slice.slice_id;
    write(s, asked, SPEC);
    s.capture("slice.widen", "slice", "widen", asked, "--why", "It should also change the reminder email, which is a second message.");
    s.capture("slice.show.small-widened-asked", "slice", "show", asked);
    s.capture("slice.widen.refused-already", "slice", "widen", asked, "--why", "Again.");
    const full = s.drafted({ title: "Invite a teammate" });
    s.capture("slice.widen.refused-full", "slice", "widen", full, "--why", "It is bigger.");
    s.capture("status.small-changes", "status");

    // The adjustment marked ready on the light path.
    s.capture("slice.ready.small", "slice", "ready", adjustment);
    s.capture("slice.show.small-ready", "slice", "show", adjustment);
    s.capture("status.small-ready", "status");

    // Marked ready, and that same act finds it is not small (a High risk tier): not marked ready, a full slice now.
    const atReady = s.ok(s.a, "slice", "new", "--epic", "EPIC-001", "--title", "Invitation link for a single sign-on workspace",
      "--small", "--change", "adjustment").slice.slice_id;
    write(s, atReady, SPEC, "High");
    s.capture("slice.ready.small-widened", "slice", "ready", atReady);
    s.capture("slice.show.small-widened-at-ready", "slice", "show", atReady);
  });
}

/** A request picked up as a small change. */
function smallRequest() {
  run((s) => {
    s.projectAndEpic();
    const found = s.ok(s.a, "refresh").requests.items.filter((item) => item.number === 42);
    if (found.length !== 1) throw new Error(`request #42: found ${found.length}`);
    s.capture("request.pick.small", "request", "pick", "42", "--epic", "EPIC-001", "--title", "Clearer invitation wording",
      "--small", "--change", "adjustment");
  }, (s) => s.useRequests());
}
