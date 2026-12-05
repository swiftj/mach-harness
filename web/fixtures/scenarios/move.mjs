// Fixtures for M21 F in the app: taking the whole project to another repository and bringing one in.
//
// Run by generate.mjs (node web/fixtures/generate.mjs, or --only move to write just these). Each scenario drives MACH's
// program with --app, in the same throwaway repositories and stand-in for gh as the program's own tests, and saves
// exactly what it printed. Nothing is invented: the file brought in is the one `project export` wrote in the first
// repository; the import that stopped part way was really stopped, by a write the system refused after it had placed
// the project, its principles and its two epics (0.38.1's generator killed the process after four files; the Go
// program cannot be stopped at a chosen file from outside, so the folder the first slice's spec goes to is made
// read-only for that one run, and the program stops there as it does for any write that fails).
//
// The host adds `downloads` to the export's answer and `kept` to a plan's; the fixture transport (src/dev/moveTransport.ts)
// adds those, as the host would. The states, with the parameter that reaches each in fixture mode, are listed there.
import { chmodSync, copyFileSync, mkdirSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, join } from "node:path";
import { scenario } from "../lib/scenario.mjs";

const STATEMENT = "A published version MUST NOT be changed in place.";

export function generate() {
  const folder = mkdtempSync(join(tmpdir(), "mach-move-"));
  try {
    const archive = leaving(folder);
    arriving(archive);
    joining(archive);
    stopped(archive);
  } finally {
    rmSync(folder, { recursive: true, force: true });
  }
}

/**
 * A project with two epics, principles published, two slices marked ready and one a draft: exported. The refusal
 * before there is a project. Returns a copy of the file, outside the scenario that wrote it.
 */
function leaving(folder) {
  return scenario((s) => {
    s.capture("project.export.refused-no-project", "project", "export");
    s.ok(s.a, "project", "init", "--id=lending", "--name=Lending", "--vision=Members borrow what they need.", "--outcome=Members can borrow books");
    s.ok(s.a, "epic", "add", "--title=Loans", "--criterion=A loan has a due date");
    s.ok(s.a, "epic", "add", "--title=Renewals", "--criterion=A member can renew once");
    const first = s.drafted({ title: "Borrow a book" });
    const second = s.drafted({ title: "Return a book", depends: [first] });
    s.ok(s.a, "slice", "ready", first);
    s.ok(s.a, "slice", "ready", second);
    s.ok(s.a, "slice", "new", "--epic=EPIC-002", "--title=Renew a loan");
    s.ok(s.a, "principle", "add", "--title=Versions stay as published", `--statement=${STATEMENT}`, "--reason=Readers rely on it.");
    s.ok(s.a, "principle", "publish");
    const exported = s.capture("project.export", "project", "export");
    const copy = join(folder, basename(exported.file));
    copyFileSync(exported.file, copy);
    // Another product manager's computer, with nothing of the project in its workspace: MACH reads it from GitHub.
    s.capture("project.export.from-github", "project", "export", { project: s.b });
    // GitHub cannot be read: the export says so, prominently; with nothing here either, it is refused.
    s.ghFails("issue list", undefined, false);
    s.capture("project.export.github-not-read", "project", "export");
    s.capture("project.export.refused-no-project-no-github", "project", "export", { project: s.b });
    return copy;
  });
}

/** The file, in this scenario's own folder, where a person's download would be. */
function placed(s, archive) {
  const files = join(s.root, "files");
  mkdirSync(files, { recursive: true });
  const target = join(files, basename(archive));
  copyFileSync(archive, target);
  return target;
}

/** A repository with nothing in it yet: look first, bring it in, then the lookups and the answers to a second try. */
function arriving(archive) {
  scenario((s) => {
    const path = placed(s, archive);
    s.capture("project.import.abandon.refused-none", "project", "import", "--abandon");
    s.capture("project.imports.none", "project", "imports");
    s.capture("status.import-empty", "status");
    s.capture("project.import.plan", "project", "import", path, "--plan");
    s.capture("project.import", "project", "import", path);
    s.capture("status.import-done", "status");
    s.capture("project.imports", "project", "imports");
    s.capture("project.imports.lookup", "project", "imports", "SLICE-002");
    s.capture("project.imports.lookup-none", "project", "imports", "SLICE-099");
    s.capture("project.import.already", "project", "import", path, "--plan");
    // Marking ready what was ready there, for this import already done: it stops at the principles not yet published,
    // then, once they are, carries on.
    s.capture("project.imports.ready.stopped", "project", "imports", "ready");
    s.ok(s.a, "principle", "publish");
    s.capture("project.imports.ready", "project", "imports", "ready");
    s.capture("project.imports.ready.again", "project", "imports", "ready");
  });
}

/** A repository with its own project, one epic and a slice: the project joins it with new numbers. */
function joining(archive) {
  scenario((s) => {
    const path = placed(s, archive);
    s.ok(s.a, "project", "init", "--id=workbench", "--name=Workbench", "--vision=Teams book shared rooms.", "--outcome=Rooms are never double-booked");
    s.ok(s.a, "epic", "add", "--title=Rooms", "--criterion=Every room has a calendar");
    s.drafted({ title: "Add a room" });
    s.capture("project.import.plan-join", "project", "import", path, "--plan");
    // Brought in with "also mark ready": the import is done, and marking ready says where it stopped.
    s.capture("project.import.join", "project", "import", path, "--ready");
    s.capture("project.imports.lookup-join", "project", "imports", "SLICE-001");
  });
}

/**
 * Bringing it in stopped part way (after the project, its principles and its two epics were placed): what status says,
 * the export refused, a look at the same file again, then set aside.
 */
function stopped(archive) {
  scenario((s) => {
    const path = placed(s, archive);
    // The program places the project, then the principles and the epics, then the slices' specs. The specs' folder is
    // read-only for this one run, so the first spec cannot be placed and the import stops there, its record unfinished.
    const specs = s.draft(s.a, "specs/slices");
    mkdirSync(specs, { recursive: true });
    chmodSync(specs, 0o555);
    let r;
    try {
      r = s.run(s.a, ["project", "import", path]);
    } finally {
      chmodSync(specs, 0o755);
    }
    if (r.code !== 1 || !/stopped part way/.test(r.json?.refused?.message ?? "")) {
      throw new Error(`the import was to stop part way: exit ${r.code}\n${r.stdout}${r.stderr}`);
    }
    s.capture("status.import-unfinished", "status");
    s.capture("project.export.refused-unfinished", "project", "export");
    s.capture("project.imports.unfinished", "project", "imports");
    s.capture("project.import.plan-resuming", "project", "import", path, "--plan");
    s.capture("project.import.abandon", "project", "import", "--abandon");
    s.capture("status.import-set-aside", "status");
    s.capture("project.imports.set-aside", "project", "imports");
  });
}
