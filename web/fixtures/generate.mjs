#!/usr/bin/env node
// Regenerates the fixtures in this folder from MACH's own program (mach studio).
//
// Every file here is the exact answer `mach studio <argv> --app --json` gave in a real scenario (a local bare
// repository reached through a github.com address, and the stand-in for gh in web/e2e/fakes/gh.mjs, which keeps
// issues, labels and comments in a file), with temporary folders replaced by /project. Nothing is invented, so the
// web application is developed and tested against what MACH really answers.
//
// The program runs with --app, as Product Studio's host runs it, so the wording is the app's: no terminal commands. A
// refusal's hint, built from its code as the host builds it, is kept under "hint".
//
// Run from the repository root:   node web/fixtures/generate.mjs
// One part only:                   node web/fixtures/generate.mjs --only <github|product|needs|small|start|team|move|share|small-change>
// Needs Go (to build apps/mach, unless MACH_BIN names a built mach) and Git. FIXTURES_KEEP=1 keeps each world.
// FIXTURES_OUT=<folder> writes there instead of here (node web/fixtures/compare.mjs does, to check this folder).
import { readdirSync, readFileSync, unlinkSync } from "node:fs";
import { join } from "node:path";
import { output, written } from "./lib/scenario.mjs";

const parts = ["github", "product", "needs", "small", "start", "team", "move", "share"];
const load = async (name) => import(`./scenarios/${name}.mjs`);

const snapshot = () => new Map(readdirSync(output).filter((f) => f.endsWith(".json")).map((f) => [f, readFileSync(join(output, f))]));
const args = process.argv.slice(2);

if (args.length === 2 && args[0] === "--only") {
  const before = snapshot();
  if (args[1] === "small-change") {
    // M18: only Shape's small-change fixtures.
    (await load("product")).shapeSmallChange();
  } else if (parts.includes(args[1])) {
    await (await load(args[1])).generate();
  } else {
    console.error(`no part called ${args[1]}; the parts are ${parts.join(", ")} and small-change`);
    process.exit(2);
  }
  const after = snapshot();
  const changed = [...after].filter(([f, data]) => !before.get(f)?.equals(data)).length;
  console.log("wrote", changed, "fixtures to", output);
} else if (args.length === 0) {
  // Written over the checked-in ones (whose key order each keeps), then every fixture no scenario wrote is removed.
  for (const part of parts) await (await load(part)).generate();
  for (const f of readdirSync(output)) if (f.endsWith(".json") && !written.has(f)) unlinkSync(join(output, f));
  console.log("wrote", snapshot().size, "fixtures to", output);
} else {
  console.error("usage: node web/fixtures/generate.mjs [--only <part>]");
  process.exit(2);
}
