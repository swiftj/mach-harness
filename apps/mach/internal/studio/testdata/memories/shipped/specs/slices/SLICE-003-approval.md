# SLICE-003: Invite with approval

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


## Functional requirements

- **FR-01:** [Ubiquitous] The system SHALL expire an invitation after 7 days.
- **FR-02:** [Ubiquitous] The system SHALL ask an owner to approve an invitation.

## Acceptance criteria

### Scenarios

#### AC-01: It works

- **Covers:** FR-01
- **Given** a member
- **When** the member opens the page
- **Then** the page is shown

#### AC-02: It works

- **Covers:** FR-02
- **Given** a member
- **When** the member opens the page
- **Then** the page is shown

## Effects on shipped behaviour

| Shipped rule | Effect | In this slice | Note |
|---|---|---|---|
| SLICE-001/FR-01 | kept | AC-02 | An approved invitation is still sent by email. |
| SLICE-001/FR-02 | replaced | FR-01 | |
| SLICE-001/R2 | retired | | Signed-out people are sent to sign in first. |

## Open questions

- None.
