// M16: Shape, the part of Product Studio before epics (the shape_* scenarios of 0.38.1's web/fixtures/product_memory.py).
//
// Every case the Shape sketch shows and the awkward ones, each made by doing the real thing in the world Shape's own tests
// used (ShapeBase in tests/test_mach_shape.py and RouteBase in tests/test_mach_shape_route.py), with one exception said
// where it is made: "not determined" high-risk areas need a computer that cannot say which files a shipped slice changed,
// so that one answer from Git is withheld for the one size it is captured for.
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { ideaBody } from "../lib/issues.mjs";
import { FIXTURE, REPO, git, scenario, specFor } from "../lib/scenario.mjs";

// ---- the texts (copied from tests/test_mach_shape_brief.py, test_mach_shape.py, test_mach_shape_route.py and
// test_mach_policy_packs.py) ----

const BRIEF = `# Brief: Let members renew a loan themselves

## Problem

A member who wants more time with a book has to call or come in.

## Who has it

Members with items on loan. Desk staff at Central.

## Outcomes

- **O-1:** Members renew without calling the library.
  - How we would know: renewal calls at Central fall from about 40 a week to under 15 within two months.
- **O-2:** Members are not surprised by a renewal that was refused.
  - How we would know: complaints about unexpected fines after a refused renewal fall to none in a quarter.

## Not doing

Changing how many times a loan can be renewed.

## Assumptions

- **A-1:** Most renewal calls are for items nobody is waiting for. (assumed, not confirmed)
- **A-2:** Members who renew already sign in to the catalogue. (confirmed by the head of lending services on 2026-11-18)

## Open questions

None.

## Risks

A branch loses sight of items it wanted back for a display.

## What it touches

- Capabilities: Lending (EPIC-001), Member account
- Shipped rules: SLICE-004/FR-02, SLICE-007/INV-01
`;

const CASE = `# Case: Let members renew a loan themselves

## As the customer would hear it

You can now renew a loan from your account, at any hour, without calling us. If you cannot renew, the page tells you why.

## Hard questions

- **Q-1:** Who would not want this?
  - Answer: Desk staff at the small branches, who use renewal calls to check on older members.
- **Q-2:** What does it cost if A-1 is wrong?
  - Answer: Calls fall less than we hope, and O-1 is not met.
- **Q-3:** What would make us stop?
  - Not answered: the product manager wants the first month's numbers first.
`;

const FAULT = "AUTO-20261120T101500Z";
const REQUEST_BODY = "Members keep phoning to renew. Please let them renew online. Contact ada@example.com.";
const TEMPLATE_BODY = ideaBody({ problem: "Renewals take calls.", outcome: "Members renew themselves.", affected: "Members and desk staff.",
  constraints: "Same limits as the desk.", open_questions: "- Who answers when it is refused?" });

const O2 = "- **O-2:** Members are not surprised by a renewal that was refused.\n" +
  "  - How we would know: complaints about unexpected fines after a refused renewal fall to none in a quarter.\n";
const EFFECTS = "## Effects on shipped behaviour\n\n| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n" +
  "| SLICE-001/INV-02 | kept | AC-01 | Still one per address. |\n| SLICE-001/FR-09 | replaced | FR-09 | |\n";

function briefWith({ outcomes = 2, capabilities = "Lending (EPIC-001), Member account", rules = "SLICE-001/FR-01, SLICE-001/INV-02" } = {}) {
  const text = outcomes === 2 ? BRIEF : BRIEF.replace(O2, "");
  return text.replace("- Capabilities: Lending (EPIC-001), Member account", `- Capabilities: ${capabilities}`)
    .replace("- Shipped rules: SLICE-004/FR-02, SLICE-007/INV-01", `- Shipped rules: ${rules}`);
}

const SEVERAL = briefWith();
const EPIC = briefWith({ capabilities: "Lending (EPIC-001)" });
const ONE = briefWith({ outcomes: 1, capabilities: "Lending (EPIC-001)" });

const OWNER = "Data protection officer (@acme/privacy)";
const STATEMENT_1 = "An invitation email MUST name the workspace that sent it.";
const STATEMENT_2 = "Personal data MUST NOT be sent to a service outside the EU region.";

function packText({ name = "privacy", applies = ["all"], status = "active", owner = OWNER, statements = [STATEMENT_1, STATEMENT_2], title = "Privacy",
  extra = "" } = {}) {
  const lines = ["---", `id: POL-${name}`, `title: ${title}`, `owner: ${owner}`, `status: ${status}`, "applies-to:", ...applies.map((item) => `  - ${item}`),
    "---", "", `# ${title}`, "", ...statements.map((text, i) => `- **POL-${name}-${String(i + 1).padStart(2, "0")}:** ${text}`), ""];
  return lines.join("\n") + extra;
}

// ---- product_memory.py's constants for Shape ----

