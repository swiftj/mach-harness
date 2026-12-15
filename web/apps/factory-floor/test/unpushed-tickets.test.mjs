// Merged tickets on main on this computer and not on GitHub (merge.method "local"): one quiet chip in the top
// bar, built from the ticket IDs and numbers the observer passes on, with what to do.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./_load.mjs";

const notices = await import("../src/shell/notices.ts");
const src = (p) => readFileSync(new URL(`../src/${p}`, import.meta.url), "utf8");

test("the chip says how many, which, and what to do, in the information tone", () => {
  const n = notices.unpushedNotice("live", { tickets: ["13", "16", "23"], count: 3, branch: "main", github: true });
  assert.equal(n.tone, "info");
  assert.equal(n.chip, "3 tickets not on GitHub");
  assert.equal(n.title, "3 merged tickets are on main on this computer and not on GitHub");
  assert.match(n.body, /^Tickets 13, 16 and 23 were merged here, and MACH never pushes main\. Push main, or open a pull request for it/);
  assert.match(n.body, /merge\.method "pr" in \.factory\/config\.json/);
  for (const words of [n.chip, n.title, n.body]) assert.doesNotMatch(words, /[–—]|cell/);
});

test("one ticket, another host, many tickets", () => {
  const one = notices.unpushedNotice("live", { tickets: ["7"], count: 1, branch: "develop", github: false });
  assert.equal(one.chip, "1 ticket not on origin");
  assert.equal(one.title, "1 merged ticket is on develop on this computer and not on origin");
  assert.match(one.body, /^Ticket 7 was merged here/);
  const ids = Array.from({ length: 12 }, (_, i) => String(i + 1));
  const many = notices.unpushedNotice("live", { tickets: ids, count: 12, branch: null, github: true });
  assert.match(many.body, /^Tickets 1, 2, 3, 4, 5, 6, 7, 8, 9, 10 and 2 more were merged here/);
});

test("nothing is shown when there are none, or the page is not live", () => {
  assert.equal(notices.unpushedNotice("live", null), null);
  assert.equal(notices.unpushedNotice("live", { tickets: [], count: 0, branch: "main", github: true }), null);
  assert.equal(notices.unpushedNotice("simulation", { tickets: ["1"], count: 1, branch: "main", github: true }), null);
});

test("the top bar carries the chip beside the Factory's state", () => {
  assert.match(src("shell/Shell.tsx"), /<FactoryStateChip \/>\s*<UnpushedChip \/>/);
  assert.match(src("live/observer.ts"), /const unpushed = readUnpushed\(r\.unpushed\)/);
});
