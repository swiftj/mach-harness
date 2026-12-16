# A fourth film: MACH for a team (draft script)

A draft for the owner to read and change. Nothing here is recorded, captured or rendered. It follows the form of the
third film (`src/shape/narration.ts`): one narration line per scene, read by the same voice, each scene cut on its line.

- **Working title:** MACH for a team
- **Look:** light, like the second and third films
- **Length:** ten scenes, about two minutes at the third film's pace
- **What it adds to the first three:** they show one product manager and one engineer. This one shows several people
  sharing one plan, one line and one codebase, and what MACH does so they never have to work around it.
- **The story's people:** a product manager who plans, a second product manager who refines, an engineer who runs the
  Factory, and a colleague who reviews. Names on screen are the sample world's, never a real team's.

## Narration

| Scene | Narration |
|-------|-----------|
| `title` | One person can run a software factory. A team has to share one. This is MACH, for a team. |
| `plan` | It starts with a plan nobody else can see yet. Epics, each named for an outcome you could show. Slices, most of them only a title and a number held for later. |
| `share` | So share it. Before anything is ready, the whole plan goes to the team: every epic, every placeholder. Nothing shared is approved, and the builders leave it alone. |
| `refine` | Now the work divides. A colleague opens a placeholder and refines it. You see who has what. And if two of you change the same slice, MACH keeps both, and you choose. |
| `coming` | The engineers see it too. What is being built, what is ready, and what is coming next, epic by epic. No status meeting. No snapshot document that drifts. |
| `size` | When a slice is marked ready, the Factory plans it. And if the plan is too big for one person to review, MACH says so now, while splitting it is still cheap. |
| `request` | Every ticket lands as its own pull request, and it opens with how to review it. The product code first, in reading order. The tests, the contract and the records set apart. |
| `review` | Then a colleague reviews it, the way your team already does. And if they ask for changes, MACH does not merge. Their comments go back to the builder, on the same ticket. |
| `panel` | Your own review rules can sit on MACH's panel as well. A skill your team wrote, reading every change beside the three seats MACH brings. |
| `close` | One plan. One line. One ticket from the idea to the merge, however many of you there are. MACH. All in Claude Code. |

## What is on screen, and where it comes from

| Scene | On screen | Source |
|-------|-----------|--------|
| `title` | The mark, the title, four small figures in place of the usual two. | A new scene in the films' own drawing. |
| `plan` | Product Studio's home: three or four epics, each with "Who sees a difference" and "What would you show", and slices as drafts. The line "… are only on this computer." | Product Studio footage, the fixture world. |
| `share` | "Share with your team", the preview with its count, then the slices turning to shared drafts. | Product Studio footage. |
| `refine` | A second workspace after a refresh: the same epics arrive. A slice assigned to someone, "Mine" switched on. | Product Studio footage, two workspaces in the stand-in GitHub. |
| `coming` | `/mach progress` in a terminal: an epic with shipped, building, ready and proposed slices, "refined by" beside two of them. | A terminal scene drawn like the earlier films' terminals, from the command's real output. |
| `size` | The Factory Floor: a ticket waiting at the plan, with "past this project's size for one review", the suggested parts, and the two choices. | Factory Floor footage. The built-in sample factory does not show this yet; it needs a scripted state. |
| `request` | A pull request's description: "How to review this", the size sentence, "Read in this order". | Drawn from a real rendered description. No GitHub page is captured. |
| `review` | A review that asks for changes; then the Floor's "Needs you" with "Send back with the review"; then the ticket moving back to the builder and landing again. | Drawn review card, then Factory Floor footage. |
| `panel` | The review panel with a fourth seat carrying a team's own name, marked advisory. | Factory Floor footage, a scripted state. |
| `close` | The mark, and the line. | The films' own closing scene. |

## Notes for whoever makes it

- **Say only what is true of the release it ships with.** Sharing, assignment and proposals in `/mach progress` are
  0.53.0. One pull request per ticket for a team, "How to review this", the size check and a project's own review seat
  are 0.52.0. A review coming back to the same ticket is 0.51.0.
- **`request` assumes `merge.method` `pr`.** The film should not suggest a pull request appears with `local`.
- **`review` shows a person's review.** MACH reads people's reviews, not bots', so the reviewer on screen is a person.
- **`panel` says "can".** A project's own seat is a setting, and advisory unless the project says it counts.
- **Two scenes need states the sample factory does not have:** a ticket waiting on its plan's size, and a panel with a
  fourth seat. They need a scripted world, as the Product Studio footage has, before the Floor can be captured.
- **Narration is generated, so each changed line is a new take.** Settle the words before the voice is made.
- **Wait for use.** The team this is drawn from is still shaping these features. A fortnight of real use before
  recording will save a re-record.
