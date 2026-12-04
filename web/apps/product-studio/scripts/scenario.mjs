#!/usr/bin/env node
// Builds a real Product Studio project for screenshots and manual checks, through MACH's own program.
//
//   node scenario.mjs empty        a Git project with one commit and a shared remote on GitHub; no product yet
//   node scenario.mjs established  Ada's project: a slice marked ready that the builders took, one edited
//                                  on GitHub after approval, a second epic, a slice in interview with
//                                  open questions, a draft
//
// Prints JSON: {"project": <folder for --project>, "root": <the world's folder>, "mach": <the program>, "env": {...}}.
// Start the host with that environment and `--mach <mach>` so marking ready and refresh reach the stand-in for gh.
// The folder is left in place for the caller to delete. Uses the fixture generator's world (a local bare repository
// reached through a github.com address, and a stand-in gh), so nothing touches the network. Needs Go (to build
// apps/mach, unless MACH_BIN names a built mach) and Git.
import { execFileSync } from "node:child_process";
import { mkdirSync, readFileSync, renameSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { repo, Scenario } from "../../../fixtures/lib/scenario.mjs";

// The program outlives this process (the caller starts the host with it): built into a folder of its own.
if (!process.env.MACH_BIN) {
  const folder = join(tmpdir(), "mach-studio-scenario");
  mkdirSync(folder, { recursive: true });
  const fresh = join(folder, `mach-${process.pid}`);
  execFileSync("go", ["build", "-o", fresh, "./cmd/mach"], { cwd: join(repo, "apps/mach"), stdio: ["ignore", "ignore", "inherit"] });
  renameSync(fresh, join(folder, "mach"));
  process.env.MACH_BIN = join(folder, "mach");
}

const OPEN_QUESTIONS =
  "## Open questions\n\n" +
  "- Does a removed teammate keep access until the end of the billing period? Follow up: ask Finance.\n" +
  "- Can an admin remove themselves? Follow up: ask the product owner.";

function main(kind) {
  const s = new Scenario();
  const a = s.a;
  if (kind === "established") {
    s.ok(a, "project", "init", "--id=team-space", "--name=Team Space", "--vision=Teams work together without friction.",
      "--outcome=Teams can work together", "--outcome=Admins stay in control of who has access");
    s.ok(a, "epic", "add", "--title=Team membership", "--criterion=Only invited people can join", "--criterion=Admins can see who is invited");
    // Marked ready; the builders took it.
    const first = s.ready(s.drafted({ title: "Invite a teammate" })).issue;
    s.changeIssue(first, { labels: [{ name: "mach:slice" }, { name: "mach:building" }] });
    // Marked ready, then edited on GitHub by someone else.
    const second = s.ready(s.drafted({ title: "Resend an invitation" })).issue;
    s.changeIssue(second, { body: s.issue(second).body.replace("An admin", "Anyone") });
    // More work: a second epic, a slice in interview with open questions, a draft.
    s.ok(a, "epic", "add", "--title=Workspace settings", "--criterion=Admins can rename the workspace", "--criterion=Admins can see the seat count");
    const removal = s.ok(a, "slice", "new", "--epic=EPIC-001", "--title=Remove a teammate").slice.slice_id;
    s.writeSlice(a, removal);
    const spec = s.draft(a, `specs/slices/${removal}-invite-teammate.md`);
    s.write(spec, specText(spec).replace("## Open questions\n\n- None.", OPEN_QUESTIONS));
    s.ok(a, "slice", "check", removal);
    s.ok(a, "slice", "pause", removal, "--note=Settled who may remove a teammate. Next: does access end at once or at the end of the billing period?");
    s.ok(a, "slice", "new", "--epic=EPIC-002", "--title=Rename the workspace");
    s.ok(a, "refresh");
  }
  const env = Object.fromEntries(["PATH", "FAKE_GH_STATE", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "MACH_GH_RETRY_WAITS"].map((k) => [k, s.env[k]]));
  process.stdout.write(JSON.stringify({ project: a, root: s.root, mach: s.mach, env }) + "\n");
}

const specText = (path) => readFileSync(path, "utf8");

main(process.argv[2] ?? "empty");
