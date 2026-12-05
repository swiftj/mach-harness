# SLICE-001: Invite by email

> Epic: Team membership (EPIC-001). Slice issue: none.

## Summary

- **Actor:** Member
- **Trigger:** The member opens the page
- **Outcome:** The page is shown

## Scope

### In scope

- The page

### Out of scope

- Nothing else

## Preconditions

- The member is known

## Invariants

- **INV-01:** An invitation MUST name one email address.

## Functional requirements

- **FR-01:** [Ubiquitous] The system SHALL send the invitation by email.
- **FR-02:** [Ubiquitous] The system SHALL expire an invitation after 14 days.

## Acceptance criteria

### Decision matrix

| Rule | Signed in | Expected outcome | Side effects | Covers |
|---|---|---|---|---|
| R1 | Yes | Sent | None | FR-01 |
| R2 | No | Refused | None | FR-01 |

### Scenarios

#### AC-01: It works

- **Covers:** FR-01
- **Given** a member
- **When** the member opens the page
- **Then** the page is shown

## Effects on shipped behaviour

None.

## Open questions

- None.
