#!/usr/bin/env node
// Compares two sets of fixtures as JSON values: every path whose value differs, was added or was removed, one line
// each. Key order is not a difference. Exits 1 when anything differs, so it is a standing check.
//
//   node web/fixtures/compare.mjs                      regenerate into a scratch folder (generate.mjs with
//                                                      FIXTURES_OUT) and compare it with the fixtures in this folder:
//                                                      a change to `mach studio` that alters an answer is seen here
//   node web/fixtures/compare.mjs --rev <revision>     compare this folder with the fixtures checked in at a revision
//   node web/fixtures/compare.mjs --dir <folder>       compare a folder of fixtures with this folder
//                [--base <folder>]                     ... or with another folder
//   [--volatile] [name ...]
//
// --volatile also lists what differs from run to run by nature (times, the day of the run in words, SHA-256 digests of texts with a time in them,
// commit hashes, an import record's name, an archive's size); without it those are left out. Names are fixture names without .json; none means every fixture.
import { execFileSync, spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, readdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { fixtures, repo } from "./lib/scenario.mjs";

const args = process.argv.slice(2);
let rev = null;
let dir = null;
let base = null;
let volatile = false;
const names = [];
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--rev") rev = args[++i];
  else if (args[i] === "--dir") dir = resolve(args[++i]);
  else if (args[i] === "--base") base = resolve(args[++i]);
  else if (args[i] === "--volatile") volatile = true;
  else names.push(args[i].replace(/\.json$/, ""));
}

const TIME = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;
const STAMP = /\d{8}T\d{6}Z/;
// Two times are the same kind of value when they are written the same way (Z or an offset); only the moment differs.
const zone = (t) => /UTC|^\d{8}T/.test(t) ? t.replace(/-\d+$/, "").replace(/\d/g, "9") : /Z$/.test(t) ? "Z" : t.slice(-6);
const isVolatile = (a, b) =>
  typeof a === "string" && typeof b === "string" &&
  ((TIME.test(a) && TIME.test(b) && zone(a) === zone(b)) || (/^[0-9a-f]{64}$/.test(a) && /^[0-9a-f]{64}$/.test(b)) ||
    (/^[0-9a-f]{32}$/.test(a) && /^[0-9a-f]{32}$/.test(b)) || (/^[0-9a-f]{40}$/.test(a) && /^[0-9a-f]{40}$/.test(b)) ||
    (STAMP.test(a) && STAMP.test(b) && a.replace(STAMP, "") === b.replace(STAMP, "")) ||
    // A sentence or a file name with a time, a commit or a digest in it (an export's name, a refusal naming when
    // something happened, data fenced with the commit it was read at).
    (plain(a) === plain(b) && sameZones(a, b)) ||
    // A day in words that is the day the fixtures were made ("brought in here on 2026-12-04"): regenerated, it is the
    // day of this run, in UTC or here. Any other day that differs is a difference.
    (sameZones(a, b) && sameButTheRunDay(plain(a), plain(b))));
const DAY = /\b\d{4}-\d{2}-\d{2}\b/g;
const localDay = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
const RUN_DAYS = new Set([new Date().toISOString().slice(0, 10), localDay(new Date())]);
const sameButTheRunDay = (a, b) => {
  const was = a.match(DAY) ?? [];
  const now = b.match(DAY) ?? [];
  return was.length > 0 && was.length === now.length && a.replace(DAY, "D") === b.replace(DAY, "D") && now.every((d, i) => d === was[i] || RUN_DAYS.has(d));
};
// An import's record is named by the start of the archive's digest (16 hex digits).
const plain = (s) => s.replace(TIMES, "T").replace(/\b[0-9a-f]{40}\b|\b[0-9a-f]{64}\b|\b[0-9a-f]{16}\b/g, "H");
const TIMES = /\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})|\d{8}T\d{6}(\d{6})?Z(-\d+)?|(\d{4}-\d{2}-\d{2} )?\d{2}:\d{2} UTC( on \d{4}-\d{2}-\d{2})?/g;
const sameZones = (a, b) => JSON.stringify((a.match(TIMES) ?? []).map(zone)) === JSON.stringify((b.match(TIMES) ?? []).map(zone));

