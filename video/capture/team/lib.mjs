// Shared set-up for the fourth film's clips ("MACH for a team").
//
// Product Studio clips: the app's own fixture mode (`vite --mode fixtures`, sample data from web/fixtures, no host,
// no engine, no claude), light theme, a 1280x720 layout drawn at 1.5x and taken at 1920x1080, 30 fps.
// Factory Floor clips: the page's built-in sample factory, which labels itself "Simulation" (as capture/floor).
//
// Recording is Chromium's own screencast (as capture/floor/lib.mjs does), not testreel: testreel draws its pointer
// with ffmpeg's overlay filter, which the ffmpeg Remotion ships does not have, and this film is made without a
// system ffmpeg. The pointer is testreel's own picture, drawn in the page, so the clips look like the third film's.
//
// The sharing fixtures come from separate engine runs, so a few of their words differ from one file to the next.
// `alignPlan` makes the served fixture JSON tell one plan's story (text and fields changed on the way into the
// page; no tracked file is touched): both epics say who sees a difference and what you would show, Billing is
// named for whom it is, the slice taken off GitHub in another scenario is left out, and the counts follow.
// Everything is on 127.0.0.1.
import { mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { ffmpeg, probe } from "../../scripts/ffmpeg.mjs";

const here = dirname(fileURLToPath(import.meta.url));
export const videoRoot = resolve(here, "../..");
export const footageDir = join(videoRoot, "public/footage");
export const rawDir = join(videoRoot, "capture/raw/team");
export const ORIGIN = process.env.TEAM_ORIGIN ?? "http://127.0.0.1:5290";
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// ---------------------------------------------------------------------------------------------
// One plan's story in the sharing fixtures
// ---------------------------------------------------------------------------------------------

/** What the film's world has done so far; the capture script moves it on between and inside clips. */
export const world = { shared: false, assigned: false, extra: {} };

const EPIC_WORDS = {
  "EPIC-001": { for: "Team admins and the people they invite", demo: "An admin invites a teammate, who joins and sees the team's work" },
  "EPIC-002": { title: "Billing for team admins", for: "Team admins who pay for seats", demo: "An admin opens billing and sees every seat they pay for" },
};
const DROP = "SLICE-005"; // taken off GitHub by its author in the sample run: another story
const clone = (v) => JSON.parse(JSON.stringify(v));
let SEAT = null; // SLICE-006, "Show the seat count", as the shared-plan run has it

function fixture(name) {
  return JSON.parse(readFileSync(resolve(videoRoot, "../web/fixtures", `${name}.json`), "utf8"));
}

function sharedAs(issue) {
  return { issue, url: `https://github.com/acme/team-space/issues/${issue}`, at: "2026-12-16T19:16:52Z", by_you: true, stage: "proposed", digest: "0".repeat(64), revision: 1, unshared_changes: false, withdrawn: null };
}

/** A status answer, made to say the film's plan at the point the story has reached. */
function alignStatus(json) {
  const d = json.data;
  if (!d?.epics) return json;
  SEAT ??= fixture("status.shared-plan").data.slices.find((s) => s.slice_id === "SLICE-006");
  d.saved = { everything_saved: true, note: "Everything is saved.", not_saved: [] };
  // The film's slices: the shared-plan run's five less the withdrawn one, with the seat count in Billing.
  d.slices = d.slices.filter((s) => s.slice_id !== DROP);
  if (!d.slices.some((s) => s.slice_id === "SLICE-006") && !d.mine) d.slices.push(clone(SEAT));
  d.next_actions = (d.next_actions ?? []).filter((a) => a.target !== DROP);
  for (const e of d.epics) {
    Object.assign(e, EPIC_WORDS[e.epic_id] ?? {});
    e.scope_notes = [];
  }
  for (const o of d.order ?? []) {
    o.slices = (o.slices ?? []).filter((s) => s.slice_id !== DROP);
    if (o.github_order) o.github_order = o.github_order.filter((id) => id !== DROP);
    if (o.epic_id === "EPIC-002" && !o.slices.some((s) => s.slice_id === "SLICE-006") && !d.mine) o.slices.push({ slice_id: "SLICE-006", title: SEAT.title, in_workspace: true, issue: null, state_label: null });
  }
  for (const s of d.slices) {
    s.github.changed_on_github = false;
    if (s.shared) s.shared.unshared_changes = false;
    if (s.github.shared) s.github.shared.unshared_changes = false;
    delete s.changed_since_shared;
    if (!world.assigned) {
      s.assigned_to = null;
      s.github.assigned_to = null;
      s.github.assignment = null;
    }
    const to = world.assigned ? world.extra[s.slice_id] : null;
    if (to) {
      s.assigned_to = to;
      s.github.assigned_to = to;
      s.github.assignment = { to, at: "2026-12-16T19:18:10Z", on_github: true, problem: null };
    }
    if (world.shared && !s.shared && s.status === "draft") {
      const issue = s.slice_id === "SLICE-006" ? 11 : s.slice_id === "SLICE-004" ? 6 : Number(s.slice_id.slice(-1)) + 2;
      s.shared = sharedAs(issue);
      s.github.shared = sharedAs(issue);
      s.github.issue = issue;
      s.github.url = sharedAs(issue).url;
      for (const o of d.order ?? []) for (const r of o.slices) if (r.slice_id === s.slice_id) r.issue = issue;
    }
    if (!world.shared && s.slice_id !== "SLICE-001") {
      s.shared = null;
      s.github.shared = null;
      s.github.issue = null;
      s.github.url = null;
    }
  }
  for (const e of d.epics) {
    const mine = d.slices.filter((s) => s.epic_id === e.epic_id);
    const by = {};
    for (const s of mine) by[s.github.progress] = (by[s.github.progress] ?? 0) + 1;
    e.counts = { ...e.counts, total: mine.length, by_progress: by, ready_or_further: mine.filter((s) => ["ready_to_build", "building", "shipped"].includes(s.github.progress)).length };
    e.assigned = {};
    for (const s of mine) if (s.assigned_to) e.assigned[s.assigned_to] = (e.assigned[s.assigned_to] ?? 0) + 1;
    if (world.shared) {
      e.shared = true;
      if (e.epic_id === "EPIC-002") Object.assign(e, { issue: 10, url: "https://github.com/acme/team-space/issues/10" });
    } else if (e.epic_id !== "EPIC-001") e.shared = false;
  }
  for (const o of d.order ?? []) if (world.shared && o.epic_id === "EPIC-002") Object.assign(o, { issue: 10, on_github: true });
  const local = d.slices.filter((s) => !s.shared && s.status === "draft").map((s) => s.slice_id);
  const localEpics = d.epics.filter((e) => !e.shared).map((e) => e.epic_id);
  d.not_shared = world.shared
    ? { epics: [], slices: [], note: null }
    : { epics: localEpics, slices: local, note: `${localEpics.length} epic and ${local.length} slices are only on this computer. Share them so the team can see and refine them.` };
  if (world.shared) d.next_actions = d.next_actions.filter((a) => a.kind !== "share_plan");
  return json;
}

/** The preview and the share answer, counted for the film's plan (one epic and four slices to make). */
function alignShare(json, done) {
  const d = json.data;
  if (!d) return json;
  d.items = d.items.filter((i) => i.slice_id !== DROP);
  if (!d.items.some((i) => i.slice_id === "SLICE-002")) d.items.unshift({ slice_id: "SLICE-002", epic_id: "EPIC-001", action: "make", issue: done ? 4 : null, url: null, stage: "proposed", done });
  for (const i of d.items) if (i.slice_id !== "SLICE-001") i.action = "make";
  d.made = 5;
  d.epics_made = 1;
  d.slices_made = 4;
  d.note = done
    ? "Shared with your team on GitHub: 1 epic and 4 slices. They are drafts for your team to see and refine; nothing is marked ready, and the builders leave them alone."
    : "This makes 5 issues on GitHub: 1 epic and 4 slices. Nothing was written yet.";
  return json;
}

const module_ = (route, value) => route.fulfill({ status: 200, contentType: "text/javascript", body: `export default ${JSON.stringify(value)};` });
const parsed = async (route) => JSON.parse(await (await route.fetch({ url: route.request().url().replace("?import", "") })).text());

export async function alignPlan(ctx) {
  // Once the plan is shared, a status read of either sample is the shared plan: a page reads each fixture file once
  // (it is a module), so after an act the capture asks for the other name to have the page read the plan again.
  await ctx.route(/\/fixtures\/status\.shared-(nothing|plan)\.json\?import/, async (route) => module_(route, alignStatus(fixture(world.shared ? "status.shared-plan" : "status.shared-nothing"))));
  await ctx.route(/\/fixtures\/status\.shared-plan-mine\.json\?import/, async (route) => module_(route, alignStatus(await parsed(route))));
  await ctx.route(/\/fixtures\/share\.everything-preview\.json\?import/, async (route) => module_(route, alignShare(await parsed(route), false)));
  await ctx.route(/\/fixtures\/share\.everything\.json\?import/, async (route) => module_(route, alignShare(await parsed(route), true)));
  // The fixture JSON is also imported statically by some transports; those requests carry no ?import.
  await ctx.route(/\/fixtures\/status\.shared-[\w-]+\.json$/, async (route) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(alignStatus(await parsed(route))) }));
}

