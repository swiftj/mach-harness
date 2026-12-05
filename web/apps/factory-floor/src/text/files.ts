/**
 * A file a ticket recorded, named by what it is: "Review decision, round 2", "The security
 * reviewer's vote, round 1", "Commit a15c0e1", "Screenshot: signin". The path inside the ticket's
 * folder is MACH's own layout, so it is never the name: a screen gives it only as a secondary
 * reference (a tooltip, a quiet second line in the file's own pane), because a person may need it to
 * find the file. A file of the product (a source file, a test, a contract) is named by its own file
 * name: that is the product's, not MACH's.
 *
 * Pure: no React, so the Line, the Floor, the inspector and the Evidence Tracker name a file alike.
 */

/** What MACH's own files are, by the name the stations give them (skills/<station>/scripts). */
const OWN_FILES: ReadonlyArray<readonly [RegExp, string]> = [
  [/^spec\.(json|md)$/, "Spec"],
  [/^intent\.md$/, "Intent"],
  [/^plan\.(md|json)$/, "Plan"],
  [/^build\.json$/, "Build state"],
  [/^build-report\.json$/, "Build report"],
  [/^contract-check\.log$/, "Contract check log"],
  [/^test-suite\.log$/, "Test run log"],
  [/^results\.json$/, "Verification results"],
  [/^summary\.json$/, "Verification summary"],
  [/^findings\.md$/, "Findings"],
  [/^verification-findings\.\w+$/, "Verification findings"],
  [/^architecture-findings\.json$/, "The architecture reviewer's findings"],
  [/^security-findings\.json$/, "The security reviewer's findings"],
  [/^product-findings\.json$/, "The product reviewer's findings"],
  [/^[a-z-]+-findings\.json$/, "A reviewer's findings"],
  [/^decision\.json$/, "Review decision"],
  [/^packet\.json$/, "Review packet"],
  [/^diff(\.\w+)?$/, "Review diff"],
  [/^runs\.jsonl( line)?$/, "Run record"],
  [/^cell\.json$/, "Ticket record"],
  [/\.tar\.gz$/, "Archive"],
];

/** The kind a record gives a file, in words, when its name says nothing more. */
const KIND_NAMES: Readonly<Record<string, string>> = {
  intent: "Intent",
  spec: "Spec",
  contract: "Contract",
  plan: "Plan",
  commit: "Commit",
  "build-state": "Build state",
  "build-report": "Build report",
  "findings-copy": "Findings for the builder",
  evidence: "Evidence",
  "verification-results": "Verification results",
  "verification-summary": "Verification summary",
  "verification-findings": "Verification findings",
  "review-packet": "Review packet",
  "review-diff": "Review diff",
  vote: "Reviewer's vote",
  "review-findings": "Review findings",
  decision: "Review decision",
  "merge-commit": "Merge commit",
  archive: "Archive",
  "run-record": "Run record",
};

const IMAGE = /\.(png|jpe?g|gif|webp|avif|bmp)$/i;
const VIDEO = /\.(mp4|webm|mov|m4v|ogv)$/i;

export interface FileName {
  /** What it is, for a person: "Review decision, round 2". */
  readonly name: string;
  /** Where it is, as recorded ("review/round-2/decision.json"): secondary, for a tooltip or a second line. Null when the name is the path. */
  readonly path: string | null;
}

export interface FileLike {
  readonly path: string;
  readonly kind?: string | null;
  readonly label?: string | null;
  readonly round?: number | null;
  readonly sha?: string | null;
}

const upper = (s: string) => (s ? s[0]!.toUpperCase() + s.slice(1) : s);

/** "a15c0e1" from "commit/a15c0e1" or a commit's sha. */
const short = (sha: string) => sha.slice(0, 7);

/**
 * The name of a file a ticket recorded, and its path as a secondary reference. `round` is the round
 * as a person reads it (the caller's `roundAt`), when the record gives one and the path does not.
 */
