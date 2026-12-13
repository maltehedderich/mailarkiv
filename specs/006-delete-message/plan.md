# Implementation Plan: Permanently Delete a Message

**Branch**: `006-delete-message` | **Date**: 2026-12-12 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/006-delete-message/spec.md`

## Summary

An administrator presses Delete on a message sheet and confirms. `archive` removes the message from the catalog in one transaction, which also writes the audit entry and records what is left to remove: the stored original and the search entry. The request removes the original, the indexer removes the entry, each is retried until done, and the page says Deleted only when both are. The worst failures are a removal that unlinks the original of a newly archived copy of the same bytes, a crash that leaves a deletion unfinished or reported as done, and a deleted message that can still be found.

Four mechanisms carry the design. Capture and removal lock the blob's directory, so the import command, a separate process, can't lose its file. The search protocol gains `remove` and `exclude`. An export holds its messages, so a deletion is refused while one runs. `processed_seq` comes from a counter, because with today's `MAX + 1` a deletion would leave the next message out of search. The feature adds one migration with three tables, one route, and protocol version 2. No package, dependency, setting, or `mise` task is added.

## Technical Context

**Language/Version**: Go 1.27.3 in `go.mod`, built with the 1.27.5 toolchain on the development host. Rust 1.100.0, edition 2024, for the search process. TypeScript 6.0.3 and Svelte 5.57.3.

**Primary Dependencies**: None new. Tantivy 0.27.0's `TermSetQuery` for the exclusion, and `syscall.Flock`, which the server already uses for its data directory lock.

**Storage**: Migration 0005 adds `deletion_audit`, `deletion_pending`, and `processing_sequence`. Originals stay where they are. [data-model.md](data-model.md) has the details.

**Testing**: `go test -race` against real SQLite, real files, and the shipped search process. Process tests run the built `mailarkiv` and its `faults` build. `cargo test` with and without `faults`. Vitest. Playwright in Chromium against the built binaries.

**Target Platform**: Linux on amd64 and arm64, with macOS for development, as [ADR 0010](../../docs/adr/0010-platforms.md) decides. Locking a directory was checked on Linux only; the lock tests also run on macOS.

**Project Type**: Web service with an embedded single-page interface, and its command line.

**Performance Goals**: SC-009: with 10,000 messages, Deleted within 5 seconds. Counting 5,000,000 processed messages takes 180 ms on 4 cores, measured in [research.md](research.md#processed_seq-comes-from-a-counter).

**Constraints**: The server answers within 30 seconds, so it stops waiting at 25. Capture's order of fsync, rename, and commit doesn't change. What a deletion writes holds no path, hash, or mail content. A deletion that can't finish never stops the server from starting.

**Scale/Scope**: One migration, one route, two protocol fields, changes in `archive`, `search`, `export`, `processing`, `opstatus`, `web`, and the frontend, one ADR, and an operator guide section.

## Constitution Check

*Gate result: passes before research and again after design. The exception is in [Complexity Tracking](#complexity-tracking). Version 1.0.0.*

| Principle | How this plan complies |
| --------- | ---------------------- |
| I. User value, YAGNI | Scope matches the issue's. One message at a time, no trash, no setting, no audit screen, and no forced merge of the index. The waits are constants |
| II. Modular architecture | `archive` owns the three new tables, including the audit entry, because the entry must commit with the rows it records ([research.md](research.md#archive-owns-it)). `search` alone talks to the search process. No module gains an import. `archtest` gains the three tables |
| III. Explicit contracts and failures | Five outcomes, each with a fixed status and code in [contracts/http-api.md](contracts/http-api.md). The catalog change has a 10-second limit, and every search call keeps its own. Every retried step is idempotent. The protocol version changes, so an old search program is refused |
| IV. Security and privacy | Signed in only, with the cross-origin check, and the session checked again inside the transaction. The audit entry holds three fields, and triggers refuse changes to it. Errors are logged as a cause word, because a file error holds the content hash in its path |
| V. Test according to risk | Failures are ranked below with a check at the lowest layer that catches each. Real catalog, files, binaries, and search process. The only doubles are fault points and test hooks that pause a step |
| VI. Small batches | The [delivery order](#delivery-order) starts with a walking skeleton from the button to a removed original. The feature merges as one pull request. A failed or unfinished deletion shows on the status screen and in the log. The exception is in Complexity Tracking |
| Governance | The spec defines scope. This plan names each check and its layer. ADR 0016 records the lasting decisions |

## Credible failures

Ranked by harm first, then likelihood.

| # | Failure | Likelihood | Harm | Check | Layer |
| --- | ------- | ---------- | ---- | ----- | ----- |
| 1 | A removal unlinks the stored original that a newly archived copy of the same bytes uses | Low | Critical | A hook pauses capture between its blob step and its commit, for a reused and a newly renamed blob; a removal started then waits, and the new message downloads byte for byte. The import command killed while it holds the lock releases it. 100 runs of a deletion beside an arrival of the same bytes, by browser import, IMAP collection, and the import command, each ending with the new message intact | Integration, process |
| 2 | A crash leaves a deletion unfinished, or Deleted is shown early | Medium | Critical | The crash matrix runs the `faults` build with a kill at `before-delete-commit`, `after-delete-commit`, `after-delete-search` with the unlink refused, `after-delete-unlink`, and `before-delete-answer`, and a search process exit at `after-commit`. Each restart ends exactly as before or fully deleted, with one audit entry or none, and no Deleted answer came first | Process |
| 3 | A deleted message stays in search, or a batch or build adds it back | Medium | Critical | Deletions while a message waits for processing or is being processed, between a batch's read and its send, during the first build, during a rebuild, while Needs rebuild, and while paused for disk space. No search for its marker finds it afterward. Rust tests for `remove` before and after a commit, and for `exclude` in hits and totals | Integration, Rust |
| 4 | Bytes of a deleted message, or a path to them, stay reachable: history, preview, attachment, download, export, sources' counts | Low | Critical | One message of each kind in the spec's Story 1, and one each with a missing and a damaged original, is deleted, then every route is requested and every table compared before and after. `PRAGMA foreign_key_check` is clean and no file is named by the hash | Integration |
| 5 | A request without authority, or a forged, malformed, or repeated one, deletes mail | Low | Critical | The route table's access test, no, expired, and signed-out sessions, a sign-out while the change waits for the write lock, a cross-origin request, `GET`, and each bad ID. Nothing changes and no audit entry appears | Integration |
| 6 | A newly processed message is never searchable, because its `processed_seq` was used before, or an empty batch resends the whole archive | High | High | Delete the newest processed message, process another, and find it by search. Delete between the highest read and the batch, and check the feed's position. Migration test of the counter's start | Integration |
| 7 | The audit entry, the log, or the status screen holds content | Medium | High | `TestNoMarkersInLogOrStatus` gains deletions that end in each outcome, including a refused unlink, whose error holds the path. Triggers refuse `UPDATE` and `DELETE` on the audit table | Process, integration |
| 8 | A deletion slips past an export, or an export includes a deleted message | Low | High | Unit tests of the hold's release at each way an export ends. 100 runs that start an export and a deletion at random offsets of up to 1 second (SC-008) | Integration |
| 9 | The page reports the wrong outcome, such as Not deleted for a proxy's 502, or sends two confirmations | Medium | High | Vitest over every status, code, and marker. Playwright with a 502, a dropped connection, and a double press | Unit, end to end |
| 10 | A read racing a deletion records a false Stored original missing, or processing logs a failure | Medium | Medium | A hook deletes between the row read and the file open, for a download, a view, processing, and indexing. Each answers not found, with no event and no error line. Events recorded earlier for the message leave the status screen | Integration |
| 11 | Recovery lists an original awaiting removal as unreferenced, or a removal that fails stops the start | Medium | Medium | The restarts in risk 2 check the status. A start with the unlink still refused listens and lists the deletion | Process |
| 12 | A slow deletion is cut off by a timeout and shows Unconfirmed, not Finishing | High | Medium | A process test with search unavailable and the server's default timeouts: the answer is 202 within 30 seconds | Process |
| 13 | The migration or the reused ID rule breaks the catalog | Low | High | A migration from a version 4 catalog with processed messages. Delete the highest ID, import, and get a higher one | Integration |

## Required checks

The commands in `AGENTS.md` stay. No task, tool, or dependency is added.

| Command | Runs for this feature | Layer |
| ------- | --------------------- | ----- |
| `mise run lint` | Unchanged | Static |
| `mise run typecheck` | Unchanged | Static |
| `mise run audit` | Unchanged; no dependency is added | Static, needs network |
| `mise run search:test` | `remove`, `exclude`, protocol 2, and the fault build | Unit, integration |
| `mise run server:test` | `archive` against real SQLite and files, the indexer against the shipped search process, export, web, `archtest`, and the process tests: crash matrix, a running import command, search unavailable, a refused unlink, and markers | Unit, integration, process |
| `mise run frontend:test` | Delete outcomes, the `deletions` and export parsers, and the toast | Unit |
| `mise run test:e2e` | `delete.spec.ts`, and the tests that asserted the removed notices | End to end |
| `mise run test` | The four test tasks | |
| `mise run check` | `lint`, `typecheck`, `test`, `audit`. CI gates on this | |

The refused unlink uses a new fault point, not file permissions, where the tests might run as root. This planning change adds documents only. Per `AGENTS.md`, its check is a review against the constitution and of local links.

## Project Structure

### Documentation (this feature)

```text
specs/006-delete-message/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── http-api.md
│   └── search-process.md
├── checklists/requirements.md
└── tasks.md              # Written by /speckit-tasks
```

### Source Code (repository root)

```text
internal/
├── sqlitedb/migrations/ # 0005_deletion.sql
├── archive/             # delete.go (catalog change, removal, retry task, unfinished list),
│                        # hold.go, bloblock.go; capture.go takes the lock; retrieve.go
│                        # rereads a lost file; recovery.go finishes removals;
│                        # processed.go uses the counter
├── search/              # The removal pass, exclude, a skipped deleted message,
│                        # empty batches, counted progress, protocol 2
├── export/              # Holds its messages until it ends
├── processing/          # A deleted message is dropped
├── opstatus/            # Two categories, dropped events, log without listing
├── web/                 # The DELETE route, status, history row, export IDs
└── archtest/            # The three tables
cmd/mailarkiv/           # serve.go adds the retry task and the shutdown wait; process tests
mailarkiv-search/        # remove, exclude, protocol 2
frontend/src/lib/
├── api.ts               # deleteMessage, deletions, message_ids
├── components/          # DeleteConfirm (new), MessageSheet, ImportBox, AddSource,
│                        # EditSource; RemovalWarning goes
├── status/, export/, toasts/  # Words and the two new outcomes' toast
frontend/tests/e2e/      # delete.spec.ts
docs/                    # OPERATIONS.md, ARCHITECTURE.md, adr/0016-permanent-deletion.md
```

**Structure Decision**: The same Go module, crate, and frontend package. Imports don't change. `tableOwners` gains `deletion_audit`, `deletion_pending`, and `processing_sequence` for `internal/archive`.

## Delivery order

Each step ends in behavior that tests can check. The feature merges to `main` as one pull request with `mise run check` passing.

| Step | Delivers | Verified by |
| ---- | -------- | ----------- |
| 1. Walking skeleton | ADR 0016. Migration 0005. The catalog change and the removal of the original. `DELETE /api/messages/{id}`. A Delete button with a confirmation that shows Deleted or an error. A processed message answers Finishing until step 3 | US1 scenarios 1 to 3 and 6 to 8. US3. US4 scenarios 1, 4, 5. Risks 4, 5, 13 |
| 2. Same bytes | The blob lock in capture and removal. The `decideOutcome` comment that says no operation deletes rows | US1 scenario 9. US5 scenario 1. Risk 1 |
| 3. Search | Protocol 2. The removal pass, `exclude`, the counter's use, counted progress, empty batches, and a message deleted while a batch is built | US1 scenario 5. US5 scenarios 2, 3. Risks 3, 6 |
| 4. Finishing | The retry task, the startup pass, recovery's skip, the 25-second answer, the graceful stop, and the fault points | US2. Risks 2, 11, 12 |
| 5. Overlap | The export hold and its IDs, reads that lose their file, processing, two deletions at once, and dropped failure events | US5 scenarios 4, 7 to 9. Risks 8, 10 |
| 6. Status and log | `deletions`, the problem count, `delete_not_saved`, `delete_unfinished`, the two log lines, and the markers | US4 scenarios 6, 7. Risk 7 |
| 7. Interface | The full confirmation, all five outcomes, the selection, the offer to export the others, the status screen, the removed notices, keyboard, and 360 px | US5 scenarios 5, 6. SC-010. Risk 9 |
| 8. Completion | The operator guide, the architecture principles, the README, and quickstart scenario 7's time | SC-009, SC-011. FR-033, FR-034 |

## Changes to other documents

| Document | Change | When |
| -------- | ------ | ---- |
| `docs/adr/0016-permanent-deletion.md` (new) | The order of a deletion and its record, the directory lock, the wait for exports, and the never-reused `processed_seq` | Step 1 |
| `docs/OPERATIONS.md` | A section "Deleting a message": the outcomes, what goes and what stays (FR-033), how the same bytes come back, unfinished deletions, how to read the audit table with `sqlite3`, and that the web interface doesn't show it (FR-034), also beside the container, whose image has no shell. Storage, Recovery, the status tables, and "What this version doesn't promise" change, and "No deletion" goes | Step 8 |
| `docs/ARCHITECTURE.md` | Rule 3: recovery also removes the original of a committed deletion. Rule 9: the two independent steps, the blob lock, and the wait for exports. The search note that leaves the merge to this slice: no merge is forced, and a rebuild removes the words | Step 8 |
| `README.md`, the Status line of `docs/OPERATIONS.md` | Slice 5 works | Step 8 |

The earlier specs that this changes are listed in [the spec](spec.md#changes-to-earlier-slices) and aren't edited. `docs/PRODUCT.md` already describes the capability.

## Choices to confirm

The first is the spec's own open question. The other two are how this plan reads the spec.

- **A deletion waits for an export that holds the message.** It is Refused until the export ends, which can take minutes.
- **At a start, only the stored original is removed before the server listens.** The search entry goes once the search process is up, and every search excludes the message until then. FR-013 says "at each start before the server accepts requests".
- **A message deleted elsewhere is named by its ID**, such as "Message 12", when an export is refused. Nothing else about it remains.

## Remaining risks

- A deleted message's words stay in the index files until a rebuild, and its bytes and catalog values stay in free disk blocks, the WAL, and free database pages until something overwrites them. The operator guide says so.
- A search sent before the catalog change committed may still count the message in its total. It isn't listed.
- An import command from an earlier version doesn't take the blob lock and could lose a file to a removal. The operator guide already requires one version.
- A process that hangs while it holds a blob's lock keeps that deletion unfinished. The removal tries for 10 seconds, then again each minute, and the status screen shows it.
- When the search program can't start, a processed message's deletion stays Finishing until it can.
- Counts that were arithmetic become `COUNT` queries. The 180 ms at 5,000,000 rows was measured on the query alone, not by the sizing run.
- Only Chromium runs the screens, and no check cuts power, as in earlier slices.

## Complexity Tracking

| Rule | Present need | Alternative rejected |
| ---- | ------------ | -------------------- |
| VI: isolate unreleased behavior | The owner confirmed on 2026-11-13 that MailArkiv is a greenfield application with no users, and no release is tagged. The route and the button are reachable on the branch while the feature is built | A flag around an irreversible action adds a path to test without protecting a current user. The feature merges to `main` only when complete |

The VI exception is the sixth in a row; Slices 1 to 4 and the archive import recorded it too. An amendment is the owner's decision.