const LOOKUP_NOTES = {
  shipped_rules: [{ rule: "SLICE-001/FR-01", note: "An invitation is sent by email today; a renewal would reach members the same way." },
    { rule: "SLICE-001/INV-02", note: "One address, one membership: a renewal is for the member signed in." }],
  similar: [{ idea: "IDEA-001", note: "A reminder before the due date is about the same loans." },
    { request: 57, note: "Members asked for reminders by email." }],
  principles: [{ id: "PP-01", note: "A renewal refused today is explained by a person; here the page must do it." }],
  policies: [{ id: "POL-privacy-02", note: "A renewal notice must not leave the EU region." }],
};
const FINDING_BRIEF_PARTS = [
  ["  - How we would know: complaints about unexpected fines after a refused renewal fall to none in a quarter.",
    "  - How we would know: not written yet"],
  ["  - How we would know: renewal calls at Central fall from about 40 a week to under 15 within two months.",
    "  - How we would know: members are happier with renewals."],
  ["## Open questions\n\nNone.",
    "## Open questions\n\n- What does a member see when a renewal is refused because someone else is waiting? Who can answer: the head of lending services."],
];

// M16 clean-up: the board's ideas by the suffix of their idea.show fixture (shapeTransport.ts answers each idea with these).
const BOARD_IDEAS = { "IDEA-001": "request", "IDEA-002": "exploring", "IDEA-003": "brief-written", "IDEA-004": "fault", "IDEA-005": "not-now",
  "IDEA-006": "go", "IDEA-007": "change", "IDEA-008": "shaped-one-slice" };
const FAULT_TWO = "AUTO-20261120T094000Z";
const LONG_REASON = "Not now. The branches have nobody to run reading challenges before the summer, the children's librarians are already " +
  "covering two vacancies, and the schools asked us to wait until the new term so that teachers can join in. We should " +
  "come back to it in September with the head of children's services, when the summer reading scheme has finished and " +
  "we know how many volunteers stayed on. Nothing here says the idea is wrong; the timing is.";
const HEADER_ISSUES = { "SLICE-001": 40, "SLICE-002": 41 };

/** A shipped spec with the header line the Factory writes at dispatch: it names the slice's epic (taken off again before
 * any hash is compared). The specs the engine's own tests commit have none, so their rules carry no epic. */
function headed(text) {
  const lines = text.split("\n");
  const title = lines.findIndex((line) => line.startsWith("# "));
  const sliceId = Object.keys(HEADER_ISSUES).find((key) => text.includes(key));
  const header = `> Epic: Team membership (EPIC-001, issue #12). Slice issue: #${HEADER_ISSUES[sliceId]}.`;
  return [...lines.slice(0, title + 1), "", header, ...lines.slice(title + 1)].join("\n");
}

/** A brief that passes with warnings only: a vague way to know, and an open question. */
function warningsBrief(text) {
  for (const [old, now] of FINDING_BRIEF_PARTS.slice(1)) text = text.replace(old, now);
  return text;
}

function findingBrief(text) {
  for (const [old, now] of FINDING_BRIEF_PARTS) text = text.replace(old, now);
  return text;
}

// ---- Shape's world: ShapeBase and RouteBase, with the fixtures' own helpers ----

/** Shape's own test world: SLICE-001 shipped on main (the product manager's copy pulled), the stand-in for gh. */
function shapeScenario(body) {
  scenario((s) => {
    s.write(join(s.eng, "specs/slices/SLICE-001-invite-teammate.md"), FIXTURE);
    git(s.eng, "add", "-A");
    git(s.eng, "commit", "-q", "-m", "SLICE-001 shipped");
    git(s.eng, "push", "-q", "origin", "main");
    git(s.a, "pull", "-q"); // the product manager's copy; Studio itself never fetches
    body(new Shape(s));
  });
}

/** The helpers of ShapeBase, RouteBase and LookbackTest the scenarios use, over one Scenario. */
class Shape {
  constructor(s) {
    this.s = s;
  }

  path(relative, project = this.s.a) {
    return this.s.draft(project, relative);
  }

  /** Adds an idea (its title after `--`, as the host sends it). */
  add(title = "Let members renew a loan themselves", { project = this.s.a, from = [] } = {}) {
    return this.s.ok(project, "idea", "add", ...from, "--", title).idea;
  }

  writeBrief(ideaId, text) {
    this.s.write(this.path(`product/briefs/${ideaId}.md`), text);
  }

  writeCase(ideaId, text = CASE) {
    writeFileSync(this.path(`product/briefs/${ideaId}.case.md`), text);
  }

  brief(ideaId, text, title = null) {
    if (title) text = text.replace("# Brief: Let members renew a loan themselves", `# Brief: ${title}`);
    this.writeBrief(ideaId, text);
  }

  lookups(ideaId, data) {
    const source = join(this.s.root, `${ideaId}-lookups.json`);
    writeFileSync(source, JSON.stringify(data));
    return source;
  }

