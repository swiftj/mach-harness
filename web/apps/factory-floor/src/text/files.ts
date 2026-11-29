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
