// Records the fourth film's clips ("MACH for a team") into video/public/footage/team-*.mp4.
//
//   (once)  cd web/apps/product-studio && pnpm exec vite --mode fixtures --port 5290 --strictPort
//   node video/capture/team/capture.mjs                  all of them, in order
//   node video/capture/team/capture.mjs plan share       just these: plan | share | refine | choose | needs-you
//
// Product Studio clips: its fixture mode (sample data, no host, no engine, no claude), light theme, 1920x1080, 30 fps;
// lib.mjs makes the sharing fixtures tell one plan's story. The Factory Floor clip: the page's built-in sample factory
// ("Simulation"), built and served by capture/floor/lib.mjs as the second film's light clips are. No ffmpeg needs
// installing: lib.mjs uses the machine's or Remotion's own (scripts/ffmpeg.mjs).
import { serve } from "../floor/lib.mjs";
import { launch, openStudio, paneGlide, report, setQuery, sleep, startRecording, world } from "./lib.mjs";

const wanted = process.argv.slice(2);
const want = (n) => wanted.length === 0 || wanted.includes(n);
const results = [];
const browser = await launch();

try {
  // 1. The plan nobody else can see yet: epics with their two answers, slices as drafts, and the line that says so.
  if (want("plan")) {
    Object.assign(world, { shared: false, assigned: false, extra: {} });
    const { page, problems } = await openStudio(browser, "?fixture=status.shared-nothing&refresh=refresh.rich");
    const main = page.locator("main");
    await paneGlide(page.getByRole("heading", { name: "Team membership" }).first(), 10, 18);
    await sleep(400);
    const rec = await startRecording(page);
    await rec.begin();
    rec.mark("Team membership, its two answers");
    await sleep(500);
    await rec.hover(page.getByText("Team admins and the people they invite").first(), { ms: 900 });
    await sleep(700);
    await rec.hover(page.getByText("An admin invites a teammate, who joins").first(), { ms: 600 });
    await sleep(700);
    await paneGlide(page.getByText("Show pending invitations").first(), 1100, 260);
    rec.mark("its slices, drafts");
    await rec.hover(main.getByText("Draft", { exact: true }).nth(1), { ms: 700 });
    await sleep(600);
    await paneGlide(page.getByRole("heading", { name: "Billing for team admins" }).first(), 1300, 18);
    rec.mark("Billing for team admins");
    await rec.hover(page.getByText("An admin opens billing and sees every seat").first(), { ms: 800 });
    await sleep(900);
    await paneGlide(page.getByText(/are only on this computer/).first(), 1400, 40);
    rec.mark("the line: only on this computer");
    await rec.hover(page.getByText(/are only on this computer/).first(), { ms: 800, dx: 0.35 });
    await sleep(1800);
    results.push(await rec.stop("team-plan"));
    if (problems.length) console.log("  [team-plan] page problems:", problems.slice(0, 5));
    await page.context().close();
  }

  // 2. Share with your team: the preview with its count, confirmed, the toast, then the slices as shared drafts.
  if (want("share")) {
    Object.assign(world, { shared: false, assigned: false, extra: {} });
    const { page, problems } = await openStudio(browser, "?fixture=status.shared-nothing&refresh=refresh.rich");
    const rec = await startRecording(page);
    await rec.begin();
    rec.mark("the line and its button");
    await sleep(400);
    await rec.click(page.getByRole("button", { name: "Share with your team" }).first(), { ms: 1000 });
    const dialog = page.getByRole("dialog");
    await dialog.waitFor();
    rec.mark("the preview");
    await sleep(500);
    await rec.hover(dialog.getByText("4 slices").first(), { ms: 700 });
    await sleep(1300);
    // From here the plan is on GitHub: the next status read says so (a fixture not yet read on this page).
    world.shared = true;
    await setQuery(page, "fixture=status.shared-plan&refresh=refresh.rich");
    await rec.click(dialog.getByRole("button", { name: "Share with your team" }), { ms: 800 });
    rec.mark("confirmed");
    await dialog.waitFor({ state: "detached" });
    await page.getByText("Shared with your team on GitHub").first().waitFor();
    rec.mark("the toast");
    await sleep(1800);
    await paneGlide(page.getByText("Invite a teammate", { exact: true }).first(), 1200, 120);
    rec.mark("rows: shared as a draft");
    await rec.hover(page.getByText("Shared as a draft").first(), { ms: 800 });
    await sleep(500);
    await rec.hover(page.getByText("Shared as a draft").nth(2), { ms: 700 });
    await sleep(1600);
    results.push(await rec.stop("team-share"));
    if (problems.length) console.log("  [team-share] page problems:", problems.slice(0, 5));
    await page.context().close();
  }

  // 3. The work divides: who has what, the slice menu, assigning one to a colleague, and Mine.
  if (want("refine")) {
    Object.assign(world, { shared: true, assigned: true, extra: {} });
    const { page, problems } = await openStudio(browser, "?fixture=status.shared-plan&refresh=refresh.rich");
    await page.context().route(/\/fixtures\/slice\.assign\.someone\.json\?import/, async (route) => {
      // The sample run assigned SLICE-003 (#5); the film assigns SLICE-002, which is #4.
      const text = (await (await route.fetch({ url: route.request().url().replace("?import", "") })).text()).replaceAll("(#5)", "(#4)").replaceAll('"issue":5', '"issue":4').replaceAll('"issue": 5', '"issue": 4');
      route.fulfill({ status: 200, contentType: "text/javascript", body: `export default ${text};` });
    });
    await paneGlide(page.getByText("Invite a teammate", { exact: true }).first(), 10, 120);
    await sleep(400);
    const rec = await startRecording(page);
    await rec.begin();
    rec.mark("rows, two assigned");
    await sleep(400);
    await rec.hover(page.getByText("Assigned to @ben-pm").first(), { ms: 900 });
    await sleep(800);
    await rec.click(page.getByRole("button", { name: "More for Remove a teammate" }), { ms: 900 });
    rec.mark("the slice menu");
    await sleep(500);
    await rec.hover(page.getByRole("menuitem", { name: /Assign to me/ }), { ms: 500 });
    await sleep(600);
    await rec.click(page.getByRole("menuitem", { name: /Assign to someone/ }), { ms: 500 });
    const dialog = page.getByRole("dialog");
    await dialog.waitFor();
    rec.mark("assign to someone");
    await sleep(500);
    await rec.type("ben-pm", 70);
    await sleep(500);
    world.extra["SLICE-002"] = "ben-pm";
    // The next status read must be a fixture this page has not read yet; lib.mjs answers it with the film's plan.
    await setQuery(page, "fixture=status.shared-nothing&refresh=refresh.rich");
    await rec.click(dialog.getByRole("button", { name: /Assign to @ben-pm/ }), { ms: 700 });
    await dialog.waitFor({ state: "detached" });
    rec.mark("assigned");
    await page.getByText("Assigned to @ben-pm").nth(1).waitFor({ timeout: 10000 }).catch(() => console.log("  [team-refine] the second assignment did not show"));
    await sleep(500);
    await rec.hover(page.getByText("Assigned to @ben-pm").first(), { ms: 700 });
    await sleep(1200);
    await paneGlide(page.locator("label").filter({ hasText: /^Mine$/ }).first(), 900, 200);
    await rec.click(page.locator("label").filter({ hasText: /^Mine$/ }).first(), { ms: 800 });
    rec.mark("Mine");
    await page.getByText(/assigned to you/).first().waitFor();
    await sleep(500);
    await rec.hover(page.getByText("Assigned to you (@ada-pm)").first(), { ms: 900 });
    await sleep(2000);
    results.push(await rec.stop("team-refine"));
    if (problems.length) console.log("  [team-refine] page problems:", problems.slice(0, 5));
    await page.context().close();
  }

  // 4. Two people changed the same text: MACH keeps both, side by side, and the person chooses. Nothing is chosen here.
  if (want("choose")) {
    const { page, problems } = await openStudio(browser, "?team=epic-changed#/epics/EPIC-001/today");
    await page.getByText("Yours, in this workspace").first().waitFor();
    await paneGlide(page.getByText(/Someone else changed EPIC-001/).first(), 10, 30);
    await sleep(400);
    const rec = await startRecording(page);
    await rec.begin();
    rec.mark("both versions");
    await sleep(500);
    await rec.hover(page.getByText("Yours, in this workspace").first(), { ms: 900 });
    await sleep(900);
    await rec.hover(page.getByText("Theirs, on GitHub").first(), { ms: 900 });
    await sleep(900);
    await rec.hover(page.getByRole("button", { name: "Keep mine" }).first(), { ms: 800 });
    await sleep(700);
    await rec.hover(page.getByRole("button", { name: "Take theirs" }).first(), { ms: 800 });
    await sleep(1500);
    results.push(await rec.stop("team-choose"));
    if (problems.length) console.log("  [team-choose] page problems:", problems.slice(0, 5));
    await page.context().close();
  }

  // 5. The Factory Floor's built-in sample: a ticket waiting for a person, as the second film's light-needs-you.
  if (want("needs-you")) {
    const s = await serve();
    try {
      const context = await browser.newContext({ viewport: { width: 1440, height: 810 }, deviceScaleFactor: 4 / 3, colorScheme: "light", reducedMotion: "no-preference" });
      const page = await context.newPage();
      await page.goto(`${s.origin}/?simulation&theme=light#line`);
      await page.waitForFunction(() => window.__machSim);
      await page.evaluate(() => document.fonts.ready);
      await sleep(400);
      await page.evaluate((t) => window.__machSim.seek(t * 1000), 2830);
      await sleep(600);
      await page.locator('[data-line-row="134"] [data-row-button]').click();
      await sleep(500);
      const rec = await startRecording(page, { pointer: 22 });
      await rec.begin();
      rec.mark("the line, a ticket building");
      await sleep(1800);
      await rec.click(page.locator('[data-need="132"]').first(), { ms: 1100 });
      rec.mark("needs you: 132");
      await sleep(1200);
      await rec.hover(page.getByText("Approve it, or send it back with your reason.").first(), { ms: 1000 });
      await sleep(3600);
      const stamp = await page.evaluate(() => [...document.querySelectorAll("[data-simulation-stamp]")].some((el) => el.getBoundingClientRect().width > 0 && getComputedStyle(el).visibility !== "hidden"));
      if (!stamp) console.warn("WARNING: Simulation label not visible in team-needs-you");
      results.push(await rec.stop("team-needs-you"));
      await context.close();
    } finally {
      await s.stop();
    }
  }
} finally {
  await browser.close();
}
report(results);
process.exit(0);
