# Tasks — Extend permanent deletion to the message sheet

**Inputs** · [Plan](plan.md) · [Specification](spec.md) · [Decisions](research.md) · [Deletion records](data-model.md) · [HTTP](contracts/http-api.md) · [Search](contracts/search-process.md) · [Review scenarios](quickstart.md)

Paths start at the repository root. Story numbers follow the specification, which assigns no priority labels. Follow the plan's delivery order. Tasks marked `[P]` can run together in the groups below. Use synthetic mail, real owned collaborators and deterministic barriers. Write each new regression check before the corresponding change. Reuse passing coverage for existing guarantees.

## Phase 1 — Setup

- [X] T001 Trace the three start requests in `specs/006-delete-message/contracts/http-api.md` against `internal/web/web.go`, `internal/archive/operations.go` and `frontend/src/lib/problems.svelte.ts`. Identify the shared transaction, export guard and saved key to reuse. Keep migration `internal/sqlitedb/migrations/0006_problem_operations.sql`, the search protocol, dependencies, configuration and workers unchanged.

## Phase 2 — Shared progress lookup

Complete this move before starting the sheet path. Ship both ends of the route change together.

- [X] T002 [P] In `internal/web/problems_test.go`, exercise retry and deletion through their existing POSTs. Read each saved key at `GET /api/operations/{id}` after catalog changes. Require a marked 200 snapshot for the owner, 401 without a session and 404 `unknown_operation` for absent keys and a second account.
- [X] T003 [P] In `frontend/src/lib/api.test.ts` and `frontend/src/lib/problems.test.ts`, verify both problem POST paths and bodies stay intact and saved retry and delete keys resume through the shared GET without another POST.
- [X] T004 Replace `GET /api/processing-problems/operations/{id}` in `internal/web/web.go` and `frontend/src/lib/api.ts` with the signed-in route from T002. Separate lookup from start URL construction. Preserve account filtering in `internal/web/operations.go` and the storage key in `frontend/src/lib/problems.svelte.ts`. Run `mise run server:test` and `mise run frontend:test`.

**Checkpoint** · Existing problem actions resume after reload and remain private to their initiating account.

## Phase 3 — US1 · Delete one message

**Goal** · Confirm one identifiable message in any state and reconcile the list and selection safely (FR-001–004).

**Independent test** · Select two messages, open a processed search hit, cancel, then confirm. Only the target disappears and focus returns to the list. Repeat from a direct link with a failed preview. A stale tab downloads nothing until the administrator reviews the survivors and explicitly starts another export.

### Processed message from the sheet

- [X] T005 [P] [US1] In `internal/archive/operations_test.go`, repair one member of a problem selection. Verify both problem actions reject the entire selection, including a singleton repaired target. Delete that target through the sheet operation, replay it after removal and reject conflicting account, action or target keys. Check unchanged mail and audit rows on each refusal.
- [X] T006 [P] [US1] In `internal/web/delete_test.go`, exercise the [HTTP contract](contracts/http-api.md) with real sessions and a test route via `newHandler`. Cover reads, no session, cross-origin requests, invalid paths, queries, extra fields, multiple targets, missing or malformed keys, stale IDs, unfinished retry, busy key, rollback and lost post-commit snapshot. Verify exact codes, marker, no writes on refusal, prompt 202 with cleanup held, replay and owner-only GET after removal.
- [X] T007 [P] [US1] In `frontend/src/lib/api.test.ts`, check the single-target URL and key-only body, matching operation ID, action, total and removed target. Distinguish accepted pending and complete snapshots, marked refusals, session expiry and uncertain answers. Keep a one-item problem selection on its original route.
- [X] T008 [P] [US1] In `frontend/tests/e2e/delete-message.spec.ts`, cover a processed search hit, confirmation identity and warnings, initial Cancel focus, Cancel and Escape with unchanged selection, duplicate submission prevention, acceptance, list focus, refreshed results and the surviving selected row. Assert no general list or selection Delete action.
- [X] T009 [US1] In `internal/archive/operations.go`, expose a single-ID deletion operation sharing the writer transaction. Resolve matching key, account, action and target before checking existence. Apply “One existing message in any processing state” only to the sheet. For both problem actions enforce “Every selected ID must still be a message with processing problems”. Preserve “An outstanding operation on the target blocks a new one.” Keep the whole selection atomic.
- [X] T010 [US1] In `internal/web/operations.go`, implement signed-in `POST /api/messages/{id}/delete` for one positive decimal path ID, no query and only required `request_id` matching `^[a-zA-Z0-9_-]{20,64}$`. Pass the session account through `WithoutExport` in `internal/export/export.go`. Return the marked 202 snapshot immediately after commit. Map errors per contract, including stale IDs and busy conflicts. Reserve 500 `catalog_write_failed` for proven rollback. Keep the route out of production registration during verification.
- [X] T011 [US1] In `frontend/src/lib/api.ts`, distinguish sheet starts from problem actions by entry point. Send the bounded request from T007 and parse the marked response into explicit success, refusal, session and uncertain results. Validate target and counters before changing selection.
- [X] T012 [US1] In `frontend/src/lib/problems.svelte.ts`, reuse the one-operation-per-tab guard, generate and save a random key before POST, and follow the same key on ambiguity. Preserve sign-out handling. On confirmed acceptance reconcile `removed_ids` immediately through `frontend/src/lib/selection/selection.svelte.ts`, broadcast the change and refresh results even while cleanup runs.
- [X] T013 [US1] Read `frontend/DESIGN.md` and `frontend/src/lib/styles/tokens.css`. Add Delete to `frontend/src/lib/components/MessageSheet.svelte`. Bind confirmation to the displayed ID through navigation and loading. Show available subject, sender, date and size, permanence, backup rotation and possible rearchiving. Focus Cancel, dismiss safely on Escape or Cancel and block repeat submissions.
- [X] T014 [US1] Connect confirmation to the tracker in `frontend/src/lib/components/MessageSheet.svelte` and `frontend/src/lib/list/sheet.svelte.ts`. Close the matching sheet on verified acceptance, including acceptance learned by polling. Restore list focus when its row is gone in `frontend/src/routes/(app)/+page.svelte` and `frontend/src/routes/(app)/problems/+page.svelte`. Run `mise run server:test`, `mise run frontend:test` and `mise run test:e2e` with local route wiring to verify T005–T008 before broadening coverage.