/** Sets the fixture parameters (the query before the hash) without leaving the page, for the next read. */
export const setQuery = (page, query) => page.evaluate((q) => history.replaceState(null, "", `${location.pathname}?${q}${location.hash}`), query);

// ---------------------------------------------------------------------------------------------
// Recording: Chromium's screencast at 1920x1080 device pixels, laid on a constant 30 fps timeline
// ---------------------------------------------------------------------------------------------

const POINTER = `data:image/png;base64,${readFileSync(join(videoRoot, "node_modules/testreel/dist/default.png")).toString("base64")}`;

// testreel's pointer (the third film's), 40 px drawn at the page's scale, with its click ripple.
const POINTER_JS = (src, size) => `(() => {
  if (window.__cur) return;
  const c = document.createElement('img');
  c.src = '${src}';
  c.style.cssText = 'position:fixed;left:0;top:0;width:${size}px;height:auto;z-index:2147483647;pointer-events:none;opacity:0;transform:translate(-100px,-100px);transition:opacity .25s;filter:drop-shadow(0 1px 1.5px rgba(0,0,0,.35))';
  const r = document.createElement('div');
  r.style.cssText = 'position:fixed;left:0;top:0;width:${Math.round(size * 1.2)}px;height:${Math.round(size * 1.2)}px;margin:-${Math.round(size * 0.6)}px 0 0 -${Math.round(size * 0.6)}px;border-radius:50%;background:rgba(20,20,19,.16);border:2px solid rgba(20,20,19,.35);z-index:2147483646;pointer-events:none;opacity:0';
  document.documentElement.append(r, c);
  window.__cur = {
    move(x, y) { c.style.transform = 'translate(' + (x - 2) + 'px,' + (y - 1) + 'px)'; c.style.opacity = '1'; r.style.left = x + 'px'; r.style.top = y + 'px'; },
    click() { r.animate([{ opacity: .9, transform: 'scale(.3)' }, { opacity: 0, transform: 'scale(1.4)' }], { duration: 450, easing: 'ease-out' }); },
  };
})()`;

