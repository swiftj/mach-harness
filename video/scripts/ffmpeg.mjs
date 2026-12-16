// ffmpeg and ffprobe for the scripts and captures: the machine's own when it has them, otherwise the copies Remotion
// ships (@remotion/compositor-*), which are what `npx remotion ffmpeg` and `npx remotion ffprobe` run. Remotion's copy
// is built with few filters (no fps, setpts or overlay), so callers that may get it use only scale, format, trim and
// concat, and set the frame rate with -r. Paths given to either must be absolute: Remotion's copy runs in its own folder.
import { execFileSync, spawnSync } from "node:child_process";
import { existsSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";

const onPath = (name) => spawnSync("sh", ["-c", `command -v ${name}`], { encoding: "utf8" }).stdout.trim() || null;

function remotions(name) {
  const require = createRequire(import.meta.url);
  for (const pkg of [`@remotion/compositor-${process.platform}-${process.arch}`, "@remotion/compositor-darwin-arm64", "@remotion/compositor-darwin-x64", "@remotion/compositor-linux-x64-gnu"]) {
    try {
      const dir = dirname(require.resolve(`${pkg}/package.json`));
      if (existsSync(join(dir, name))) return join(dir, name);
    } catch {}
  }
  return null;
}

/** Where the tool is, and how to run it: Remotion's copy needs its own folder as the working folder to find its libraries. */
export function tool(name) {
  const own = onPath(name);
  if (own) return { bin: own, opts: {}, remotion: false };
  const bin = remotions(name);
  if (!bin) throw new Error(`${name} is not installed, and Remotion's copy was not found: run npm install in video/`);
  const dir = dirname(bin);
  return { bin, opts: { cwd: dir, env: { ...process.env, DYLD_LIBRARY_PATH: dir, LD_LIBRARY_PATH: dir } }, remotion: true };
}

/** Runs ffmpeg with `args`; throws with its error output when it fails. */
export function ffmpeg(args) {
  const t = tool("ffmpeg");
  const r = spawnSync(t.bin, args, { ...t.opts, encoding: "utf8", maxBuffer: 64 * 1024 * 1024 });
  if (r.status !== 0) throw new Error(`ffmpeg: ${r.stderr || r.error}`);
  return r;
}

/** A media file's length in seconds. */
export function seconds(file) {
  const t = tool("ffprobe");
  return Number(execFileSync(t.bin, ["-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", file], { ...t.opts, encoding: "utf8" }).trim());
}

/** Width, height, codec, pixel format and length of a video file's first stream. */
export function probe(file) {
  const t = tool("ffprobe");
  const j = JSON.parse(execFileSync(t.bin, ["-v", "error", "-show_entries", "stream=width,height,codec_name,pix_fmt:format=duration", "-of", "json", file], { ...t.opts, encoding: "utf8" }));
  return { duration: +j.format.duration, ...j.streams[0] };
}
