// One product manager's project on GitHub, the builders' question, a slice saved by someone else, and a computer
// signed out of GitHub: the five scenarios 0.38.1's web/fixtures/generate.py defined itself.
import { readFileSync, writeFileSync } from "node:fs";
import { approvalComment, comment, parseSliceBody, sliceIssueBody, textSha256 } from "../lib/issues.mjs";
import { intentFor, scenario, specFor, NETWORK_DOWN } from "../lib/scenario.mjs";

const OPEN_QUESTIONS = "## Open questions\n\n- Does a removed teammate keep access until the end of the billing period? Follow up: ask Finance.\n" +
  "- Can an admin remove themselves? Follow up: ask the product owner.";

const QUESTION = "FR-02 says a pending invitation holds a seat, but INV-03 says only accepted members count against the seat limit. Which one wins?";

const MOMENT_LABELS = { building: "mach:building", question: "mach:question", shipped: "mach:shipped" };

const pad = (n) => String(n).padStart(2, "0");

/** What the Factory writes on a slice's issue (the ticket station's own template), dated by the stand-in's clock. */
function factorySays(s, number, moment, question = null) {
  const state = s.gh();
  const issue = state.issues[String(number)];
  const marker = parseSliceBody(issue.body);
  const { body } = comment(moment, [`${marker.slice_id}@r${marker.revision}`], "0".repeat(32), question);
  state.clock = (state.clock ?? 0) + 3600;
  const c = state.clock;
  const at = `2026-11-17T${pad(10 + Math.floor(c / 3600))}:${pad(Math.floor(c / 60) % 60)}:${pad(c % 60)}Z`;
  issue.comments.push({ login: "erin-eng", body, created_at: at, updated_at: at });
  issue.labels = [{ name: "mach:slice" }, { name: MOMENT_LABELS[moment] }];
  if (moment === "shipped") issue.state = "CLOSED";
  s.writeGh(state);
}

/** Someone else (Ben) saves a newer revision of a slice on its issue, with his approval comment. */
function benSavesNewer(s, number, sliceId, words) {
  const marker = parseSliceBody(s.issue(number).body);
  const spec = specFor(sliceId) + words;
  const newer = sliceIssueBody(sliceId, marker.revision + 1, marker.epic, [], intentFor(sliceId), spec);
  const approval = approvalComment(sliceId, marker.revision + 1, "ben-pm", textSha256(spec), textSha256(intentFor(sliceId)));
  s.changeIssue(number, { body: newer, comments: [...s.issue(number).comments, { login: "ben-pm", body: approval }] });
}