const ease = (t) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);

/**
 * Opens a recording session on `page`. `pointer` is the pointer's width in CSS pixels (0: none).
 * Call begin() to start taking frames, mark(label) to note a time, and stop(name) for the MP4 in public/footage.
 */
export async function startRecording(page, { pointer = 27 } = {}) {
  const cdp = await page.context().newCDPSession(page);
  const frames = [];
  const dir = join(rawDir, `frames-${process.pid}`);
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(dir, { recursive: true });
  let n = 0, began = null;
  const marks = [];
  cdp.on("Page.screencastFrame", (f) => {
    const file = join(dir, `${String(n++).padStart(6, "0")}.jpg`);
    writeFileSync(file, Buffer.from(f.data, "base64"));
    frames.push({ file, ts: f.metadata.timestamp });
    cdp.send("Page.screencastFrameAck", { sessionId: f.sessionId }).catch(() => {});
  });
  const draw = async () => { if (pointer) await page.evaluate(POINTER_JS(POINTER, pointer)).catch(() => {}); };
  await draw();
  page.on("load", draw);
  let pos = { x: 900, y: 520 };
  const api = {
    page,
    marks,
    async begin() {
      await cdp.send("Page.startScreencast", { format: "jpeg", quality: 95, maxWidth: 1920, maxHeight: 1080, everyNthFrame: 1 });
      began = Date.now() / 1000;
    },
    mark(label) { marks.push({ t: +(Date.now() / 1000 - began).toFixed(2), label }); },
    async move(x, y, ms = 800) {
      const from = pos, t0 = Date.now();
      for (;;) {
        const t = Math.min(1, (Date.now() - t0) / ms), k = ease(t);
        const cx = from.x + (x - from.x) * k, cy = from.y + (y - from.y) * k;
        await page.mouse.move(cx, cy);
        if (pointer) await page.evaluate(([a, b]) => window.__cur?.move(a, b), [cx, cy]);
        if (t >= 1) break;
        await sleep(8);
      }
      pos = { x, y };
    },
    async hover(target, { ms = 800, dx = 0.5, dy = 0.5 } = {}) {
      const loc = typeof target === "string" ? page.locator(target).first() : target;
      await loc.scrollIntoViewIfNeeded();
      const b = await loc.boundingBox();
      await api.move(b.x + b.width * dx, b.y + b.height * dy, ms);
    },
    async click(target, o = {}) {
      await api.hover(target, o);
      await sleep(220);
      if (pointer) await page.evaluate(() => window.__cur?.click());
      await page.mouse.down(); await sleep(60); await page.mouse.up();
    },
    async type(text, delay = 45) {
      for (const ch of text) { await page.keyboard.type(ch); await sleep(delay); }
    },
    async stop(name) {
      await sleep(250);
      const endTs = Date.now() / 1000;
      await cdp.send("Page.stopScreencast");
      await sleep(200);
      const out = join(footageDir, `${name}.mp4`);
      const info = encode(frames, out, dir, endTs);
      mkdirSync(rawDir, { recursive: true });
      const at0 = frames[0]?.ts ?? began;
      const shifted = marks.map((m) => ({ ...m, t: +(m.t - (at0 - began)).toFixed(2) }));
      writeFileSync(join(rawDir, `${name}.marks.json`), JSON.stringify(shifted, null, 2));
      return { mp4: out, marks: shifted, ...info };
    },
  };
  return api;
}

