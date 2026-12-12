# Implementation Plan: Import an Archive File

**Branch**: `005-import-archive` | **Date**: 2026-12-11 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/005-import-archive/spec.md`

## Summary

The operator runs `mailarkiv import --data-dir DIR --source LABEL FILE` on the host. The command reads a tar, tar.gz, or ZIP file, recognized by its content, and stores each regular `.eml` entry through the same capture a browser import uses, with a history entry that holds the label, the archive file's name, and the entry path. It prints four counts, the first 1,000 rejected entries with their reasons, and a stop reason when it ends early, and exits 0, 3, 1, or 2. The worst failures are a stored original that differs from its entry, a kill or a rerun that leaves an entry missing or doubled, a damaged archive file that half-imports without saying so, and an entry name that becomes a file system path or a terminal command.

A new Go package, `bulkimport`, reads the archive file and maps each capture result to a count, a rejection, or a stop. `archive` gains `StoreArchiveEntry`, which runs the existing capture with a new history kind, `archive_import`, inserted with `ON CONFLICT DO NOTHING` on a new unique index on `(source_label, message_id)`. Migration 0004 rebuilds `source_observation` with three new columns. The command takes no lock and runs beside the server, as the `account` commands do. Processing, which woke only on captures in its own process, also looks for new messages every 5 seconds while idle. The web interface and the export manifest show the new kind. No dependency, setting, or `mise` task is added.

## Technical Context

**Language/Version**: Go 1.27.3 in `go.mod`, built with the 1.27.5 toolchain on the development host. TypeScript 6.0.3 and Svelte 5.57.3. The Rust search process doesn't change.

**Primary Dependencies**: None new. Go's `archive/tar`, `archive/zip`, `compress/gzip`, `os/signal`, and `unicode`. The process tests build archive files with the system `tar` and Go's writers.

**Storage**: Migration 0004 rebuilds `source_observation` with `source_label`, `archive_name`, and `entry_path`, a third `source_type`, and one new unique index. Originals are stored as before, under `blobs/` through `tmp/`. [data-model.md](data-model.md) has the details.

**Testing**: `go test -race` against real SQLite and real originals. Process tests run the built `mailarkiv` and its `faults` build, with and without a running server. Archive files are generated in the tests, never checked in. Vitest for the API parser and the entry names. Playwright in Chromium against the built binaries, with a `.tar.gz` built by the system `tar`.

**Target Platform**: Linux on amd64 and arm64, with macOS for development, as [ADR 0010](../../docs/adr/0010-platforms.md) decides. The command runs on the host or in the container through `docker compose exec`.

**Project Type**: Web service with an embedded single-page interface, and its command line.

**Performance Goals**: SC-011: a 30,444-entry `.tar.gz` imports in one run on a host with 4 cores and 8 GiB, with its time recorded. SC-006: an idle server starts processing an imported message within 5 seconds.

**Constraints**: Capture doesn't change: the 150,000,000-byte limit, the head check, and the fsync and commit order hold for every entry. No entry name is used as a path. The command never creates a data directory and never takes the server's lock. Logs and the status screen get no names and no content.

**Scale/Scope**: One new Go package, one new command, one migration, one new `archive` function, a 5-second poll in processing, one new history kind in the API, the interface, and the export manifest, one ADR, and an operator guide section.

## Constitution Check

*Gate result: passes before research and again after design. The exceptions are in [Complexity Tracking](#complexity-tracking). Version 1.0.0.*

| Principle | How this plan complies |
| --------- | ---------------------- |
| I. User value, YAGNI | Scope matches the issue's. The only option is the label, which the issue requires. No batching, no worker pool, no resume file: a rerun resumes through duplicates. The 5-second poll is a constant. `shorten` is copied from `collect` rather than shared, because a shared package for one 8-line function adds a boundary without a second use inside `bulkimport` |
| II. Modular architecture | `bulkimport` is a module above `archive`. It imports `archive`, `opstatus`, and `fault` only, owns no table, and only `cmd/mailarkiv` imports it. `archive` still owns `source_observation`. `archtest` gains the rules |
| III. Explicit contracts and failures | Rejection reasons, stop reasons, and exit codes are closed sets with fixed words in [contracts/cli.md](contracts/cli.md). Every capture result maps to exactly one count, rejection, or stop, and an unknown one panics. A damaged tar stops, never skips. The catalog refuses an archive import row without its three values. The snapshot refuses a name that isn't valid UTF-8. The export file contract gains the kind and the rule for unknown kinds |
| IV. Security and privacy | The command checks ownership as `account` does. Names are recorded, never used as paths. Links and devices are never followed or created. Every printed name is escaped. The log holds no names. Entry sizes in headers aren't trusted. No new dependency |
| V. Test according to risk | Failures are ranked below with a check at the lowest layer that catches each. Real catalog, originals, binaries, and server. The only doubles are the clock for progress and the fault points |
| VI. Small batches | The [delivery order](#delivery-order) starts with a walking skeleton from the command to a stored original with its history entry. The poll landed first as its own commit. The command is reachable while the feature is built; the exception is in Complexity Tracking |
| Governance | The spec defines scope. This plan names each check and its layer. [ADR 0015](../../docs/adr/0015-bulk-import-runs-as-a-host-command.md) records the host command, the missing lock, and the poll |

## Credible failures

Ranked by harm first, then likelihood. Numbers follow the design brief.

| # | Failure | Likelihood | Harm | Check | Layer |
| --- | ------- | ---------- | ---- | ----- | ----- |
| 1 | A stored original differs from its entry | Low | Critical | A round trip compares the SHA-256 of each entry, its stored original, and its download, for tar, tar.gz, and ZIP with stored and deflate entries, including an entry of exactly 150,000,000 bytes. A tar.gz with a wrong gzip checksum is refused before anything is stored. A ZIP entry with a wrong CRC is rejected and nothing of it is stored | Integration, process, end to end |
| 2 | A kill leaves an entry missing, stored twice, or without its history entry | Medium | Critical | The crash matrix runs the `faults` build with a kill at `before-temp-create`, `mid-temp-write`, `after-temp-fsync`, `after-rename`, `after-dir-fsync`, `before-commit`, and `after-commit` during the first entry, then reruns the normal build and checks every entry once, one history entry per message for the label, and counts that add up | Process |
| 3 | A rerun or a second import at once adds messages or history entries | Medium | High | A rerun reports 0 imported and N duplicates with unchanged message and history counts. `TestConcurrentArchiveEntries` races `StoreArchiveEntry` on the same bytes and label. A process test runs two imports of one file at once | Integration, process |
| 4 | A damaged or cut archive file half-imports without saying so | Medium | High | A tar.gz cut in a header, inside an entry, and before its gzip trailer; a wrong gzip checksum; a tar.gz that changes after its check; a plain tar cut inside an entry; a ZIP without its end; a ZIP with one damaged entry. Each ends with the specified stop, refusal, or rejection, counts, and exit code | Integration, process |
| 5 | An entry over the limit is stored, or read in full | Low | High | An entry of 150,000,001 bytes is rejected with at most 150,000,001 bytes read, with a ZIP header claiming less and a tar header claiming more. An entry of exactly 150,000,000 bytes is imported. `TestStoreArchiveEntrySizeLimit` covers the `archive` side | Integration |
| 6 | An entry name becomes a path, or a link is followed | Low | Critical | Entries named `../../x.eml` and `/abs/x.eml`, a symbolic link and a hard link named `.eml`, and a device: nothing appears outside `blobs/` and `tmp/`, links and devices count as ignored, and names are recorded as given. `TestStoreArchiveEntryHostilePaths` covers the `archive` side | Integration, process |
| 7 | A running server never processes or indexes the imported messages | High | High | `TestProcessingFindsAnotherProcessCapture` stores through a second catalog connection. A process test starts the server, imports, and waits for the list, processing, and a search hit without a restart. `archive-import.spec.ts` does the same in the browser | Integration, process, end to end |
| 8 | A server restart removes the temp file of the entry in progress, and the entry vanishes | Low | High | `TestStoreArchiveEntryTempFileRemoved` removes the temp file mid-entry and expects `storage_write_failed`. A rerun stores the entry | Integration |
| 9 | The command runs as root or another user and leaves files the server can't read | Medium | High | `checkOwner` is unit tested already. A process test with a data directory owned by another user, where the test can create one, expects the refusal and no change. The wiring is checked by review | Unit, process, review |
| 10 | An entry name rewrites the operator's terminal | Low | Medium | A unit test of the escaping covers C0, DEL, C1, each bidirectional character, U+2028, U+2029, `\`, and U+FFFD. A process test imports names with ESC, CR, U+202E, and `\` and reads the output bytes | Unit, process |
| 11 | Names or mail reach the server log or the status screen | Medium | High | `TestNoMarkersInLogOrStatus` gains an import with markers in the label, the archive file's name, entry paths, and content while the server runs. The server's stderr and `/api/status` hold no marker. The command's stderr holds no content marker | Process |
| 12 | A wrong exit code or wrong counts | Medium | Medium | Process tests for exit 0, 3, 1 after a stop, 1 after a refusal, and 2, each with the expected output | Process |
| 13 | A format is misdetected | Medium | Medium | tar, tar.gz, ZIP with deflate and stored entries, an empty ZIP, MailArkiv's own export ZIP, a gzip of one `.eml`, random bytes, an empty file, and a folder, each with a misleading name | Integration |
| 14 | The migration loses or renumbers history | Low | Critical | `TestMigrateVersion3Catalog` migrates a catalog with both earlier kinds and checks IDs, each message's latest entry, the indexes, and `PRAGMA foreign_key_check`. `TestObservationColumnsMatchTheirType` and `TestSourceTypeAcceptsImportCollectionAndArchiveImport` check each constraint | Integration |
| 15 | The new kind breaks the interface or the export | Medium | High | Vitest for the parser and the names. `internal/web/archive_import_test.go` for the JSON. The manifest test compares the manifest with the history drawer's answer. `archive-import.spec.ts` | Unit, integration, end to end |
| 16 | 30,444 entries take too long to be usable | Medium | Medium | Quickstart scenario 9 imports a synthetic 30,444-entry `.tar.gz` and records the time and the rate in [research.md](research.md#commits-per-entry) | Manual |

## Required checks

The commands in `AGENTS.md` stay. No task, tool, or dependency is added.

| Command | Runs for this feature | Layer |
| ------- | --------------------- | ----- |
| `mise run lint` | Unchanged | Static |
| `mise run typecheck` | Unchanged | Static |
| `mise run audit` | Unchanged; no dependency is added | Static, needs network |
| `mise run search:test` | Unchanged; the search process doesn't change | Unit, integration |
| `mise run server:test` | `bulkimport` with real archive files and a real archive. `StoreArchiveEntry`, migration 0004 and its constraints, the snapshot, the web JSON, the manifest, the poll, and `archtest`. Process tests of the command: exit codes, output, escaping, crash matrix, rerun, two at once, beside a server, and markers | Unit, integration, process |
| `mise run frontend:test` | The `archive_import` parser cases and the entry names | Unit |
| `mise run test:e2e` | `archive-import.spec.ts` | End to end |
| `mise run test` | The four test tasks | |
| `mise run check` | `lint`, `typecheck`, `test`, `audit`. CI gates on this | |

The process tests that read `/proc` or need a second user sit in `_linux_test.go` files, as [ADR 0010](../../docs/adr/0010-platforms.md) requires. This planning change adds documents only. Per `AGENTS.md`, its check is a review against the constitution and of local links.

## Project Structure

### Documentation (this feature)

```text
specs/005-import-archive/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── cli.md
│   ├── http-api.md
│   └── export-file.md
├── checklists/requirements.md
└── tasks.md
```

### Source Code (repository root)

```text
cmd/mailarkiv/
├── main.go              # The import command in the usage text and the dispatch
└── import.go            # New. Flags, refusals, signals, the report, the stop lines, escaping
                         # Process tests: exit codes, crash matrix, beside a server, markers
