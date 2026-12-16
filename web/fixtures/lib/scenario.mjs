// One scenario's world for the fixture generator, and the capture of what MACH's program answers in it.
//
// The world (0.38.1's IssuesBase in tests/test_mach_product_issues.py, made here without Python): a local bare
// repository as the shared remote, an engineer's clone (eng) and two product managers' clones (a: Ada, b: Ben), each
// reaching the remote through a github.com address (url.<remote>.insteadOf); the stand-in gh first on PATH, keeping
// issues, labels, comments and sub-issues in one JSON file; and Git configuration of its own. Nothing reaches the
// network.
//
// MACH's program runs as Product Studio's host runs it: `mach studio <argv> --app --json --project <clone>`. A capture
// is written as {exit_code, data, refused, hint}, with this world's folders replaced by /project, so the web app is
// developed and tested against what the program really answers.
import { execFileSync, spawnSync } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
export const fixtures = resolve(here, "..");
/** Where this run writes: $FIXTURES_OUT when set (the standing check writes into a scratch folder), else this folder. */
export const output = process.env.FIXTURES_OUT ? resolve(process.env.FIXTURES_OUT) : fixtures;
export const repo = resolve(fixtures, "../..");
export const REPO = "acme/team-space";
export const ADDRESS = `https://github.com/${REPO}.git`;
export const NETWORK_DOWN = "error connecting to api.github.com";
/** The valid spec every scenario's slices start from (the repository's test fixture, kept beside this file). */
export const FIXTURE = readFileSync(join(here, "SLICE-001-invite-teammate.md"), "utf8");

// ---- MACH's program ----

let built = null;
/** The mach program: $MACH_BIN when set, else built once from apps/mach into a scratch folder. */
export function machBinary() {
  if (process.env.MACH_BIN) return resolve(process.env.MACH_BIN);
  if (built) return built;
  const folder = mkdtempSync(join(tmpdir(), "mach-fixtures-bin-"));
  built = join(folder, "mach");
  execFileSync("go", ["build", "-o", built, "./cmd/mach"], { cwd: join(repo, "apps/mach"), stdio: ["ignore", "ignore", "inherit"] });
  process.on("exit", () => rmSync(folder, { recursive: true, force: true }));
  return built;
}

/** The common flags go after the verb's words and before any `--` (an idea's title follows it). */
export function machArgv(argv, project, { app = true } = {}) {
  const common = [...(app ? ["--app"] : []), "--json", "--project", project];
  const at = argv.indexOf("--");
  return at < 0 ? ["studio", ...argv, ...common] : ["studio", ...argv.slice(0, at), ...common, ...argv.slice(at)];
}

// ---- refusal hints, built from the refusal's code as Product Studio's host builds them ----

const HINTED = new Set(["reopen-slice", "mark-ready", "define-project", "edit-project", "start-anyway", "ready-without-mocks",
  "renumber-slice", "renumber-epic", "finish-ready", "reconcile", "share-stopped"]);
const NO_TARGET = new Set(["define-project", "edit-project", "start-anyway", "share-stopped"]);

/** The act's own subject: the slice of a slice act (and of policy accept, request link, prd draft and confirm), a reconcile's target. */
function subjectOf(argv) {
  const [group, verb] = argv;
  if (group === "reconcile") return argv[1] ?? null;
  if (group === "slice" && verb === "mock") return argv[3] ?? null;
  if (group === "slice") return argv[2] ?? null;
  if (group === "policy" && verb === "accept") return argv[2] ?? null;
  if (group === "request" && verb === "link") return argv[3] ?? null;
  if (group === "prd" && (verb === "draft" || verb === "confirm")) return argv[2] ?? null;
  return null;
}

/** {kind, target} for a refusal whose code the app routes on; null for any other. */
export function hintFor(code, message, argv) {
  if (!HINTED.has(code)) return null;
  const kind = code.replaceAll("-", "_");
  if (NO_TARGET.has(code)) return { kind, target: null };
  let target = subjectOf(argv);
  if (code === "mark-ready") target = /depends on (SLICE-[0-9]{3,})/.exec(message)?.[1] ?? target;
  if (code === "renumber-epic") target = /(EPIC-[0-9]{3,})/.exec(message)?.[1] ?? null;
  if (code === "renumber-slice" || code === "finish-ready") target = /(SLICE-[0-9]{3,}) is now (SLICE-[0-9]{3,})/.exec(message)?.[2] ?? target;
  return { kind, target };
}

