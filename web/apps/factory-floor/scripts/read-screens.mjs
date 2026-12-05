// Read every screen of the Factory Floor and save what a person, and a screen reader, is given.
//
//   pnpm --filter @mach/factory-floor screens                      (a small generated project)
//   pnpm --filter @mach/factory-floor screens -- --find "of \\d+" --find cell
//   pnpm --filter @mach/factory-floor screens -- --project /path/to/a/project --out /tmp/floor
//   pnpm --filter @mach/factory-floor screens -- --synth "--approvals --stopped --cells 400"
//
// Run `pnpm build` here and `make build` in apps/observer first. It makes a project with mach-synth (or takes
// yours with --project, which it only reads), builds the tests' stand-in for mach (apps/observer/internal/
// testkit/standin) into a scratch folder, and starts the observer on a free port with it as --mach (--real
// builds this checkout's own mach, apps/mach, instead, which only lists here), opens the Line, each
// ticket's panel and full record, the Evidence Tracker, the Floor at fit and zoomed, every pane the panes
// link to, Analytics, Decisions and Help, and writes all of it to <out>/screens.txt. Then it counts, screen
// by screen, each pattern given with --find (default: the words the style guide keeps off the screen) into
// <out>/found.txt, and stops the observer it started. Nothing is decided, started or changed in a project.
import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

const HERE = dirname(fileURLToPath(import.meta.url));
const REPO = resolve(HERE, "../../../..");
const OBSERVER = join(REPO, "apps/observer");
const argv = process.argv.slice(2).filter((a) => a !== "--");
const one = (name, fallback) => (argv.includes(name) ? argv[argv.indexOf(name) + 1] : fallback);
const many = (name) => argv.flatMap((a, i) => (a === name ? [argv[i + 1]] : []));
const out = resolve(one("--out", join(tmpdir(), "mach-floor-screens")));
const cap = Number(one("--cap", "40"));
const synth = one("--synth", "--approvals --verifying --stopped --m15 --events 14000");
const program = join(OBSERVER, "bin/mach-observer");
if (!existsSync(program)) {
  console.error("The observer is not built. Run `pnpm build` in web/apps/factory-floor, then `make build` in apps/observer.");
  process.exit(2);
}
mkdirSync(out, { recursive: true });

let project = one("--project", null);
let made = null;
if (!project) {
  made = mkdtempSync(join(tmpdir(), "mach-floor-project-"));
  project = join(made, "project");
  const done = spawnSync("go", ["run", "./internal/testkit/cmd/mach-synth", "--out", project, ...synth.split(/\s+/).filter(Boolean)], { cwd: OBSERVER, encoding: "utf8" });
  if (done.status !== 0) {
    console.error(done.stderr || done.stdout);
    process.exit(2);
  }
}
project = resolve(project);
// The program the observer runs for "Needs you" and decisions: the stand-in, or (--real) this checkout's mach.
const machDir = mkdtempSync(join(tmpdir(), "mach-floor-program-"));
const mach = join(machDir, process.platform === "win32" ? "mach.exe" : "mach");
const built = argv.includes("--real")
  ? spawnSync("go", ["build", "-o", mach, "./cmd/mach"], { cwd: join(REPO, "apps/mach"), encoding: "utf8" })
  : spawnSync("go", ["build", "-o", mach, "./internal/testkit/standin"], { cwd: OBSERVER, encoding: "utf8" });
if (built.status !== 0) {
  console.error(built.stderr || built.stdout);
  process.exit(2);
}
const linkFile = join(project, ".factory/local/observer/link");
rmSync(linkFile, { force: true });
const host = spawn(program, ["--project", project, "--mach", mach], { stdio: ["ignore", "ignore", "ignore"], env: { ...process.env, MACH_FACTORY_NO_START: "1" } });
const stop = () => {
  try {
    host.kill();
  } catch {
    /* already gone */
  }
  if (made) rmSync(made, { recursive: true, force: true });
  rmSync(machDir, { recursive: true, force: true });
};
process.on("exit", stop);
process.on("SIGINT", () => process.exit(130));

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
for (let i = 0; i < 300 && !existsSync(linkFile); i++) await sleep(200);
if (!existsSync(linkFile)) {
  console.error("The observer did not start: no link was written.");
  process.exit(2);
}
const link = readFileSync(linkFile, "utf8").trim();
const origin = new URL(link).origin;
const sections = [];
const deadline = Date.now() + Number(process.env.BUDGET_MS ?? 900000);
const late = () => Date.now() > deadline;
const add = (name, text) => sections.push(`\n===== ${name}\n${text}`);

