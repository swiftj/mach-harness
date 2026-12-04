#!/usr/bin/env node
// Compares the fixtures in this folder with the ones checked in at a Git revision (default HEAD), as JSON values:
// every path whose value differs, was added or was removed, one line each. Key order is not a difference.
//
//   node web/fixtures/compare.mjs [--rev <revision>] [--volatile] [name ...]
//
// --volatile also lists what differs from run to run by nature (times, SHA-256 digests of texts with a time in them,
// temporary folders); without it those are left out. Names are fixture names without .json; none means every fixture.
import { execFileSync } from "node:child_process";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { fixtures, repo } from "./lib/scenario.mjs";

const args = process.argv.slice(2);
let rev = "HEAD";
let volatile = false;
const names = [];
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--rev") rev = args[++i];
  else if (args[i] === "--volatile") volatile = true;
  else names.push(args[i].replace(/\.json$/, ""));
}

const TIME = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;
const STAMP = /\d{8}T\d{6}Z/;
const isVolatile = (a, b) =>
  typeof a === "string" && typeof b === "string" &&
  ((TIME.test(a) && TIME.test(b)) || (/^[0-9a-f]{64}$/.test(a) && /^[0-9a-f]{64}$/.test(b)) ||
    (/^[0-9a-f]{32}$/.test(a) && /^[0-9a-f]{32}$/.test(b)) || (/^[0-9a-f]{40}$/.test(a) && /^[0-9a-f]{40}$/.test(b)) ||
    (STAMP.test(a) && STAMP.test(b) && a.replace(STAMP, "") === b.replace(STAMP, "")));

function diff(path, before, after, out) {
  if (JSON.stringify(before) === JSON.stringify(after)) return;
  const object = (v) => v !== null && typeof v === "object";
  if (object(before) && object(after) && Array.isArray(before) === Array.isArray(after)) {
    const keys = Array.isArray(before) ? [...Array(Math.max(before.length, after.length)).keys()] : [...new Set([...Object.keys(before), ...Object.keys(after)])];
    for (const k of keys) {
      const p = `${path}${Array.isArray(before) ? `[${k}]` : `.${k}`}`;
      if (!(k in before)) out.push(`+ ${p} = ${JSON.stringify(after[k])}`);
      else if (!(k in after)) out.push(`- ${p} (was ${JSON.stringify(before[k])})`);
      else diff(p, before[k], after[k], out);
    }
    return;
  }
  if (!volatile && isVolatile(before, after)) return;
  out.push(`~ ${path}: ${JSON.stringify(before)} -> ${JSON.stringify(after)}`);
}

const checkedIn = new Set(execFileSync("git", ["ls-tree", "--name-only", rev, "--", "web/fixtures/"], { cwd: repo, encoding: "utf8" })
  .split("\n").filter((f) => f.endsWith(".json")).map((f) => f.slice("web/fixtures/".length, -".json".length)));
const here = new Set(readdirSync(fixtures).filter((f) => f.endsWith(".json")).map((f) => f.slice(0, -".json".length)));
const all = names.length ? names : [...new Set([...checkedIn, ...here])].sort();
let same = 0;
for (const name of all) {
  if (!here.has(name)) {
    console.log(`${name}: not generated`);
    continue;
  }
  if (!checkedIn.has(name)) {
    console.log(`${name}: new`);
    continue;
  }
  const before = JSON.parse(execFileSync("git", ["show", `${rev}:web/fixtures/${name}.json`], { cwd: repo, encoding: "utf8", maxBuffer: 64 << 20 }));
  const after = JSON.parse(readFileSync(join(fixtures, `${name}.json`), "utf8"));
  const out = [];
  diff("", before, after, out);
  if (out.length === 0) same++;
  else console.log(`${name}:\n  ${out.join("\n  ")}`);
}
console.log(`${same} of ${all.length} the same`);