// ---- writing a fixture ----

/** The names of the fixtures written in this run. */
export const written = new Set();

const isObject = (v) => v !== null && typeof v === "object" && !Array.isArray(v);

/** value with its objects' keys in the order `like` has them (keys `like` lacks come last), so a regenerated fixture's diff
 * shows only what changed. JSON objects have no order; the program prints its keys sorted. */
export function ordered(value, like) {
  if (Array.isArray(value)) return value.map((v, i) => ordered(v, Array.isArray(like) ? like[i] : undefined));
  if (!isObject(value)) return value;
  const out = {};
  const keys = isObject(like) ? [...Object.keys(like).filter((k) => k in value), ...Object.keys(value).filter((k) => !(k in like))] : Object.keys(value);
  for (const k of keys) out[k] = ordered(value[k], isObject(like) ? like[k] : undefined);
  return out;
}

// ---- the texts a slice is written with ----

export function specFor(sliceId, deferred = null, extra = "") {
  const lines = FIXTURE.split("\n").filter((line) => !line.includes("(Deferred to"));
  if (lines.at(-1) === "") lines.pop();
  const at = lines.indexOf("### Out of scope") + 2;
  lines.splice(at, 0, deferred ? `- Inviting many teammates at once (Deferred to ${deferred})` : "- None.");
  const text = lines.join("\n").replaceAll("SLICE-001", sliceId) + "\n";
  const heading = "## Effects on shipped behaviour";
  if (extra.includes(heading)) return text.replace(heading + "\n\nNone.\n", extra.trim() + "\n");
  return text + extra;
}

export const intentFor = (sliceId) => `# Intent: Invite a teammate

- **Slice:** ${sliceId} at specs/slices/${sliceId}-invite-teammate.md
- **Status:** Ready for approval

## Why

- **Problem:** An admin cannot bring a colleague in.
- **Who it is for:** A workspace admin.
- **Success looks like:** The colleague receives an invitation.

## Goal ancestry

- **Goal:** Teams can work together
- **Epic:** EPIC-001: Team membership
- **Slice:** ${sliceId}: An admin invites one teammate.

## Constraints

- None.

## Risk

- **Tier:** High
- **Reason:** It grants access.

## Deferred work

- None.
`;

export function git(folder, ...args) {
  const done = spawnSync("git", args, { cwd: folder, encoding: "utf8", env: gitEnv });
  if (done.status !== 0) throw new Error(`git ${args.join(" ")} in ${folder}: ${done.stderr}`);
  return done.stdout;
}
let gitEnv = process.env;

// ---- the world ----

const STAND_INS = { issues: join(repo, "web/e2e/fakes/gh.mjs"), requests: join(here, "gh-requests.mjs") };