/** One product manager's project on GitHub, from nothing to slices in every state the engine reports. */
function onGithub() {
  scenario((s) => {
    s.capture("status.empty", "status");
    s.capture("where", "where");
    s.capture("project.init", "project", "init", "--id", "team-space", "--name", "Team Space", "--vision", "Teams work together without friction.",
      "--outcome", "Teams can work together", "--outcome", "Admins stay in control of who has access");
    s.capture("epic.add", "epic", "add", "--title", "Team membership", "--criterion", "Only invited people can join", "--criterion", "Admins can see who is invited");
    s.capture("status.project-and-epic", "status");
    s.capture("slice.new", "slice", "new", "--epic", "EPIC-001", "--title", "Invite a teammate");
    s.capture("slice.ready.refused-no-spec", "slice", "ready", "SLICE-001");
    s.capture("slice.resume.no-spec", "slice", "resume", "SLICE-001");
    s.writeSlice(s.a, "SLICE-001");
    s.capture("slice.pause", "slice", "pause", "SLICE-001", "--note", "Settled who may invite and the seat limit. Next: do invitations expire?");
    s.capture("slice.check.ready", "slice", "check", "SLICE-001");
    s.capture("slice.resume.ready", "slice", "resume", "SLICE-001");
    s.capture("slice.show.ready", "slice", "show", "SLICE-001");
    s.capture("status.slice-ready", "status");
    const first = s.capture("slice.ready", "slice", "ready", "SLICE-001").issue;
    s.capture("slice.show.on-github", "slice", "show", "SLICE-001");
    s.capture("status.on-github", "status");
    s.capture("refresh.on-github", "refresh");

    // A slice that needs the first, marked ready, then a question from the builders.
    s.capture("slice.new.with-dependency", "slice", "new", "--epic", "EPIC-001", "--title", "Remove a teammate", "--depends-on", "SLICE-001");
    const remove = s.artifactId("Remove a teammate");
    s.writeSlice(s.a, remove);
    s.capture("status.with-dependency", "status");
    const second = s.ok(s.a, "slice", "ready", remove).issue;

    // Two more slices marked ready: one ships, one is edited on GitHub after approval.
    const resend = s.drafted({ title: "Resend an invitation" });
    const third = s.ok(s.a, "slice", "ready", resend).issue;
    const rename = s.drafted({ title: "Rename a teammate" });
    const fourth = s.ok(s.a, "slice", "ready", rename).issue;

    // The builders take the first, ask about the second, ship the third; someone edits the fourth.
    factorySays(s, first, "building");
    factorySays(s, second, "question", QUESTION);
    factorySays(s, third, "building");
    factorySays(s, third, "shipped");
    s.changeIssue(fourth, { body: s.issue(fourth).body.replace("An admin", "Anyone") });
    s.capture("refresh.states", "refresh");
    s.capture("status.states", "status");

    // Reopening a slice the builders have started.
    s.capture("slice.reopen", "slice", "reopen", "SLICE-001");
    s.capture("status.after-reopen", "status");
    s.writeSlice(s.a, "SLICE-001", null, "\nA clarification.\n");
    s.ok(s.a, "slice", "ready", "SLICE-001");

    // Someone else saves a newer version of the fourth while it is reopened here.
    s.ok(s.a, "slice", "reopen", rename);
    // Adapted: mach's refresh brings a newer version from GitHub into a reopened copy that is unchanged (0.38.1 left it
    // as newer elsewhere), so Ada changes hers first and there are two versions to choose from.
    s.writeSlice(s.a, rename, null, "\nAda's own words.\n");
    benSavesNewer(s, fourth, rename, "\nChanged by Ben.\n");
    s.capture("refresh.newer-elsewhere", "refresh");
    s.capture("status.newer-elsewhere", "status");
    s.capture("reconcile.theirs", "reconcile", rename, "--take", "theirs");
    // Never blocked: Ben saves once more, and Ada marks her own text ready over it. Hers replaces it; Ben's is kept. (The file
    // keeps its old name, from when this was refused.)
    benSavesNewer(s, fourth, rename, "\nChanged by Ben again.\n");
    // Adapted: mach's reconcile names the spec file it takes from GitHub after the slice's title (0.38.1 kept the old
    // name), so Ada's words go into the file the draft has, not a second one.
    s.write(s.specPath(rename), specFor(rename, null, "\nAda's own words.\n"));
    s.write(s.draft(s.a, `product/intents/${rename}.md`), intentFor(rename));
    s.capture("slice.ready.refused-newer-elsewhere", "slice", "ready", rename);

    // A draft whose number another slice on GitHub already uses.
    const taken = s.drafted({ title: "Invite by link" });
    const state = s.gh();
    const other = sliceIssueBody(taken, 1, 1, [], intentFor(taken), specFor(taken));
    state.issues["77"] = { number: 77, id: 9077, title: "Someone else's slice", body: other, state: "OPEN", labels: [{ name: "mach:slice" }],
      comments: [], events: [], sub_issues: [], author: { login: "ben-pm" }, updatedAt: "2026-11-10T09:00:00Z" };
    s.writeGh(state);
    s.capture("refresh.number-taken", "refresh");
    s.capture("status.number-taken", "status");
    s.capture("slice.ready.refused-number-taken", "slice", "ready", taken);
    s.capture("slice.renumber", "slice", "renumber", taken);

    // A draft with open questions, then with validator errors; a second epic.
    const openSlice = s.ok(s.a, "slice", "new", "--epic", "EPIC-001", "--title", "Invite a teammate by email").slice.slice_id;
    s.writeSlice(s.a, openSlice);
    const specFile = s.draft(s.a, `specs/slices/${openSlice}-invite-teammate.md`);
    writeFileSync(specFile, readFileSync(specFile, "utf8").replace("## Open questions\n\n- None.", OPEN_QUESTIONS));
    s.capture("slice.check.open-questions", "slice", "check", openSlice);
    s.capture("slice.show.open-questions", "slice", "show", openSlice);
    s.capture("slice.ready.refused-open-questions", "slice", "ready", openSlice);
    const text = readFileSync(specFile, "utf8");
    writeFileSync(specFile, text.slice(0, text.indexOf("## Invariants")) + text.slice(text.indexOf("## Functional requirements")));
    s.capture("slice.check.errors", "slice", "check", openSlice);
    s.capture("slice.show.errors", "slice", "show", openSlice);
    writeFileSync(specFile, text);
    s.ok(s.a, "slice", "check", openSlice);
    s.ok(s.a, "epic", "add", "--title", "Workspace settings", "--criterion", "Admins can rename the workspace");
    s.ok(s.a, "slice", "new", "--epic", "EPIC-002", "--title", "Rename the workspace");
    s.capture("validate", "validate");
    s.capture("refresh.rich", "refresh");
    s.capture("status.rich", "status");
    s.capture("slice.move", "slice", "move", resend, "--before", remove);
    s.capture("slice.move.refused-other-epic", "slice", "move", resend, "--before", "SLICE-008");
    s.capture("status.moved", "status");
    s.lose("api PATCH priority");
    s.ok(s.a, "refresh");
    s.capture("slice.move.refused-interrupted", "slice", "move", resend, "--first");
    s.capture("status.move-unfinished", "status");
    s.capture("slice.move.finished", "slice", "move", resend, "--first");

    // Saving stops part way: the slice is approved, and marking it ready again finishes the job.
    const interrupted = s.drafted({ title: "Invite with a message" });
    s.lose("api POST sub_issues");
    s.capture("slice.ready.refused-interrupted", "slice", "ready", interrupted);
    s.capture("status.finish-ready", "status");

    // GitHub cannot be reached.
    s.ghFails("*", NETWORK_DOWN, false);
    s.capture("refresh.offline", "refresh");
    s.capture("status.offline", "status");
  });
}

