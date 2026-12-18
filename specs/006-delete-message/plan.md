# Extend permanent deletion to the message sheet

**Branch** `006-delete-message` · **Revised** 2026-12-18 · [Specification](spec.md) · [Decisions](research.md)

Use the deletion path from #54. The only new authority is the ability to delete one message in any processing state. Keep retry and bulk deletion restricted to Processing problems.

## Technical context

The Go server owns a SQLite catalog and content-addressed originals. The Svelte frontend follows durable operations. The existing Rust search process removes documents. Keep the [data model](data-model.md), [search behavior](contracts/search-process.md) and module boundaries. Move the shared progress route, add the [single-message deletion route](contracts/http-api.md) and extend stale export responses. No schema migration, search protocol change, dependency, configuration or new background task.

## Delivery order

1. **Move progress tracking to `GET /api/operations/{id}`.** Update the [route table](../../internal/web/web.go), [API client](../../frontend/src/lib/api.ts) and their tests together. Separate progress lookup from the Processing problems POST paths. Verify that retry and deletion still resume with saved keys and that another account cannot read progress.
2. **Delete a processed message from its sheet.** In [archive](../../internal/archive/operations.go), separate the two eligibility rules while sharing the transaction, replay check and cleanup. Keep the current problem selection check for both existing actions. In [web](../../internal/web/operations.go), bind the new route to one ID and use [WithoutExport](../../internal/export/export.go). Connect [MessageSheet](../../frontend/src/lib/components/MessageSheet.svelte) to the existing [operation tracker](../../frontend/src/lib/problems.svelte.ts) and [API client](../../frontend/src/lib/api.ts). Include confirmation, session handling, progress, selection refresh and focus. Verify a successful deletion, refusal, replay, and the repaired-selection regression before expanding coverage.
3. **Cover unavailable originals and overlapping work.** Verify direct links, unprocessed and unreadable mail, missing or damaged files, and dismissal. Use history when preview fails. Handle late reads and processing without reporting false damage. Return missing export IDs and let the administrator review the remaining selection. Verify export ordering, reimport, search interruption, reload and restart against the shared workers. Fix gaps at the owning boundary.
4. **Make the capability discoverable.** Update ImportBox and RemovalWarning, preserving the source-removal warning. Verify accessibility and the existing Status counts under failure. Update [Operations](../../docs/OPERATIONS.md), [Product](../../docs/PRODUCT.md), [Architecture](../../docs/ARCHITECTURE.md) rule 9 and any affected README claims in the same change. Check the [review scenarios](quickstart.md) and run the required checks.

Keep the new entry point unrouted until its safeguards and verification are complete. Land the complete feature together. Leave earlier feature specifications as historical records.

## Credible failures

| Risk | Likelihood / harm | Smallest useful check |
| --- | --- | --- |
| A repaired message is deleted from a stale bulk selection | High / irreversible | Archive integration test for both problem actions and the sheet on the same repaired message |
| A forged, ambiguous or replayed request deletes the wrong mail | Medium / irreversible | Direct route tests with real sessions, two accounts, malformed targets, mismatched keys and concurrent submissions. Inspect audit projection and marker privacy. |
| Export or recapture races deletion | Medium / data loss | Order both sides deterministically with real export snapshots and blob storage. Include a separate host import and verify exact bytes. |
| A crash loses work or reports success early | Medium / data loss | Reuse the [seven crash points](../../cmd/mailarkiv/index_crash_test.go). Exercise the sheet path across restart and inspect pending and completed records. |
| Processing, a read or a rebuild resurrects data or reports false damage | Medium / privacy or integrity failure | Real catalog, files and search process. Check old and new IDs, search totals, source counts, status and recovery. |
| A lost answer or failed preview misleads the administrator | High / accidental retry or blocked deletion | Client tests for ambiguous replies and polling. Browser journeys for confirmation, reload, focus and a stale export. |

## Required checks

| Command | Layer and evidence |
| --- | --- |
| `mise run lint` | Static formatting and analysis |
| `mise run typecheck` | Static frontend contracts |
| `mise run audit` | Dependency security, requires network |
| `mise run search:test` | Search unit and integration, including fault build |
| `mise run server:test` | Go unit, race, integration, process, crash and fuzz checks |
| `mise run frontend:test` | Client parsing, progress, selection and failure states |
| `mise run test:e2e` | Browser journeys against built programs |
| `mise run test` | All four test tasks |
| `mise run check` | Required implementation gate combining static checks, tests and audit |

Use Linux CI for Linux-only checks. For this documentation revision, review local links, scope and acceptance behavior against the constitution and current code.

## Constitution check

- **I and II** Reuse the archive's single writer, export guard, search worker and frontend tracker. Keep eligibility in the archive and presentation in the client.
- **III and IV** Validate one target at the boundary, preserve account-scoped replay and explicit uncertainty, and verify that deletion records and reports expose no mail content.
- **V and VI** Test irreversible failures at the lowest reliable layer. Reuse shared crash coverage. Deliver verified paths together with their contracts and operator guidance. The existing Status view and operation progress expose failures.

## Complexity Tracking

No exceptions. The existing architecture covers the durable decisions. No additional ADR is needed.