  /** The request cache as a refresh leaves it: these requests, each accepted (labelled by a writer) or not. */
  requestsCache(items) {
    const home = join(this.s.a, ".factory/studio");
    mkdirSync(home, { recursive: true });
    const cached = {};
    for (const [n, title, body, state] of items) {
      cached[String(n)] = { number: n, title, body, labels: ["mach:request"],
        decision: { state, labelled_by: "ben-pm", ...(state !== "accepted" ? { reason: "Not accepted." } : {}) } };
    }
    writeFileSync(join(home, "requests.json"), JSON.stringify({ schema_version: 1, repository: REPO, nonce: "0".repeat(32), picked: {}, outbox: [], items: cached }));
  }

  ideaIssues() {
    return this.s.issues("mach:idea");
  }

  go(text = SEVERAL, ideaId = "IDEA-001", title = "Let members renew a loan themselves") {
    if (!existsSync(this.path(`product/ideas/${ideaId}.json`))) this.add(title);
    this.writeBrief(ideaId, text);
    return this.s.ok(this.s.a, "verdict", "record", ideaId, "--decision", "go", "--reason", "Members ask for it at every desk.");
  }

  sized(text = SEVERAL, ideaId = "IDEA-001") {
    this.go(text, ideaId);
    return this.s.ok(this.s.a, "idea", "size", ideaId);
  }

  mapFile(data) {
    const source = join(this.s.root, "map.json");
    writeFileSync(source, JSON.stringify(data));
    return source;
  }

  recordMap(data, ideaId = "IDEA-001") {
    return this.s.ok(this.s.a, "idea", "map", ideaId, "--from", this.mapFile(data));
  }

  severalMap() {
    return { epics: [{ key: "E1", title: "Renew loans yourself", criteria: ["A member renews without calling"] },
      { key: "E2", title: "Member notices", criteria: ["A refusal says why"] }],
    slices: [{ key: "S1", title: "Renew a loan from my loans", scope: "One loan, from the loans page", epic: "E1",
      depends_on: [], outcomes: ["O-1"], cites: ["9-10"] },
    { key: "S2", title: "Say why a renewal is refused", scope: "The reason, on the loans page", epic: "E2",
      depends_on: ["S1"], outcomes: ["O-2"], cites: ["11-12"] }] };
  }

  /** SLICE-002 shipped on main: the fixture's rules again, keeping SLICE-001/INV-02 and replacing SLICE-001/FR-09. */
  shipSecondSlice(files = [], effects = EFFECTS) {
    const { s } = this;
    s.write(join(s.eng, "specs/slices/SLICE-002-invite-teammate.md"), specFor("SLICE-002", null, effects));
    for (const name of files) s.write(join(s.eng, name), "# code\n");
    git(s.eng, "add", "-A");
    git(s.eng, "commit", "-q", "-m", "SLICE-002 shipped");
    git(s.eng, "push", "-q", "origin", "main");
    git(s.a, "pull", "-q");
  }

  applied(text = SEVERAL, data = null) {
    this.s.projectAndEpic();
    this.sized(text);
    this.recordMap(data ?? this.severalMap());
    return this.s.ok(this.s.a, "idea", "apply", "IDEA-001");
  }

  /** What a refresh leaves when the slice's issue carries mach:shipped: the slice approved and saved, its issue seen shipped. */
  ship(sliceId) {
    const work = this.path(`product/slices/${sliceId}.json`);
    const data = JSON.parse(readFileSync(work, "utf8"));
    data.status = "approved_for_engineering";
    writeFileSync(work, JSON.stringify(data));
    const ledgerPath = join(this.s.a, ".factory/studio/issues.json");
    const ledger = existsSync(ledgerPath) ? JSON.parse(readFileSync(ledgerPath, "utf8")) : { schema_version: 1, slices: {}, epics: {} };
    (ledger.slices ??= {})[sliceId] = { saved: "github", number: 50, revision: 1, base_revision: 1, shipped: [], run: null, id: 9050 };
    (ledger.seen ??= {}).slices = { [sliceId]: [{ issue: 50, state_label: "mach:shipped", revision: 1, matches_approval: true }] };
    ledger.seen.refreshed_at = "2026-11-20T12:00:00Z";
    writeFileSync(ledgerPath, JSON.stringify(ledger));
  }

  /**
   * The environment of a computer that cannot say which files a shipped slice changed: a git on PATH that answers every
   * command but the one listing the integration commits that touched a slice spec. (0.38.1's fixture replaced the engine's
   * changed_files with one answering None, for this one capture.)
   */
  gitCannotSayChangedFiles() {
    const folder = join(this.s.root, "git-blind");
    mkdirSync(folder, { recursive: true });
    const real = this.s.env.PATH.split(":").map((p) => join(p, "git")).find((p) => p && existsSync(p));
    const wrapper = join(folder, "git");
    writeFileSync(wrapper, `#!/bin/sh
case " $* " in
  *" rev-list "*"--first-parent "*"specs/slices/"*) echo "fatal: this computer cannot say" >&2; exit 128 ;;
esac
exec "${real}" "$@"
`);
    chmodSync(wrapper, 0o755);
    return { PATH: [folder, this.s.env.PATH].join(":") };
  }
}