const grabJs = (rootSel) => {
  const root = rootSel ? document.querySelector(rootSel) : document.body;
  if (!root) return "(none)";
  const parts = [root.innerText];
  const labels = new Set();
  for (const el of root.querySelectorAll("[aria-label],[title],[aria-description],[aria-roledescription]")) {
    for (const a of ["aria-label", "title", "aria-description"]) {
      const v = el.getAttribute(a);
      if (v) labels.add(`[${a}] ${v}`);
    }
  }
  for (const t of root.querySelectorAll("svg title, svg text, svg desc")) if (t.textContent.trim()) labels.add(`[svg] ${t.textContent.trim()}`);
  // labelled-by
  for (const el of root.querySelectorAll("[aria-labelledby]")) {
    const ids = el.getAttribute("aria-labelledby").split(/\s+/);
    const txt = ids.map((id) => document.getElementById(id)?.textContent ?? "").join(" ").trim();
    if (txt) labels.add(`[labelledby] ${txt}`);
  }
  return parts.join("\n") + "\n--- labels\n" + [...labels].join("\n");
};

const browser = await chromium.launch({ headless: true });
const ctx = await browser.newContext({ viewport: { width: 1512, height: 982 } });
const page = await ctx.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
await page.goto(link, { waitUntil: "load" });
const t0 = Date.now();
await page.goto(`${origin}/#line`, { waitUntil: "load" });
// Loading: record what the page says while it loads.
const loading = [];
let lastText = "";
for (let i = 0; i < 600; i++) {
  const txt = await page.evaluate(() => document.body.innerText.slice(0, 4000)).catch(() => "");
  const line = txt.split("\n").filter((l) => /Connecting|Loading|records|history/i.test(l)).slice(0, 4).join(" | ");
  if (line !== lastText) {
    loading.push(`${((Date.now() - t0) / 1000).toFixed(1)}s: ${line}`);
    lastText = line;
  }
  const rows = await page.locator("[data-line-row]").count();
  const ready = await page.locator("[data-scene-ready]").count();
  if ((rows > 0 && ready > 0 && !/Connecting|Loading the history/.test(txt)) || errors.length) break;
  await sleep(250);
}
loading.push(`ready after ${((Date.now() - t0) / 1000).toFixed(1)}s`);
add("LOADING", loading.join("\n"));
await sleep(6000);
add("LINE", await page.evaluate(grabJs, null));
let tickets = await page.$$eval("[data-line-row]", (els) => els.map((e) => e.getAttribute("data-line-row")));
const special = tickets.filter((t) => !/^SYN-\d+$/.test(t));
const plain = tickets.filter((t) => /^SYN-\d+$/.test(t)).slice(0, Math.max(0, cap - special.length));
tickets = [...special, ...plain];
add("TICKETS", tickets.join(" "));

for (const t of tickets) {
  if (late()) break;
  await page.goto(`${origin}/#line?sel=cell:${t}`);
  await sleep(500);
  add(`LINE PANEL ${t}`, await page.evaluate(grabJs, 'aside[aria-label="Details"]'));
  const rec = page.locator("[data-open-record]");
  if (await rec.count()) {
    await rec.first().click();
    await sleep(400);
    add(`FULL RECORD ${t}`, await page.evaluate(grabJs, '[role="dialog"]'));
    await page.keyboard.press("Escape");
  }
}
for (const t of tickets.slice(0, Math.min(tickets.length, 25))) {
  if (late()) break;
  await page.goto(`${origin}/#line?evidence=${t}`);
  await sleep(700);
  add(`EVIDENCE ${t}`, await page.evaluate(grabJs, null));
}
await page.goto(`${origin}/#floor`);
await sleep(2500);
add("FLOOR", await page.evaluate(grabJs, null));
// Zoom in a few steps for pad lettering.
for (let i = 0; i < 14; i++) {
  await page.getByRole("button", { name: "Zoom in" }).click().catch(() => {});
  await sleep(300);
}
await sleep(800);
add("FLOOR ZOOMED", await page.evaluate(grabJs, "svg"));

