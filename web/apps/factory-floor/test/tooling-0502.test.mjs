// MACH 0.50.2: tooling changes landed without a ticket (`mach tooling land`, .factory/tooling.jsonl). The observer serves
// them newest first at /api/v1/tooling; the Line's side panel shows them under "What just happened", and nothing when
// there are none. The person's words (what the change does, their reason to land it anyway, MACH's next step) are free
// text: only ever UncheckedText, set apart as quotations, never in a link or a title.
import "./_render.mjs";
import { test } from "node:test";
import assert from "node:assert/strict";

const M = await import("../src/tooling/model.ts");
const T = await import("../src/tooling/ToolingChanges.tsx");
const U = await import("../src/text/unchecked.ts");
const { setTimeBase } = await import("../src/shell/vocab.ts");
const { createElement } = await import("react");
const { renderToStaticMarkup } = await import("react-dom/server");

const reply = {
  items: [
    {
      at: "2026-12-06T10:30:00+00:00",
      files: [".github/workflows/ci.yml", "eslint.config.js"],
      files_hidden: 1,
      why: "Run the linter in CI.",
      by: "Ana Silva",
      commit: "fedcba9876543210fedcba9876543210fedcba98",
      branch: "tooling/ci-lint",
      lint: "fail",
      test: "timeout",
      anyway: "The lint failures are old ones.",
      pull_request: "https://github.com/acme/shop/pull/42",
      next: "Merge the pull request when its checks pass.",
    },
    { at: "2026-12-05T09:00:00+00:00", files: [".gitignore"], files_hidden: 0, why: "Ignore the coverage folder.", by: null, commit: "0123456789abcdef", branch: "main", lint: "pass", test: "missing", anyway: null, pull_request: null, next: null },
    "not an entry",
    { at: "yesterday", files: "no", why: 7, commit: "zz", lint: "green", test: null, pull_request: "javascript:alert(1)" },
  ],
  more: true,
  unreadable: 2,
};

test("the reply is read tolerantly, and the words stay contained", () => {
  const list = M.readTooling(reply);
  assert.equal(list.items.length, 3, "a value that is not an entry is left out");
  assert.equal(list.more, true);
  const [a, b, odd] = list.items;
  assert.equal(a.by, "Ana Silva");
  assert.equal(a.commit, "fedcba9", "shortened as every commit on the Floor");
  assert.equal(a.branch, "tooling/ci-lint");
  assert.deepEqual(a.files, [".github/workflows/ci.yml", "eslint.config.js"]);
  assert.equal(a.filesHidden, 1);
  assert.equal(a.pullRequest, "https://github.com/acme/shop/pull/42");
  for (const k of ["why", "anyway", "next"]) {
    assert.ok(U.isUnchecked(a[k]), `${k} is free text`);
    assert.equal(String(a[k]), "[free text]");
  }
  assert.equal(b.by, null);
  assert.equal(b.anyway, null);
  assert.equal(odd.at, null);
  assert.equal(odd.commit, null);
  assert.equal(odd.lint, null);
  assert.equal(odd.pullRequest, null, "only an https address is a link");
  assert.deepEqual(odd.files, []);
  assert.deepEqual(M.readTooling(null), { items: [], more: false });
  assert.deepEqual(M.readTooling({ items: "x" }), { items: [], more: false });
});

test("how the checks ended is said in plain words", () => {
  assert.equal(M.checksWords({ lint: "pass", test: "pass" }), "Lint passed. Tests passed.");
  assert.equal(M.checksWords({ lint: "fail", test: "timeout" }), "Lint failed. Tests ran out of time.");
  assert.equal(M.checksWords({ lint: "missing", test: "unavailable" }), "Lint has no command set in this project. Tests could not run.");
  assert.equal(M.checksWords({ lint: null, test: "missing" }), "Lint: not recorded. Tests have no command set in this project.");
  assert.equal(M.notPassing({ lint: "pass", test: "pass" }), false);
  assert.equal(M.notPassing({ lint: "pass", test: "missing" }), true);
  assert.equal(M.landedByWords({ by: null }), "A person landed it");
  assert.equal(M.pullRequestWords("https://github.com/acme/shop/pull/42"), "Pull request #42");
  assert.equal(M.pullRequestWords("https://example.com/review/abc"), "Pull request");
  assert.equal(M.hiddenFilesWords(0), null);
  assert.equal(M.hiddenFilesWords(2), "2 more files not shown");
});

const render = (list) => renderToStaticMarkup(createElement(T.ToolingChangesList, { list }));
const text = (html) => html.replace(/<\/?(span|a|time)\b[^>]*>/g, "").replace(/<[^>]+>/g, " ").replace(/&#x27;/g, "'").replace(/\s+/g, " ").trim();

test("the panel shows each change, and nothing when there are none", () => {
  setTimeBase("wall");
  assert.equal(render(null), "", "not read yet: nothing");
  assert.equal(render({ items: [], more: false }), "", "no changes: nothing");
  const html = render(M.readTooling(reply));
  const words = text(html);
  for (const want of [
    "Tooling changes",
    "Changes to the project's tooling landed without a ticket. Newest first.",
    "Ana Silva landed it",
    "Run the linter in CI.",
    ".github/workflows/ci.yml, eslint.config.js, 1 more file not shown",
    "Commit fedcba9 on tooling/ci-lint. Lint failed. Tests ran out of time.",
    "Landed with a check not passing. Their reason:",
    "The lint failures are old ones.",
    "Pull request #42",
    "Merge the pull request when its checks pass.",
    "A person landed it",
    "Ignore the coverage folder.",
    "Lint passed. Tests have no command set in this project.",
    "Older changes are in the project's .factory/tooling.jsonl.",
  ]) {
    assert.ok(words.includes(want), `says ${JSON.stringify(want)}: ${words}`);
  }
  assert.match(html, /<a href="https:\/\/github.com\/acme\/shop\/pull\/42" target="_blank" rel="noreferrer noopener"/);
  // The person's words are quotations, never in a title, a label or a link.
  assert.equal((html.match(/<blockquote/g) ?? []).length, 3);
  for (const w of ["Run the linter", "old ones", "Merge the pull"]) {
    assert.ok(!new RegExp(`(title|aria-label|href)="[^"]*${w}`).test(html), `${w} only as text`);
  }
  assert.ok(!/cell|—/.test(words), "plain words: no 'cell', no em dash");
});