// ---- the scenarios ----

/** The ideas board: every stage, every source (typed, a request, an idea-template issue, a fault, a change to a shipped
 * rule), a No kept with its reason, lookups in all three groups, a brief that passes and one with a finding and warnings,
 * a case with one question not answered on purpose. */
export function shapeBoard() {
  shapeScenario((t) => {
    const { s } = t;
    s.commitToMain({ "policies/privacy/policy.md": packText() }, "privacy pack");
    t.shipSecondSlice();
    // The shipped specs name their epic in their header line, as the Factory writes it, so the rules looked up carry it.
    const headedSpecs = {};
    for (const name of ["SLICE-001-invite-teammate.md", "SLICE-002-invite-teammate.md"]) {
      headedSpecs[`specs/slices/${name}`] = headed(readFileSync(join(s.eng, "specs/slices", name), "utf8"));
    }
    s.commitToMain(headedSpecs, "specs with their epic");
    s.projectAndEpic();
    s.ok(s.a, "principle", "add", "--title", "Tell before refusing", "--statement", "A member MUST be told why a renewal is refused.",
      "--reason", "Members trust a reason.");
    s.capture("idea.list.empty", "idea", "list");
    t.requestsCache([[57, "Email a reminder two days before a loan is due", REQUEST_BODY, "accepted"],
      [58, "Let members renew a loan themselves", TEMPLATE_BODY, "accepted"],
      [59, "Not counted", "Body", "not_accepted"]]);
    // New: from a request issue.
    s.capture("idea.add.from-request", "idea", "add", "--from-request", "57", "--", "Email a reminder two days before a loan is due");
    s.capture("idea.add.refused-twice", "idea", "add", "--from-request", "57", "--", "Remind me again");
    s.capture("idea.add.refused-not-template", "idea", "add", "--from-issue", "57", "--", "Email a reminder");
    // Exploring: from an idea-template issue, with lookups in all three groups and a brief that does not pass yet.
    s.capture("idea.add.from-issue", "idea", "add", "--from-issue", "58", "--", "Let members renew a loan themselves");
    s.capture("idea.stage", "idea", "stage", "IDEA-002", "exploring");
    s.capture("idea.lookups", "idea", "lookups", "IDEA-002", "--from", t.lookups("IDEA-002", LOOKUP_NOTES));
    t.brief("IDEA-002", findingBrief(SEVERAL));
    s.capture("brief.check.finding", "brief", "check", "IDEA-002");
    s.capture("brief.show.finding", "brief", "show", "IDEA-002");
    s.capture("idea.show.exploring", "idea", "show", "IDEA-002");
    s.capture("idea.show.request", "idea", "show", "IDEA-001");
    // Brief written: typed by the product manager; its brief passes, its case has a question not answered on purpose.
    s.capture("idea.add", "idea", "add", "--", "Reserve a study room online");
    s.capture("case.show.refused-none", "case", "show", "IDEA-003");
    t.brief("IDEA-003", EPIC, "Reserve a study room online");
    s.capture("brief.check.passes", "brief", "check", "IDEA-003");
    s.capture("brief.show.passes", "brief", "show", "IDEA-003");
    t.writeCase("IDEA-003", CASE);
    s.capture("case.show", "case", "show", "IDEA-003");
    s.capture("case.check", "case", "check", "IDEA-003");
    s.capture("idea.show.brief-written", "idea", "show", "IDEA-003");
    // Decided No, from a fault, kept with its reason; the fault's own record on this computer is shown fenced.
    s.capture("idea.add.from-fault", "idea", "add", "--from-fault", FAULT, "--", "Overdue fine shown twice at self-checkout");
    const inbox = join(s.a, ".factory/inbox");
    mkdirSync(inbox, { recursive: true });
    writeFileSync(join(inbox, `${FAULT}.json`), JSON.stringify({ ticket_id: FAULT, title: "TypeError in fines.py",
      body: "Seen 14 times this week at self-checkout. Stack: fines.py line 88." }));
    s.capture("verdict.record.no", "verdict", "record", "IDEA-004", "--decision", "no",
      "--reason", "The fine is shown twice by the kiosk's own screen; it is the supplier's fault, not ours.");
    s.capture("idea.show.fault", "idea", "show", "IDEA-004");
    // The faults on this computer an idea may start from: one already started, one not.
    writeFileSync(join(inbox, `${FAULT_TWO}.json`), JSON.stringify({ ticket_id: FAULT_TWO, title: "Timeout when renewing from the catalogue",
      state: "open", occurrences_ingested: 6, last_seen: "2026-11-20T09:40:00Z" }));
    s.capture("idea.faults", "idea", "faults");
    // Decided Not now, typed, with no brief at all.
    t.add("Reading challenges for children");
    s.capture("verdict.record.not-now", "verdict", "record", "IDEA-005", "--decision", "not-now",
      "--reason", "Worth doing after the summer. The branches have nobody to run it before then.");
    s.capture("idea.show.not-now", "idea", "show", "IDEA-005");
    // Decided Go.
    t.add("Members pay fines online");
    t.brief("IDEA-006", ONE, "Members pay fines online");
    s.capture("verdict.record.go", "verdict", "record", "IDEA-006", "--decision", "go",
      "--reason", "Members ask for it at every desk, and the payment provider is already approved.");
    s.capture("idea.show.go", "idea", "show", "IDEA-006");
    // Exploring: a change to what exists, from a shipped rule, with its starter brief.
    s.capture("idea.change", "idea", "change", "SLICE-001/INV-02", "--title", "Let one address hold two memberships");
    s.capture("idea.change.refused-replaced", "idea", "change", "SLICE-001/FR-09");
    s.capture("idea.show.change", "idea", "show", "IDEA-007");
    s.capture("brief.check.change-starter", "brief", "check", "IDEA-007");
    s.capture("brief.show.change-starter", "brief", "show", "IDEA-007");
    s.capture("brief.show.refused-none", "brief", "show", "IDEA-001");
    // Shaped into work.
    t.add("Show members what they have on loan");
    t.brief("IDEA-008", ONE, "Show members what they have on loan");
    s.ok(s.a, "verdict", "record", "IDEA-008", "--decision", "go", "--reason", "Members ask what they have out.");
    s.ok(s.a, "idea", "size", "IDEA-008");
    t.recordMap({ epics: [], slices: [{ key: "S1", title: "Show my loans", scope: "The member's loans, on one page", epic: "EPIC-001",
      depends_on: [], outcomes: ["O-1"], cites: ["9-10"] }] }, "IDEA-008");
    s.ok(s.a, "idea", "apply", "IDEA-008");
    s.capture("idea.show.shaped-one-slice", "idea", "show", "IDEA-008");
    for (const [ideaId, suffix] of Object.entries(BOARD_IDEAS)) { // each board idea's map-status, to answer beside its idea.show
      s.capture(`idea.map-status.${suffix}`, "idea", "map-status", ideaId);
    }
    s.capture("idea.list.board", "idea", "list");
    s.capture("status.ideas", "status");
    s.capture("refresh.ideas-none-saved", "refresh");
  });
}