function diff(path, before, after, out) {
  if (JSON.stringify(before) === JSON.stringify(after)) return;
  const object = (v) => v !== null && typeof v === "object";
  if (object(before) && object(after) && Array.isArray(before) === Array.isArray(after)) {
    const keys = Array.isArray(before) ? [...Array(Math.max(before.length, after.length)).keys()] : [...new Set([...Object.keys(before), ...Object.keys(after)])];
    for (const k of keys) {
      const p = `${path}${Array.isArray(before) ? `[${k}]` : `.${k}`}`;
      if (!(k in before)) out.push(`+ ${p} = ${JSON.stringify(after[k])}`);
      else if (!(k in after)) out.push(`- ${p} (was ${JSON.stringify(before[k])})`);
      // An archive's size: the zip holds the moment it was written, which compresses to a few bytes more or less.
      else if (!volatile && k === "bytes" && typeof after.file === "string" && after.file.endsWith(".zip") &&
        typeof before[k] === "number" && typeof after[k] === "number") continue;
      else diff(p, before[k], after[k], out);
    }
    return;
  }
  if (!volatile && isVolatile(before, after)) return;
  out.push(`~ ${path}: ${JSON.stringify(before)} -> ${JSON.stringify(after)}`);
}

const jsonNames = (folder) => new Set(readdirSync(folder).filter((f) => f.endsWith(".json")).map((f) => f.slice(0, -".json".length)));
const readIn = (folder) => (name) => JSON.parse(readFileSync(join(folder, `${name}.json`), "utf8"));

// The fixtures before (what is checked in) and after (what was generated).
let beforeNames;
let readBefore;
let afterFolder = dir;
let scratch = null;
if (rev) {
  beforeNames = new Set(execFileSync("git", ["ls-tree", "--name-only", rev, "--", "web/fixtures/"], { cwd: repo, encoding: "utf8" })
    .split("\n").filter((f) => f.endsWith(".json") && !f.slice("web/fixtures/".length).includes("/"))
    .map((f) => f.slice("web/fixtures/".length, -".json".length)));
  readBefore = (name) => JSON.parse(execFileSync("git", ["show", `${rev}:web/fixtures/${name}.json`], { cwd: repo, encoding: "utf8", maxBuffer: 64 << 20 }));
  afterFolder ??= fixtures;
} else {
  const folder = base ?? fixtures;
  beforeNames = jsonNames(folder);
  readBefore = readIn(folder);
  if (!afterFolder) {
    scratch = mkdtempSync(join(tmpdir(), "mach-fixtures-check-"));
    afterFolder = scratch;
    console.log(`regenerating the fixtures into ${scratch} ...`);
    const done = spawnSync(process.execPath, [join(fixtures, "generate.mjs")], { cwd: repo, stdio: ["ignore", "ignore", "inherit"],
      env: { ...process.env, FIXTURES_OUT: scratch } });
    if (done.status !== 0) {
      rmSync(scratch, { recursive: true, force: true });
      console.error("generate.mjs failed; nothing was compared");
      process.exit(2);
    }
  }
}

const here = jsonNames(afterFolder);
const readAfter = readIn(afterFolder);
const all = names.length ? names : [...new Set([...beforeNames, ...here])].sort();
let same = 0;
for (const name of all) {
  if (!here.has(name)) {
    console.log(`${name}: not generated`);
    continue;
  }
  if (!beforeNames.has(name)) {
    console.log(`${name}: new`);
    continue;
  }
  const out = [];
  diff("", readBefore(name), readAfter(name), out);
  if (out.length === 0) same++;
  else console.log(`${name}:\n  ${out.join("\n  ")}`);
}
if (scratch && process.env.FIXTURES_KEEP !== "1") rmSync(scratch, { recursive: true, force: true });
console.log(`${same} of ${all.length} the same`);
process.exit(same === all.length ? 0 : 1);
