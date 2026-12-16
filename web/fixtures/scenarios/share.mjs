// Fixtures for 0.53.0 in the app: a product manager's plan shared with the team on GitHub before anything is ready.
//
// One scenario on Ada's and Ben's clones of one repository, with the stand-in for gh (which keeps who an issue is
// assigned to). Every file is named `<operation>.shared-<state>.json`; `status.shared-plan` is the home screen's picture:
//
//   EPIC-001 Team membership   shared, with a ready slice, shared drafts (one changed since shared, one assigned to
//                              Ben, one assigned to Ada) and a draft Ben shared and then took off GitHub
//   EPIC-002 Billing           only on this computer, with one slice
//
// The addresses that reach each state in fixture mode are listed in src/dev/shareTransport.ts.
import { readFileSync, writeFileSync } from "node:fs";
import { scenario, specFor } from "../lib/scenario.mjs";

const BEN_INIT = ["project", "init", "--id", "team-space", "--name", "Team Space", "--vision", "Teams work together.", "--outcome", "Teams can work together"];

function sharedPlan() {
  scenario((s) => {
    s.projectAndEpic();
    // SLICE-001 is ready to build; three more drafts under EPIC-001.
    s.drafted();
    s.ready();
    s.drafted({ title: "Remove a teammate" });
    s.drafted({ title: "Invite by link" });
    s.drafted({ title: "Show pending invitations" });
    // EPIC-002 stays only on this computer; its slice is made once Ben's draft has its number.
    s.ok(s.a, "epic", "add", "--title=Billing", "--criterion=Admins see what they pay for");

    s.capture("status.shared-nothing", "status");
    s.capture("share.preview", "share", "--epic", "EPIC-001", "--dry-run");
    s.capture("share.epic", "share", "--epic", "EPIC-001");

    // Ada changes SLICE-002 after sharing it.
    const spec = s.specPath("SLICE-002");
    writeFileSync(spec, readFileSync(spec, "utf8") + "\nA removed teammate loses access at once.\n");

    s.capture("slice.assign.someone", "slice", "assign", "SLICE-003", "--to", "ben-pm");
    s.capture("slice.assign.me", "slice", "assign", "SLICE-004", "--to", "me");
    s.capture("slice.assign.not-taken", "slice", "assign", "SLICE-004", "--to", "nobody-here");
    s.capture("slice.assign.refused", "slice", "assign", "SLICE-004", "--to", "not a login");
    s.ok(s.a, "slice", "assign", "SLICE-004", "--to=me");

    // Ben shares a draft of his own; Ada's refresh brings it in; Ben takes it off GitHub; Ada's next refresh says so.
    s.ok(s.b, ...BEN_INIT);
    s.ok(s.b, "refresh");
    s.setGh({ me: "ben-pm" });
    const ben = s.ok(s.b, "slice", "new", "--epic=EPIC-001", "--title=Resend an invitation").slice.slice_id;
    s.writeSlice(s.b, ben);
    s.ok(s.b, "share", ben);
    s.setGh({ me: "ada-pm" });
    s.ok(s.a, "refresh");
    s.setGh({ me: "ben-pm" });
    s.ok(s.b, "unshare", ben);
    s.setGh({ me: "ada-pm" });
    s.ok(s.a, "slice", "new", "--epic=EPIC-002", "--title=Show the seat count");
    s.capture("refresh.shared-withdrawn", "refresh");

    s.capture("status.shared-plan", "status");
    s.capture("status.shared-plan-mine", "status", "--mine");
    s.capture("share.preview-slice", "share", "SLICE-006", "--dry-run");
    s.capture("share.preview-again", "share", "SLICE-002", "--dry-run");
    s.capture("share.again", "share", "SLICE-002");
    s.capture("share.everything-preview", "share", "--dry-run");
    s.capture("slice.unassign", "slice", "unassign", "SLICE-003");
    s.capture("unshare", "unshare", "SLICE-004");
    s.capture("unshare.refused", "unshare", "SLICE-006");
    s.capture("slice.placeholder.none", "slice", "placeholder", "--from-reserved");
    s.capture("share.everything", "share");
  });
}

/** Sharing stops part way: GitHub stops answering after the epic's issue is made. */
function shareStopped() {
  scenario((s) => {
    s.projectAndEpic();
    s.drafted();
    s.drafted({ title: "Remove a teammate" });
    s.ghFails("issue create:mach:slice", "error connecting to api.github.com");
    s.capture("share.stopped", "share");
  });
}

/** Earlier specs reserved IDs for deferred work that no slice has yet. */
function reserved() {
  scenario((s) => {
    s.projectAndEpic();
    const id = s.drafted();
    s.write(s.specPath(id), specFor(id, "SLICE-009"));
    s.capture("slice.placeholder.preview", "slice", "placeholder", "--from-reserved");
    s.capture("slice.placeholder", "slice", "placeholder", "--from-reserved", "--confirm");
  });
}

export function generate() {
  sharedPlan();
  shareStopped();
  reserved();
}