/** The builders ask a question about a slice; the product manager reopens it and the interview starts from it. */
function buildersQuestion() {
  scenario((s) => {
    s.projectAndEpic();
    s.drafted();
    const number = s.ready().issue;
    factorySays(s, number, "question", QUESTION);
    s.capture("refresh.question", "refresh");
    s.capture("status.question", "status");
    s.capture("slice.show.question", "slice", "show", "SLICE-001");
    s.capture("slice.reopen.question", "slice", "reopen", "SLICE-001");
    s.capture("slice.resume.question", "slice", "resume", "SLICE-001");
  });
}

const BEN_INIT = ["project", "init", "--id", "team-space", "--name", "Team Space", "--vision", "Teams work together.", "--outcome", "Teams can work together"];

/** Ben's workspace has the project; Ada saved a slice he does not have. Refresh lists it as on GitHub only, and he opens it here. */
function someoneElses() {
  scenario((s) => {
    s.projectAndEpic();
    s.drafted();
    s.ready();
    s.ok(s.b, ...BEN_INIT);
    s.capture("refresh.elsewhere", "refresh", { project: s.b });
    s.capture("status.elsewhere", "status", { project: s.b });
    s.capture("slice.take", "slice", "take", "3", { project: s.b });
    s.capture("slice.take.again", "slice", "take", "SLICE-001", { project: s.b });
    s.capture("status.after-take", "status", { project: s.b });
  });
}

/** Ben already has a different EPIC-001, so Ada's slice under hers cannot be opened until he renumbers his. */
function someoneElsesRefused() {
  scenario((s) => {
    s.projectAndEpic();
    s.drafted();
    s.ready();
    s.ok(s.b, ...BEN_INIT);
    s.ok(s.b, "epic", "add", "--title", "Billing", "--criterion", "Invoices are sent");
    s.ok(s.b, "refresh");
    s.capture("slice.take.refused-epic", "slice", "take", "3", { project: s.b });
  });
}

/** No GitHub tool on this computer: a slice marked ready is written to the ready folder. */
function withoutGh() {
  scenario((s) => {
    s.setGh({ signed_in: false });
    s.projectAndEpic();
    s.drafted();
    s.capture("slice.ready.folder", "slice", "ready", "SLICE-001");
    s.capture("status.folder", "status");
    s.capture("slice.reopen.folder", "slice", "reopen", "SLICE-001");
  });
}

/**
 * 0.52.0: an epic's scope. Who sees a difference and what to show, MACH's scope note on a bare capability, a ready
 * slice moved to another epic (its warning first, in status) and an epic split. The flag names are the `mach studio`
 * ones for the operations' arguments (for, demo, to_epic, slice).
 */
function epicScope() {
  scenario((s) => {
    s.projectAndEpic();
    s.drafted();
    s.ready();
    s.drafted({ title: "Remove a teammate" });
    s.drafted({ title: "Invite by link" });
    // SLICE-002 reopened twice: its status carries a scope note.
    s.ready("SLICE-002");
    s.ok(s.a, "slice", "reopen", "SLICE-002");
    s.ready("SLICE-002");
    s.ok(s.a, "slice", "reopen", "SLICE-002");
    s.capture("epic.add.scope", "epic", "add", "--title", "Define a rule", "--criterion", "A rule can be written and saved");
    s.capture("epic.set.scope", "epic", "set", "EPIC-001", "--for", "Team admins and the people they invite", "--demo", "An admin invites a teammate, who joins and sees the team's work");
    s.capture("status.epic-scope", "status");
    s.capture("slice.move.to-epic", "slice", "move", "SLICE-001", "--to-epic", "EPIC-002");
    s.capture("epic.split", "epic", "split", "EPIC-001", "--title", "Invite by link or email", "--slice", "SLICE-002", "--slice", "SLICE-003");
  });
}

export function generate() {
  onGithub();
  epicScope();
  buildersQuestion();
  someoneElses();
  someoneElsesRefused();
  withoutGh();
}