/** A verdict gone stale when the brief changed; Go refused without a passing brief; GitHub unreachable; recorded with
 * nobody signed in, then refused for GitHub until it is recorded again. */
export function shapeVerdicts() {
  shapeScenario((t) => {
    const { s } = t;
    s.projectAndEpic();
    t.add("Let members renew a loan themselves");
    s.capture("verdict.record.refused-go-without-brief", "verdict", "record", "IDEA-001", "--decision", "go", "--reason", "Yes.");
    t.brief("IDEA-001", ONE);
    s.ok(s.a, "verdict", "record", "IDEA-001", "--decision", "go", "--reason", "Members ask for it at every desk.");
    t.brief("IDEA-001", ONE.replace("call or come in", "phone or visit"));
    s.capture("brief.show.stale-verdict", "brief", "show", "IDEA-001");
    s.capture("idea.show.stale-verdict", "idea", "show", "IDEA-001");
    s.capture("brief.check.stale-verdict", "brief", "check", "IDEA-001");
    s.capture("status.ideas-stale-verdict", "status");
    s.ghFails("*", undefined, false);
    // GitHub cannot be reached: the verdict is recorded here without a GitHub name, as 0.38.1 recorded it.
    s.capture("verdict.record.offline", "verdict", "record", "IDEA-001", "--decision", "go", "--reason", "Still yes.");
    s.setGh({ fail: {} });
    s.setGh({ signed_in: false });
    s.capture("verdict.record.no-login", "verdict", "record", "IDEA-001", "--decision", "go", "--reason", "Still yes.");
    s.setGh({ signed_in: true });
    s.capture("idea.publish.refused-no-login", "idea", "publish", "IDEA-001");
  });
}

/** Size and route: one slice, an epic with high-risk areas not determined, several epics reaching sign-in and billing;
 * sizing refused without a Go; a route gone stale. */
export function shapeRoutes() {
  shapeScenario((t) => {
    const { s } = t;
    t.shipSecondSlice(["src/auth/login.py", "src/billing/invoice.py", "src/catalogue/search.py"]);
    s.projectAndEpic();
    t.go(ONE, "IDEA-001", "Renew one loan from my loans");
    s.capture("idea.size.one-slice", "idea", "size", "IDEA-001");
    t.go(EPIC, "IDEA-002", "Let members renew a loan themselves");
    // This computer cannot say which files SLICE-001 changed.
    s.capture("idea.size.epic", "idea", "size", "IDEA-002", { env: t.gitCannotSayChangedFiles() });
    t.go(briefWith({ rules: "SLICE-002/FR-01, SLICE-001/FR-01" }), "IDEA-003", "Renew loans and pay fines in one place");
    s.capture("idea.size.several-epics", "idea", "size", "IDEA-003");
    s.capture("idea.show.sized", "idea", "show", "IDEA-003"); // a Go and a route, no map yet
    s.capture("idea.map-status.sized", "idea", "map-status", "IDEA-003");
    t.add("Reading challenges for children");
    s.capture("idea.size.refused-no-go", "idea", "size", "IDEA-004");
    t.brief("IDEA-001", ONE.replace("call or come in", "phone or visit"));
    s.capture("idea.show.stale-route", "idea", "show", "IDEA-001");
    s.capture("idea.map-status.stale-route", "idea", "map-status", "IDEA-001");
    s.capture("idea.map.refused-stale", "idea", "map", "IDEA-001", "--from", t.mapFile({ epics: [], slices: [] }));
    s.capture("status.ideas-routes", "status");
  });
}

