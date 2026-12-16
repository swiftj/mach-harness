# MACH Product Studio: Sharing a plan with the team

## Sharing a plan

A draft is on the PM's own computer until they share it or mark it ready. Sharing puts work that is not ready on GitHub for the team to see and refine: the project, its epics and their slices, placeholders included. Nothing shared is approved, and the builders leave it alone until the PM marks a slice ready. Sharing, taking a shared draft back, assigning and making placeholders are the PM's acts: run them only when the PM has said, in this conversation, to do that specific thing.

**Say what is only here.** `STUDIO status` carries `not_shared` (the epics and slices that are only on this computer, and one sentence). When it has anything, say that sentence once where the PM starts, and offer to share. Never share by yourself, and never before the PM has seen what would be shared.

**Sharing.** `STUDIO share` shares the whole plan, `STUDIO share --epic <EPIC-ID>` one epic and its slices, `STUDIO share <SLICE-ID>` one slice (with its epic and the project if they are not on GitHub yet).

1. Run it with `--dry-run` first and read the PM its `note`: how many epics and slices would reach GitHub. Anything under `skipped` is said with its reason.
2. On the PM's word, run it again without `--dry-run`. When it answers `needs_confirm` (more than 20 new issues), say the count and run it with `--confirm` only when the PM says to go ahead.
3. Read the PM the `note` as written. If sharing stopped part way, say what was shared and what is still only here, and that sharing again finishes it; nothing is made twice.
4. A slice whose number someone else already holds on GitHub is given the next free number (`renumbered`): say which, in one line.

A placeholder with no spec yet is shared with its title alone. A draft is shared with the words written so far, marked as a draft product has not approved. Sharing again after changes updates the same place on GitHub; a slice that has not changed is left as it is. `status` shows `shared.unshared_changes` for a slice changed since it was shared.

**Marking a shared slice ready** is the same act as ever (**Marking a slice ready**): it becomes the ready slice in the same place on GitHub, with its number and history.

**Taking a shared draft back.** `STUDIO unshare <SLICE-ID>`, on the PM's word, takes it off GitHub; it stays on this computer. Setting an epic aside takes back its shared drafts too. Say the `note`.

## What teammates shared

`STUDIO refresh` brings in what others shared, as it brings in slices marked ready: epics and drafts that are not here arrive as drafts the PM can open and refine. One changed both here and on GitHub is `newer_elsewhere`, and the PM chooses, as for any slice (**Keeping in step**). One the other person took back is `withdrawn`: the PM's copy stays here, only on this computer; say so, and whether they had changed it.

Opening or changing a draft that someone else is assigned to is never refused. Say the warning `STUDIO` gives (`warned`), who has it, then carry on.

## Who is refining what

- `STUDIO slice assign <SLICE-ID> --to <GitHub login>` or `--to me`, on the PM's word. A slice that is only here is shared first; say so. If GitHub would not assign that person, say the `problem` as written: the assignment is kept here as the PM intended.
- `STUDIO slice unassign <SLICE-ID>`.
- `STUDIO status --mine` lists what is assigned to the PM. Each slice shows `assigned_to`, and each epic how many of its slices each person has.

Never guess a login. Use the one the PM gives, or `me`.

## Numbers held for later

A spec's Out of scope section holds numbers for features put off. `STUDIO slice placeholder --from-reserved` lists the held numbers that have no slice yet, each with the feature and the spec that holds it. On the PM's word, `--confirm` makes a placeholder slice for each, in the epic of the spec that held it; the PM can move them after (**Splitting an epic**). Sharing the placeholders holds their numbers on GitHub, where the first to hold a number keeps it. When a spec holds a number another spec or a slice on GitHub already has, the check says so and names the next free number: use that one.

## A slice written before Product Studio

A slice that exists only as a spec in the repository can be brought into the workspace: `STUDIO slice adopt <SLICE-ID> --epic <EPIC-ID>`, on the PM's word. Moving it to another epic or naming it in a split does this by itself and says so. One that has shipped is read only here and is never built again; one that has not is a draft.
