// The fourth film's narration ("MACH for a team"), one line per scene, in order. This is the text the voice is
// generated from: SCRIPT below is the scene-script form (one "NAME: text" line each) used for the earlier films,
// read by the same voice (NARRATOR, c6SfcYrb2t09NHXiT80T), written to public/audio/narration-team.mp3 with its
// .cues.json. The film cuts each scene on its line's cue, so keep one line per scene. The words are the approved
// draft's (video/drafts/team-film.md).
export const NARRATION = [
  ["title", "One person can run a software factory. A team has to share one. This is MACH, for a team."],
  ["plan", "It starts with a plan nobody else can see yet. Epics, each named for an outcome you could show. Slices, most of them only a title and a number held for later."],
  ["share", "So share it. Before anything is ready, the whole plan goes to the team: every epic, every placeholder. Nothing shared is approved, and the builders leave it alone."],
  ["refine", "Now the work divides. A colleague opens a placeholder and refines it. You see who has what. And if two of you change the same slice, MACH keeps both, and you choose."],
  ["coming", "The engineers see it too. What is being built, what is ready, and what is coming next, epic by epic. No status meeting. No snapshot document that drifts."],
  ["size", "When a slice is marked ready, the Factory plans it. And if the plan is too big for one person to review, MACH says so now, while splitting it is still cheap."],
  ["request", "Every ticket lands as its own pull request, and it opens with how to review it. The product code first, in reading order. The tests, the contract and the records set apart."],
  ["review", "Then a colleague reviews it, the way your team already does. And if they ask for changes, MACH does not merge. Their comments go back to the builder, on the same ticket."],
  ["panel", "Your own review rules can sit on MACH's panel as well. A skill your team wrote, reading every change beside the three seats MACH brings."],
  ["close", "One plan. One line. One ticket from the idea to the merge, however many of you there are. MACH. All in Claude Code."],
] as const;

export const VOICE = { NARRATOR: "c6SfcYrb2t09NHXiT80T" };

/** The ElevenLabs model the narration is generated on. The same voice on another model sounds different. */
export const MODEL = "eleven_v3";

/**
 * MACH is said like the verb "mock". A generated voice reads "MACH" its own way (the first take said a breathy
 * "Mahh"), so the text sent to the voice spells the name as it is said. What is on screen stays "MACH".
 */
export const spoken = (text: string) => text.replaceAll("MACH", "Mock");

/** What the voice is given: each line on its own, so every scene has an exact cue. */
export const SPOKEN = NARRATION.map(([id, text]) => [id, spoken(text)] as const);

export const SCRIPT = SPOKEN.map(([, text]) => `NARRATOR: ${text}`).join("\n");