export function fileName(file: FileLike): FileName {
  const path = file.path || file.label || "";
  const kind = file.kind ?? "";
  const withPath = (name: string): FileName => ({ name, path: path && path !== name ? path : null });
  const roundIn = /(?:^|\/)round-(\d+)\//.exec(path)?.[1];
  const round = roundIn !== undefined ? Number(roundIn) : (file.round ?? null);
  const ofRound = (name: string) => (round !== null && round > 0 ? `${name}, round ${round}` : name);

  // A commit: by its short id. The simulation labels a commit with its message, which stays secondary.
  const commit = /^commit\/([0-9a-f]{7,40})$/i.exec(path)?.[1];
  if (commit) return withPath(`Commit ${short(commit)}`);
  if (kind === "commit" || kind === "merge-commit") {
    const sha = file.sha ?? null;
    const word = kind === "merge-commit" ? "Merge commit" : "Commit";
    return sha ? { name: `${word} ${short(sha)}`, path: file.label && file.label !== path ? file.label : path || null } : withPath(word);
  }

  const base = path.split("/").pop() ?? path;
  // A reviewer's vote: "votes/security.json".
  const vote = /(?:^|\/)votes\/([a-z][a-z0-9-]*)\.json$/i.exec(path)?.[1];
  if (vote) return withPath(ofRound(`The ${vote.replace(/-/g, " ")} reviewer's vote`));
  // A round's review findings: "round-2/findings.md", "review-findings-2.md".
  const findingsN = /^review-findings-(\d+)\.\w+$/.exec(base)?.[1];
  if (findingsN) return withPath(`Review findings, round ${findingsN}`);
  const verifyN = /^verification-findings-(\d+)\.\w+$/.exec(base)?.[1];
  if (verifyN) return withPath(`Verification findings, round ${verifyN}`);
  if (/(?:^|\/)round-\d+\/findings(\.\w+)?$/.test(path)) return withPath(ofRound("Review findings"));

  // What the verifier captured: a screenshot, a recording, a check's log ("AC-01-r2.txt").
  if (/(?:^|\/)evidence\//.test(path) || kind === "evidence") {
    const stem = base.replace(/\.[^.]+$/, "");
    if (IMAGE.test(base)) return withPath(`Screenshot: ${stem}`);
    if (VIDEO.test(base)) return withPath(`Recording: ${stem}`);
    const check = /^([A-Za-z]+-?\d+)-r(\d+)$/.exec(stem);
    if (check) return withPath(`Evidence for ${check[1]}, round ${check[2]}`);
    const own = OWN_FILES.find(([re]) => re.test(base));
    if (own) return withPath(ofRound(own[1]));
    return withPath(`Evidence: ${stem}`);
  }

  const own = OWN_FILES.find(([re]) => re.test(base));
  if (own) return withPath(ofRound(own[1]));
  // A file of the product (a contract, a test, a source file): its own name is its name.
  if (kind === "contract" && base) return { name: `Contract: ${base}`, path: base !== path ? path : null };
  if (base && /\.[a-z0-9]+$/i.test(base) && !KIND_NAMES[kind]) return { name: base, path: base !== path ? path : null };
  if (KIND_NAMES[kind]) return withPath(ofRound(KIND_NAMES[kind]!));
  return { name: upper(base || path), path: base !== path ? path : null };
}

/** A file's name inside a sentence: "the review decision, round 2", "the security reviewer's vote", "commit a15c0e1", "plan.md". */
export function fileNameInline(name: string): string {
  if (/^The /.test(name)) return `t${name.slice(1)}`;
  if (/^(Commit|Merge commit|Screenshot|Recording|Evidence|Contract)\b/.test(name)) return `${name[0]!.toLowerCase()}${name.slice(1)}`;
  if (/\.[a-z0-9]+$/i.test(name)) return name;
  return `the ${name[0]!.toLowerCase()}${name.slice(1)}`;
}

/**
 * The sentence for a file MACH recorded (`artifact.recorded`), with the file named by what it is:
 * "SYN-6: MACH recorded the review decision, round 2." Null for any other record.
 */
export function recordedFileSentence(event: { readonly type: string; readonly ids?: { readonly ticket_id?: string | null; readonly round?: number | null } | null; readonly data?: unknown }): string | null {
  if (event.type !== "artifact.recorded") return null;
  const d = (event.data ?? {}) as { path_rel?: string; kind?: string; integrity?: string };
  if (!d.path_rel) return null;
  const who = event.ids?.ticket_id ?? "A ticket";
  const { name } = fileName({ path: d.path_rel, kind: d.kind ?? null, round: event.ids?.round ?? null });
  const integrity = d.integrity === "mismatch" ? ", which differs from the hash MACH recorded" : d.integrity === "missing" ? ", which is missing from disk" : "";
  return `${who}: MACH recorded ${fileNameInline(name)}${integrity}.`;
}

/** A path inside a ticket's own folder: the ticket and the rest ("review/round-2/findings.md"). */
const CELL_PATH = /^(?:\.\/)?\.factory\/worktrees\/([^/]+)\/(.+)$/;