// Every pane reachable from the tickets' panes and the overview.
const seen = new Set();
const perKind = new Map();
const queue = tickets.map((t) => `cell:${t}`);
await page.goto(`${origin}/#floor`);
await sleep(800);
if (!(await page.locator('[data-inspector="run"]').count())) {
  await page.mouse.click(5, 300);
  await page.keyboard.press("i");
  await sleep(800);
}
add("OVERVIEW", await page.evaluate(grabJs, '[data-inspector="run"]'));
const overviewRefs = await page.$$eval("[data-ref], a[href*='sel=']", (els) => els.map((e) => e.getAttribute("data-ref") ?? decodeURIComponent((e.getAttribute('href') || '').split("sel=")[1]?.split("&")[0] ?? "")));
queue.push(...overviewRefs.filter(Boolean));
let visited = 0;
while (queue.length && visited < 600 && !late()) {
  const r = queue.shift();
  if (seen.has(r)) continue;
  seen.add(r);
  const kind = r.slice(0, r.indexOf(":"));
  const n = perKind.get(kind) ?? 0;
  if (n >= (kind === "cell" ? 40 : kind === "agent" || kind === "tool" || kind === "execution" ? cap * 2 : cap)) continue;
  perKind.set(kind, n + 1);
  visited++;
  await page.goto(`${origin}/#floor?sel=${encodeURIComponent(r)}`);
  await sleep(350);
  const text = await page.evaluate(grabJs, "[data-inspector-heading]") ;
  const pane = await page.evaluate(() => {
    const h = document.querySelector("[data-inspector-heading]");
    let el = h;
    for (let i = 0; i < 8 && el && el.parentElement; i++) el = el.parentElement.tagName === "ASIDE" ? el.parentElement : el.parentElement;
    const aside = h?.closest("aside") ?? h?.closest("section") ?? document.body;
    return aside ? aside.id || aside.getAttribute("aria-label") || "" : "";
  });
  const paneText = await page.evaluate(() => {
    const h = document.querySelector("[data-inspector-heading]");
    const aside = h?.closest("aside") ?? h?.parentElement?.parentElement;
    if (!aside) return "(no pane)";
    const labels = [...aside.querySelectorAll("[aria-label],[title]")].map((e) => `[label] ${e.getAttribute("aria-label") ?? ""} ${e.getAttribute("title") ?? ""}`.trim());
    return aside.innerText + "\n--- labels\n" + [...new Set(labels)].join("\n");
  });
  add(`PANE ${r}`, paneText);
  const refs = await page.$$eval("[data-ref], a[href*='sel=']", (els) => els.map((e) => e.getAttribute("data-ref") ?? decodeURIComponent((e.getAttribute('href') || '').split("sel=")[1]?.split("&")[0] ?? "")));
  for (const x of refs) if (x && !seen.has(x)) queue.push(x);
  void text;
  void pane;
}
add("PANE KINDS", [...perKind].map(([k, n]) => `${k}: ${n}`).join("\n"));
add("PAGE ERRORS", errors.join("\n"));
add("BUDGET", late() ? "stopped at the time budget" : "complete");


// The other workspaces, and Help.
for (const [name, hash] of [["ANALYTICS", "#analytics"], ["DECISIONS", "#decisions"]]) {
  await page.goto(`${origin}/${hash}`);
  await sleep(2500);
  add(name, await page.evaluate(grabJs, null));
}
await page.goto(`${origin}/#line`);
await sleep(800);
await page.keyboard.press("?");
await sleep(600);
add("HELP", await page.evaluate(grabJs, '[role="dialog"]'));

await browser.close();
writeFileSync(join(out, "screens.txt"), sections.join("\n"));

// What was looked for, screen by screen.
const given = many("--find");
const FIND = given.length
  ? given.map((p) => new RegExp(p, "gi"))
  : [/[a-z]+\.[a-z]+_[a-z_]+/g, /\b[a-z]+_[a-z_]+\b/g, /\.factory\//g, /\.json\b/g, /\bround \d+ of \d+/gi, /\bthe last round/gi, /\(s\)/g, /\u2014/g, /\bkind\b/gi, /\bengine\b/gi, /light path/gi, /\bscript\b/gi, /\bcell\b/gi, /\bcleanup\b/gi, /Human approval/g, /Not recorded/g, /Authoritative/g, /not checked for names/gi, /Factory stopped/gi];
const lines = sections.join("\n").split("\n");
const report = [];
for (const re of FIND) {
  const hits = [];
  let section = "";
  for (const l of lines) {
    if (l.startsWith("===== ")) {
      section = l.slice(6);
      continue;
    }
    if (section === "LOADING" || section === "TICKETS" || section === "PANE KINDS") continue;
    re.lastIndex = 0;
    if (re.test(l)) hits.push(`  [${section}] ${l.trim().slice(0, 220)}`);
  }
  const uniq = [...new Set(hits)];
  report.push(`${re.source}: ${hits.length}`, ...uniq.slice(0, 80));
}
writeFileSync(join(out, "found.txt"), report.join("\n"));
console.log(report.filter((l) => !l.startsWith("  ")).join("\n"));
console.log(`\n${visited} panes read; ${errors.length} page errors. All text: ${join(out, "screens.txt")}  What was found: ${join(out, "found.txt")}`);
process.exit(errors.length ? 1 : 0);
