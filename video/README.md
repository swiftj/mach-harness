# The MACH films

Four short films, built with [Remotion](https://www.remotion.dev): `MachDemo` (the introduction, dark), `MachFactory` (the software factory, light), `MachShape` (from idea to proof, light) and `MachTeam` (MACH for a team, light). The first three are published at https://youtu.be/M1HSnETFg5Q, https://youtu.be/ejPnwHeqsI8 and https://youtu.be/ehJI7cH6bJs; the fourth has no YouTube address yet.

Audio, screen footage and renders are git-ignored; this folder holds what makes them.

| Part | Where | How it is made |
|------|-------|----------------|
| Scenes | `src/` | React components in MACH's own colours and typefaces. `src/script.ts`, `src/factory/script.ts`, `src/shape/script.ts` and `src/team/script.ts` cut each scene to its narration line. |
| Product Studio footage | `capture/studio/capture.mjs` | Testreel, against the end-to-end suite's world: the real host and MACH's program (`mach`, built from `apps/mach`) with a stand-in GitHub and a scripted interviewer. |
| Factory Floor footage | `capture/floor/shots.mjs` (dark), `shots-light.mjs` (light) | Chromium's own screen capture of the page's built-in sample factory, which labels itself "Simulation". |
| The fourth film's footage | `capture/team/capture.mjs` | Product Studio's own fixture mode (`cd web/apps/product-studio && pnpm exec vite --mode fixtures --port 5290 --strictPort` first), with the sharing fixtures made to tell one plan's story on their way into the page, and the Factory Floor's sample factory; Chromium's screen capture for both, so no system ffmpeg is needed. |
| Voice and music | `public/audio/` | ElevenLabs: `narration.mp3` and `music.mp3` for the introduction, `narration-factory.mp3` and `music-factory.mp3` for the second film, `narration-shape.mp3` and `music-shape.mp3` for the third (its narration text is `src/shape/narration.ts`), `narration-team.mp3` and `music-team.mp3` for the fourth (`src/team/narration.ts`), each narration with the `.cues.json` its generator wrote (one line per scene). |

## Making a film again

```bash
npm install
npx playwright install chromium
node capture/studio/capture.mjs
node capture/floor/shots.mjs
node capture/floor/shots-light.mjs
node capture/team/capture.mjs
node scripts/sync.mjs
npm run render
npm run render:factory
npm run render:shape
npm run render:team
```

`scripts/sync.mjs` records which clips and narration exist and how long each is (`src/assets.json`); run it after any capture or new narration. It and the captures use the machine's `ffmpeg` and `ffprobe` where there are any, and otherwise the copies Remotion ships (`scripts/ffmpeg.mjs`; `npx remotion ffmpeg` runs the same one). A scene whose clip or narration is missing still previews, with a placeholder and fallback line lengths. The narration and music must be generated again before a render, since they are not in the repository. Nothing here starts a Factory or a real `claude`.

Remotion is free for individuals and for companies of up to three people; a larger company needs its licence.

## The name, spoken

MACH is said like the verb "mock". A generated voice does not know that, so the fourth film's narration text spells the name "Mock" for the voice (`src/team/narration.ts`, `spoken`), on the model named there (`MODEL`). What is on screen is always "MACH". Its narration is generated one line at a time and joined with 1.2 seconds between lines, which is where its cue sheet comes from.
