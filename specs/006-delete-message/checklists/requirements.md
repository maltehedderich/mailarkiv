# Specification Quality Checklist: Permanently Delete a Message

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-12-12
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
- [ ] Feature meets measurable outcomes defined in Success Criteria
- [x] User scenarios cover primary flows
- [x] No implementation details leak into specification

## Notes

- Items marked incomplete require spec updates before `/speckit-clarify` or `/speckit-plan`
- "Feature meets measurable outcomes" stays open until the code exists. SC-002, SC-005, SC-006, and SC-008 need the crash, overlap, and race tests the plan will define, and SC-009 needs a timed run.
- The spec names the catalog, the search index, the stored original, the audit entry, the import command, HTTP 502 and 504, and the design guide. These are the product's own terms from Slices 1 to 5 and the interface the issue fixes, not implementation choices. It names no database, search engine, or file layout beyond the content hash that Slice 1 already makes visible.
- The issue left five choices open. The Assumptions section records each, and the first two need the user's word before planning:
  - A deletion is refused while an export holds the message, instead of leaving the message out of the export. The alternative would keep a deleted message's history in a manifest or change manifest format 1.
  - A message's words stay in the search index files until a rebuild. The architecture notes left this decision to this slice. A merge forced by each deletion would cost minutes and gigabytes at the target size.
  - Delete sits on the message sheet only, behind a confirmation, with no password prompt.
  - The audit entry names the administrator by internal account ID, because the issue says it holds no address.
  - Failure events about a deleted message leave the status screen, and the log keeps its lines.
- Slice 4's spec left to this slice what happens to a selection or a running export when a message is deleted. FR-027 and FR-028 decide it, and the "Changes to earlier slices" table lists every earlier requirement this feature changes.
- Existing notices that say mail can't be removed (the import screen, the add-source screen, the add-folder action, and the operator guide) become false with this slice. FR-031, FR-033, and FR-034 name them, so they change in the same release.