### Failed previews and overlapping exports

- [X] T015 [P] [US1] In `frontend/src/lib/message/load.test.ts` and `frontend/tests/e2e/delete-message.spec.ts`, exercise unprocessed, processed-with-problems and unreadable mail plus missing and damaged originals. Cover direct links without a row, delayed replies after stepping, history fallback and cancellation.
- [X] T016 [P] [US1] In `internal/web/exports_test.go` and `internal/export/export_test.go`, order a real snapshot before deletion in waiting and sending states, then reverse the order. Require busy refusal without audit changes or 409 `unknown_message` with all and only missing `removed_ids` and no export. Update exact response expectations including boundary IDs.
- [X] T017 [P] [US1] In `frontend/src/lib/export/start.test.ts`, `frontend/src/lib/api.test.ts` and `frontend/tests/e2e/export.spec.ts`, cover missed tab updates, mixed and fully stale selections, malformed or unrelated IDs and explicit export of survivors. Assert no partial download or automatic retry.
- [X] T018 [US1] Retain available capture identity and size from history in `frontend/src/lib/message/load.ts`. Use them in `frontend/src/lib/components/MessageSheet.svelte` when fields or preview are unavailable. Keep deletion independent of fetching the original and ignore stale loads.
- [X] T019 [US1] Return the IDs from `archive.UnknownMessagesError` in `internal/web/exports.go` with the T016 refusal. Preserve the snapshot exclusion in `internal/export/export.go` through acceptance on both deletion paths.
- [X] T020 [US1] In `frontend/src/lib/api.ts`, validate missing IDs against the submitted export selection before removal. In `frontend/src/lib/export/follow.ts` and `frontend/src/lib/export/words.ts`, identify unavailable IDs, remove only verified ones, keep survivors selected and require a fresh choice. Preserve the separate missing or damaged file flow. Align the response fixture in `frontend/tests/e2e/screens.spec.ts`.

**Checkpoint** · Run `mise run server:test`, `mise run frontend:test` and `mise run test:e2e` with local route wiring. All four processing states and both export orderings satisfy the independent test.

## Phase 4 — US2 · Finish deletion safely

**Goal** · Preserve one atomic, recoverable deletion across disconnects, concurrent work and restarts (FR-005–008).

**Independent test** · Start deletion over HTTP without the UI, interrupt at each durable boundary and inspect the catalog, search, files, recovery and audit projection. Expect intact mail before commit or one recoverable deletion afterward. A control message and recaptured bytes remain readable.

### Verify shared guarantees