export class Scenario {
  /** Makes the world: the remote, the three clones, the stand-in gh for issues, and the program's environment. */
  constructor({ out = output } = {}) {
    this.out = out;
    this.root = realpathSync(mkdtempSync(join(process.env.FIXTURES_SCRATCH || tmpdir(), "mach-fixtures-")));
    this.origin = join(this.root, "origin.git");
    this.bin = join(this.root, "bin");
    this.ghState = join(this.root, "gh.json");
    this.mach = machBinary();
    mkdirSync(this.bin);
    const gitconfig = join(this.root, "gitconfig");
    writeFileSync(gitconfig, "[init]\n\tdefaultBranch = main\n[commit]\n\tgpgsign = false\n[advice]\n\tdetachedHead = false\n");
    this.env = { ...process.env, PATH: [this.bin, process.env.PATH || ""].join(":"), FAKE_GH_STATE: this.ghState,
      GIT_CONFIG_GLOBAL: gitconfig, GIT_CONFIG_NOSYSTEM: "1", GIT_TERMINAL_PROMPT: "0",
      // No further try of a read that failed for the network: a scenario sets one failure and captures it.
      MACH_GH_RETRY_WAITS: "," };
    for (const name of Object.keys(this.env)) {
      if (name.startsWith("MACH_") && name !== "MACH_GH_RETRY_WAITS") delete this.env[name];
    }
    for (const name of ["GH_TOKEN", "GITHUB_TOKEN", "ANTHROPIC_API_KEY", "GIT_DIR", "GIT_WORK_TREE"]) delete this.env[name];
    gitEnv = this.env;
    git(this.root, "init", "-q", "--bare", "-b", "main", this.origin);
    this.eng = this.clone("eng", "Erin Engineer");
    writeFileSync(join(this.eng, "README.md"), "# Team Space\n");
    writeFileSync(join(this.eng, "app.py"), "print('hello')\n");
    git(this.eng, "add", "-A");
    git(this.eng, "commit", "-q", "-m", "start");
    git(this.eng, "push", "-q", "origin", "main");
    this.a = this.clone("a", "Ada PM");
    this.b = this.clone("b", "Ben PM");
    this.useStandIn("issues");
    for (const project of [this.eng, this.a, this.b]) this.onGitHub(project);
    this.writeGh({ repo: REPO, me: "ada-pm", issues: {}, labels: [], fail: {}, calls: [],
      accounts: { "ada-pm": { id: 3001, role: "write" }, "ben-pm": { id: 3002, role: "write" }, "erin-eng": { id: 2001, role: "admin" } } });
  }

  /** A clone of the remote, with its person's name. */
  clone(name, person) {
    const folder = join(this.root, name);
    git(this.root, "clone", "-q", this.origin, folder);
    git(folder, "config", "user.name", person);
    git(folder, "config", "user.email", `${name}@example.com`);
    git(folder, "config", "commit.gpgsign", "false");
    return folder;
  }

  /** The clone reaches the remote through its github.com address. */
  onGitHub(project) {
    git(project, "remote", "set-url", "origin", ADDRESS);
    git(project, "config", `url.${this.origin}.insteadOf`, ADDRESS);
  }

