# SLICE-021: Expire sooner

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

- **FR-01:** [Ubiquitous] The system SHALL expire an invitation after 3 days.

## Acceptance criteria

### Scenarios

#### AC-01: It works

- **Covers:** FR-01
- **Given** a member
- **When** the member opens the page
- **Then** the page is shown

## Effects on shipped behaviour

| Shipped rule | Effect | In this slice | Note |
|---|---|---|---|
| SLICE-001/FR-02 | replaced | FR-01 | |

## Open questions

- None.
