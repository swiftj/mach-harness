// A throwaway world for one run: a local bare repository as the shared remote, reached by the
// product managers' clones through a github.com address (url.insteadOf); an engineer's clone with
// MACH installed (`mach install --share-settings`: the project's settings, REVIEW.md and AGENTS.md
// committed and pushed); each product manager's clone with MACH installed for them as well
// (`mach install`: .factory/bin/mach and the skills under .claude/skills, kept out of Git); the
// stand-in gh for GitHub issues (fakes/gh.mjs); (optionally) the scripted stand-in claude
// (fakes/claude.mjs) first on PATH; and Git configuration isolated from the person's own. Nothing
// reaches the network: the installs skip the two apps, the only things an install would fetch.
import { execFileSync, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, readdirSync, readFileSync, renameSync, rmdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { join, relative } from "node:path";
import { buildMach } from "./build.mjs";
import { e2e, keepScratch, scratch, specFixture } from "./env.mjs";
import { SLICE_STATE_LABELS, approvalComment, parseSliceBody, questionComment, sliceIssueBody, textSha256 } from "./issues.mjs";

/** The GitHub repository the stand-in gh answers for, and the address the clones use for it. */
export const REPO = "acme/team-space";
const ADDRESS = `https://github.com/${REPO}.git`;

function git(cwd, env, ...args) {
  return execFileSync("git", args, { cwd, env, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
}

/** mach's argument vector for one `mach studio` operation: the common flags after the verb's words, before any `--`. */
export function studioArgv(argv, project, { app = false } = {}) {
  const common = [...(app ? ["--app"] : []), "--json", "--project", project];
  const at = argv.indexOf("--");
  return at < 0 ? ["studio", ...argv, ...common] : ["studio", ...argv.slice(0, at), ...common, ...argv.slice(at)];
}

const sleeper = new Int32Array(new SharedArrayBuffer(4));

export function createWorld({ claude = "fake", turns, clones = ["pm"] } = {}) {
  const mach = buildMach();
  const root = scratch("mach-e2e-world");
  const bin = join(root, "bin");
  mkdirSync(bin);
  const gitconfig = join(root, "gitconfig");
  writeFileSync(gitconfig, "[init]\n\tdefaultBranch = main\n[commit]\n\tgpgsign = false\n[advice]\n\tdetachedHead = false\n");
  // The stand-ins are Node scripts, run by this very Node.
  const shebang = `#!${process.execPath}\n`;
  const install = (source, name) => {
    const target = join(bin, name);
    writeFileSync(target, readFileSync(source, "utf8").replace(/^#!.*\n/, shebang));
    chmodSync(target, 0o755);
    return target;
  };
  install(join(e2e, "fakes/gh.mjs"), "gh");
  let claudePath = null;
  if (claude === "fake") {
    // On PATH, as the host finds it by default. Its config and call log live beside it. It runs mach as the
    // interviewer would: the program the host runs, which the interviewer's rules allow.
    claudePath = install(join(e2e, "fakes/claude.mjs"), "claude");
    writeFileSync(join(bin, "config.json"), JSON.stringify({ fixture: specFixture, mach, turns: turns ?? [] }));
  }
  const ghState = join(root, "gh.json");
  writeFileSync(ghState, JSON.stringify({ repo: REPO, me: "ada-pm", issues: {}, labels: [], fail: {}, calls: [] }));
  // PATH: our bin first, so `gh` (and, with the stand-in, `claude`) resolve to the stand-ins before
  // any real one. With claude "none" a non-executable placeholder shadows the real one.
  if (claude === "none") writeFileSync(join(bin, "claude"), "not a program\n");
  const env = {
    ...process.env,
    PATH: [bin, process.env.PATH || ""].join(":"),
    FAKE_GH_STATE: ghState,
    GIT_CONFIG_GLOBAL: gitconfig,
    GIT_CONFIG_NOSYSTEM: "1",
    GIT_TERMINAL_PROMPT: "0",
  };
  for (const name of ["ANTHROPIC_API_KEY", "GH_TOKEN", "GITHUB_TOKEN", "GIT_DIR", "GIT_WORK_TREE"]) delete env[name];
  // The person's own MACH settings (an isolation, a release mirror, a skipped app) never reach the world.
  for (const name of Object.keys(env)) if (name.startsWith("MACH_")) delete env[name];

  /** MACH installed in a clone, as a person installs it: no app fetched, so nothing leaves this machine. */
  const installMach = (folder, ...flags) => {
    const done = spawnSync(mach, ["install", "--no-studio", "--no-floor", ...flags, "--project", folder], { env, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
    if (done.status !== 0) throw new Error(`mach install in ${folder} failed (${done.status}):\n${done.stdout}${done.stderr}`);
    for (const rel of [".factory/bin/mach", ".claude/skills/mach-studio/SKILL.md", ".claude/skills/mach-intent/SKILL.md"]) {
      if (!existsSync(join(folder, rel))) throw new Error(`mach install left no ${rel} in ${folder}`);
    }
  };

  const origin = join(root, "origin.git");
  git(root, env, "init", "-q", "--bare", "-b", "main", origin);
  const clone = (name, person, onGithub = true) => {
    const folder = join(root, name);
    git(root, env, "clone", "-q", origin, folder);
    git(folder, env, "config", "user.name", person);
    git(folder, env, "config", "user.email", `${name}@example.test`);
    if (onGithub) {
      git(folder, env, "remote", "set-url", "origin", ADDRESS);
      git(folder, env, "config", `url.${origin}.insteadOf`, ADDRESS);
    }
    return folder;
  };
  const eng = clone("eng", "Erin Engineer", false);
  writeFileSync(join(eng, "README.md"), "# Team Space\n");
  writeFileSync(join(eng, "app.js"), 'console.log("hello");\n');
  git(eng, env, "add", "-A");
  git(eng, env, "commit", "-q", "-m", "start");
  installMach(eng, "--isolation", "auto", "--share-settings");
  git(eng, env, "add", "-A");
  git(eng, env, "commit", "-q", "-m", "install MACH");
  git(eng, env, "push", "-q", "origin", "main");
  const people = { pm: "Ada PM", direct: "Dan Direct", other: "Ben PM" };
  const projects = Object.fromEntries(
    clones.map((name) => {
      const folder = clone(name, people[name] || name);
      installMach(folder);
      return [name, folder];
    }),
  );

  const readGh = () => JSON.parse(readFileSync(ghState, "utf8"));

  const world = {
    root,
    bin,
    env,
    origin,
    eng,
    pm: projects.pm,
    projects,
    /** MACH's program, as the host is given it (--mach). */
    mach,
    claudePath,
    app: false,
    /** The stand-in gh's issues, labels and comments. */
    gh: readGh,
    /** Every gh call: { argv, cwd }. */
    ghCalls: () => (existsSync(`${ghState}.calls`) ? readFileSync(`${ghState}.calls`, "utf8").split("\n").filter(Boolean).map((line) => JSON.parse(line)) : []),
    /** Issues carrying a label, by number. */
    issues(label) {
      return Object.values(readGh().issues)
        .filter((i) => !label || i.labels.some((l) => l.name === label))
        .sort((a, b) => a.number - b.number);
    },
    /**
     * Changes GitHub the way someone else would, under the stand-in's own lock (fakes/gh.mjs: the folder
     * <state>.lock): `change(state)` edits the stand-in's state in place.
     */
    onGithub(change) {
      const lock = `${ghState}.lock`;
      for (let tries = 0; ; tries++) {
        try {
          mkdirSync(lock);
          break;
        } catch (error) {
          if (error.code !== "EEXIST" || tries > 3000) throw error;
          Atomics.wait(sleeper, 0, 0, tries < 50 ? 5 : 20);
        }
      }
      try {
        const state = readGh();
        change(state);
        const tmp = `${ghState}.world.tmp`;
        writeFileSync(tmp, JSON.stringify(state));
        renameSync(tmp, ghState);
      } finally {
        rmdirSync(lock);
      }
    },
    /** The builders' state label on a slice's issue, as the Factory would set it. */
    setStateLabel(number, label) {
      world.onGithub((state) => {
        const issue = state.issues[String(number)];
        issue.labels = [...issue.labels.filter((l) => !SLICE_STATE_LABELS.includes(l.name)), { name: label }];
      });
    },
    /** Another product manager saves the next version of a slice, with their own approval. */
    newerVersion(number, extra) {
      world.onGithub((state) => {
        const issue = state.issues[String(number)];
        const marker = parseSliceBody(issue.body);
        const spec = marker.spec + extra;
        const revision = marker.revision + 1;
        issue.body = sliceIssueBody(marker.slice_id, revision, marker.epic, marker.depends, marker.why, spec);
        issue.comments.push({ login: "ben-pm", body: approvalComment(marker.slice_id, revision, "ben-pm", textSha256(spec), marker.why_sha256) });
      });
    },
    /** The builders ask the product manager a question on a slice's issue: their status comment and the question label. */
    buildersAsk(number, question, at = "2026-11-17T12:00:00Z") {
      world.onGithub((state) => {
        const issue = state.issues[String(number)];
        const marker = parseSliceBody(issue.body);
        const body = questionComment(`${marker.slice_id}@r${marker.revision}`, "0".repeat(32), question);
        issue.comments.push({ login: "erin-eng", body, created_at: at, updated_at: at });
        issue.labels = [...issue.labels.filter((l) => !SLICE_STATE_LABELS.includes(l.name)), { name: "mach:question" }];
      });
    },
    claudeCalls() {
      const folder = join(bin, "calls");
      if (!existsSync(folder)) return [];
      return readdirSync(folder).sort().map((name) => JSON.parse(readFileSync(join(folder, name), "utf8")));
    },
    /**
     * MACH's program run directly, as the terminal skill runs it: `mach studio <argv> --json --project <project>`.
     * The answer is JSON on stdout; a refusal is {"refused": {code, message}} with exit 1.
     */
    studio(project, ...args) {
      // world.app: word reports as the host asks the program to (--app); artifacts must not depend on it.
      const done = spawnSync(mach, studioArgv(args, project, { app: world.app }), { env, encoding: "utf8" });
      let json = null;
      try {
        json = JSON.parse(done.stdout);
      } catch {
        /* not JSON */
      }
      return { code: done.status, json, stdout: done.stdout, stderr: done.stderr };
    },
    status(project = world.pm) {
      const r = world.studio(project, "status");
      if (r.code !== 0) throw new Error(`status failed: ${r.stderr}${r.stdout}`);
      return r.json;
    },
    /**
     * The PM's checkout, byte for byte: HEAD, local branches, the raw index file, the stash, the
     * Git config, and every file outside .git and .factory. Read without taking Git's optional
     * locks, so taking the snapshot cannot itself refresh the index.
     */
    checkout(project = world.pm) {
      const hash = (b) => createHash("sha256").update(b).digest("hex");
      const files = {};
      const walk = (folder) => {
        for (const name of readdirSync(folder)) {
          const path = join(folder, name);
          const rel = relative(project, path);
          if (rel === ".git" || rel === ".factory") continue;
          const st = statSync(path);
          if (st.isDirectory()) walk(path);
          else files[rel] = hash(readFileSync(path));
        }
      };
      walk(project);
      const quiet = { ...env, GIT_OPTIONAL_LOCKS: "0" };
      return {
        head: readFileSync(join(project, ".git/HEAD"), "utf8"),
        headCommit: git(project, quiet, "rev-parse", "HEAD").trim(),
        branches: git(project, quiet, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads"),
        stash: git(project, quiet, "stash", "list"),
        index: existsSync(join(project, ".git/index")) ? hash(readFileSync(join(project, ".git/index"))) : null,
        config: hash(readFileSync(join(project, ".git/config"))),
        status: git(project, quiet, "status", "--porcelain=v1", "--untracked-files=all"),
        files,
      };
    },
    /** Every file of .factory/studio/draft, by path. */
    draftTree(project = world.pm) {
      const home = join(project, ".factory/studio/draft");
      const tree = {};
      const walk = (folder) => {
        if (!existsSync(folder)) return;
        for (const name of readdirSync(folder)) {
          const path = join(folder, name);
          if (statSync(path).isDirectory()) walk(path);
          else tree[relative(home, path)] = readFileSync(path, "utf8");
        }
      };
      walk(home);
      return tree;
    },
    cleanup() {
      if (!keepScratch) rmSync(root, { recursive: true, force: true });
    },
  };
  return world;
}