internal/
├── bulkimport/          # New. Format detection, entries, names, labels, counts, rejections, stops
├── archive/             # StoreArchiveEntry, ArchiveImportEntry in history and snapshot
├── sqlitedb/migrations/ # 0004_archive_import.sql
├── processing/          # The 5-second poll while idle (landed first)
├── web/                 # archive_import in the history entry JSON
├── export/              # archive_import in the manifest
├── exporttest/          # The manifest check knows the new kind
└── archtest/            # bulkimport's imports
frontend/src/lib/
├── api.ts               # ArchiveImportObservation
├── format/entry.ts      # The label and the entry path as a name
└── components/          # EntryName, HistoryDrawer, MessageHeader
frontend/tests/e2e/      # archive-import.spec.ts; support/server.ts runs the command,
                         # support/archivefile.ts builds the .tar.gz
docs/OPERATIONS.md, docs/adr/0015-bulk-import-runs-as-a-host-command.md, README.md
```

**Structure Decision**: The same Go module and frontend package. Allowed imports change as follows, and `archtest` enforces them:

- `bulkimport` uses `archive`, `opstatus`, and `fault`. `opstatus` names the capture failures it maps to stops.
- `cmd/mailarkiv` adds `bulkimport`. No other module imports it.
- `archive`, `collect`, `web`, `export`, and `processing` keep their imports.

`tableOwners` doesn't change: `archive` owns `source_observation`.

## Delivery order

Each step ends in behavior that tests can check. The feature merges to `main` as one pull request, as Slice 4 did, with `mise run check` passing.

| Step | Delivers | Verified by |
| ---- | -------- | ----------- |
| 0. Poll | Processing looks for new messages every 5 seconds while idle. Landed as its own commit before the feature | `TestProcessingFindsAnotherProcessCapture`. Risk 7, server side |
| 1. Walking skeleton | Migration 0004. `StoreArchiveEntry` with the new history kind and its unique index. `bulkimport` reading a plain tar of regular `.eml` files. The command with its flags, the four counts, and exit 0. `archtest` | US1 scenario 1 on a plain tar. Round trip of risk 1 for tar. Risk 14 |
| 2. Formats and entries | tar.gz and ZIP detection by content, the two refusals, folders, links, devices, other names ignored, `.EML`, names recorded and shortened, the size limit | US1 scenarios 4 to 8. US5 scenarios 1, 2. Risks 1, 5, 6, 13 |
| 3. Rejections and stops | Every rejection and stop reason, the report's list, the stop lines, exit codes 3 and 1, the tar.gz check before storing, ZIP entry damage, progress every 10 seconds | US2. Risks 4, 12 |
| 4. Crash and rerun | Signals, the entry in progress finishing, the crash matrix, reruns, two imports at once, the temp file removed by a server start | US3. Risks 2, 3, 8 |
| 5. Safety | Ownership refusal, the label rules, escaping, the marker test | US5 scenarios 3 to 6. Risks 9 to 11 |
| 6. Beside the server | The process test with a running server: list, processing, search without a restart | US4 scenarios 1, 5. Risk 7 |
| 7. History and export | `archive_import` in the API, the parser, row and header names, the history drawer, and the manifest. `archive-import.spec.ts` | US4 scenarios 2 to 4. Risk 15 |
| 8. Completion | ADR 0015, the operator guide section, the README, the export file contract's rule for unknown kinds, quickstart scenario 9 with the numbers in [research.md](research.md) | SC-011, SC-012. FR-026. Risk 16 |

## Changes to other documents

| Document | Change | When |
| -------- | ------ | ---- |
| `docs/adr/0015-bulk-import-runs-as-a-host-command.md` (new) | The command runs on the host beside the server, without the lock. Its consequences across processes, the 5-second poll, and the rejected upload | Step 1 |
| `docs/OPERATIONS.md` | A section "Importing an archive file": the command, who runs it, the container, formats, entries, labels, the report, every reason's words, exit codes, the running server, reruns, kills, temp files, MailArkiv's own export, and the known limits. The manifest's history entries gain `archive_import`. Storage and "What this version doesn't promise" | Step 8 |
| `specs/004-export-selected-mail/contracts/export-file.md` | Owned by Slice 4 and unchanged. This feature's [contracts/export-file.md](contracts/export-file.md) records the new kind and the rule that readers skip kinds they don't know | Step 7 |
| `docs/adr/0012-export-file-format.md` | Its version rule covers unknown fields. A sentence that readers also skip history entries of a kind they don't know would make the rule whole. Owned outside this feature's documents | Step 8, by the lead |
| `specs/001-import-browse-retrieve/spec.md`, `specs/004-export-selected-mail/spec.md` | The exclusions "Importing several `.eml` files at once" and "Importing an export, or several `.eml` files, in one step" point at this feature | Step 8 |
| `README.md` | Status names the archive file import | Step 8 |
| `.specify/feature.json` | Points at this feature | Step 0 |

`docs/ARCHITECTURE.md` and `docs/PRODUCT.md` don't change. The architecture's source adapters and its crash rule cover the command as written.

## Remaining risks

- A tar.gz is read twice: once to check it, once to import it. The check took 3.7 s of the 141 s measured run. A tar.gz that changes between the two reads stops at its end with entries from the changed bytes already stored. Tar has no checksum over entry data, so a plain tar with flipped bits stores them without a word. ZIP checks a CRC per entry.
- A plain tar cut exactly where an entry begins reads as complete.
- An empty tar, holding only its end blocks, and a tar from before POSIX are refused as not a tar file.
- The command's capture failures go to its own stderr, not to the server's status screen.
- A server that listed an unreferenced original at its start keeps listing it until its next restart, even after the import uses it. An original that the import restores for a message the server skipped as missing waits for the server's next restart to be processed. [ADR 0015](../../docs/adr/0015-bulk-import-runs-as-a-host-command.md) records both.
- An import from a newer MailArkiv than the running server updates the catalog's tables under it, as an upgrade's first `serve` would. The operator guide says to run the same version.
- Each process waits up to SQLite's 5-second busy timeout for the other's write. A server write held longer would stop the import with a catalog stop reason; running it again continues. Capture's and processing's transactions are short, so no test forces this.
- The process test refuses a data directory that another user owns. Root's own case, a directory that a user owns, runs only where the tests run as root, which CI and `linux:check` don't. `checkOwner` has unit tests for root.
- Each entry is committed and flushed before the next. The measured 30,444-entry run took 141 s, so batching isn't needed; if a larger archive ever needs it, batching needs its own design for the crash rules.
- Only Chromium shows the history entry in tests, as in earlier slices.
- As in earlier slices, no check cuts power.

## Complexity Tracking

| Rule | Present need | Alternative rejected |
| ---- | ------------ | -------------------- |
| I: a second way to do something needs an ADR and a plan to converge | Processing has two wake-ups: the signal from a capture in its own process, and the 5-second poll for captures by another process. ADR 0015 records why. They don't converge: the poll alone would delay a browser import's processing by up to 5 seconds, and the signal can't cross processes | File system notifications, which need a dependency or Linux-only code. A socket or signal from the command to the server, which adds an interface and fails when no server runs. `PRAGMA data_version`, which is per connection while the reader is a pool |
| VI: isolate unreleased behavior | The owner confirmed on 2026-11-13 that MailArkiv is a greenfield application with no users. The command is reachable while the feature is built | A hidden command adds a code path to test without protecting any current user. Keep the required checks and deliver in small steps |

The VI exception is the fifth in a row; Slices 1 to 4 recorded it too. As Slice 4's plan says, an amendment is the owner's decision.

Adding `archive_import` to the export manifest without raising `format_version` isn't an exception. No release has shipped, the only reader in this repository, `exporttest`, changes in the same step, and the contract now says that readers skip kinds they don't know.
