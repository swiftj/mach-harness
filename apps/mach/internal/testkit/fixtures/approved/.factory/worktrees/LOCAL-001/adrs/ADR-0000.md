---
status: accepted
date: 2026-11-18
applies-to:
  - topic:language
  - topic:framework
  - topic:storage
  - topic:testing
  - topic:deployment
  - topic:coding-standards
---

# Test project: Python standard library, unittest, no storage, not deployed

## Context and Problem Statement

A throwaway project made by a test needs its basic technical decisions written down before it is planned.

## Decision Outcome

Python 3 with the standard library only and no framework; tests use unittest under tests/; the project keeps no data and is never deployed; the code follows PEP 8.
