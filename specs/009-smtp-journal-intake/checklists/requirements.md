# Specification Quality Checklist: Receive journal mail over SMTP

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-12-23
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

- SMTP, STARTTLS, `250`, and certificates are what the operator sets up on the sending server, not implementation choices. The reader is an IT administrator or maintainer. `go-smtp` appears in the table of changes and in FR-026, because ADR 0003 and ADR 0020 chose it.
- "Feature meets measurable outcomes" means the requirements cover every success criterion. Nothing is built yet.
- FR-010 leaves the limits on connections and time to the plan.
- Issue #2's acceptance criteria map to:
  - `250` only after durable capture: FR-012, SC-002
  - Disk failures give a transient error: FR-013, SC-003
  - Restart and retry: FR-015, SC-002
  - The restart policy: FR-024, SC-006
  - A report lists as its original message: FR-017, SC-005, for a source marked as sending journal reports
  - No listen address, no port: FR-001, story 1 scenario 4
  - Unknown address and other networks: FR-008, FR-009, SC-004
  - Last delivery and quiet sources: FR-019, FR-020, SC-007. The time is on Sources, and Status lists quiet sources
  - Alternate journaling mailbox: FR-025. The guide says to import its reports, not to resend them
- Changes from the issue and ADR 0020 are in the spec's table "What changed since the issue". The one about trust also changes ADR 0019, `docs/ARCHITECTURE.md`, and `docs/PRODUCT.md` (FR-026).