/** MACH's own files outside a ticket's folder, by what they are. */
const MACH_FILES: ReadonlyArray<readonly [RegExp, string]> = [
  [/^\.factory\/config\.json$/, "The project's Factory settings"],
  [/^\.factory\/intake\.jsonl$/, "MACH's intake log"],
  [/^\.factory\/local\//, "A file MACH keeps on this computer"],
  [/^\.factory\/archive\//, "A ticket's archive"],
  [/^\.factory\//, "One of MACH's own files"],
];

/** Whether a string holds a path into MACH's own folders: never reader text. A file of the product (src/app.ts) is not one. */
export function isMachPath(s: string): boolean {
  return /(^|[\s(/])\.factory\//.test(s) || /(?:^|\/)round-\d+\//.test(s);
}

/**
 * Any path a record gives, from the project's folder, named for a person: "Review findings, round 2"
 * for ".factory/worktrees/SYN-11/review/round-2/findings.md", "The ticket's own record" for its cell.json,
 * "Change record" for docs/changes/SYN-1.md. A file of the product keeps its own name.
 */
export function pathName(path: string, opts: { readonly kind?: string | null } = {}): string {
  const p = path.trim();
  const cell = CELL_PATH.exec(p);
  if (cell) {
    const rest = cell[2]!;
    if (rest === "cell.json") return "The ticket's own record";
    return fileName({ path: rest, kind: opts.kind ?? null }).name;
  }
  const mach = MACH_FILES.find(([re]) => re.test(p));
  if (mach) return mach[1];
  if (/^docs\/changes\/[^/]+\.md$/.test(p)) return "Change record";
  return fileName({ path: p, kind: opts.kind ?? null }).name;
}

/** The same inside a sentence: "the review findings, round 2", "the ticket's own record", "app.ts". */
export function pathNameInline(path: string, opts: { readonly kind?: string | null } = {}): string {
  return fileNameInline(pathName(path, opts));
}

/** What a tool does, as a verb at the start of a line: "Read", "Run", "Search". */
const TOOL_VERBS: Readonly<Record<string, string>> = {
  Read: "Read",
  Write: "Write",
  Edit: "Edit",
  MultiEdit: "Edit",
  NotebookEdit: "Edit",
  Bash: "Run",
  Grep: "Search",
  Glob: "Find",
  Task: "Start",
  Agent: "Start",
  Workflow: "Run",
  WebFetch: "Fetch",
  WebSearch: "Search the web for",
  Skill: "Use",
  StructuredOutput: "Report its result",
  TodoWrite: "Update its to-do list",
};

/** What a tool had an agent doing: "Reading a file". */
const TOOL_DOING: Readonly<Record<string, string>> = {
  Read: "Reading a file",
  Write: "Writing a file",
  Edit: "Editing a file",
  MultiEdit: "Editing a file",
  NotebookEdit: "Editing a notebook",
  Bash: "Running a command",
  Grep: "Searching the code",
  Glob: "Finding files",
  Task: "Starting an agent",
  Agent: "Starting an agent",
  Workflow: "Running a workflow",
  WebFetch: "Reading a web page",
  WebSearch: "Searching the web",
  Skill: "Using a skill",
  StructuredOutput: "Reporting its result",
  TodoWrite: "Updating its to-do list",
};

/** The last tool an agent used, as what it was doing ("Reporting its result"); null for a tool this table does not know. */
export function lastToolWords(tool: string | null | undefined): string | null {
  return tool ? (TOOL_DOING[tool] ?? null) : null;
}

/** An agent type as MACH names its agents ("mach-builder"), as the role in words ("Builder"); null when none is recorded. */
export function agentTypeWords(type: string | null | undefined): string | null {
  const t = (type ?? "").trim();
  if (!t) return null;
  const words = t.replace(/^mach[-_:]/i, "").replace(/[-_]+/g, " ").trim();
  return words ? words[0]!.toUpperCase() + words.slice(1) : null;
}

/** A workflow's name in words: MACH's own ("mach-belt") as "MACH's belt"; any other as it is named. */
export function workflowNameWords(name: string): string {
  const own = /^mach[-_](.+)$/i.exec(name.trim())?.[1];
  return own ? `MACH's ${own.replace(/[-_]+/g, " ")}` : name;
}

/** What a target class is, in words (the observer records only the class for some calls). */
const TARGET_CLASSES: Readonly<Record<string, string>> = {
  workflow: "a workflow",
  agent: "an agent",
  skill: "a skill",
  search: "a search",
  "repo-file": "a file in the project",
  "cell-file": "a file in the ticket's workspace",
  "outside-project": "a file outside the project",
  "station-script": "a MACH station step",
  git: "a git command",
  "test-run": "a test run",
  other: "a command",
  untyped: "something not recorded",
};

/** MACH's steps for the whole line (mach next, mach status, ...), by what they do. */
const RUN_STEPS: Readonly<Record<string, string>> = {
  next: "MACH's next step",
  status: "MACH's status",
  decide: "MACH's list of decisions",
  pull: "MACH's pull",
  doctor: "MACH's health check",
  where: "where MACH is installed",
};

/** A station's name as the station it belongs to ("cell", in a recorded script name, is the ticket's own step). */
const scriptOwner = (file: string): string => (file === "cell" ? "the ticket's" : `the ${file.replace(/[_-]+/g, " ")} station's`);

/**
 * A tool call's target in words: a class ("a command"), a path in MACH's folders by what it is ("the
 * ticket's own record"), a MACH step by what it does ("MACH's next step for 132"), a product file by its
 * own name. Never a path into `.factory/`, a script's name or its flags.
 */
export function toolTargetWords(target: string | null | undefined, tool?: string | null): string {
  if (!target) return "something not recorded";
  const t = target.trim();
  if (TARGET_CLASSES[t]) return TARGET_CLASSES[t]!;
  const forTicket = (arg: string | undefined) => (arg && !arg.startsWith("-") && /\d/.test(arg) ? ` for ${arg}` : "");
  // One of MACH's skills or agents: "mach:intent 131 --headless", "mach:contract-engineer".
  const own = /^mach:([a-z][a-z-]*)(?:\s+(\S+))?/.exec(t);
  if (own) return `MACH's ${own[1]!.replace(/-/g, " ")}${tool === "Skill" ? " skill" : ""}${forTicket(own[2])}`;
  // MACH's program with its command words (0.50.0): "mach next 132 --headless", "mach build next 131",
  // ".factory/bin/mach verify record 131 AC-01". A step of the whole line, or a station's step.
  const program = /(?:^|[\s/])mach\s+([a-z][a-z-]*)(?:\s+([a-z][a-z-]*))?(?:\s+([A-Za-z0-9][\w-]*))?/.exec(t);
  if (program) {
    const [, word, sub, arg] = program;
    const step = RUN_STEPS[word!] ?? (sub ? `${scriptOwner(word!)} ${sub.replace(/-/g, " ")} step` : `MACH's ${word!.replace(/-/g, " ")} step`);
    return `${step}${forTicket(RUN_STEPS[word!] ? (arg ?? sub) : arg)}`;
  }
  // A recorded target that names a station's script file with its arguments, as a project's older records
  // hold them ("run.py next 132 --headless", "build.py next 131"), or a bare step ("next 132").
  const script = /(?:^|[\s/])([a-z][a-z0-9_-]*)\.py\b\s*([a-z][a-z-]*)?(?:\s+([A-Za-z0-9][\w-]*))?/.exec(t) ?? /^()(next|status|decide|pull|doctor|where)\b(?:\s+([A-Za-z0-9][\w-]*))?/.exec(t);
  if (script) {
    const [, file, sub, arg] = script;
    const run = !file || file === "run";
    const step = run ? (sub && RUN_STEPS[sub] ? RUN_STEPS[sub]! : `MACH's ${sub ? `${sub.replace(/-/g, " ")} ` : ""}step`) : `${scriptOwner(file!)} ${sub ? `${sub.replace(/-/g, " ")} ` : ""}step`;
    return `${step}${forTicket(arg)}`;
  }
  // A guide a MACH skill reads: "references/reviewer-brief.md".
  const guide = /^references\/([a-z0-9-]+)\.md$/i.exec(t);
  if (guide) return `MACH's ${guide[1]!.replace(/-/g, " ")} guide`;
  // A search or a file pattern is said by what it does, never as its raw argument ("message .*Request", "proto/**/*.proto").
  if (tool === "Grep") return "the code for a pattern";
  if (tool === "Glob" || /[*?]/.test(t)) return "files matching a pattern";
  // A path: by what it is.
  if (!/\s/.test(t) && (t.includes("/") || /\.[a-z0-9]+$/i.test(t))) return pathNameInline(t);
  // A command or a search kept as typed, unless it names a MACH path.
  if (isMachPath(t)) return "one of MACH's own files";
  return t;
}

/** A tool call in words, as a line: "Read the ticket's own record", "Run a command", "Run MACH's next step for 132". */
export function toolCallWords(tool: string | null | undefined, target: string | null | undefined): string {
  const verb = tool ? TOOL_VERBS[tool] : undefined;
  if (tool === "StructuredOutput" || tool === "TodoWrite") return verb!;
  const what = toolTargetWords(target, tool);
  if (!verb) return tool ? `${tool}: ${what}` : what[0]!.toUpperCase() + what.slice(1);
  return `${verb} ${what}`;
}
