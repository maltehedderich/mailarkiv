# Specification Quality Checklist: Know the Archive Can Be Recovered

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-12-20
**Feature**: [spec.md](../spec.md)

## Content Quality

- [x] No implementation details (languages, frameworks, APIs)
- [x] Focused on user value and business needs
- [x] Written for non-technical stakeholders
- [x] All mandatory sections completed

## Requirement Completeness

- [x] No [NEEDS CLARIFICATION] markers remain
- [x] Requirements are testable and unambiguous
- [x] Success criteria are measurable
- [x] Success criteria are technology-agnostic (no implementation details)
- [x] All acceptance scenarios are defined
- [x] Edge cases are identified
- [x] Scope is clearly bounded
- [x] Dependencies and assumptions identified

## Feature Readiness

- [x] All functional requirements have clear acceptance criteria
- [x] User scenarios cover primary flows
- [x] Feature meets measurable outcomes defined in Success Criteria
- [x] No implementation details leak into specification

## Notes

- The spec names systemd, Docker Compose, SIGKILL, `tar`, and the `mailarkiv backup` and `mailarkiv restore` commands because they are the operator's interface and the issue requires them. It doesn't name the catalog's storage engine, how the snapshot is taken, exact tar entry names or manifest fields, how the check or the unfinished-restore marker work, or specific systemd directives; those belong to the plan.
- The readers are operators and maintainers of a self-hosted server, so host terms such as data directory, tar, standard output, exit code, and SIGTERM count as plain language here.
- Each of the issue's seven acceptance criteria maps to a scenario: test restore (US1 #2), index rebuild (US1 #3), corruption shown as actionable (US2 #1, #2, #4), unreferenced blobs listed (US2 #3), deletion during backup (US2 #5), restart and collection resumes (US4 #1, #2), documentation statements (FR-026, SC-007).
- Defaults chosen instead of clarification questions, recorded under Scope and Assumptions: "failed" means Couldn't be read (moved out of Processing so it isn't repeated); `Indexed` comes from catalog progress and is unknown during Unavailable or Needs rebuild; a backup is a self-contained uncompressed tar (written to a file or `--stdout`) restored with `mailarkiv restore` (from a file or `--stdin`), deferring catalog-only/incremental tooling support to a later iteration; check findings join the existing Problems list, stay in memory until the next check finishes, individual resolution, or restart, and cap display at 100 and per-finding log lines at 1,000; SC-006 targets 4 hours each for backup, restore, and integrity check at 5,000,000 messages while reusing the measured full-rebuild time.
- The directory is numbered 007 to continue the earlier specs 001 to 006, which were removed from `specs/` after delivery, so the number isn't reused.