/** Frames carry timestamps; lay them on a constant 30 fps timeline so stalls are held, not skipped. */
function encode(frames, outFile, dir, endTs) {
  if (frames.length < 2) throw new Error("no frames captured");
  const list = join(dir, "list.txt");
  let txt = "";
  for (let i = 0; i < frames.length; i++) {
    const dur = i + 1 < frames.length ? Math.max(0.001, frames[i + 1].ts - frames[i].ts) : Math.max(0.05, Math.min(5, endTs - frames[i].ts));
    txt += `file '${frames[i].file}'\nduration ${dur.toFixed(5)}\n`;
  }
  writeFileSync(list, txt);
  const span = Math.max(frames.at(-1).ts, endTs) - frames[0].ts;
  mkdirSync(dirname(outFile), { recursive: true });
  // -r rather than the fps filter, and -t for the recorded span: Remotion's ffmpeg has no fps filter.
  ffmpeg(["-loglevel", "error", "-y", "-f", "concat", "-safe", "0", "-i", list,
    "-vf", "scale=1920:1080:flags=lanczos:in_range=pc:out_range=tv:in_color_matrix=bt601:out_color_matrix=bt709,format=yuv420p",
    "-r", "30", "-t", span.toFixed(3), "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv",
    "-c:v", "libx264", "-preset", "slow", "-crf", "14", "-movflags", "+faststart", outFile]);
  rmSync(dir, { recursive: true, force: true });
  return { frames: frames.length, seconds: +span.toFixed(2), hz: +(frames.length / span).toFixed(1) };
}

