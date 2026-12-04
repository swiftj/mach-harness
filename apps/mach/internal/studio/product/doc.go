// Package product is Product Studio's model: the product memory a product manager's project holds, and the one
// writer of each of its records. Every other part of Product Studio (briefs and the PRD on-ramp, shaping, the
// handoff to GitHub, moving a project between repositories) builds on it.
//
// The product memory is a private draft workspace, .factory/studio/ in the project, never committed:
//
//	.factory/studio/session.json                  where the interview stands (Session)
//	.factory/studio/draft/product/project.json    the project: name, vision, outcomes (Project)
//	.factory/studio/draft/product/epics/EPIC-NNN.json
//	.factory/studio/draft/product/slices/SLICE-NNN.json   a slice's work order (Slice)
//	.factory/studio/draft/product/intents/SLICE-NNN.md    a slice's why
//	.factory/studio/draft/specs/slices/SLICE-NNN-name.md  a slice's spec
//	.factory/studio/draft/product/principles.json  the product principles (Principles)
//	.factory/studio/draft/product/needs.json       the technical needs (Needs)
//	.factory/studio/draft/product/mocks/SLICE-NNN/<sha256>.<png|jpg>
//	.factory/studio/draft/product/briefs/IDEA-NNN.md, IDEA-NNN.case.md
//	.factory/studio/draft/product/prds/PRD-NN/, designs/DES-NN/
//	.factory/studio/draft/product/ready/          what is handed to the builders without GitHub
//
// Open finds it; Memory's methods read each record and change it under the memory's lock (Memory.Update...), then
// check the whole memory and put everything back if a change would leave it inconsistent (0.38.1:
// studio.py commit_or_restore). Records are written in 0.38.1's byte form (keys sorted, two-space indent), so a file
// written here and one written by 0.38.1 for the same act are the same file.
//
// Also here, because every part needs them: the IDs (ProjectIDFrom, the allocators and the ID rewriter a project
// moved between repositories goes through), the structural validator (Validate), one writer at a time for a cache
// file (Hold), and Product Studio's calls to GitHub through gh with the reason a call failed (GitHub, Classify).
//
// 0.38.1: skills/studio/scripts/product.py, project_ids.py, one_writer.py, collab.py and studio.py's Studio class.
package product
