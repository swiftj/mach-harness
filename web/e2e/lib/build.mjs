// Builds the real host with the real app embedded, entirely in scratch folders: the app's own
// dist/ and the committed placeholder in apps/studio/internal/webui/dist are never touched (other
// people build there concurrently).
//
// Set E2E_BINARY to reuse a binary from `node web/e2e/build.mjs`.
//
// It also builds MACH's program, mach, the same way: apps/mach copied to a scratch folder, filled with the files
// `mach install` writes (as apps/mach/build.sh fills it), and built there, so nothing under apps/mach is written.
// Set E2E_MACH to reuse one from `node web/e2e/build.mjs mach` (or apps/mach/bin/mach from apps/mach/build.sh).
import { execFileSync } from "node:child_process";
import { cpSync, existsSync, readdirSync, readFileSync, rmSync, statSync } from "node:fs";
import { join, resolve } from "node:path";
import { appDir, hostSource, keepScratch, machSource, repo, scratch } from "./env.mjs";

let machBuilt = null;

/**
 * MACH's program: $E2E_MACH when set, else built once per process into a scratch folder (removed when the process
 * ends, unless `keep` or E2E_KEEP=1). It must carry the install's files, as a build by apps/mach/build.sh does: the
 * worlds install MACH with it.
 */
export function buildMach({ keep = false } = {}) {
  if (process.env.E2E_MACH) {
    const given = resolve(process.env.E2E_MACH);
    if (!existsSync(given)) throw new Error(`E2E_MACH ${given} does not exist`);
    return given;
  }
  if (machBuilt) return machBuilt;
  const folder = scratch("mach-e2e-mach");
  const source = join(folder, "src");
  const files = join(machSource, "internal/setup/files");
  // The module without its builds and without the files a build in the checkout filled (they are filled afresh below).
  cpSync(machSource, source, {
    recursive: true,
    filter: (p) => p !== join(machSource, "bin") && !(p.startsWith(files + "/") && p !== join(files, "README.md")),
  });
  execFileSync("go", ["run", "./internal/setup/fill", repo, join(source, "internal/setup/files")], { cwd: source, stdio: ["ignore", "ignore", "inherit"] });
  const binary = join(folder, "mach");
  execFileSync("go", ["build", "-trimpath", "-o", binary, "./cmd/mach"], { cwd: source, stdio: ["ignore", "inherit", "inherit"] });
  rmSync(source, { recursive: true, force: true });
  if (!keep && !keepScratch) process.on("exit", () => rmSync(folder, { recursive: true, force: true }));
  machBuilt = binary;
  return binary;
}

function walk(folder) {
  return readdirSync(folder).flatMap((name) => {
    const path = join(folder, name);
    return statSync(path).isDirectory() ? walk(path) : [path];
  });
}

/** The same refusals as apps/studio/build.sh: a build that cannot run under the host's CSP. */
export function cspProblems(dist) {
  const problems = [];
  for (const file of walk(dist)) {
    if (/\.(js|css|html)$/.test(file) && /data:(font|application)\//.test(readFileSync(file, "utf8"))) problems.push(`data: URI font/script in ${file}`);
  }
  const index = readFileSync(join(dist, "index.html"), "utf8");
  if (/style="|<script>/.test(index)) problems.push("inline <script> or style= in index.html");
  return problems;
}

export function buildHost({ attempts = 2 } = {}) {
  if (process.env.E2E_BINARY) {
    if (!existsSync(process.env.E2E_BINARY)) throw new Error(`E2E_BINARY ${process.env.E2E_BINARY} does not exist`);
    return { binary: process.env.E2E_BINARY, folder: null };
  }
  const folder = scratch("mach-e2e-build");
  const dist = join(folder, "dist");
  let lastError;
  // Other agents edit the app concurrently, so one transient failure is retried before it counts.
  for (let i = 0; i < attempts; i++) {
    try {
      execFileSync("pnpm", ["--filter", "@mach/product-studio", "exec", "vite", "build", "--outDir", dist, "--emptyOutDir", "--logLevel", "warn"], {
        cwd: appDir,
        stdio: ["ignore", "inherit", "inherit"],
      });
      lastError = undefined;
      break;
    } catch (error) {
      lastError = error;
    }
  }
  if (lastError) throw new Error(`the app did not build: ${lastError.message}`);
  const problems = cspProblems(dist);
  if (problems.length) throw new Error(`the build cannot run under the host's CSP:\n${problems.join("\n")}`);
  const source = join(folder, "studio");
  cpSync(hostSource, source, { recursive: true, filter: (p) => p !== join(hostSource, "bin") && p !== join(hostSource, "mach-studio") });
  rmSync(join(source, "internal/webui/dist"), { recursive: true, force: true });
  cpSync(dist, join(source, "internal/webui/dist"), { recursive: true });
  const binary = join(folder, "mach-studio");
  execFileSync("go", ["build", "-trimpath", "-o", binary, "./cmd/mach-studio"], { cwd: source, stdio: ["ignore", "inherit", "inherit"] });
  return { binary, folder };
}