- [ ] T021 [P] [US2] In `internal/archive/operations_test.go`, race matching and competing submissions against a multi-source message. Verify “A refusal or rollback leaves the message unchanged.” Check replay, all history, summaries, problems, MIME rechecks and counts per source. Compare pending and completed rows using the [audit projection](data-model.md#audit). Expect one internal actor, UTC acceptance time in Unix milliseconds and target ID, excluding the request key and private cleanup fields.
- [ ] T022 [P] [US2] In `internal/web/delete_test.go`, hold cleanup after acceptance. Verify fresh lists, history, content, text, HTML preview, attachments, original download, selection and export cannot expose the ID. Let a previously opened download finish. Check an unaffected message, source and mailbox and verify disconnect or sign-out cannot cancel work.
- [ ] T023 [P] [US2] In `internal/web/search_test.go` and `internal/search/indexer_test.go`, verify the [search contract](contracts/search-process.md) against real generations. Cover earlier writes, active and building indexes, interruption, recovery, rebuild and newest-ID cursor changes. Require 503 `deletion_pending` for search and Select all overlapping removal even when it finishes mid-query. Check hits and totals during storage-only delay.
- [ ] T024 [P] [US2] Extend `cmd/mailarkiv/index_crash_test.go` to exercise the sheet path across restart. Reuse all seven existing points before and after commit, after index commit and acknowledgment, after unlink, directory sync and completion. Preserve problem-path coverage. Inspect pending stages, replay by key, final audit and file state. Reject early completion.
- [ ] T025 [P] [US2] Extend `internal/archive/recovery_test.go`, `internal/archive/collected_test.go` and `cmd/mailarkiv/import_test.go` for pending and completed recovery, missing files, failed unlink and same-byte recapture during cleanup through collection and a separate host import. Verify a new ID, byte-identical download, inaccessible old ID and no false unreferenced report.
- [ ] T026 [P] [US2] In `internal/processing/background_test.go` and `internal/web/status_test.go`, finish reads and processing after deletion. Assert no resurrection or false missing or damaged report. Inject private markers in synthetic mail, filenames, paths and keys. Check deletion logs and Status for leaks including hashes, addresses and message content.

### Close gaps at the owning boundary

- [ ] T027 [US2] Verify the existing transaction in `internal/archive/operations.go` against T021–T022 and correct any gaps. At `remove`, “One transaction wrote the operation and item, removed the message and dependent rows including `mime_recheck`, and updated source counts. Searches are guarded until index removal finishes.” Discard late results in `internal/archive/processed.go` and suppress false damage from late reads in `internal/archive/retrieve.go` where tests expose a race.
- [ ] T028 [US2] Verify ordered removal and retry in `internal/search/indexer.go` and the overlap guards in `internal/search/search.go` and `internal/search/matching.go` against T023–T024. Correct any gaps before release to `unlink`. Preserve the existing 503 mapping in `internal/web/search.go` and the processing counter in `internal/archive/operations.go`.
- [ ] T029 [US2] Check `internal/archive/operations.go` and `internal/archive/recovery.go` against T024–T026 and correct any gaps. At `unlink`, “The indexer acknowledged removal. Cleanup takes the exclusive blob lock and checks for a new owner. It unlinks an unclaimed original and syncs its directory. A missing file is harmless. A failed cleanup stays queued.” Resume from the durable stage and exclude pending hashes from unreferenced reports.
- [ ] T030 [US2] Verify `done` with outcome `deleted` in `internal/archive/operations.go`. “The item no longer holds a blob hash or retry time. The operation and item remain for audit and progress reads.” Correct any disclosure in deletion reporting in `internal/web/status.go` and `internal/search/indexer.go`. Run `mise run search:test` and `mise run server:test`.

**Checkpoint** · Before commit the message remains intact. After commit a single durable operation resumes without the client.

## Phase 5 — US3 · Understand the outcome

**Goal** · Distinguish acceptance, completion, confirmed refusal and uncertainty. Explain recovery and deletion limits (FR-009–012).

**Independent test** · Drop a committed reply and reload while indexing stalls. Follow the saved key through Deleting to Deleted. Contrast a proven rollback with an unknown operation. Complete the failed-preview journey by keyboard at 360 px and check the operator instructions against the actual results.

### Tests

- [ ] T031 [P] [US3] In `frontend/src/lib/api.test.ts` and `frontend/src/lib/problems.test.ts`, exercise immediate completion, stalled progress, lost answers, timeout, proxy errors, absent markers, malformed snapshots, ambiguous 500, proven rollback, missing operation, expired session and blocked storage. Assert bounded polling by the original key, no second POST and no unsupported outcome.
- [ ] T032 [P] [US3] In `frontend/tests/e2e/delete-message.spec.ts`, drop the committed reply, hold index removal, reload the tab and then delay storage cleanup. Verify announcements, pending Status counts, search pause and recovery, one operation and completion only after both steps. Cover keyboard-only confirmation and dismissal with failed preview at 360 px, focus and no horizontal overflow.
- [ ] T033 [P] [US3] In `frontend/tests/e2e/import-flow.spec.ts` and `frontend/tests/e2e/support/sources.ts`, replace expectations for the obsolete deletion restriction. Retain checks for two-step import and the warning about mail kept after source or folder removal.

### Implementation and guidance

- [ ] T034 [US3] In `frontend/src/lib/problems.svelte.ts` and `frontend/src/lib/components/Toasts.svelte`, announce Deleting on acceptance until `done == total`, then Deleted. Allow immediate Deleted. Resume the saved key after same-tab reload when possible and continue live polling if storage is blocked. Point stalled users to Status for search or storage failures. Check existing counts in `frontend/src/routes/(app)/status/+page.svelte`.
- [ ] T035 [US3] In `frontend/src/lib/api.ts`, `frontend/src/lib/problems.svelte.ts` and `frontend/src/lib/components/MessageSheet.svelte`, show Couldn't delete with reason and retry advice only on confirmed refusal or rollback. Poll through uncertainty. On verified `unknown_operation`, ask for refresh and review before retrying. Preserve session handling and keyboard access. Resolve any focus, announcement or width failures from T032.
- [ ] T036 [US3] Update `frontend/src/lib/components/ImportBox.svelte` and `frontend/src/lib/components/RemovalWarning.svelte` to explain single-message deletion. Keep both import steps and the explicit warning that removing a folder or source leaves archived mail intact.
- [ ] T037 [P] [US3] Update `docs/OPERATIONS.md` for both paths, eligibility, export holds and stale selections, progress, uncertainty, Status, search pause, recovery and the exact read-only audit query from `specs/006-delete-message/data-model.md`. Explain UTC milliseconds, audit limits, backup restoration until rotation, existing downloads and exports, unchanged mailboxes, recapture, residual index words until merge or rebuild, disk blocks and earlier logs.
- [ ] T038 [P] [US3] Align `docs/PRODUCT.md`, rule 9 in `docs/ARCHITECTURE.md` and `README.md` with sheet deletion in any state, problem-only bulk actions and retry, shared operation lookup and ordered cleanup. Leave earlier feature specifications unchanged.

**Checkpoint** · Run `mise run frontend:test` and `mise run test:e2e`. Check the three outcomes and uncertain state against the independent test and the revised notices.

## Phase 6 — Polish and release checks

- [ ] T039 Complete the [review scenarios](quickstart.md) in `specs/006-delete-message/quickstart.md` with a disposable archive and the locally wired build. Compare control and recaptured downloads byte for byte, verify the old link and search marker stay unavailable, and inspect the audit row and cleared hash separately. Check affected links and FR-001–012 against `specs/006-delete-message/spec.md` and `.specify/memory/constitution.md`.
- [ ] T040 Once safeguards pass, include the signed-in POST in `internal/web/web.go` with the complete feature. Exercise the production route table in `internal/web/delete_test.go`. Run `mise run check` as defined in `mise.toml` and `AGENTS.md`. Report failures, skipped checks, reasons and remaining risk. Confirm Linux-only coverage in CI before declaring it passed.

## Dependencies and execution order

```text
Setup → Shared GET → US1 processed sheet → US1 fallback and exports
      → US2 recovery and isolation → US3 outcomes and guidance → Release checks
```

The shared GET blocks all stories. US2 exercises the US1 entry point with real workers. US3 relies on US1's tracker and US2's durable stages. Each story has a separate acceptance check. The sequence orders integration, not the importance of data safety.

### Parallel examples

| After | Independent work |
| --- | --- |
| T001 | T002 server lookup and T003 saved client keys |
| T004 · US1 | T005 archive, T006 HTTP, T007 client and T008 browser tests |
| T014 · US1 | T015 preview fallback, T016 export ordering and T017 stale client selection |
| T020 · US2 | T021 transaction, T022 access, T023 search, T024 crash, T025 recapture and T026 privacy tests |
| T030 · US3 | T031 tracker, T032 browser journey and T033 notice expectations |
| T036 · US3 | T037 operator instructions and T038 product and architecture updates |

## Implementation strategy

1. **First demo** · Move progress lookup, then verify T005–T014 on a processed message. Use `newHandler` for isolated HTTP tests. For browser and process checks, wire the signed-in POST locally in `internal/web/web.go` without landing the route. Keep any preparatory refactor separate and green.
2. **MVP** · Finish US1 including unavailable previews and stale exports. Validate each further story against the same path. Reuse shared workers and fix only demonstrated gaps.
3. **Release** · Land all three stories, contracts and guidance together. The final gate includes static checks (`mise run lint`, `mise run typecheck`), dependency checks (`mise run audit`) and `mise run test` covering Rust search, Go race, process and fuzz tests, frontend unit tests and browser journeys.
