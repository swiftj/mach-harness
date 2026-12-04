<!-- mach:slice id=SLICE-002 revision=1 epic=#2 depends=none
     spec-sha256=e891d94b9bad92900fd638366d0a4edd30d13f636955e01a702502bc15023660 why-sha256=a25fe6361dc9786c539c1b74cf5cfd354a803f85083169edb6bc76dc652e7356 kind=small change=adjustment -->
## Why
# Intent: Clearer expired invitation message

- **Slice:** SLICE-002 at specs/slices/SLICE-002-expired-invitation-message.md
- **Status:** Ready for approval

## Why

- **Problem:** An invitee with an expired link does not know who to ask.
- **Who it is for:** An invitee.
- **Success looks like:** The invitee asks the right person for a new invitation.

## Goal ancestry

- **Goal:** Teams can work together
- **Epic:** EPIC-001: Team membership
- **Slice:** SLICE-002: An expired link says who to ask.

## Constraints

- None.

## Risk

- **Tier:** Low
- **Reason:** It changes one message.

## Deferred work

- None.

## Specification
# SLICE-002: Clearer expired invitation message

## Summary

- **Actor:** Invitee
- **Trigger:** The invitee opens an invitation link that has expired
- **Outcome:** The invitee is told who to ask for a new invitation

## Scope

### In scope

- The message shown when an expired invitation link is opened

### Out of scope

- None.

## Preconditions

- The invitation link was sent more than 7 days ago

## Invariants

- **INV-01:** An expired invitation link MUST NOT add the invitee to the workspace.

## Functional requirements

- **FR-01:** [Unwanted behavior] If the invitee opens an expired invitation link, then the system SHALL display "This invitation has expired. Ask the person who invited you for a new one."

## Acceptance criteria

### Decision matrix

| Rule | Link expired (Yes / No) | Expected outcome | Side effects | Covers |
|---|---|---|---|---|
| R1 | Yes | Shows "This invitation has expired. Ask the person who invited you for a new one." | None | FR-01, INV-01 |
| R2 | No | Not possible: this slice covers only expired links | None | INV-01 |

### Scenarios

#### AC-01: An expired link says who to ask

- **Covers:** FR-01, INV-01
- **Given** an invitation was sent to "sam@example.com" 8 days ago
- **When** the invitee opens the invitation link
- **Then** the system displays "This invitation has expired. Ask the person who invited you for a new one."
- **And** "sam@example.com" is not a member of the workspace

## Effects on shipped behaviour

None.

## Dependencies and permissions

- **External dependencies:** None.
- **Required permissions:** None.

## Assumptions

- None.

## Accepted defaults

- None.

## Open questions

- None.
