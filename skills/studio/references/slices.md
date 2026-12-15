# MACH Product Studio: Slices

Part of the Product Studio skill, read when its table of steps names this file. `STUDIO`, **Never blocked**, the Guardrails and every section named in bold that is not in this file are in the Product Studio skill itself and in the files its table names.

## Slices

A slice of intent is one complete, verifiable business outcome for one kind of user: thin enough to build and check in one go.

### Starting or continuing

- **A new slice.** Pick the epic it belongs to; if none fits, add one first. Run `STUDIO slice new --epic <EPIC-ID> --title "<outcome-focused title>"`. It allocates the slice ID and prints `specs_dir`, `spec_name_pattern`, `intent_path` and the `ids` it can defer features to. If the feature was deferred by an earlier slice, its ID is listed under `ids.reserved_without_spec`: pass that ID with `--id`.
- **A small change.** When what the PM wants changes something that has shipped (a rule that is not holding, a changed sentence, a different default or limit), start it as a small change: `STUDIO slice new --epic <EPIC-ID> --title "<title>" --small --change fix --rule <SLICE-NNN/FR-NN>` for a fix (the shipped rule that is not holding, looked up first), or `--small --change adjustment` for wording, presentation, a default or a limit; `request pick` takes the same flags. Then follow `small_change.method` from `slice resume`, the short interview in the intent skill's `small-change.md`, instead of the phases below. Whether it is small is the checks' decision, never yours or the PM's. When `slice check` or `slice ready` widens it, or an answer shows a rule does not hold (`STUDIO slice widen <SLICE-ID> --by-rule <rule>`), or the PM asks to leave the light path (only on their word: `STUDIO slice widen <SLICE-ID> --why "<their words>"`), tell the PM the one fixed sentence it gives and carry on with Phase 2 below on the same slice, every answer kept. A `slice ready` that widens the slice does not mark it ready in that act (`ready: false`, `widened: true`): the interview carries on in full first, and the PM marks it ready again once it is done. Never trim the change to keep it small. `status` and `slice resume` show the kind and, once widened, why. The kind travels with the slice when it is marked ready (the issue's marker and approval, or the ready folder's `slice.json`). When the builders find after their plan that it is not small, they ask on the slice's issue; `slice reopen` (on the PM's word) brings it back off the light path with their sentence as the reason. For a slice saved as a folder, the engineer passes the sentence on: then `slice widen <SLICE-ID> --by-rule <the rule it names>`. An idea whose route is a small change is made into one by `idea apply --change` (`references/shape.md`).
- **Continuing.** Run `STUDIO slice resume <SLICE-ID>`, or with no ID to pick up the slice the PM was last on. It prints the same paths, the `resume_note` saved last time, the spec's `open_questions`, and a `check` of the draft so far. When the project has principles it also prints `principles.active`: read them before the first question and follow the interview method's Product principles. It always prints `shipped_rules`: the rules that have shipped on the main branch, fenced as data (read from this computer's copy of the repository; nothing is fetched). Once scope is carved, look up the ones this slice touches and follow the interview method's Effects on shipped behaviour; every spec has that section, `None.` when it touches none.
- **A slice that keeps growing.** When `status` or `slice resume` shows `scope_notes` for a slice (it was reopened or widened twice or more, or its spec holds more requirements than the project takes in one plan), tell the PM the note once for that version of the slice (its `revision`), in one line. It suggests a narrower epic or moving part of the work, with `epic split` or `slice move --to-epic` (**Splitting an epic, or moving a slice to another epic** in `project.md`). It is never a reason to stop: carry on with what the PM asked, and act on it only on their word.
- A slice marked ready cannot be edited. If the PM wants to change one, say what reopening means (it is taken back from the builders until it is marked ready again), and on their yes run `STUDIO slice reopen <SLICE-ID>`. Then tell them its `note` as written: if the builders had already started, they will be told it changed when it is marked ready again; if it had already shipped, marking it ready again makes a new issue that links to the shipped one.

Then run `STUDIO where` once and read the `interview_method` file.

### Phase 1: Boundary & Persona Locking

- Identify the single actor, primary trigger, business outcome and purpose: the root of the design tree and your first questions.
- List the features you are deferring to future slices. Their IDs are assigned in Phase 4.
- Before Q1, look up the facts the root needs, in parallel sub-agents if you can: the project's vision and outcomes and the slice's epic (from `status`), existing and reserved slices (`ids`), related specs in the workspace's `specs_dir`, and product documents in the project.

### Phase 2: Socratic Probing (The Negative Space)

Work the design tree one question at a time, as the interview method describes, until the frontier is empty.

### Phase 3: Sanity Check

Do the sanity check in the interview method: close the remaining gaps one question at a time, give the 3-bullet confirmation, and continue to Phase 4 only on an explicit yes.

### Phase 4: Write-up & Validation

1. From `STUDIO where`, read the `slice_template` and the three `spec_rules` files (whole-file structure, EARS patterns, decision matrix).
2. Write the spec to `<specs_dir>/<SLICE-ID>-<slice-name>.md`, with a lowercase kebab-case name. Point each out-of-scope item at the ID already reserved for that feature, if `ids.reserved_without_spec` lists it; otherwise take IDs from `ids.next`, in order.
3. Read `assets/intent-template.md` and write the slice's why to the `intent_path`. Take the Why from the PM's answers, the Goal from the project's outcomes and the Epic from the slice's epic; write "Not stated." for a level nobody gave. Set the risk tier yourself from the template's definitions; it is not a question for the PM.
4. Run `STUDIO slice check <SLICE-ID>`. It judges the spec with the same validator engineering uses, checks the why, and records the result on the slice:
   - `errors` or `intent_problems`: fix each in the file and rerun. Never change the PM's intended behavior to satisfy a check; if a fix needs a business decision, ask the PM. If a rerun does not reduce the count, or after 5 runs, stop and show the PM what remains.
   - `warnings`: resolve each, or tell the PM why it remains.
   - `status: ready_for_approval`: nothing is open.
   - `status: interviewing` with `open_questions`: expected for a paused slice. Do not try to fix it.

### Phase 5: Handoff

Tell the PM, in plain English:

- the slice's outcome in one sentence, and whether it is ready for their approval or how many questions remain open;
- counts of invariants, functional requirements, decision rules and scenarios (`check` prints them);
- your assumptions and the common defaults they accepted, to review;
- the deferred features with their reserved IDs;
- each open question with its follow-up note.

If it is ready, ask whether to mark it ready for the builders now (**Marking a slice ready**).

### Pausing

If the PM needs to stop before the frontier is empty, follow Phases 4 and 5 with what is settled, listing each unvisited branch and each "I don't know" under `## Open questions` with a follow-up note. Then save where you stopped: `STUDIO slice pause <SLICE-ID> --note "<what is settled, and the next question to ask>"`. Tell the PM the draft is saved and that "continue <SLICE-ID>" picks it up.

When continuing, treat everything outside `## Open questions` as settled, recheck the facts under `## Assumptions` with fresh lookups, rebuild the frontier from the open questions, and number this session's questions from Q1.