  /** Puts a stand-in for gh on PATH: "issues" (the default) or "requests" (requests only; see gh-requests.mjs). */
  useStandIn(which) {
    const target = join(this.bin, "gh");
    writeFileSync(target, `#!${process.execPath}\n` + readFileSync(STAND_INS[which], "utf8").replace(/^#!.*\n/, ""));
    chmodSync(target, 0o755);
  }

  /** gh is no longer on PATH (the stand-in is removed; any other gh the PATH holds is left out too). */
  withoutGh() {
    rmSync(join(this.bin, "gh"), { force: true });
    this.env.PATH = [this.bin, ...(process.env.PATH || "").split(":").filter((p) => p && !existsSync(join(p, "gh")))].join(":");
  }

  cleanup() {
    if (process.env.FIXTURES_KEEP !== "1") rmSync(this.root, { recursive: true, force: true });
  }

  // ---- the program ----

  /** Runs `mach studio <argv>` for a project: {code, stdout, stderr, json}. With app (the default), as the host runs it. */
  run(project, argv, { app = true, env = {} } = {}) {
    const done = spawnSync(this.mach, machArgv(argv, project, { app }), { cwd: project, encoding: "utf8", env: { ...this.env, ...env },
      maxBuffer: 64 << 20 });
    if (done.error) throw done.error;
    const out = done.stdout.trim();
    let json = null;
    if (out.startsWith("{")) json = JSON.parse(out);
    return { code: done.status, stdout: done.stdout, stderr: done.stderr, json };
  }

  /** The answer of a command that must succeed (run as a person in the terminal runs it: without --app). */
  ok(project, ...argv) {
    const r = this.run(project, argv, { app: false });
    if (r.code !== 0) throw new Error(`mach studio ${argv.join(" ")}: exit ${r.code}\n${r.stdout}${r.stderr}`);
    return r.json;
  }

  /** The message of a command that must be refused. */
  refused(project, ...argv) {
    const r = this.run(project, argv, { app: false });
    if (r.code !== 1 || !r.json?.refused) throw new Error(`mach studio ${argv.join(" ")} was not refused: exit ${r.code}\n${r.stdout}${r.stderr}`);
    return r.json.refused.message;
  }

  /**
   * Runs one command as the host does and writes its fixture: capture(name, ...argv[, {project}]). Returns the answer
   * (null when refused).
   */
  capture(name, ...rest) {
    const options = rest.length && isObject(rest.at(-1)) ? rest.pop() : {};
    const argv = rest.map(String);
    const r = this.run(options.project ?? this.a, argv, { env: options.env });
    let data = null;
    let refused = null;
    let hint = null;
    if (r.code === 0) {
      if (!r.json) throw new Error(`${name}: the answer is not JSON:\n${r.stdout}${r.stderr}`);
      data = r.json;
    } else if (r.code === 1 && r.json?.refused) {
      refused = r.json.refused.message;
      hint = hintFor(r.json.refused.code, refused, argv);
    } else if (r.code === 2) {
      refused = (r.stderr.split("\n")[0] || "").replace(/^mach: /, "");
    } else {
      throw new Error(`${name}: mach studio ${argv.join(" ")} failed (exit ${r.code}):\n${r.stdout}${r.stderr}`);
    }
    this.save(name, { exit_code: r.code, data, refused, hint });
    return data;
  }

  /** Writes a fixture, with this world's folders as /project and its keys in the order the checked-in one has them. */
  save(name, value) {
    const path = join(this.out, `${name}.json`);
    let like;
    try {
      // The checked-in fixture's key order, wherever this run writes.
      like = JSON.parse(readFileSync(join(fixtures, `${name}.json`), "utf8"));
    } catch {
      like = undefined;
    }
    const text = JSON.stringify(ordered(value, like), null, 2)
      .replaceAll(this.root, "/project-root").replaceAll("/project-root/a", "/project").replaceAll("/project-root/b", "/project");
    writeFileSync(path, text + "\n");
    written.add(`${name}.json`);
  }

  // ---- the workspace ----

  draft(project, relative) {
    return join(project, ".factory/studio/draft", relative);
  }

  artifact(project, relative) {
    return JSON.parse(readFileSync(this.draft(project, relative), "utf8"));
  }

  write(path, text) {
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, text);
  }

  writeSlice(project, sliceId, deferred = null, extra = "") {
    this.write(this.draft(project, `specs/slices/${sliceId}-invite-teammate.md`), specFor(sliceId, deferred, extra));
    this.write(this.draft(project, `product/intents/${sliceId}.md`), intentFor(sliceId));
  }

  projectAndEpic(project = this.a) {
    this.ok(project, "project", "init", "--id=team-space", "--name=Team Space", "--vision=Teams work together.", "--outcome=Teams can work together");
    this.ok(project, "epic", "add", "--title=Team membership", "--criterion=Only invited people can join");
  }

  drafted({ project = this.a, title = "Invite a teammate", depends = [] } = {}) {
    const sliceId = this.ok(project, "slice", "new", "--epic=EPIC-001", `--title=${title}`, ...depends.map((d) => `--depends-on=${d}`)).slice.slice_id;
    this.writeSlice(project, sliceId);
    return sliceId;
  }

  ready(sliceId = "SLICE-001", project = this.a) {
    return this.ok(project, "slice", "ready", sliceId);
  }

  /** The slice ID the program gave a title (IDs skip numbers a spec reserves). */
  artifactId(title, project = this.a) {
    const folder = this.draft(project, "product/slices");
    const found = readdirSync(folder).filter((f) => /^SLICE-.*\.json$/.test(f)).sort()
      .filter((f) => JSON.parse(readFileSync(join(folder, f), "utf8")).title === title);
    return found.at(-1).replace(/\.json$/, "");
  }

  // ---- the stand-in GitHub ----

  gh() {
    return JSON.parse(readFileSync(this.ghState, "utf8"));
  }

  writeGh(state) {
    writeFileSync(this.ghState, JSON.stringify(state));
  }

  setGh(changes) {
    this.writeGh({ ...this.gh(), ...changes });
  }

  issues(label = null) {
    return Object.values(this.gh().issues).filter((i) => label === null || i.labels.some((l) => l.name === label)).sort((x, y) => x.number - y.number);
  }

  issue(number) {
    return this.gh().issues[String(number)];
  }

  changeIssue(number, changes) {
    const state = this.gh();
    Object.assign(state.issues[String(number)], changes);
    this.writeGh(state);
  }

  labelsOf(number) {
    return this.issue(number).labels.map((l) => l.name);
  }

  /** The next call with this key fails with the message (every such call when once is false). */
  ghFails(key, message = NETWORK_DOWN, once = true) {
    const state = this.gh();
    state.fail[key] = message;
    if (once) (state.fail_once ??= []).push(key);
    this.writeGh(state);
  }

  /** The next call with this key is done, then its answer is lost. */
  lose(key) {
    const state = this.gh();
    (state.lose ??= []).push(key);
    this.writeGh(state);
  }

  // ---- the main branch ----

  /** An engineer merges files to main; the product manager's copy pulls it. Studio itself never fetches. */
  commitToMain(files, message, pullers = [this.a]) {
    for (const [relative, text] of Object.entries(files)) this.write(join(this.eng, relative), text);
    git(this.eng, "add", "-A");
    git(this.eng, "commit", "-q", "-m", message);
    git(this.eng, "push", "-q", "origin", "main");
    for (const project of pullers) git(project, "pull", "-q");
  }

  /** The draft spec of a slice, whatever its name. */
  specPath(sliceId, project = this.a) {
    const folder = this.draft(project, "specs/slices");
    return join(folder, readdirSync(folder).find((f) => f.startsWith(`${sliceId}-`) && f.endsWith(".md")));
  }

  // ---- requests (0.38.1's RequestBase in tests/test_mach_requests.py, and IdeaBase in tests/test_idea.py) ----

  /**
   * GitHub answers requests only: the requests stand-in (lib/gh-requests.mjs) with request #42, labelled by a writer
   * (erin-eng). With create, it also makes issues (an idea filed from the idea skill).
   */
  useRequests({ create = false } = {}) {
    this.useStandIn("requests");
    const events = JSON.parse(readFileSync(join(here, "gh_events/issue_events.json"), "utf8"));
    const view = JSON.parse(readFileSync(join(here, "gh_events/issue_view.json"), "utf8"));
    this.writeGh({ repo: REPO, me: { login: "ada-pm", id: 3001 }, ...(create ? { can_create: true } : {}),
      permissions: { "erin-eng": JSON.parse(readFileSync(join(here, "gh_events/permission_write.json"), "utf8")),
        "tess-triage": JSON.parse(readFileSync(join(here, "gh_events/permission_triage.json"), "utf8")) },
      issues: { 42: { ...view, events, comments: [] } } });
  }

  /** Changes request #number on the requests stand-in. */
  changeRequest(number = "42", changes = {}) {
    const state = this.gh();
    Object.assign(state.issues[String(number)], changes);
    this.writeGh(state);
  }

  /** A request on the requests stand-in, labelled by erin-eng (a writer) unless events say otherwise. */
  addRequest(number, title, { body = "", events = null, author = null } = {}) {
    const state = this.gh();
    state.issues[String(number)] = { number, title, body, state: "OPEN", updatedAt: "2026-11-10T09:00:00Z",
      author: author ?? { login: "casey-customer", id: "U_x", is_bot: false }, labels: [{ name: "mach:request" }],
      events: events ?? [labeled("erin-eng", 2001)], comments: [] };
    this.writeGh(state);
  }
}

/** A label event as GitHub's events API gives it, for the requests stand-in. */
export function labeled(login, userId, { label = "mach:request", at = "2026-11-10T09:01:00Z", kind = "User", app = null, event = "labeled" } = {}) {
  return { event, label: { name: label }, created_at: at, performed_via_github_app: app,
    actor: login === null ? null : { login, id: userId, type: kind } };
}

/** Runs a scenario: makes its world, runs body(s), and always removes the world. */
export function scenario(body, options) {
  const s = new Scenario(options);
  try {
    return body(s);
  } finally {
    s.cleanup();
  }
}
