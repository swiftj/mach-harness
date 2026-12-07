/**
 * Tooling changes (MACH 0.50.2): the changes to the project's tooling (ignore files, lint and format settings, build
 * scripts, CI) that `mach tooling land` landed without a ticket. The observer reads `.factory/tooling.jsonl` and serves
 * the newest first (`GET /api/v1/tooling`); this reads its reply tolerantly. What the change does, the person's reason
 * to land it with a check not passing, and MACH's next step are free text: handed on only as `UncheckedText`. The
 * person's name is served as MACH recorded it (`display_policy.named`). Pure: no React.
 */
import { timeOf } from "../live/observer";
import { unchecked, type UncheckedText } from "../text/unchecked";

/** The observer's limits for the free text (`display_policy.free_text`). */
export const TOOLING_WHY_MAX = 600;
export const TOOLING_ANYWAY_MAX = 2000;
export const TOOLING_NEXT_MAX = 600;

/** How the project's lint or test command ended with the change in place. */
export type ToolingCheck = "pass" | "fail" | "missing" | "unavailable" | "timeout";

export interface ToolingChange {
  /** When it landed (ms); null when not recorded. */
  readonly at: number | null;
  /** The person who landed it, as MACH recorded them; null when not recorded. */
  readonly by: string | null;
  readonly why: UncheckedText | null;
  readonly files: readonly string[];
  /** Files named in the record that the observer does not serve as a path. */
  readonly filesHidden: number;
  /** The commit, shortened as the Floor shows every commit. */
  readonly commit: string | null;
  readonly branch: string | null;
  readonly lint: ToolingCheck | null;
  readonly test: ToolingCheck | null;
  /** The person's reason to land it with lint or the tests not passing. */
  readonly anyway: UncheckedText | null;
  /** The pull request's address, only when it is an https address. */
  readonly pullRequest: string | null;
  readonly next: UncheckedText | null;
}

export interface ToolingList {
  readonly items: readonly ToolingChange[];
  /** Older changes are recorded and not shown. */
  readonly more: boolean;
}

const CHECKS: ReadonlySet<string> = new Set(["pass", "fail", "missing", "unavailable", "timeout"]);
const COMMIT = /^[0-9a-f]{7,64}$/;

const str = (v: unknown): string | null => (typeof v === "string" && v.trim() !== "" ? v.trim() : null);

function checkOf(v: unknown): ToolingCheck | null {
  return typeof v === "string" && CHECKS.has(v) ? (v as ToolingCheck) : null;
}

/** An https address with a host, or null. */
export function pullRequestOf(v: unknown): string | null {
  if (typeof v !== "string" || v.length > 300) return null;
  try {
    const u = new URL(v);
    return u.protocol === "https:" && u.hostname !== "" && u.username === "" && u.password === "" ? u.href : null;
  } catch {
    return null;
  }
}

/** "Pull request #42" when the address ends in its number; "Pull request" otherwise. */
export function pullRequestWords(url: string): string {
  const m = /\/(?:pull|pulls|merge_requests)\/([0-9]+)\/?$/.exec(url);
  return m ? `Pull request #${m[1]}` : "Pull request";
}

/** `/api/v1/tooling`'s data, read tolerantly: an entry that is not an object is left out. */
export function readTooling(data: unknown): ToolingList {
  const d = data && typeof data === "object" ? (data as Record<string, unknown>) : {};
  const items: ToolingChange[] = [];
  for (const raw of Array.isArray(d.items) ? d.items : []) {
    if (!raw || typeof raw !== "object") continue;
    const r = raw as Record<string, unknown>;
    const files = (Array.isArray(r.files) ? r.files : []).filter((f): f is string => typeof f === "string" && f !== "");
    const hidden = typeof r.files_hidden === "number" && r.files_hidden > 0 ? Math.floor(r.files_hidden) : 0;
    const commit = typeof r.commit === "string" && COMMIT.test(r.commit) ? r.commit.slice(0, 7) : null;
    items.push({
      at: r.at === null || r.at === undefined ? null : timeOf(r.at),
      by: str(r.by),
      why: unchecked(r.why, "tooling why", TOOLING_WHY_MAX),
      files,
      filesHidden: hidden,
      commit,
      branch: str(r.branch),
      lint: checkOf(r.lint),
      test: checkOf(r.test),
      anyway: unchecked(r.anyway, "tooling anyway", TOOLING_ANYWAY_MAX),
      pullRequest: pullRequestOf(r.pull_request),
      next: unchecked(r.next, "tooling next", TOOLING_NEXT_MAX),
    });
  }
  return { items, more: d.more === true };
}

const CHECK_WORDS: Readonly<Record<ToolingCheck, readonly [string, string]>> = {
  pass: ["passed", "passed"],
  fail: ["failed", "failed"],
  missing: ["has no command set in this project", "have no command set in this project"],
  unavailable: ["could not run", "could not run"],
  timeout: ["ran out of time", "ran out of time"],
};

/** "Lint passed. Tests failed." What was not recorded is said so. */
export function checksWords(c: Pick<ToolingChange, "lint" | "test">): string {
  const lint = c.lint ? `Lint ${CHECK_WORDS[c.lint][0]}.` : "Lint: not recorded.";
  const test = c.test ? `Tests ${CHECK_WORDS[c.test][1]}.` : "Tests: not recorded.";
  return `${lint} ${test}`;
}

/** Whether lint or the tests did not pass (missing counts: nothing was checked). */
export function notPassing(c: Pick<ToolingChange, "lint" | "test">): boolean {
  return (c.lint !== null && c.lint !== "pass") || (c.test !== null && c.test !== "pass");
}

/** "Dana Smith landed it", or "A person landed it" when no name is recorded. */
export function landedByWords(c: Pick<ToolingChange, "by">): string {
  return `${c.by ?? "A person"} landed it`;
}

/** "3 more files", for the files the record names that are not shown. */
export function hiddenFilesWords(n: number): string | null {
  return n > 0 ? `${n} more ${n === 1 ? "file" : "files"} not shown` : null;
}
