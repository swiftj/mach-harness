// Builds, in scratch folders, and prints the path of:
//   the host with the app embedded:  export E2E_BINARY=$(node web/e2e/build.mjs)
//   MACH's program, mach:            export E2E_MACH=$(node web/e2e/build.mjs mach)
import { buildHost, buildMach } from "./lib/build.mjs";

if (process.argv[2] === "mach") console.log(buildMach({ keep: true }));
else console.log(buildHost().binary);