/** M18: the small-change route: one outcome in one capability, one shipped rule, nothing in a high-risk area. Its map
 * holds one slice; applying it is refused until the product manager says which kind it is, then makes a small draft. */
export function shapeSmallChange() {
  shapeScenario((t) => {
    const { s } = t;
    s.projectAndEpic();
    t.go(briefWith({ outcomes: 1, capabilities: "Lending (EPIC-001)", rules: "SLICE-001/INV-02" }), "IDEA-001", "Say who to ask when a renewal is refused");
    s.capture("idea.size.small-change", "idea", "size", "IDEA-001");
    t.recordMap({ epics: [], slices: [{ key: "S1", title: "Say who to ask", scope: "The refusal message on the loans page",
      epic: "EPIC-001", depends_on: [], outcomes: ["O-1"], cites: ["9-10"] }] });
    s.capture("idea.show.small-change", "idea", "show", "IDEA-001");
    s.capture("idea.map-status.small-change", "idea", "map-status", "IDEA-001");
    s.capture("idea.apply.refused-small-kind", "idea", "apply", "IDEA-001");
    s.capture("idea.apply.small-change", "idea", "apply", "IDEA-001", "--change", "adjustment");
  });
}

/** The map: an outcome no slice carries, settled to a slice and out of scope, applied, applied again; the chain. */
export function shapeMap() {
  shapeScenario((t) => {
    const { s } = t;
    s.projectAndEpic();
    t.sized(SEVERAL);
    const partial = t.severalMap();
    partial.slices = partial.slices.slice(0, 1);
    partial.epics = partial.epics.slice(0, 1);
    partial.slices.push({ key: "S2", title: "Renew from the catalogue", scope: "One loan, from the catalogue", epic: "EPIC-001",
      depends_on: ["S1"], outcomes: ["O-1"], cites: ["9"] });
    s.capture("idea.map.uncovered", "idea", "map", "IDEA-001", "--from", t.mapFile(partial));
    s.capture("idea.map-status.uncovered", "idea", "map-status", "IDEA-001");
    s.capture("idea.show.uncovered", "idea", "show", "IDEA-001");
    s.capture("status.ideas-settle", "status");
    s.capture("idea.apply.refused-unsettled", "idea", "apply", "IDEA-001");
    s.capture("idea.settle.refused-carried", "idea", "settle", "IDEA-001", "--outcome", "O-1", "--as", "later");
    s.capture("idea.settle", "idea", "settle", "IDEA-001", "--outcome", "O-2", "--as", "slice:S2", "--reason", "The catalogue says why.");
    s.capture("idea.map-status.settled", "idea", "map-status", "IDEA-001");
    s.capture("idea.show.settled", "idea", "show", "IDEA-001");
    s.capture("status.ideas-apply", "status");
    s.capture("idea.apply", "idea", "apply", "IDEA-001");
    s.capture("idea.apply.again", "idea", "apply", "IDEA-001");
    s.capture("idea.map-status.applied", "idea", "map-status", "IDEA-001");
    s.capture("idea.show.applied", "idea", "show", "IDEA-001");
    s.writeSlice(s.a, "SLICE-005");
    s.capture("slice.show.from-idea", "slice", "show", "SLICE-005");
    s.capture("slice.resume.from-idea", "slice", "resume", "SLICE-005");
    s.capture("idea.chain", "idea", "chain", "IDEA-001");
    s.capture("idea.show.shaped", "idea", "show", "IDEA-001");
    s.capture("idea.map-status.shaped", "idea", "map-status", "IDEA-001");
    // An epic route whose second outcome is out of scope, in the product manager's words.
    t.go(EPIC, "IDEA-002", "Renew loans from the catalogue");
    s.ok(s.a, "idea", "size", "IDEA-002");
    t.recordMap({ epics: [], slices: [{ key: "S1", title: "Renew from the catalogue", scope: "One loan", epic: "EPIC-001",
      depends_on: [], outcomes: ["O-1"], cites: ["9-10"] },
    { key: "S2", title: "Renew every loan at once", scope: "All loans", epic: "EPIC-001",
      depends_on: ["S1"], outcomes: ["O-1"], cites: ["9"] }] }, "IDEA-002");
    s.capture("idea.settle.out-of-scope", "idea", "settle", "IDEA-002", "--outcome", "O-2", "--as", "out-of-scope",
      "--reason", "Refusals are explained by the desk for now.");
    s.capture("idea.show.mapped", "idea", "show", "IDEA-002");
    s.capture("idea.map-status.mapped", "idea", "map-status", "IDEA-002");
  });
}

