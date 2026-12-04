# Product memories MACH 0.38.1 wrote

Each folder is one project's product memory as the real 0.38.1 engine (`skills/studio/scripts/studio.py`) left it,
taken from the web fixtures' generators (`web/fixtures/generate.py` and the `*_memory.py` beside it, and
`web/apps/product-studio/scripts/scenario.py established`). The generators drive the engine with `--app` in
throwaway repositories (a bare remote reached through `github.com/acme/team-space`, two product managers' clones `a`
(Ada, `ada-pm`) and `b` (Ben, `ben-pm`)) with a stand-in for gh that keeps GitHub in a JSON file. They were run once,
from a copy in a scratch folder changed only to copy the memory at the moments named below; nothing was written by
hand.

Each folder holds:

- `.factory/studio/` exactly as the engine left it (its empty `*.lock` files left out).
- `specs/` when the project's own folder had shipped specs (the engineers' merges the scenario made); committed there.
- `github.json`: the stand-in GitHub's state at that moment: `repo`, `me`, `signed_in` (when set), `issues`, `labels`,
  `accounts`, `next_number`. The stand-in's own bookkeeping (`calls`, `fail`, `lose`, `clock`) is left out.
  `request` comes from the requests tests' stand-in (`me` is an account, events are GitHub's own objects); the others
  from `tests/test_mach_product_issues.py`'s.

Read them in a test with `studiotest.Memory(p, name)` and `studiotest.GitHub(t, name)`.

## Paths and times

Temporary paths are replaced: the clone the memory is from by `/project`, the scenario's temporary folder by
`/project-root` (only the import records' `archive.path` held one). Times are the moments the generators ran
(2026-12-04) and the stand-in's own clock (2026-11-17). `shipped.json` names commits of the repository the memory
was made in, not of a test's project.

## The memories

| Name | Scenario (generator: function) and moment | What it holds |
|---|---|---|
| `full` | `generate.py: on_github`, Ada, at the end | A whole project: two epics, eight slices (draft, interviewing, approved; one with open questions), slices on GitHub that the builders took, asked about and shipped, one edited on GitHub, one reopened and marked ready again, a newer version taken from Ben (`replaced/SLICE-004-issue-6-...`, `replaced/SLICE-004-yours-...`), a number another issue holds and renumbered, a move put in place, a mark-ready stopped part way, GitHub offline at the last refresh. Hand-off ledger with order, seen slices, clashes. |
| `folder` | `generate.py: without_gh`, at `status.folder` | No gh signed in: a slice marked ready into the ready folder (`product/ready/SLICE-001/` with `slice.json`, `spec.md`, `why.md`). |
| `team-a`, `team-b` | `team_memory.py: slice_twice`, Ada's and Ben's clones of one repository, at the end | Two product managers marked SLICE-001 ready at the same moment: two open issues held it; Ada's refresh kept hers, Ben's closed his (withdrawn, `closed-slice-SLICE-001.md`). Same `github.json` in both. |
| `team-epic` | `team_memory.py: epic_same_moment`, Ben, at the end | Ben's EPIC-001 made a moment after Ada's: his epic issue closed, the epic renumbered EPIC-002 and his slice marked ready under it. |
| `not-checked` | `team_memory.py: project_not_checked`, Ben, at the end | A project defined while GitHub could not be read (`session.started_without_github`). |
| `ideas` | `product_memory.py: shape_board`, at the end | Shape's board: ideas at every stage (new, exploring, brief, decided with go / not now / no, shaped), briefs, a case, lookups, a map with applied slices, an idea from a request, the idea ledger. |
| `lookback` | `product_memory.py: shape_look_back`, at the end | An idea published on GitHub and shaped into slices, a slice shipped, look-backs on outcomes and an assumption posted. Its `issues.json` `seen.slices.SLICE-005` was written by the 0.38.1 test's own `ship()` (tests/test_mach_shape_route.py), not by the engine. |
| `ideas-folder` | `product_memory.py: shape_publish_to_the_folder`, at the end | An idea published without GitHub: `product/ready/IDEAS/IDEA-001/`. |
| `request` | `product_memory.py: idea_request`, at the end | Requests read from GitHub, one picked into a slice (`origin`), the request texts under `requests/`. |
| `shipped` | `product_memory.py: shipped_behaviour`, at the end | Shipped specs in the project's own folder (`specs/`, committed), slices whose effects on shipped behaviour keep, replace and retire shipped rules, `shipped.json`. |
| `mocks` | `product_memory.py: jira_and_mocks`, at the end | Design mocks on a slice, a slice marked ready with its mocks (ready folder mocks), Jira keys on slices and epics, the Jira exports under `jira/`. |
| `principles` | `product_memory.py: principles_and_policies`, Ada, at the end | Principles published on GitHub, changed and retired, a newer published version from Ben kept (`replaced/principles-version-3-...`). |
| `principles-folder` | `product_memory.py: principles_in_the_folder`, at the end | Principles published without GitHub: `product/ready/PRINCIPLES/principles.json`. |
| `needs` | `needs_memory.py: needs_newer_elsewhere`, Ada, at the end | Technical needs published on GitHub and to `product/ready/NEEDS/`, a newer version from Ben kept (`replaced/needs-version-3-...`). |
| `prd` | `product_memory.py: prd_onramp`, at the end | A PRD imported, mapped, settled and applied: slices made from it (`source`), drafted answers. |
| `design` | `needs_memory.py: design_states`, at the end | A design imported, mapped, its conflict settled, published to `product/ready/DESIGN/DES-01/`. |
| `small` | `small_memory.py: small_changes`, at the end | Small changes: a fix and an adjustment, one widened, one marked ready. |
| `start` | `start_memory.py: from_nothing`, at the end | A project started from nothing: a PRD and an idea, the first epic and slices. |
| `moved-export` | `move_memory.py: leaving`, at `project.export` | A project exported: the archive under `export/` (its `facts.json`, `mach-project.json` and `workspace/`). |
| `moved-plan` | `move_memory.py: arriving`, at `project.import.plan` | An empty repository that looked at the archive: only the import plan (`imports/<id>.plan.json`). |
| `moved-in` | `move_memory.py: arriving`, at the end | The archive brought in and marked ready: a finished import record. |
| `moved-joined` | `move_memory.py: joining`, at the end | The archive joined a project already there, renumbered (`project-workbench`). |
| `moved-unfinished` | `move_memory.py: stopped`, at `status.import-unfinished` | An import stopped part way (the process killed after four files): the open import record, its `.placed` log and the staged files under `imports/<id>/files/`. |
| `moved-set-aside` | `move_memory.py: stopped`, at the end | That import set aside (`imports/<id>.set-aside-<time>.json`). |

## The generators' one change

The generators predate spec files named by title: `on_github` wrote Ada's own text into `SLICE-004-invite-teammate.md`
beside `SLICE-004-rename-a-teammate.md`, which 0.38.1 refuses. The copy wrote a slice's text into the spec file it
already had instead.
