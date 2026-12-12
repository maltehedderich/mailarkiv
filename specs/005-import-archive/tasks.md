---

description: "Task list for importing an archive file"
---

# Tasks: Import an Archive File

**Input**: Design documents from `specs/005-import-archive/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/cli.md](contracts/cli.md), [contracts/http-api.md](contracts/http-api.md), [contracts/export-file.md](contracts/export-file.md), [quickstart.md](quickstart.md)

**Tests**: Included. Each story has an independent test, SC-001 to SC-012 need checks, and the plan names a check and a layer for each of its 16 credible failures.

**Organization**: Phases follow the plan's [delivery order](plan.md#delivery-order). All five stories are required before this feature is done.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: The user story the task serves (US1 to US5)

## Rules for every task

- Read [the constitution](../../.specify/memory/constitution.md) and [AGENTS.md](../../AGENTS.md) first. Read [frontend/DESIGN.md](../../frontend/DESIGN.md) before touching a screen.
- Work on branch `005-import-archive`. The feature merges to `main` as one pull request with `mise run check` passing.
- The command is reachable while the feature is built; see the [greenfield exception](plan.md#complexity-tracking).
- Write each phase's test tasks first and watch them fail. Expected values come from the spec, the data model, or a contract, never from running the code (constitution V).
- Run `mise run check` at each checkpoint. It must exit 0 before the next phase starts.
- Use real SQLite, real originals, the real binaries, and a real server. Use doubles only for the clock that drives progress lines and for fault points. Never skip a test or add a retry.
- Build archive files inside the tests with Go's `archive/tar`, `archive/zip`, and `compress/gzip`, or with the system `tar`. Check in no archive file.
- Capture doesn't change. No task changes its limit, its head check, or its order of writes.
- No task adds a dependency, a setting, or a `mise` task.
- Fixtures hold synthetic mail only. Addresses use `example.test`. Leak tests use marker strings such as `MARKER-ARC-7d2e`.
- No entry path, archive file name, label, or content reaches a log line or the status screen.
- Code comments never cite spec, plan, or task IDs (AGENTS.md).

## How this list relates to the plan

| Phase | Plan step | Finishes | Shown by |
| ----- | --------- | -------- | -------- |
| 1 Setup | 0 Poll | The feature pointer and the 5-second poll | `TestProcessingFindsAnotherProcessCapture` |
| 2 Foundational | Part of 1 | Migration 0004, the history kind in `archive`, module rules | `TestMigrateVersion3Catalog`, `sqlitedb` constraint tests, `archtest` |
| 3 US1 | 1 Walking skeleton | A plain tar imported by the command with four counts | `bulkimport` and process tests on a plain tar |
| 4 US1, US5 | 2 Formats and entries | tar.gz, ZIP, entry kinds, names, the size limit | `bulkimport` format and entry tests (SC-001, SC-005, SC-007) |
| 5 US2 | 3 Rejections and stops | Every reason, the report, exit codes, progress | `bulkimport` and process tests (SC-004, SC-010) |
| 6 US3 | 4 Crash and rerun | Signals, the crash matrix, reruns, two at once | Process tests (SC-002, SC-003) |
| 7 US5 | 5 Safety | Ownership, labels, escaping, markers | Unit and process tests (SC-008, SC-009) |
| 8 US4 | 6 and 7 | The running server, the history display, the manifest | Process test, Vitest, `archive-import.spec.ts` (SC-006) |
| 9 Polish | 8 Completion | ADR, operator guide, README, measurements | Link check, quickstart 9 and 10 (SC-011, SC-012) |

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Point the tools at this feature and let a running server find messages another process stored.

- [x] T001 Set `.specify/feature.json` to `{"feature_directory": "specs/005-import-archive"}`
- [x] T002 Write `TestProcessingFindsAnotherProcessCapture` in `internal/processing/background_test.go`: a message stored through a second catalog connection, while processing is idle and gets no signal, is processed within one poll interval. A poll doesn't clear the skipped set
- [x] T003 Add the 5-second poll to `internal/processing/background.go` to pass T002, as a separate commit before the feature's behavior

**Checkpoint**: `mise run check` passes. Processing picks up a message stored by another process without a restart.

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: The catalog holds archive import entries, `archive` reads them, and the module rules know `bulkimport`.

### Tests for Phase 2

> **NOTE: Write these tests first, and ensure they fail before implementation.**

- [x] T004 [P] Extend `internal/sqlitedb/sqlitedb_test.go`
  - `TestSourceTypeAcceptsImportCollectionAndArchiveImport`: the three types are accepted and any other is refused
  - `TestObservationColumnsMatchTheirType`: an `archive_import` row without any one of `source_label`, `archive_name`, and `entry_path` is refused, and a row of another type with any of them is refused
  - A second `archive_import` row for the same label and message is refused by `source_observation_once_per_label`. The same message under a label that differs only in case is accepted
- [x] T005 [P] Write `TestMigrateVersion3Catalog` in `internal/archive/migrate_test.go`: a catalog at `user_version` 3, written by hand with imports and collections, migrates with every row's ID, each message's `latest_observation_id`, all four indexes, and an empty `PRAGMA foreign_key_check`
- [x] T006 [P] Extend `internal/archive/snapshot_test.go` and `internal/archive/collected_test.go`: history and `Snapshot` return an `ArchiveImportEntry` with its time and three names, in order among the other kinds. The snapshot refuses a name that isn't valid UTF-8
- [x] T007 [P] Extend `internal/archtest/archtest_test.go`: `internal/bulkimport` may import `internal/archive` and `internal/opstatus`. `cmd/mailarkiv` may import it, and no other module may

### Implementation for Phase 2

- [x] T008 Write `internal/sqlitedb/migrations/0004_archive_import.sql` to pass T004 and T005, as [the data model](data-model.md#migration-0004) describes
- [x] T009 Add `ArchiveImportEntry` and `ArchiveImportMeta` to `internal/archive/archive.go`, and read the three columns in `internal/archive/catalog.go` and `internal/archive/snapshot.go`, to pass T006

**Checkpoint**: `mise run check` passes. Existing catalogs migrate with their history intact.

---

## Phase 3: User Story 1 - Import an archive file, walking skeleton (Priority: P1) 🎯 MVP

**Goal**: Plan step 1. The command imports a plain tar of regular `.eml` files and prints four counts.

**Independent Test**: Build a plain tar of the Slice 1 samples at `xx/yy/<hash>.eml`, run `mailarkiv import --data-dir DIR --source MailArchiva FILE`, and see `Imported: N`, exit 0, each stored original equal to its entry, and one history entry per message.

### Tests for User Story 1

- [x] T010 [P] [US1] Write `internal/archive/archive_import_test.go`: `StoreArchiveEntry` stores new bytes with one entry and moves the latest entry. The same bytes again under the same label add nothing and leave the latest entry alone. Bytes already imported or collected gain one entry. A missing original is restored. An empty entry and one without a header line are refused without reading past the head. `TestConcurrentArchiveEntries` races two stores of the same bytes and label
- [x] T011 [P] [US1] Write `internal/bulkimport/bulkimport_test.go` with a real archive: a plain tar of the Slice 1 samples gives Imported equal to their number, and each original equals its entry by SHA-256
- [x] T012 [P] [US1] Write `cmd/mailarkiv/import_test.go`, following `process_test.go`: the built binary on a plain tar prints the four count lines exactly as [the contract](contracts/cli.md#report) shows and exits 0. Missing `--data-dir`, missing or empty `--source`, and zero or two files print the usage text and exit 2

### Implementation for User Story 1

- [x] T013 [US1] Write `internal/archive/archive_import.go` to pass T010: the head read, `checkHead`, and `capture` with the insert in [the data model](data-model.md#archive-entry-commit)
- [x] T014 [US1] Write `internal/bulkimport/bulkimport.go` and `internal/bulkimport/file.go` for plain tar to pass T011: `Open`, `Run`, `Counts`, and `Report`
- [x] T015 [US1] Write `cmd/mailarkiv/import.go` and add the command to `cmd/mailarkiv/main.go`'s usage text and dispatch, to pass T012

**Checkpoint**: `mise run check` passes. US1 scenario 1 holds for a plain tar.

---

## Phase 4: User Stories 1 and 5 - Formats, entries, and names (Priority: P1)

**Goal**: Plan step 2. tar.gz and ZIP by content, every kind of entry, recorded names, and the size limit.

**Independent Test**: Pack the same samples as tar, tar.gz, ZIP with stored entries, and ZIP with deflate, each under a misleading name, and import each into a new archive with the same result. Import an archive file with links, a device, a FIFO, `.EML`, `notes.txt`, `../../x.eml`, and `/abs/x.eml`.

### Tests for Phase 4

- [x] T016 [P] [US1] Write `internal/bulkimport/file_test.go`: tar, tar.gz, ZIP stored and deflate, and an empty ZIP are recognized whatever their names. A gzip of one `.eml`, random bytes, an empty file, a folder, and a FIFO give `ErrNotArchive`. A ZIP without its end gives `ErrZIPEndDamaged`. Opening a FIFO doesn't wait for a writer
- [x] T017 [P] [US1] Extend `internal/bulkimport/bulkimport_test.go` with entries: folders aren't counted. A symbolic link, a hard link, a character device, a FIFO, a PAX global header, and a GNU sparse file named `.eml` count as ignored, and so does `notes.txt`. `UPPER.EML` and an old-style type `\0` header are imported. MailArkiv's own export ZIP imports `messages/*.eml` and ignores `SHA256SUMS` and `manifest.json`. The same bytes in two entries give one imported and one duplicate with the first entry's path recorded
- [x] T018 [P] [US5] Extend `internal/bulkimport/bulkimport_test.go` with paths: `../../x.eml` and `/abs/x.eml` are stored by their bytes and recorded as given, and after the run nothing exists in the data directory outside `catalog.db*`, `blobs/`, and `tmp/`, nor beside it
- [x] T019 [P] [US1] Write `internal/bulkimport/names_test.go`: invalid UTF-8 becomes U+FFFD per run. A name of 1,001 characters keeps its first 499 and last 500 around `…`. A name of 1,000 is kept whole. The archive file's name is the last path element as typed
- [x] T020 [P] [US1] Extend `internal/bulkimport/bulkimport_test.go` with sizes: an entry of exactly 150,000,000 bytes is imported. One of 150,000,001 bytes is rejected `too_large`, with a reader that counts bytes showing at most 150,000,001 read, both with a ZIP header claiming 10 bytes and a tar header claiming more than follows

### Implementation for Phase 4

- [x] T021 [US1] Extend `internal/bulkimport/file.go` and `internal/bulkimport/bulkimport.go` to pass T016 to T020: detection by content, the entry table, `io.LimitReader(…, archive.MaxSize+1)`, and `ErrInsecurePath` from either reader ignored
- [x] T022 [US1] Write `internal/bulkimport/names.go` to pass T019, with `shorten` copied from `internal/collect/classify.go`
- [x] T023 [US1] Map `ErrNotArchive` and `ErrZIPEndDamaged` to their refusals in `cmd/mailarkiv/import.go`, and extend `cmd/mailarkiv/import_test.go` to check both lines and exit 1

**Checkpoint**: `mise run check` passes. SC-001, SC-005, and SC-007 hold.

---

## Phase 5: User Story 2 - Rejections, stops, and exit codes (Priority: P1)

**Goal**: Plan step 3. Every rejection and stop reason with its words, the report's list, exit codes 3 and 1, the tar.gz check before storing, and progress.

**Independent Test**: Import a tar.gz with an empty entry, one without a header line, and one of 150,000,001 bytes, then tar.gz files cut at three points and one with a wrong gzip checksum, each refused with nothing stored, then a plain tar cut inside an entry, then a ZIP with one damaged entry. Each report, stop, and exit code matches [the contract](contracts/cli.md).

### Tests for User Story 2

- [x] T024 [P] [US2] Extend `internal/bulkimport/bulkimport_test.go` with stops: a tar.gz cut inside a header, inside an entry, and before its gzip trailer, and one with a wrong gzip checksum, each fail `File.Check` with `ErrDamaged` and store nothing. A tar.gz that changes after its check, and a plain tar cut inside an entry, stop with `archive_damaged`, keep the entries before, store nothing of a cut entry, and name the entry in progress only when there was one. A reader that fails with `*fs.PathError` stops with `read_failed`
- [x] T025 [P] [US2] Extend `internal/bulkimport/bulkimport_test.go` with ZIP entries: a wrong CRC, an entry cut short, and corrupt deflate data are rejected `damaged` with nothing stored, and the next entry is imported. An encrypted entry and one with method 99 are rejected `unsupported`
- [x] T026 [P] [US2] Extend `internal/bulkimport/bulkimport_test.go` with progress: with an injected clock, `progress` gets the counts after the first entry that ends 10 seconds after the start or the last call, and not before
- [x] T027 [P] [US2] Extend `cmd/mailarkiv/import_test.go`: exit 0, 3 with the rejected list in archive order, 1 after a stop with the three stop lines, 1 after a refusal, and 2, each with stdout and stderr as [the contract](contracts/cli.md#exit-codes) shows

### Implementation for User Story 2

- [x] T028 [US2] Extend `internal/bulkimport/bulkimport.go` to pass T024 to T026: `RejectReason` and `StopReason` as closed types, the capture result table in [the data model](data-model.md#closed-sets), `File.Check`, which reads a tar.gz whole before `Run`, reading gzip to its end again after the tar's end, and progress
- [x] T029 [US2] Extend `cmd/mailarkiv/import.go` to pass T027: the report, the rejection words, the stop lines, and the exit codes

**Checkpoint**: `mise run check` passes. SC-004 and SC-010 hold.

---

## Phase 6: User Story 3 - Run it again safely (Priority: P1)

**Goal**: Plan step 4. Signals, the crash matrix, reruns, two imports at once, and a temp file removed by a server start.

**Independent Test**: Kill the command at each capture point during the first entry, then run it again: every entry is archived once, with one history entry per message for the label. Run the same import twice at once.

### Tests for User Story 3

- [x] T030 [P] [US3] Write `cmd/mailarkiv/import_crash_test.go`, following `crash_test.go`: for each of `before-temp-create`, `mid-temp-write`, `after-temp-fsync`, `after-rename`, `after-dir-fsync`, `before-commit`, and `after-commit`, run `faultsBinary import` with `MAILARKIV_FAULTS=<point>=kill`, then the normal binary. The rerun's imported and duplicates add up to the entries, every original matches its entry, each message has one entry for the label, and a server start afterward lists no unreferenced original
- [x] T031 [P] [US3] Extend `cmd/mailarkiv/import_test.go`: a second run reports 0 imported and every entry as a duplicate, with the message and history counts unchanged. A second label adds one entry per message. Two imports of one file at once leave every entry once and imported counts that add up. SIGINT during a run prints the report and `The import stopped: it was interrupted.` and exits 1, with the entry in progress stored whole
- [x] T032 [P] [US3] Write `TestStoreArchiveEntryTempFileRemoved` in `internal/archive/archive_import_test.go`: a temp file removed mid-entry gives `storage_write_failed`, and storing again archives the entry

### Implementation for User Story 3

- [x] T033 [US3] Extend `cmd/mailarkiv/import.go` to pass T031: `signal.NotifyContext` for SIGINT and SIGTERM, with the handler removed once the context is done so a second signal ends the process. `bulkimport.Run` checks the context before each entry and stores the entry in progress with `context.WithoutCancel`

**Checkpoint**: `mise run check` passes. SC-002 and SC-003 hold.

---

## Phase 7: User Story 5 - Keep the host, the terminal, and the log safe (Priority: P1)

**Goal**: Plan step 5. The ownership check, the label rules, escaping, and no names in the server's log.

**Independent Test**: Run the command as a user that doesn't own the data directory. Import names with ESC, CR, U+202E, and `\`. Import with markers while the server runs and search its log.

### Tests for User Story 5

- [x] T034 [P] [US5] Extend `internal/bulkimport/names_test.go` with `ParseSourceLabel`: spaces, U+200B, and U+FEFF at both ends are trimmed. Empty, 101 characters, a control character inside, and invalid UTF-8 are refused. 100 characters and `MailArchiva` are accepted
- [x] T035 [P] [US5] Write a unit test for the escaping in `cmd/mailarkiv/import_test.go`: every C0 character, DEL, every C1 character, U+061C, U+200E, U+200F, U+202A to U+202E, U+2066 to U+2069, U+2028, and U+2029 print as `\u` and four uppercase hex digits. `\` prints as `\\`. U+FFFD, `ü`, and `…` print as is
- [x] T036 [P] [US5] Extend `cmd/mailarkiv/import_test.go`: empty entries named with ESC, CR, U+202E, and `\` print in the rejected list as `\u001B`, `\u000D`, `\u202E`, and `\\`, with no raw control byte in stdout or stderr. A missing data directory is refused and not created. A data directory without `catalog.db` is refused
- [x] T037 [P] [US5] Extend `TestImportRefusals` in `cmd/mailarkiv/import_test.go`: a data directory that another user owns, `/` or for root a directory given to `nobody`, is refused with `Run this as the user that owns the data directory.` and changes nothing
- [x] T038 [P] [US5] Extend `TestNoMarkersInLogOrStatus` in `cmd/mailarkiv/markers_test.go`: while the server runs, import an archive file whose name, label, entry paths, and content hold markers, with one rejected entry and one stop. The server's stderr and `/api/status` hold no marker. The command's stderr holds no content marker and no marker outside the stop line's entry path

### Implementation for User Story 5

- [x] T039 [US5] Extend `internal/bulkimport/names.go` and `cmd/mailarkiv/import.go` to pass T034 to T038: `ParseSourceLabel`, `checkOwner` as the `account` commands use it, the data directory checks in [the contract's order](contracts/cli.md#before-reading-entries), and one escaping function for every printed name and cause

**Checkpoint**: `mise run check` passes. SC-008 and SC-009 hold. US5's scenarios hold.

---

## Phase 8: User Story 4 - Use imported mail in the running server (Priority: P2)

**Goal**: Plan steps 6 and 7. The running server lists, processes, and indexes the import without a restart, and the history drawer, rows, and export manifest show the new kind.

**Independent Test**: With the server running, import a tar.gz. Without a restart, the list shows the messages, processing finishes, search finds one by a unique word, its history shows Imported from and Archive, and its export manifest lists `archive_import`.

### Tests for User Story 4

- [x] T040 [P] [US4] Extend `cmd/mailarkiv/import_test.go`: start the server, import a tar.gz, and without a restart see every message in `GET /api/messages`, each processed within the poll interval plus processing time, and a search hit for a unique word within 60 seconds
- [x] T041 [P] [US4] Write `internal/web/archive_import_test.go`: `latest` and `observations` carry `archive_import` with `observed_at`, `source_label`, `archive_name`, and `entry_path` exactly as stored, including control and bidirectional characters and HTML
- [x] T042 [P] [US4] Extend `internal/export/zip_test.go`, `internal/exporttest/exporttest.go` and its test, and `internal/web/exports_manifest_test.go`: the manifest writes the `archive_import` entry with its three names, and it matches the history drawer's answer
- [x] T043 [P] [US4] Extend `frontend/src/lib/api.test.ts`, `frontend/src/lib/format/entry.test.ts`, and `frontend/src/lib/format/row.test.ts`: the parser accepts an `archive_import` entry and refuses one with a missing, non-string, or empty name. `entryName` gives `<label>, <entry path>`. A row without a summary is named by the label and the entry path
- [x] T044 [P] [US4] Write `frontend/tests/e2e/archive-import.spec.ts`, with a `runImport` helper in `frontend/tests/e2e/support/server.ts` and the tar.gz built by the system `tar` in `frontend/tests/e2e/support/archivefile.ts`: entries at `xx/yy/<hash>.eml`, one name with a control character and one with U+202E. With the server running, reload until the messages are processed. The history drawer shows the entry path in full, Imported from with the label, and Archive with the archive file's name, with codes such as `U+202E`. Search finds a unique word. The download equals the entry

### Implementation for User Story 4

- [x] T045 [US4] Extend `internal/web/messages.go` to pass T041, and `internal/export/manifest.go` to pass T042
- [x] T046 [US4] Extend `frontend/src/lib/api.ts`, `frontend/src/lib/format/entry.ts`, `frontend/src/lib/components/EntryName.svelte`, `frontend/src/lib/components/HistoryDrawer.svelte`, and `frontend/src/lib/components/MessageHeader.svelte` to pass T043 and T044: the label in medium weight and `--text-1`, capped at half the width, then the entry path in regular weight and `--text-2`, cut in its middle. The drawer's entry name is the entry path in full, with Imported from and Archive through `UntrustedText`

**Checkpoint**: `mise run check` passes. SC-006 holds. US4's scenarios hold in Chromium.

---

## Phase 9: Polish & Cross-Cutting Concerns

**Purpose**: Plan step 8. Documents and measurements.

- [x] T047 [P] Write `docs/adr/0015-bulk-import-runs-as-a-host-command.md`
- [x] T048 [P] Add "Importing an archive file" to `docs/OPERATIONS.md`, and the `archive_import` history entry to its `manifest.json` section, as FR-026 lists
- [x] T049 [P] Update `README.md`'s status, and point the exclusions in `specs/001-import-browse-retrieve/spec.md` and `specs/004-export-selected-mail/spec.md` at this feature
- [x] T050 Run quickstart scenario 9, a 30,444-entry tar.gz, and scenario 10, the migration at 1,000,000 history entries, on a host with 4 cores and 8 GiB. Replace the two `measured` comments in [research.md](research.md) with the numbers. If the import is too slow to use, stop and plan batching as its own change
- [x] T051 Run the remaining quickstart scenarios by hand and record any difference from their expected output in the pull request
- [x] T052 Check every local link in the changed documents, and that the spec, plan, contracts, and operator guide agree on scope, words, and exit codes
- [x] T053 Fix two ways a hostile archive file could exhaust the host. `File.Check` in `internal/bulkimport/file.go` skips each entry with the tar reader's `Next` instead of reading it, which for a GNU sparse file meant up to 2^63 bytes of zeros. `Run` ignores sparse files, type `S` or with a `GNU.sparse.` PAX record, and keeps only the first 1,000 rejections, and `cmd/mailarkiv/import.go` ends the list with `…and N more.`. Tests build both sparse forms by hand as tar and tar.gz, import 1,000 and 1,001 empty entries, and check the report with 1,000 and 2,234 rejections

**Checkpoint**: `mise run check` passes. SC-011 and SC-012 have numbers in research.md, or a stated gap.

---

## Dependencies & Execution Order

### Phase Dependencies

- Phase 1 has no dependency. T003 lands as its own commit.
- Phase 2 depends on Phase 1's T001 only, and blocks every later phase.
- Phase 3 depends on Phase 2.
- Phases 4 to 7 depend on Phase 3. Phase 5 depends on Phase 4's T021. Phase 6 depends on Phase 5's T028, because stops and interrupts share the stop type.
- Phase 8 depends on Phase 3 for the command and on Phase 2 for the history kind. Its interface and manifest tasks, T041 to T046, can start right after Phase 2.
- Phase 9 depends on everything it documents and measures.

### User Story Dependencies

- US1 is the base. US2, US3, and US5 build on its command.
- US4 needs the history kind from Phase 2 and, for its process and browser tests, the command from Phase 3.

### Within Each Phase

- Tests first, watched failing. Then the implementation, then the checkpoint.
- In `cmd/mailarkiv/import_test.go`, tasks extend one file; run them in the order listed when they touch the same test helpers.

### Parallel Opportunities

- T004 to T007 touch four files and can run together.
- In Phase 4, T016 to T020 are separate test cases; T016 and T019 are separate files.
- T041 to T044 touch the web, export, and frontend packages and can run together, and beside Phases 4 to 7.
- T047 to T049 are separate documents.

## Parallel Examples

```text
Phase 2 tests:  T004 sqlitedb_test.go | T005 migrate_test.go | T006 snapshot_test.go | T007 archtest_test.go
Phase 8 tests:  T041 web | T042 export and exporttest | T043 Vitest | T044 Playwright
Phase 9 docs:   T047 ADR | T048 OPERATIONS.md | T049 README and earlier specs
```

## Implementation Strategy

1. Land the poll (Phase 1), then the migration and history kind (Phase 2).
2. Reach the walking skeleton (Phase 3): a plain tar in, four counts out.
3. Add formats and entries, then rejections and stops, then reruns and kills, then the safety rules, each ending at a passing `mise run check`.
4. Show the result in the running server, the interface, and the export (Phase 8), which can proceed beside steps 3 and 4 once Phase 2 is in.
5. Document and measure (Phase 9). If the 30,444-entry run is too slow, batching is a separate design.

## Notes

- The worst failures are a stored original that differs from its entry, an entry lost or doubled by a kill or rerun, and a damaged archive file that half-imports without saying so. Their checks come first in each phase.
- Process tests that need Linux, such as the ownership test, sit in `_linux_test.go` files.