/** Look back: not yet allowed (nothing shipped), allowed once a slice shipped, recorded and posted once on the idea's
 * issue, the same words not posted again, an assumption, a note refused; the chain with a result. */
export function shapeLookBack() {
  shapeScenario((t) => {
    const { s } = t;
    s.projectAndEpic();
    t.sized(SEVERAL);
    t.recordMap(t.severalMap());
    s.ok(s.a, "idea", "apply", "IDEA-001");
    s.capture("idea.publish.shaped", "idea", "publish", "IDEA-001");
    s.capture("lookback.record.refused-not-shipped", "lookback", "record", "IDEA-001", "--outcome", "O-1", "--result", "met",
      "--note", "Calls at Central were down to 11 a week.");
    s.capture("status.ideas-shaped", "status");
    t.ship("SLICE-005");
    s.capture("status.ideas-look-back", "status");
    s.capture("idea.show.look-back", "idea", "show", "IDEA-001");
    s.capture("idea.map-status.look-back", "idea", "map-status", "IDEA-001");
    s.capture("lookback.record", "lookback", "record", "IDEA-001", "--outcome", "O-1", "--result", "met",
      "--note", "Calls at Central were down to 11 a week by the start of March.");
    s.capture("lookback.record.again", "lookback", "record", "IDEA-001", "--outcome", "O-1", "--result", "met",
      "--note", "Calls at Central were down to 11 a week by the start of March.");
    s.capture("lookback.record.assumption", "lookback", "record", "IDEA-001", "--assumption", "A-1", "--result", "wrong",
      "--note", "About half the calls were about held items. O-1 was met anyway.");
    s.capture("lookback.record.too-early", "lookback", "record", "IDEA-001", "--outcome", "O-2", "--result", "too-early",
      "--note", "One quarter has not passed yet.");
    s.capture("lookback.record.refused-secret", "lookback", "record", "IDEA-001", "--assumption", "A-2", "--result", "confirmed",
      "--note", "token ghp_" + "A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r8");
    s.capture("idea.show.looked-back", "idea", "show", "IDEA-001");
    s.capture("idea.map-status.looked-back", "idea", "map-status", "IDEA-001");
    s.capture("idea.chain.looked-back", "idea", "chain", "IDEA-001");
  });
}

/** Look back with nobody signed in to GitHub: kept on this computer only. */
export function shapeLookBackWithoutGithub() {
  shapeScenario((t) => {
    const { s } = t;
    s.setGh({ signed_in: false });
    t.applied(ONE, { epics: [], slices: [{ key: "S1", title: "Renew a loan", scope: "One loan", epic: "EPIC-001",
      depends_on: [], outcomes: ["O-1"], cites: ["9"] }] });
    t.ship("SLICE-005");
    s.capture("lookback.record.folder", "lookback", "record", "IDEA-001", "--outcome", "O-1", "--result", "too-early",
      "--note", "One month of numbers only.");
  });
}

/** Published to GitHub, again with nothing to change, changed on GitHub after its verdict, publishing stopped part way,
 * and another product manager's idea holding the same number. */
export function shapePublish() {
  shapeScenario((t) => {
    const { s } = t;
    s.projectAndEpic();
    t.go(ONE, "IDEA-001", "Let members renew a loan themselves");
    s.capture("idea.publish", "idea", "publish", "IDEA-001");
    s.capture("idea.publish.again", "idea", "publish", "IDEA-001");
    s.capture("idea.show.on-github", "idea", "show", "IDEA-001");
    s.capture("refresh.ideas", "refresh");
    const number = t.ideaIssues()[0].number;
    s.changeIssue(number, { body: s.issue(number).body.replaceAll("under 15", "under 5") });
    s.capture("refresh.ideas-changed", "refresh");
    s.capture("status.ideas-changed", "status");
    s.capture("idea.list.changed", "idea", "list");
    s.capture("idea.show.changed", "idea", "show", "IDEA-001");
    s.ok(s.a, "idea", "publish", "IDEA-001"); // publishing again puts the saved brief back
    // Stopped part way: the issue is made, the verdict comment's answer is lost.
    t.go(ONE, "IDEA-002", "Members pay fines online");
    s.lose("issue comment");
    s.capture("idea.publish.refused-stopped", "idea", "publish", "IDEA-002");
    s.capture("status.ideas-unfinished", "status");
    s.capture("idea.show.unfinished", "idea", "show", "IDEA-002");
    s.capture("idea.publish.finished", "idea", "publish", "IDEA-002");
    // Ben's IDEA-003 is on GitHub; Ada's own IDEA-003 must take another number.
    s.setGh({ me: "ben-pm" });
    t.add("Their idea", { project: s.b });
    t.add("Their second idea", { project: s.b });
    t.add("Their third idea", { project: s.b });
    s.ok(s.b, "idea", "publish", "IDEA-003");
    s.setGh({ me: "ada-pm" });
    t.add("Reserve a study room online");
    s.ok(s.a, "refresh"); // the next read of GitHub sees Ben's IDEA-003
    s.capture("idea.show.number-taken", "idea", "show", "IDEA-003");
    s.capture("status.ideas-number-taken", "status");
    s.capture("idea.renumber", "idea", "renumber", "IDEA-003"); // the product manager may still renumber on their own
    // Never blocked: Ben's IDEA-005 is on GitHub before Ada's read; publishing Ada's IDEA-005 gives it the next free number and
    // saves it in the same act. (The file keeps its old name, from when this was refused.)
    s.setGh({ me: "ben-pm" });
    t.add("Their fourth idea", { project: s.b });
    t.add("Their fifth idea", { project: s.b });
    s.ok(s.b, "idea", "publish", "IDEA-005");
    s.setGh({ me: "ada-pm" });
    t.add("Lend board games");
    s.capture("idea.publish.refused-number-taken", "idea", "publish", "IDEA-005");
  });
}