// ---------------------------------------------------------------------------------------------
// Product Studio
// ---------------------------------------------------------------------------------------------

/** A page on Product Studio's fixture mode, light theme, 1280x720 drawn at 1.5x, with the film's plan. */
export async function openStudio(browser, url) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 720 }, deviceScaleFactor: 1.5, colorScheme: "light", reducedMotion: "no-preference" });
  await alignPlan(ctx);
  await ctx.addInitScript(() => { try { localStorage.setItem("mach.theme", "light"); } catch {} });
  // The "Fixture data" badge says where the sample data comes from; it is not part of the product a viewer would see.
  await ctx.addInitScript(() => {
    const hide = () => { for (const el of document.querySelectorAll("header span, header div")) if (el.childElementCount === 0 && el.textContent.trim() === "Fixture data") el.style.display = "none"; };
    new MutationObserver(hide).observe(document, { childList: true, subtree: true });
  });
  const page = await ctx.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(`pageerror ${e.message}`));
  page.on("console", (m) => m.type() === "error" && problems.push(`console ${m.text().slice(0, 160)}`));
  await page.goto(`${ORIGIN}/${url}`);
  await page.locator("main").waitFor();
  await page.evaluate(() => document.fonts?.ready);
  await sleep(900);
  return { ctx, page, problems };
}

export const launch = () => chromium.launch({ args: ["--use-angle=metal", "--enable-gpu-rasterization", "--ignore-gpu-blocklist"] });

/**
 * Smooth, eased scroll of whichever pane holds `locator` (the nearest scrollable ancestor) until the element's top sits
 * `gap` CSS pixels below the pane's top.
 */
export async function paneGlide(locator, ms, gap = 24) {
  const h = await locator.elementHandle();
  await h.evaluate(
    (el, { ms, gap }) =>
      new Promise((done) => {
        let pane = el.parentElement;
        while (pane && !(pane.scrollHeight > pane.clientHeight + 4 && /(auto|scroll)/.test(getComputedStyle(pane).overflowY))) pane = pane.parentElement;
        pane ||= document.scrollingElement;
        const top = pane === document.scrollingElement ? 0 : pane.getBoundingClientRect().top;
        const from = pane.scrollTop;
        const goal = Math.max(0, Math.min(pane.scrollHeight - pane.clientHeight, from + (el.getBoundingClientRect().top - top) - gap));
        const start = performance.now();
        const ease = (t) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);
        const tick = (now) => {
          const t = Math.min((now - start) / ms, 1);
          pane.scrollTop = from + (goal - from) * ease(t);
          t < 1 ? requestAnimationFrame(tick) : done();
        };
        requestAnimationFrame(tick);
      }),
    { ms, gap },
  );
}

export function report(results) {
  for (const r of results) {
    const p = probe(r.mp4);
    console.log(`\n${r.mp4}\n  ${p.width}x${p.height} ${p.codec_name} ${p.pix_fmt} ${p.duration.toFixed(2)} s (${r.frames} frames at ${r.hz} Hz)`);
    for (const m of r.marks) console.log(`  ${m.t.toFixed(1).padStart(5)} s  ${m.label}`);
  }
}
