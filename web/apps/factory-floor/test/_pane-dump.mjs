// Development aid, not a test: prints the words of the panes named on the command line, for the
// simulation's whole run, or with --live for a real history (fixtures/v3.mjs beltRun) whose
// approver is "Sam Rivera". node test/_pane-dump.mjs [--live] gate:131/human-approval cell:131
import "./_render.mjs";
import { sim, live } from "./_load.mjs";
import { beltRun, finalize } from "./fixtures/v3.mjs";

const { createElement } = await import("react");
const { renderToStaticMarkup } = await import("react-dom/server");
const { createSceneStore, installMachSimHook } = await import("../src/scene/store.ts");
const { manualClock } = await import("../src/scene/clock.ts");
const { SceneStoreProvider } = await import("../src/scene/react.ts");
const { Inspector } = await import("../src/shell/inspector/Inspector.tsx");
const { TooltipProvider } = await import("@mach/ui");

const words = (html) => html.replace(/<[^>]+>/g, " ").replace(/&#x27;|&#39;/g, "'").replace(/&quot;/g, '"').replace(/&amp;/g, "&").replace(/\s+/g, " ").trim();
const args = process.argv.slice(2);
let store;
if (args[0] === "--live") {
  args.shift();
  const run = beltRun({ approve: true, decision: "APPROVED" });
  sim.setApprovers("131", [{ round: run.round, repeat: 0, decision: "approved", by: "Sam Rivera", note: "Checked the totals with finance.", at: null }]);
  const log = live.createLiveLog();
  const final = finalize(run.events);
  log.ingest(final);
  store = createSceneStore({ source: "live", log, clock: manualClock() });
  store.logChanged();
  store.setLiveEdge(Math.max(...final.map((e) => Date.parse(e.time?.occurred_at ?? 0) || 0)) + 1000);
  if (!args.length) console.log(Object.keys(log.sceneAt(store.getState().now).gates).join(" "));
} else {
  store = createSceneStore({ fixture: sim.SCENARIO, clock: manualClock() });
  const hook = {};
  installMachSimHook(store, hook);
  hook.__machSim.seek(sim.SCENARIO.duration);
}
for (const entity of args) {
  store.select(entity);
  console.log(`\n== ${entity}\n${words(renderToStaticMarkup(createElement(TooltipProvider, null, createElement(SceneStoreProvider, { store }, createElement(Inspector)))))}`);
}