/** The states the screens built by altering other fixtures: a brief with warnings only; a case with every question
 * answered and one with a question that has no answer; a decided idea with a long reason; a map with route blockers; an
 * idea file that cannot be read; no fault on this computer. */
export function shapeAwkward() {
  const notAnswered = "  - Not answered: the product manager wants the first month's numbers first.\n";
  shapeScenario((t) => {
    const { s } = t;
    s.projectAndEpic();
    t.add("Let members renew a loan themselves");
    t.brief("IDEA-001", warningsBrief(SEVERAL));
    s.capture("brief.check.warnings", "brief", "check", "IDEA-001");
    s.capture("brief.show.warnings", "brief", "show", "IDEA-001");
    s.capture("brief.check.unchanged", "brief", "check", "IDEA-001"); // checked again with nothing changed
    t.writeCase("IDEA-001", CASE.replace(notAnswered, "  - Answer: Fewer than 20 renewals online in the first month.\n"));
    s.capture("case.show.all-answered", "case", "show", "IDEA-001");
    s.capture("case.check.all-answered", "case", "check", "IDEA-001");
    t.writeCase("IDEA-001", CASE.replace(notAnswered, ""));
    s.capture("case.show.unanswered", "case", "show", "IDEA-001");
    s.capture("case.check.unanswered", "case", "check", "IDEA-001");
    t.add("Reading challenges for children");
    s.capture("verdict.record.long-reason", "verdict", "record", "IDEA-002", "--decision", "not-now", "--reason", LONG_REASON);
    s.capture("idea.show.long-reason", "idea", "show", "IDEA-002");
    // A map with route blockers: the brief changed after the map was recorded, so the Go and the route no longer hold.
    t.go(EPIC, "IDEA-003", "Renew loans from the catalogue");
    s.ok(s.a, "idea", "size", "IDEA-003");
    t.recordMap({ epics: [], slices: [{ key: "S1", title: "Renew from the catalogue", scope: "One loan", epic: "EPIC-001",
      depends_on: [], outcomes: ["O-1"], cites: ["9-10"] },
    { key: "S2", title: "Say why a renewal is refused", scope: "The reason", epic: "EPIC-001",
      depends_on: ["S1"], outcomes: ["O-2"], cites: ["11-12"] }] }, "IDEA-003");
    t.brief("IDEA-003", EPIC.replace("call or come in", "phone or visit"));
    s.capture("idea.map-status.blockers", "idea", "map-status", "IDEA-003");
    s.capture("idea.show.blockers", "idea", "show", "IDEA-003");
    s.capture("idea.list.long-reason", "idea", "list");
    s.capture("status.ideas-long-reason", "status");
    // An idea's record that cannot be read: the board lists it as unreadable, and showing it is refused.
    writeFileSync(t.path("product/ideas/IDEA-004.json"), "{ not json");
    s.capture("idea.list.unreadable", "idea", "list");
    s.capture("status.ideas-unreadable", "status");
    s.capture("idea.show.refused-unreadable", "idea", "show", "IDEA-004");
    s.capture("idea.faults.empty", "idea", "faults");
  });
}

/** No GitHub on this computer: the idea and its verdict go to the ready folder in the workspace. */
export function shapePublishToTheFolder() {
  shapeScenario((t) => {
    const { s } = t;
    s.setGh({ signed_in: false });
    s.projectAndEpic();
    t.go(ONE, "IDEA-001", "Let members renew a loan themselves");
    s.capture("idea.publish.folder", "idea", "publish", "IDEA-001");
    s.capture("status.ideas-folder", "status");
    s.capture("idea.show.folder", "idea", "show", "IDEA-001");
  });
}
