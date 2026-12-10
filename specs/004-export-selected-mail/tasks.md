---

description: "Task list for Slice 4: export selected mail"
---

# Tasks: Export Selected Mail

**Input**: Design documents from `specs/004-export-selected-mail/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/http-api.md](contracts/http-api.md), [contracts/export-file.md](contracts/export-file.md), [quickstart.md](quickstart.md)

**Tests**: Included. Each story has an independent test, SC-001 to SC-011 need checks, and the plan names a check and a layer for each of its 17 credible failures.

**Organization**: Phases follow the plan's [delivery order](plan.md#delivery-order). All four stories are required before this slice is done.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: The user story the task serves (US1 to US4)

## Rules for every task

- Read [the constitution](../../.specify/memory/constitution.md) and [AGENTS.md](../../AGENTS.md) first. Read [frontend/DESIGN.md](../../frontend/DESIGN.md) before touching a screen.
- Work on branch `004-export-selected-mail`. Open a pull request at each checkpoint, and merge it when CI passes.
- `main` stays buildable and checked. Selection and Export are reachable while the slice is built; see the [greenfield exception](plan.md#complexity-tracking).
- Write each phase's test tasks first and watch them fail. Expected values come from the spec, the data model, or a contract, never from running the code (constitution V).
- Run `mise run check` at each checkpoint. It must exit 0 before the next phase starts.
- Use real SQLite, real originals, real sessions, the real search process, and the test IMAP server. Use doubles only for the clock and for the network between browser and server: a `Conn` that records, pauses, or fails writes, a client that closes early, and the `exportgate` proxy. Never skip a test or add a retry.
- Exports only read the catalog and the originals. No task adds a migration, a table, or a dependency.
- Every complete export a Go test makes goes through `exporttest.Check` (T012), which extracts it with `unzip` and `bsdtar` and runs `sha256sum -c` and `shasum -a 256 -c`. Every cut file goes through `exporttest.CheckCut`.
- Tests that wait for one of the 60-second windows run inside `testing/synctest`, in package `export`, so they wait on the bubble's clock. Process and end-to-end tests can't shorten them.
- Fixtures hold synthetic mail only. Addresses use `example.test`. Leak tests use marker strings such as `MARKER-EXP-4c1a`.
- Mail content, names, and search words never reach the log or the status screen. Message IDs and search words never appear in a request address.
- Go tests send the session cookie by hand, as in earlier slices.
- Code comments never cite spec, plan, or task IDs (AGENTS.md).
- "Extend" means add to a file that exists or that an earlier task created. "Change" means the specified behavior changed. Say so in the commit message.

## How this list relates to the plan

| Phase | Plan step | Finishes | Shown by |
| ----- | --------- | -------- | -------- |
| 1 Setup | Part of 1 | `unzip` and `bsdtar` in setup, CI, the Linux container, and `AGENTS.md`. ADRs 0011 and 0012. `ARCHITECTURE.md` | `mise run check`, link check |
| 2 Foundational | Part of 1 | `Session.Key`, `SessionActive`, CRC-32 in `OpenVerified`, module rules, the ZIP check helper | `internal/identity` and `internal/archive` tests, `archtest` |
| 3 US1 | 1 Walking skeleton | US1 scenarios 2 to 4. The POST's parse rules | `TestExportRoundTrip` on the plain samples, `TestFileClaim`, `export.spec.ts` |
| 4 US1 | 2 Manifest | US1 scenarios 5 to 8 and 12 | `TestManifestHistory` (SC-002), `TestExportRoundTrip` (SC-001, SC-003) |
| 5 US1 | 3 Selection, part 1 | US1 scenarios 1, 9 to 11 | `selection.test.ts`, `selection.spec.ts` |
| 6 US4 | 3 Selection, part 2 | US4 | `TestSelectAll` |
| 7 US2 | 4 Incomplete and stopped | US2. The cut matrix | `TestCutFileHasNoManifest`, `export-cut.spec.ts` (SC-005, SC-006) |
| 8 US3 | 5 Access | US3 | `TestExportAccess`, `access.spec.ts` (SC-004) |
| 9 Scale | 6 Scale | FR-013. Memory and timing | `TestZip64Layout`, `TestExportStreams`, quickstart 9 and 10 (SC-007, SC-008, SC-011) |
| 10 Polish | 7 Completion | FR-027, FR-028, the README | `TestNoMarkersInLogOrStatus` (SC-009), `screens.spec.ts` (SC-010) |

US1 spans Phases 3 to 5, because the plan proves the path from a row to a checked ZIP file before it adds history and selection across pages.

Writing these tasks against the code at commit `a2d1237` exposed places where the plan's wording doesn't hold. T002 records them.

| Change | Why |
| ------ | --- |
| CI installs `unzip` and `libarchive-tools` in the one install step every part runs, not only in `server` and `e2e`. `dev/linux/Dockerfile` installs them too | `.github/workflows/check.yml` has a single install step for its matrix. `mise run linux:check` runs in that container, and the plan didn't list it |
| A new test-support package, `internal/exporttest`, holds the ZIP checks | Tests in `internal/export`, `internal/web`, and `cmd/mailarkiv` all check export files. `internal/imaptest` sets the pattern. `archtest` keeps it out of every non-test file |
| The POST's body rules and `TestExportRequestRefused` land in Phase 3, not step 5 | The body is the trust boundary, parsed once (constitution III). A looser parser shouldn't ship even for one step. Phase 8 keeps the session, cross-site, and frame cases |
| `export` owns the 60-second no-progress deadline as `export.NoProgress` and moves the write deadline itself. `web` keeps `transferStall` for imports and single downloads | `Stop` sets the deadline to now. If `web` moved it before each write, the next write could move it back. `export` can't import `web`'s constant |
| `Stop` also ends exports that are still Waiting, as Stopped with `server_stopped`, and it logs each end line itself | FR-026 needs an end line for every export. A run blocked in a write or a fault point may never return to log one |
| A POST naming an unknown message is refused without a log line, like a body that breaks the syntax rules | The data model's `reason` has no word for it, and no export started |
| `TestExportStreams` measures the peak heap in use during the run, not the bytes allocated | Hashing each original allocates a 32 KB copy buffer, so 2,000 originals allocate about 64 MB in total while the heap in use stays flat. SC-007 bounds memory in use |
| The session column of the cut matrix runs in package `export` with a `Conn` that pauses at a byte offset | Over a real socket, a few KB of `SHA256SUMS` fit in the kernel's buffers, so a sign-out "while `SHA256SUMS` is written" can't be timed |
| The connection-drop column shrinks the socket buffers to 8 KiB on both ends | Otherwise the kernel absorbs the end of a small file and the server sees no failed write |
| `export-cut.spec.ts` checks Chromium's download failure and the toast. Partial files are checked in Go | Playwright gives no file for a failed download |
| The end-to-end case for Not started answers the page's poll with a `not_started` state through `page.route` | The server's 60-second timer can't be shortened in the built binary. `TestNotStartedAfter60s` checks the server |
| `web` holds the select-all limit in an unexported field, which `TestSelectAll` lowers to 3 | Package `web`'s tests can set it, and a route test with 10,001 messages would take minutes |
| `docs/ARCHITECTURE.md` links ADRs 0011 and 0012 from rule 11 instead of adding them to an ADR list | It has no general list of ADRs. Its one list names the ADRs of adopted dependencies, and ADRs 0008 to 0010 aren't in any list |
| No progress and Not started at 60 seconds are checked by `TestExportStalls` and `TestNotStartedAfter60s` in package `export`, not by `TestExportFailureEvents` and `TestExportLogLines` in `web` | Both wait out 60 seconds, which only `testing/synctest` in package `export` can fake. Each checks the end line and that no failure event is recorded |
| `export-before-entry` runs before every entry but the first | A cut before the first entry leaves an empty file, which `bsdtar` opens without an error. The cut matrix's row is "Between entries" |
| A file cut inside the central directory passes `bsdtar -tf`, so `exporttest.CheckCut` requires only Go's reader and `unzip -t` to refuse it. The plan, research, and ADR 0012 now say so | `bsdtar` 3.8.5 reads entries from their local headers and stops at the central directory, so it lists and extracts every entry and the whole manifest. `unzip` and Go's reader need the end records |
| `export-cut.spec.ts` and `export-state.spec.ts` export as many 2,000,000-byte messages as the host's largest receive and send buffers hold, plus two, not four | On loopback the kernel took about 10 MB of an answer the gate had paused, so four messages finished as Sent before any cause. The count comes from `/proc/sys/net/ipv4/tcp_rmem` and `tcp_wmem`, as in `TestShutdownStopsExport` |
| The export gate pauses an answer at a byte count and doesn't pace it | Every case needs MailArkiv blocked partway. A paced answer lets MailArkiv finish into the socket buffers, so it shows nothing a pause doesn't |
| After a sign-out in another tab, the first tab shows Stopped after its next sign-in | Its polls get 401 once the session ends, so it opens sign-in and keeps the export. Any signed-in administrator may read an export by ID |

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: The branch, the tools the tests need, and the documents step 1 changes.

- [X] T001 Create branch `004-export-selected-mail` from `main`. Commit `specs/004-export-selected-mail/` as `docs(spec): add Slice 4 spec, plan, and tasks`
- [X] T002 [P] Record the changes from "How this list relates to the plan" in `specs/004-export-selected-mail/plan.md`: the Required checks paragraph on CI's install step and `dev/linux/Dockerfile`, `internal/exporttest/` in the project structure and import rules, the POST's rules and `TestExportRequestRefused` in step 1, `Stop` ending Waiting exports, risk 8's measure, and the cut matrix's session and connection-drop columns. In `specs/004-export-selected-mail/data-model.md`, add Waiting ──shutdown──▶ Stopped to the state diagram, say the no-progress bound is `export.NoProgress`, and say a POST with an unknown ID isn't logged
- [X] T003 [P] Change `[tasks.setup]` in `mise.toml`: on Linux, after the `musl-gcc` check, stop with `Install unzip and bsdtar: sudo apt-get install unzip libarchive-tools` when `command -v unzip` or `command -v bsdtar` fails. `bsdtar` is missing on the current development host. When setup stops there, ask the user to run that command in their own terminal, and never ask for a password
- [X] T004 [P] Change `.github/workflows/check.yml`: the install step adds `unzip libarchive-tools` and is named "Install strace, musl-tools, unzip, and bsdtar". Change `dev/linux/Dockerfile` to install `unzip` and `libarchive-tools` beside `musl-tools`, and update its comment on CI's packages
- [X] T005 [P] Change `AGENTS.md`: on Linux, `mise run setup` also needs `unzip` and `bsdtar` (`sudo apt-get install unzip libarchive-tools`) and stops with that hint. The `server:test` row needs `unzip` and `bsdtar` besides `strace`, and the `test:e2e` row needs `unzip`. The CI paragraph says each part also installs `unzip` and `libarchive-tools`
- [X] T006 [P] Write `docs/adr/0011-exports-use-the-browser-download.md` in the style of `docs/adr/0009-parse-worker-processes.md`, from [research.md](research.md#a-second-way-to-download). Exports go to the browser's own download through a POST that checks and a single-use file address; one original and one attachment keep Slice 1's in-page download. The rule: a single file of at most 150,000,000 bytes goes through the page; an export goes to the browser. The plan to converge: a later structural change moves single downloads onto the check and the browser download, then removes the in-page buffer. Name the rejected alternatives: a form POST into the download, a `Blob` in the page, a service worker, and the File System Access API
- [X] T007 [P] Write `docs/adr/0012-export-file-format.md` from [research.md](research.md#zip-file) and [the export file contract](contracts/export-file.md): stored entries written with `CreateRaw`, CRC-32 and sizes in every local header and no data descriptors, names from content hashes, `SHA256SUMS`, `manifest.json` last, JSON with `format_version` 1, and the rule that a change keeps every version 1 field readable or raises the version. Rejected: Deflate, `CreateHeader` with data descriptors, CSV, mbox, and a trailing marker entry
- [X] T008 [P] Change `docs/ARCHITECTURE.md`: rule 11 says entries are stored, named by content hash, with `manifest.json` last, and links ADRs 0011 and 0012

**Checkpoint**: `mise run check` passes, locally and in CI. Check local links, and that the plan, the data model, and this list agree, as `AGENTS.md` requires for documentation changes.

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: The session key, the CRC-32 that every ZIP header needs, the module rules, and the ZIP checks every test uses.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests for Phase 2

> **NOTE: Write these tests first, and ensure they fail before implementation.**

- [X] T009 [P] Extend `internal/identity/session_test.go`: `LookupSession` sets `Session.Key` to the SHA-256 of the token. `SessionActive(ctx, key)` is true for a live session. It is false after `SignOut`, after `SetPassword` for the session's account, once the injected clock reaches the session's expiry, and for a key with no row
- [X] T010 [P] Write `internal/archive/retrieve_test.go`: for each of seven synthetic samples (valid mail, broken MIME, non-UTF-8 text, no `Message-ID`, mixed line endings, NUL bytes, no final line break) and one generated original of 3,000,000 bytes, `OpenVerified` returns `CRC32` equal to `crc32.ChecksumIEEE` of the input, with `File` at offset 0 and reading back the same bytes
- [X] T011 [P] Extend `internal/archtest/archtest_test.go`
  - Imports, from [the plan](plan.md#project-structure): `internal/export` uses `internal/archive`, `internal/collect`, `internal/identity`, and `internal/fault`. `internal/web` and `cmd/mailarkiv` add `internal/export`. `internal/exporttest` imports no module
  - No other module imports `internal/export`, and no non-test file imports `internal/exporttest`. `tableOwners` doesn't change, and `internal/export` writes no table
  - Add one bad in-memory source per new rule, including `internal/archive` → `internal/export`, `internal/collect` → `internal/export`, `internal/export` → `internal/web`, `internal/export` → `internal/sqlitedb`, and `internal/web` → `internal/exporttest`, so the checker can't pass on an empty tree

### Test support for Phase 2

- [X] T012 [P] Write `internal/exporttest/exporttest.go`, standard library only
  - `Check(t, file []byte) Result`: write the file to `t.TempDir()`, extract it with `unzip -q` into one folder and with `bsdtar -xf` into another, and run `sha256sum -c SHA256SUMS` and `shasum -a 256 -c SHA256SUMS` in each. When no `.eml` was exported, check that `SHA256SUMS` is empty instead. Both extractions must hold the same bytes
  - Read the file with `archive/zip` and check the layout in [the contract](contracts/export-file.md#layout): `messages/<sha256>.eml` entries, then `SHA256SUMS`, then `manifest.json`; at most 10,002 entries; ASCII names; no directory entries; method 0; flag bit 3 clear; the creator is MS-DOS with no Unix mode. Walk the local headers from offset 0 and check that each holds the entry's CRC-32 and both sizes, so a streaming reader needs nothing else
  - Decode `manifest.json` strictly into a typed `Manifest` with every version 1 field in the contract, and check: every `.eml`'s SHA-256 equals its name, its `SHA256SUMS` line, and its manifest entry's `sha256` and `path`; `SHA256SUMS` lists exactly the `.eml` entries, in order; `counts` agree with the entries; `result` is `complete` exactly when `left_out` is 0. Return the entries' bytes in order and the manifest
  - `CheckCut(t, partial []byte) CutResult`: `unzip -t` exits non-zero, `bsdtar -tf` fails, and `zip.NewReader` returns an error. Walk the local headers from offset 0 and report the complete entries and whether a complete `manifest.json` is among them
  - When `unzip` or `bsdtar` is missing, fail with "install unzip and bsdtar: sudo apt-get install unzip libarchive-tools"

### Implementation for Phase 2

- [X] T013 Add `SessionKey` (`[32]byte`, "the SHA-256 of a session's token, which is the `session` table's key"), `Session.Key` set by `LookupSession`, and `SessionActive(ctx, key)` to `internal/identity/identity.go` and `internal/identity/session.go`, to pass T009. `SessionActive` reads the row and its expiry with the injected clock on the reader pool, as `LookupSession` does, and changes nothing
- [X] T014 Change `openMatching` in `internal/archive/retrieve.go` to feed SHA-256 and CRC-32 through one `io.MultiWriter`, and add `CRC32 uint32` to `Original`, to pass T010

**Checkpoint**: `mise run check` passes. Single downloads behave as before, and `archtest` knows `export` and `exporttest`.

---

## Phase 3: User Story 1 - Export selected messages (Priority: P1) 🎯 MVP

**Goal**: The walking skeleton, plan step 1. A row control on the current page, a bar with the count, size, and Export, a POST that checks the selection, a hidden `<a download>` click, a file of stored entries with `SHA256SUMS` and a manifest with every top-level field and entries without history, and a toast that polls through Sending to Sent. This phase finishes US1 scenarios 2 to 4. Phases 4 and 5 finish US1.

**Independent Test**: Import the seven round-trip samples, select three rows on page 1, and press Export. The browser saves `mailarkiv-export-<time>.zip` without leaving the page. `unzip` gives `messages/` with three files named by content hash, each with the input's bytes, and `sha256sum -c SHA256SUMS` passes. The toast shows Sent with 3 messages.

### Tests for User Story 1

> **NOTE: Write these tests first, and ensure they fail before implementation.**

- [X] T015 [P] [US1] Write `internal/archive/snapshot_test.go` with real SQLite and originals
  - `Snapshot(ctx, ids)` returns one `Item` per ID with `MessageID`, `ContentHash`, `Size`, and `FirstArchivedAt`, sorted into list order (list date, then first archive time, then ID, all newest first) whatever order the IDs came in. Set `list_date` through SQL in the test
  - IDs that name no message give `*UnknownMessagesError` listing them in the order given. 10,000 IDs, of which 9,997 are unknown, give an error listing 9,997, which shows the IDs travel as one JSON array and not as one placeholder each
  - `CheckStored(ctx, items)` returns nothing when every original exists with its recorded size. A removed file gives `stored_original_missing`, and a file with one byte appended gives `stored_original_damaged`, in list order. It never reads a whole file
- [X] T016 [P] [US1] Write `internal/export/zip_test.go` for the writer alone, with entries built in the test: every property in [the contract's ZIP table](contracts/export-file.md#zip-properties). Each entry's modified time is the export's start time, in the MS-DOS field and the extended timestamp field. `SHA256SUMS` is one `<hash>  messages/<hash>.eml\n` line per exported entry, in order, with no byte order mark. `manifest.json` is indented with two spaces, ends in a line feed, keeps `<`, `>`, and `&` unescaped, and writes times as `2026-12-06T14:03:22.418Z`
- [X] T017 [P] [US1] Write `internal/export/export_test.go` with real SQLite, originals, identity, and `collect.Labeler`, the injected clock, and a recording `Conn` as the network's double
  - `TestBounds` asserts the production values: `MaxMessages` 10,000, `FileWindow` 60 s, `NoProgress` 60 s, `KeptFinished` 1,000, and `MaxBody` 256 KiB
  - `Start` returns a record in `waiting` whose ID is 22 characters of unpadded base64url from 16 random bytes, never repeated over 1,000 starts. `StartedAt` is the injected clock's time in UTC, cut to milliseconds. The file name is `mailarkiv-export-<YYYYMMDD>T<HHMMSS>Z.zip` from it
  - `Claim` succeeds once for the starting session's key within 60 s. A second claim, another session's key, an unknown ID, and a claim at 60 s all fail with the same error
  - `Send` on a claimed export writes a file that passes `exporttest.Check`, with the entries in list order and each `.eml` equal to its stored original. The state passes through `sending` to `sent`, with `done` and `exported` equal to `selected`, and `bytes_sent` equal to the file's length. The manifest has every top-level field in [the contract](contracts/export-file.md#top-level), with `exported_by` the starting account's address
- [X] T018 [P] [US1] Write `internal/web/exports_test.go` with the real handler, following `internal/web/download_test.go`
  - `TestExportRequestRefused`: for each body in [the contract](contracts/http-api.md#post-apiexports), the answer and no record. Checks in this order: a body that isn't one JSON object with only `message_ids` gives 400 `invalid_fields`; `message_ids` missing or not a list gives `bad_message_id`; an empty list gives `no_messages`; 10,001 entries give `too_many_messages`; an entry that is a string, negative, zero, a fraction, written with an exponent, a sign, or a leading zero, or past 2^63−1 gives `bad_message_id`; a repeat gives `repeated_message_id`; an ID that names no message gives 409 `unknown_message`; a body over 256 KiB is refused as `decodeBody` refuses one on other routes. None of them logs a line
  - `TestStartExport`: 201 with the body in the contract, `file_address` `/api/exports/{id}/file`, and `state` `waiting`. `GET /api/exports/{id}` answers the same record, and 404 `not_found` for an unknown or malformed ID
  - `TestFileClaim`: the starting session gets 200 once. A second request, another administrator's session, and a request after 60 s get 404 `not_found`. `Sec-Fetch-Site` of `cross-site`, `same-site`, or `none` gets 403 `cross_origin` and leaves the export claimable. No refusal has `Content-Disposition` or a byte of mail or manifest
  - `TestFileHeaders`: `Content-Type` `application/zip`, `Content-Disposition` `attachment; filename="mailarkiv-export-<time>.zip"`, no `Content-Length`, chunked transfer, `Cache-Control` `no-store`, the global `Content-Security-Policy` with `frame-ancestors 'none'`, and no `Accept-Ranges`. A `Range` header changes nothing
- [X] T019 [P] [US1] Write `TestExportRoundTrip` in `internal/web/exports_roundtrip_test.go`: import the seven `roundTripSamples` through `POST /api/imports`, export them all, and run `exporttest.Check`. Each `.eml` equals its input byte for byte
- [X] T020 [P] [US1] Write `frontend/src/lib/export/start.test.ts` and `frontend/src/lib/export/poll.test.ts`, and extend `frontend/src/lib/api.test.ts`
  - `parseExport` accepts the 201 body and refuses an unknown `state` or `reason`, as `parseFailure` refuses an unknown category
  - `startExport` answers `started`, `refused` with the 400 or 409 code, `session_ended` on 401, and `unavailable` for an answer without the `MailArkiv-Response` marker. On `started` it clicks one hidden `<a download>` whose `href` is `file_address`, then removes it
  - The poller reads `GET /api/exports/{id}` every second while the state is `waiting` or `sending`, stops at a final state, and reports each state it reads
- [X] T021 [P] [US1] Write `frontend/tests/e2e/export.spec.ts`: import the round-trip samples, select three rows on page 1, press Export, and take the download from `page.waitForEvent("download")`. The page's address doesn't change. `suggestedFilename()` matches `mailarkiv-export-\d{8}T\d{6}Z\.zip`. Extracted with `unzip`, the file holds three `.eml` files equal to their inputs, and `sha256sum -c SHA256SUMS` passes. The toast shows Sending, then Sent with 3 messages and the file's size

### Implementation for User Story 1

- [X] T022 [US1] Write `internal/archive/snapshot.go` to pass T015: `Item`, `Snapshot`, `UnknownMessagesError`, `Unavailable`, and `CheckStored` without failure events. `Snapshot` reads in one read transaction through `sqlitedb.InTx`, passing the IDs as one JSON array to `json_each` and ordering by `list_date DESC, first_archived_at DESC, id DESC`
- [X] T023 [P] [US1] Write `internal/export/zip.go` to pass T016: each entry through `zip.Writer.CreateRaw` with `Method: zip.Store`, the CRC-32, both sizes, `Modified` set to the start time in UTC, flag bit 3 clear, and no call to `SetMode`. `SHA256SUMS` and `manifest.json` are built in memory first, so their CRC-32 and sizes are known
- [X] T024 [US1] Write `internal/export/manifest.go` to pass T016 and T017: the version 1 types from [the contract](contracts/export-file.md#manifestjson), encoded with `SetEscapeHTML(false)` and two-space indentation. In this phase every entry's `history` is an empty list, and `mailarkiv_version` is a placeholder that T040 replaces
- [X] T025 [US1] Write `internal/export/export.go` and `internal/export/run.go` to pass T017
  - A package comment says what `export` owns. `Config` holds `Archive`, `Labels`, `Identity`, `Logger`, and `Now`. The bounds are constants
  - `State`, `StopReason`, `NotStartedReason`, and `LeftOutReason` are closed sets with private fields, as `archive.Outcome` is, and their wire words come from [the HTTP contract](contracts/http-api.md#words-on-the-wire)
  - The `Export` record has every field in [the data model](data-model.md#export): `ID` ("16 random bytes from `crypto/rand` in unpadded base64url. Never reused"), `AccountID`, `AccountEmail` ("for the manifest only. Never logged"), `SessionKey`, `StartedAt` ("time, UTC, milliseconds"), `Items` ("1 to 10,000"), `State`, `Done`, `Exported`, `LeftOut`, `BytesSent`, and `Reason` ("Set only in Stopped and Not started"). A mutex guards it, and `View` returns a copy for the state route
  - `Start(ctx, session, ids)` runs `Snapshot`, then `CheckStored`, and returns `*UnknownMessagesError` or `*UnavailableError` with the snapshot's rows unchanged. `Claim(id, key)` follows [the claim rules](research.md#the-60-second-windows). `Send(ctx, export, conn)` writes each entry, then `SHA256SUMS`, then `manifest.json`, then `Close`s the writer and flushes. `Conn` is `Write`, `Flush`, and `SetWriteDeadline`. Before each write, `Send` moves the deadline `NoProgress` ahead
- [X] T026 [US1] Write `internal/web/exports.go` to pass T018 and T019
  - Routes `POST /api/exports`, `GET /api/exports/{id}`, and `GET /api/exports/{id}/file`, all `SignedIn` with the default 401. Add `Export *export.Module` to `Deps` and `server`, and build it in `newHarnessWith` in `internal/web/web_test.go`
  - The POST reads the body with `decodeBody` at 256 KiB, decodes `message_ids` as raw values, and parses them once in the order T018 lists, before anything is read from the catalog. A 409 `originals_unavailable` answer carries each failed message as `{reason, row}`, with `row` from `encodeMessages`
  - The file route checks `Sec-Fetch-Site` first, then claims. The claimed answer's headers come from the contract and are flushed before the first entry. The adapter wraps the `ResponseWriter` and its `http.ResponseController` as an `export.Conn`. Any error from `Send` ends the handler with `panic(http.ErrAbortHandler)`, as `downloadOriginal` does
- [X] T027 [US1] Change `serveCatalog` in `cmd/mailarkiv/serve.go` to build `export.New` with the archive, `collect.NewLabeler(db)`, the identity, the logger, and `time.Now`, and pass it in `web.Deps`
- [X] T028 [US1] Extend `frontend/src/lib/api.ts` to pass T020: `EXPORT_STATES`, `STOP_REASONS`, `NOT_STARTED_REASONS`, and `UNAVAILABLE_REASONS` as `as const` arrays with their types, the `ExportRecord` type, `parseExport`, `startExport(ids)`, and `readExport(id)`. Each returns the existing result shapes for 401 and for an answer without the marker
- [X] T029 [US1] Extend `frontend/DESIGN.md` under Lists and rows and under Toasts: the row's selection control (its hit area, focus, and checked state), the selection bar (count, total size, Clear, Export, and its place at 360 px), and the export toast in Sending and Sent. Add only what this phase's screens need
- [X] T030 [US1] Write `frontend/src/lib/selection/selection.svelte.ts`, a store of message ID to size for the current page in memory, with `toggle`, `clear`, `count`, and `totalSize`. Add the row control to `frontend/src/lib/components/MessageRow.svelte` with an accessible name from the row's sender and subject or its entry name, write `frontend/src/lib/components/SelectionBar.svelte`, and show the bar in `frontend/src/routes/(app)/+page.svelte` while anything is selected
- [X] T031 [US1] Write `frontend/src/lib/export/start.ts`, `frontend/src/lib/export/poll.ts`, and `frontend/src/lib/export/words.ts` to pass T020 and T021. Add the `export` toast kind, keyed `export-<id>`, to `frontend/src/lib/toasts/store.svelte.ts`, with its words in `frontend/src/lib/toasts/words.ts` and its markup in `frontend/src/lib/components/Toasts.svelte`. Export presses Export once per press and disables the button until the POST answers

**Checkpoint**: `mise run check` passes. US1's independent test above passes in a browser. A file's manifest has no history yet.

---

## Phase 4: User Story 1 - The manifest records where each message came from (Priority: P1)

**Goal**: Plan step 2. Each manifest entry lists the message's imports and collections, oldest first, as the archive was when the export started, with the exact recorded values. `mailarkiv_version` and `status` are filled in. This phase finishes US1 scenarios 5 to 8 and 12.

**Independent Test**: Import a message twice under two names, collect it and others from the test IMAP server in two folders of two sources, remove one source, and export. Each entry's `history` equals the history drawer's entries in reverse order, with every field the contract names, and `sha256sum -c SHA256SUMS` passes.

### Tests for User Story 1

> **NOTE: Write these tests first, and ensure they fail before implementation.**

- [X] T032 [P] [US1] Extend `internal/archive/snapshot_test.go`: each `Item.History` holds every `source_observation` row for the message, ordered by `id` ascending, as `ImportEntry` and `CollectionEntry` values. A `file_name` or `account_email` set through SQL to bytes that aren't valid UTF-8 makes `Snapshot` return an error that names the message ID and the field, and never a string with a replacement character
- [X] T033 [P] [US1] Write `TestManifestHistory` in `internal/web/exports_manifest_test.go` with a collector and two `internal/imaptest` servers, as `internal/web/sources_test.go` sets them up. SC-002's set: a message imported twice under different names and collected from one folder; an import without a file name; collections from two sources and two folders; a source removed before the export; a collection whose server reported no received time; and a message imported only. Each entry's `history` equals the reverse of `GET /api/messages/{id}`'s entries, field by field: `kind`, `recorded_at`, `account_email`, `file_name` or null, `source.name`, `source.server`, `source.user_name`, `source.removed`, `folder`, and `received_at` or null
- [X] T034 [P] [US1] Write `TestManifestSnapshot` and `TestManifestExactValues` in `internal/web/exports_manifest_test.go`
  - `TestManifestSnapshot`: after the POST and before the file request, import the same bytes again and rename the source. The manifest has neither the new entry nor the new name
  - `TestManifestExactValues`: file names, a source name, a user name, and a folder name holding a control character, U+202E, `<b>&amp;</b>`, and `../../etc/passwd`. Decoding the manifest gives back each recorded value exactly. The raw JSON has `<` and `&` unescaped, and no entry's path in the ZIP holds any of them
- [X] T035 [P] [US1] Extend `TestExportRoundTrip` in `internal/web/exports_roundtrip_test.go` to SC-001's whole set
  - The seven samples and a generated original of exactly 150,000,000 bytes, each imported and, in a second archive, collected from an `internal/imaptest` server. Each `.eml` equals its input, its name, its `SHA256SUMS` line, and its manifest entry (SC-001, SC-003)
  - A message that is Not processed yet and one recorded `unreadable` with `recordProcessed` are exported like any other (US1 scenario 7)
  - Importing an exported `.eml` again answers Already archived. Importing it into a new harness gives the same content hash (US1 scenario 8)
  - Exporting the same IDs again, sent in reverse order, gives the same `.eml` files in the same order and the same `SHA256SUMS` (US1 scenario 12)
- [X] T036 [P] [US1] Write `TestManifestVersion` in `cmd/mailarkiv/export_test.go`: an export from the process's `serverBinary` has `mailarkiv_version` equal to the module version that `go version -m` prints for that binary
- [X] T037 [P] [US1] Extend `frontend/tests/e2e/export.spec.ts`: a message imported twice under two names, exported, has two `import` entries in its manifest, oldest first, with the file names the drawer shows

### Implementation for User Story 1

- [X] T038 [US1] Extend `Snapshot` in `internal/archive/snapshot.go` to pass T032: history in the same read transaction, ordered by `source_observation.id`, and a `utf8.ValidString` check on every string, with an error that names the message ID and field
- [X] T039 [US1] Change `Start` in `internal/export/export.go`: after the snapshot, read the labels of every folder the collection entries name with one `Labeler.Labels` call, and check every label string with `utf8.ValidString`. A failed check is an internal error before the download, and nothing is logged about its value
- [X] T040 [US1] Extend `internal/export/manifest.go` to pass T033 to T037: history entries per [the contract](contracts/export-file.md#history-entry), oldest first. `mailarkiv_version` from `debug.ReadBuildInfo().Main.Version`. Each entry's `status` is `exported` in this phase, and `result` follows `left_out`

**Checkpoint**: `mise run check` passes. SC-001 to SC-003 hold for every export the tests make.

---

## Phase 5: User Story 1 - Selection across pages (Priority: P1)

**Goal**: Plan step 3, first part. The selection lives in the tab's `sessionStorage` with its scope, lasts across pages, a message and back, other screens, and reload, and empties on Clear, a changed search, and sign-out. The page control selects or clears a page. The limit of 10,000 holds. This phase finishes US1.

**Independent Test**: Select 3 rows on page 1 and 2 on page 2. The bar shows 5 and their total size. Open a message and go back, open Status and come back, and reload: still 5. Change the search's words: the selection is empty.

### Tests for User Story 1

> **NOTE: Write these tests first, and ensure they fail before implementation.**

- [X] T041 [P] [US1] Write `frontend/src/lib/selection/selection.test.ts` for every rule in [the data model's selection tables](data-model.md#selection), with a stubbed `sessionStorage`
  - The scope is `{ kind: "list" }` or `{ kind: "search", query }`, where `query` is the search's words and filters as `readForm` gives them, without `page`. Two forms that differ only in field order or page have the same scope
  - A row's control adds or removes one row. The page control adds every row on the page, or removes them when all are selected. An addition that would pass 10,000 adds nothing and returns the reason "One export holds at most 10,000 messages"
  - Another page, opening a message and closing it, another screen, and reload keep the selection, read back from `sessionStorage`. A new scope empties it and takes the scope. Clear and sign-out empty it. Export changes nothing. `remove(ids)` drops the named IDs
  - `count` and `totalSize` match the stored map, and the stored JSON of 10,000 entries is under 300 KB
- [X] T042 [P] [US1] Write `frontend/tests/e2e/selection.spec.ts`: import 60 synthetic messages so the list has two pages. Select 3 rows on page 1 and 2 on page 2: the bar shows 5 and their total size, Clear, and Export (US1 scenario 1). Page 3 of the list, opening a message and closing it, Status and back, and a reload keep the 5. A search, a changed filter, Clear, and sign-out each empty it. After an export finishes, the 5 are still selected (US1 scenario 9, 10, and 12)

### Implementation for User Story 1

- [X] T043 [US1] Extend `frontend/DESIGN.md` under Lists and rows: the page control in the list's heads, its mixed state, and how the bar says the limit was reached
- [X] T044 [US1] Change `frontend/src/lib/selection/selection.svelte.ts` to pass T041: the scope, `sessionStorage` under one key per tab, the limit, `selectPage`, `remove`, and the reason for a refused addition. Keep each rule in a function the test calls without a component
- [X] T045 [US1] Add the page control to `frontend/src/lib/components/MessageTable.svelte`. In `frontend/src/routes/(app)/+page.svelte`, set the scope from the shown list or search, so a new search or a switch between the list and a search empties the selection, and a snapshot restored on back keeps it. Show the limit's reason in `SelectionBar.svelte` and announce it
- [X] T046 [US1] Change the sign-out flow in `frontend/src/routes/(app)/+layout.svelte` to empty the selection beside `clearSignedIn`

**Checkpoint**: `mise run check` passes. US1's acceptance scenarios 1 to 12 hold.

---

## Phase 6: User Story 4 - Select every result of a search (Priority: P2)

**Goal**: Plan step 3, second part. Select all takes every message of the full list or a search, up to 10,000, from one server answer. It says when results can't include some messages yet, and asks to narrow a search past 10,000.

**Independent Test**: Import messages with known senders and dates. A search with 312 results across 7 pages: Select all selects all 312, and the bar shows the count and size. A search past 10,000 offers no Select all and says to narrow it.

### Tests for User Story 4

> **NOTE: Write these tests first, and ensure they fail before implementation.**

- [X] T047 [P] [US4] Write `internal/archive/sizes_test.go`: `ListSizes(ctx, 3)` with 3 messages returns their IDs and sizes in list order and the total. With 4 it returns only the total, 4. `Sizes(ctx, ids)` returns the ID and size of each ID that exists, and leaves out the rest
- [X] T048 [P] [US4] Write `internal/search/matching_test.go` with the real search process, following `internal/search/helpers_test.go`: `MatchingIDs(ctx, query, 3)` returns up to 3 IDs in list order with the total and `NotIncluded`. With 4 matches it returns `*TooManyError` with the total 4. Words with no terms return `FullList`. A message archived after the answer isn't in it. Search being unavailable returns `*UnavailableError`, as `Search` does
- [X] T049 [P] [US4] Write `TestSelectAll` in `internal/web/selectall_test.go`, with `harnessOptions.selectLimit` and a test asserting the production value is `export.MaxMessages`
  - `GET /api/messages/ids` and `POST /api/search/ids` answer per [the contract](contracts/http-api.md#get-apimessagesids). 312 results give all 312 IDs and sizes in list order
  - Messages not yet indexed give `not_included`. Words with no terms give `full_list` true and the list's answer. With the limit at 3, a fourth match gives 409 `too_many_results` or `too_many_messages` with the total
  - A body with `page` gives 400 `invalid_fields`, and a search that takes too long or is unavailable answers 422 or 503 as `POST /api/search` does
  - Neither route puts IDs or words in an address, and neither logs a line
- [X] T050 [P] [US4] Extend `frontend/src/lib/selection/selection.test.ts` and `frontend/src/lib/api.test.ts`: Select all replaces the selection with the answer. It is offered only when the total is 10,000 or less and, for a search, search is available. `not_included` above 0 gives "Messages not included in the results yet aren't selected." A 409 gives "Narrow the search to 10,000 results or fewer." Clearing one row after Select all keeps the rest
- [X] T051 [P] [US4] Extend `frontend/tests/e2e/selection.spec.ts`: a search for a sender with 312 results, then Select all, selects 312 with the total size, including pages not opened (US4 scenarios 1 and 5). With the server started with `search: "missing"`, rows on the full list can be selected and exported, and no Select all for a search is offered (US4 scenario 7). On the full list, Select all selects every message (US4 scenario 6)

### Implementation for User Story 4

- [X] T052 [P] [US4] Write `internal/archive/sizes.go` to pass T047: `ListSizes(ctx, max)` and `Sizes(ctx, ids)`, reading through `message_list_order` and passing IDs through `json_each`
- [X] T053 [P] [US4] Write `internal/search/matching.go` to pass T048: `MatchingIDs(ctx, query, max)` makes one search call with offset 0 and limit `max + 1`, so it can tell more than `max`, reads `notIncluded` as `Search` does, and returns `FullList` when the answer has no terms
- [X] T054 [US4] Write `internal/web/selectall.go` to pass T049: the two routes, `SignedIn`. Extract the search body's parse from `searchRequest.parse` in `internal/web/search.go` into a function both routes call, with `page` required for `POST /api/search` and refused for `POST /api/search/ids`. Add `selectLimit` to `server`, set to `export.MaxMessages`
- [X] T055 [US4] Extend `frontend/src/lib/api.ts` with `selectAllMessages()` and `selectAllResults(query)`. Add Select all to `frontend/src/lib/components/ListHeader.svelte` and `frontend/src/lib/components/ResultsHeader.svelte`, with the messages from T050, and add the control's rule to `frontend/DESIGN.md` first

**Checkpoint**: `mise run check` passes. US4's acceptance scenarios hold at 312 results and at the lowered limit. Quickstart scenario 9 checks 10,000 and 10,001.

---

## Phase 7: User Story 2 - Know when an export is incomplete (Priority: P1)

**Goal**: Plan step 4. Failed originals before the download are named with an offer to export the others. Originals that fail during the export are left out and the result is Incomplete. Every way a transfer breaks ends as Stopped, with a file that can't pass for complete. Not started after 60 s. The page keeps its exports across screens and reloads and reports a restart. Failure events and two log lines per export.

**Independent Test**: Remove one original before Export: nothing downloads, the page names it, and accepting the offer saves a file with the others. Damage one while an export runs: the manifest says Incomplete. Drop the connection, cancel the download, stop the server, and sign out during an export: the browser marks the download failed and the page shows Stopped.

### Tests for User Story 2

> **NOTE: Write these tests first, and ensure they fail before implementation.**

- [X] T056 [P] [US2] Extend `internal/archive/snapshot_test.go`: `CheckStored` records one Stored original missing or Stored original damaged event, with the message ID and content hash, for each failed original
- [X] T057 [P] [US2] Write `internal/export/stop_test.go` in `testing/synctest` with the recording `Conn`
  - `TestNotStartedAfter60s`: with no claim, the export is `not_started` with `browser_did_not_fetch` at 60 s and `waiting` just before. A claim at 59.999 s succeeds. No failure event
  - `TestExportStalls`: a `Conn` whose write blocks until its deadline, then returns `os.ErrDeadlineExceeded`, stops the export as `stopped` with `no_progress` after 60 s without progress. No failure event
  - `Stop` ends every Sending export as `stopped` with `server_stopped` by cancelling it and setting its write deadline to now, and ends Waiting exports the same way. It logs each end line once, and a run that returns later logs nothing more. A write after `Stop` can't move the deadline back
  - `TestKeptRecords`: after 1,001 exports end, the oldest finished one is gone and the newest 1,000 remain. A finished record no longer holds its items
- [X] T058 [P] [US2] Write `TestExportStopsWhenSessionEnds` in `internal/export/session_test.go` with real identity sessions and a `Conn` that pauses at a byte offset taken from a complete export of the same selection. For a sign-out, a new password, and expiry on the injected clock: a pause inside a 150,000,000-byte entry makes the file end after that entry; a pause at an entry's last byte makes it end there; a pause inside `SHA256SUMS` makes it end before `manifest.json`. Each ends `stopped` with `session_ended`, passes `exporttest.CheckCut`, and records no failure event
- [X] T059 [P] [US2] Write `internal/web/exports_incomplete_test.go`
  - `TestCheckBeforeDownload`: remove one selected original and append a byte to another. The POST answers 409 `originals_unavailable` with both rows and reasons, in list order. `GET /api/status` lists both events with their IDs, and the problem count includes them. The log has `export started` and `export ended` with `outcome=not_started`, `reason=originals_unavailable`, and both IDs in `left_out_ids`. A POST without them answers 201
  - `TestLeftOutDuringExport`: after the POST and before the file request, damage one original and remove another. The file passes `exporttest.Check` with `result` `incomplete`. Their entries have `path` null and `status` `left_out_original_damaged` and `left_out_original_missing`, and `SHA256SUMS` has no line for them. The state is `incomplete` with both in `left_out`. Each has its failure event
  - `TestExportFailureEvents`: transfer broken, no progress, session ended, server stopped, and not started record no failure event. Left out records one per message
  - `TestTwoExportsAtOnce`: two exports from two sessions and two from one session, read in turns. Each file passes `exporttest.Check`, and each record has its own state and counts
  - `TestExportLogLines`: exactly one `export started` and one `export ended` per export, with every field in [the data model](data-model.md#log), for `sent`, `incomplete`, `stopped`, `not_started` with `browser_did_not_fetch`, and `not_started` with `originals_unavailable`. A refused body and an unknown ID log nothing
- [X] T060 [P] [US2] Write `TestCutFileHasNoManifest` in `internal/web/exports_cut_test.go`: the connection-drop column of [the cut matrix](plan.md#cut-matrix). The test listener sets each accepted connection's send buffer, and the client's dialer its receive buffer, to 8 KiB. The selection has enough messages that the manifest and the central directory each pass 32 KiB, imported through `archive` directly. Offsets come from a complete export of the same selection, through `zip.File.DataOffset` and sizes. The client closes inside an `.eml`, at an entry's last byte, inside `manifest.json`, and inside the central directory. Each ends `stopped` with `transfer_broke`, a body without its last chunk, no failure event, and a partial file that `exporttest.CheckCut` refuses. Only the central-directory cut leaves a complete `manifest.json`, which the test asserts as the known gap
- [X] T061 [P] [US2] Write `cmd/mailarkiv/export_cut_test.go` with the `faults` server binary, following `cmd/mailarkiv/faults_test.go` and `cmd/mailarkiv/shutdown_test.go`
  - `export-mid-entry=hang`, `export-before-entry=hang`, and `export-mid-manifest=hang`, each then SIGTERM: the log has `export ended` with `outcome=stopped` and `reason=server_stopped`, the client's body ends without its last chunk, the partial file fails `exporttest.CheckCut`, and the process exits 0
  - `export-mid-entry=kill`: the body ends without its last chunk, and the log has `export started` and no `export ended`
  - `TestReadFailsMidEntry`: `export-read=EIO` ends `stopped` with `read_failed`, records Stored original damaged for that message, and cuts the body
  - `TestShutdownStopsExport` with the normal binary: SIGTERM while the client has stopped reading. The handler returns within the 5-second grace, so the log has no "requests still running after the grace period were cut off" line, and `export ended` has `server_stopped`
- [X] T062 [P] [US2] Extend `frontend/src/lib/export/poll.test.ts` and write `frontend/src/lib/export/store.test.ts` and `frontend/src/lib/export/words.test.ts`
  - With no answer, or one without the marker, the poller reports `unreachable` and waits 1, 2, 5, then 10 s between tries, and back to 1 s once MailArkiv answers. It never reports `sent` or `incomplete` without an answer saying so. A 404 for the tab's own export reports Stopped with "MailArkiv restarted". A 401 reports `session_ended`
  - The store keeps each export's ID, start time, file name, and last known state in `sessionStorage`, restores them after a reload, drops one on dismiss, and drops all on sign-out
  - Words for every state and reason, from FR-017's table: Sending "`done` of `selected`"; Sent with the count and size and that the browser's download list shows when the file is saved; Incomplete with how many were left out and why, and that the manifest lists them; Stopped, "The file is incomplete and can't be used. Export again", and the reason; Not started with "The browser didn't start the download"; and for failed originals, each message with Stored original missing or Stored original damaged and an offer to export the others
- [X] T063 [P] [US2] Write `frontend/tests/e2e/support/exportgate.ts`, following `frontend/tests/e2e/support/proxy.ts`: a proxy on localhost that can hold a file request before forwarding it, pace a file answer, pause it at a byte count, cut it by destroying the browser's socket, and answer `GET /api/exports/{id}` with 502 and no marker. When MailArkiv's answer breaks off, the gate destroys the browser's socket, so the browser sees no last chunk, as it would without a proxy. Everything else passes straight through
- [X] T064 [P] [US2] Write `frontend/tests/e2e/export-cut.spec.ts` with T063's gate and four synthetic messages of 2,000,000 bytes each, one test per cause, each paused partway through the file: the gate cuts the connection; `download.cancel()`; `server.restart()`; and sign-out in a second page of the same context. Each expects `download.failure()` to be non-null and the toast to show Stopped. The restart case also says MailArkiv restarted, and the sign-out case opens sign-in
- [X] T065 [P] [US2] Write `frontend/tests/e2e/export-state.spec.ts` with T063's gate: while an export is paused, moving to Status and back, and reloading, keep its toast, which resumes polling and ends Sent. While the gate answers the state without the marker, the toast says it can't show the export's progress, then shows Sent once the gate lets answers through. With the state answer replaced through `page.route` by a marked `not_started` record, the toast shows Not started and says the browser didn't start the download
- [X] T066 [US2] Extend `frontend/tests/e2e/export.spec.ts`: remove one selected original's file from the server's data directory and press Export. Nothing downloads, the toast names the message with Stored original missing, and accepting the offer removes it from the selection, saves a file with the others, and shows Sent. With the gate holding the file request, damage another selected original, then release it. The toast shows Incomplete with 1 left out, and the manifest names it

### Implementation for User Story 2

- [X] T067 [US2] Change `CheckStored` in `internal/archive/snapshot.go` to record a failure event for each failed original through `recordFailedRead`, to pass T056
- [X] T068 [US2] Extend `internal/export/run.go` and `internal/export/export.go` to pass T057 to T061
  - Before each entry, including `SHA256SUMS` and `manifest.json`, call `fault.At("export-before-entry")` and check `identity.SessionActive`. An inactive session ends `session_ended`
  - Open each original through `OpenVerified`. `ErrOriginalMissing` and `ErrOriginalDamaged` leave the message out with its reason and go on. A read that fails partway through an entry calls `RecordDamaged` and ends `read_failed`. Reads go through a reader that calls `fault.At("export-read")`, and `fault.At("export-mid-entry")` runs after half of an entry's bytes. `fault.At("export-mid-manifest")` runs after half of `manifest.json`
  - A failed write ends `transfer_broke`, or `no_progress` when it wraps `os.ErrDeadlineExceeded`, unless `Stop` already ended the export. Sent or Incomplete is set only after the last byte is written and the flush returns
  - `Start` arms a 60-second timer that ends an unclaimed export as `not_started`. `Stop` follows T057. Finished records drop their items and keep the newest 1,000
- [X] T069 [US2] Write `internal/export/log.go`: `export started` with `export_id`, `account_id`, and `selected` once the POST's checks pass, and `export ended` with `export_id`, `account_id`, `selected`, `exported`, `left_out`, `bytes_sent`, `outcome`, `reason`, and `left_out_ids` when the export reaches a final state. A POST refused by `CheckStored` logs both lines with `outcome=not_started` and `reason=originals_unavailable` and creates no record. Neither line holds an address, a name, a subject, a file name, or search words
- [X] T070 [US2] Change `listenAndServe` in `cmd/mailarkiv/serve.go` to take an `onShutdown func()` and register it with `server.RegisterOnShutdown`. `serveCatalog` passes the export module's `Stop`
- [X] T071 [US2] Extend `frontend/DESIGN.md` under Toasts with every export state, the failed-originals list and its offer, the restart and can't-reach notes, and how a long list of messages stays usable at 360 px
- [X] T072 [US2] Write `frontend/src/lib/export/store.svelte.ts` and extend `poll.ts`, `words.ts`, `start.ts`, `Toasts.svelte`, and `SelectionBar.svelte` to pass T062 to T066. The toast for failed originals names each message as its row does, with `rowDisplay` and `UntrustedText`, and the offer removes them from the selection and starts a new export. The layout restores the store's exports on each screen and resumes polling. Sign-out in `frontend/src/routes/(app)/+layout.svelte` drops them

**Checkpoint**: `mise run check` passes. Every row of the cut matrix holds. SC-005 and SC-006 hold in Chromium.

---

## Phase 8: User Story 3 - Keep exports closed to anyone not signed in (Priority: P1)

**Goal**: Plan step 5. Direct requests to every new route, from every kind of caller, get no byte of mail or manifest. Every administrator can export every message.

**Independent Test**: Send direct requests that start an export, download one, and read its state, with no session, an expired one, a signed-out one, another administrator's session, and a forged cross-site request. Each is denied and returns no byte of mail or manifest.

### Tests for User Story 3

> **NOTE: Write these tests first, and ensure they fail before implementation.**

- [ ] T073 [P] [US3] Write `TestExportAccess` in `internal/web/exports_access_test.go`
  - For the five new routes, no session, an expired session on the injected clock, and a signed-out one get 401 `no_session` with no `Content-Disposition`. A redirect would make the browser save the sign-in page as the export
  - A cross-site POST to `/api/exports` and to `/api/search/ids` gets 403 `cross_origin` before the session check, with no record and no log line, as `TestForgedSearchAndRebuildAreRefused` checks other forms
  - Two administrators each export a message the other imported, and each gets 201 and the file (US3 scenario 5). The second administrator can read the first's state, and can't fetch the first's file
  - Every refusal's body is only its JSON error: it holds no `PK\x03\x04`, no sample's bytes, and no manifest field. The file answer and every refusal carry `frame-ancestors 'none'`
- [ ] T074 [P] [US3] Run `TestEveryRouteDeniesWithoutSession`, `TestEverySignedInRouteFailsClosedWhenTheCatalogFails`, and `TestOnlyTheAllowlistIsPublic` in `internal/web/access_test.go`, and extend them where they list routes or bodies, so they cover the five new routes
- [ ] T075 [P] [US3] Extend `frontend/tests/e2e/access.spec.ts` with a page on another origin, as `serveFramingPage` serves one: a form that POSTs `message_ids` to `/api/exports` is refused and nothing downloads; a link to the file address of an export started in the administrator's tab, held by the gate, saves nothing, and the export can still be fetched by its own tab; and a frame of a file address is refused

### Implementation for User Story 3

- [ ] T076 [US3] Fix in `internal/web/exports.go`, `internal/web/selectall.go`, or `internal/web/web.go` whatever T073 to T075 find. The tests must pass unchanged

**Checkpoint**: `mise run check` passes. SC-004 holds.

---

## Phase 9: Scale (Cross-Cutting)

**Purpose**: Plan step 6. Files over 4 GiB, memory that doesn't grow with the export, and the timing targets at 10,000 messages.

- [ ] T077 [P] Write `TestZip64Layout` in `internal/export/zip64_test.go`: write 31 generated entries of 150,000,000 bytes, about 4.65 GB, and the two closing entries through the export's ZIP writer into a sink that counts bytes and keeps the first and last MiB. Compute each entry's CRC-32 by streaming its generator once before writing it. From the tail, read the ZIP64 end of central directory record and its locator, an entry count of 33, and each entry that starts past 4 GiB with its offset in a ZIP64 extra field. No local header in the first MiB holds a ZIP64 field. Runs in the default suite
- [ ] T078 [P] Write `TestExportStreams` in `internal/export/streams_test.go` with real originals: one of 150,000,000 bytes and 2,000 small ones, sent to a `Conn` that discards. After `Start`, `runtime.GC()`, and a reading of `HeapInuse`, sample `HeapInuse` every 10 ms during `Send`. The peak stays under 8 MB above the reading
- [ ] T079 Fix in `internal/export/zip.go` or `internal/export/run.go` whatever T077 and T078 find
- [ ] T080 Run [quickstart scenario 9](quickstart.md#9-timing-and-memory-at-10000-messages) on a host with 4 cores and 8 GiB of memory: the check plus first byte under 5 s, the browser saving within 5 s of Export, the whole file under 120 s, server memory rising under 100 MB, Select all on 10,000 results under 3 s, no Select all at 10,001, and `no_progress` for a stalled transfer. Record the numbers, the host, and the commit in the pull request. If a target is missed, say which and by how much, and add it to the remaining risks in `specs/004-export-selected-mail/plan.md`
- [ ] T081 Run [quickstart scenario 10](quickstart.md#10-a-file-over-4-gib) on Linux with `unzip` and `bsdtar`. Windows 11 and macOS need machines this host doesn't have: ask the user to run those steps, and record each result in the pull request, or that it didn't run, with the remaining risk in `specs/004-export-selected-mail/plan.md`

**Checkpoint**: SC-007, SC-008, and SC-011 have numbers in the pull request, or a stated gap.

---

## Phase 10: Polish & Cross-Cutting Concerns

**Purpose**: Plan step 7. Accessibility and width on every new control, the leak check across every outcome, the operator guide, and the README.

- [ ] T082 [P] Extend `TestNoMarkersInLogOrStatus` in `cmd/mailarkiv/markers_test.go`: with markers in subjects, addresses, bodies, file names, source, server, user, and folder names, and account addresses, run exports that end Sent, Incomplete, Stopped, and Not started through `originals_unavailable`, and a Select all on a search for a marker through `POST /api/search/ids`. No marker appears in the log or in `GET /api/status` (SC-009)
- [ ] T083 [P] Extend `frontend/tests/e2e/screens.spec.ts`: by keyboard alone, select rows on two pages, press Export, and dismiss the outcome, with every control reached in order and showing focus (SC-010). At 360 px, the list and results with a selection, the bar, Select all, and every export toast need no sideways scroll. Axe finds no WCAG 2.2 AA violation in both themes at 1280 and 360 px, with final states shown through `page.route`. The live region's text changes with the selection count and with every export state
- [ ] T084 Fix whatever T082 and T083 find, in `internal/export/log.go`, `internal/web/selectall.go`, or the components `frontend/src/lib/components/SelectionBar.svelte`, `MessageRow.svelte`, `MessageTable.svelte`, `ListHeader.svelte`, `ResultsHeader.svelte`, and `Toasts.svelte`
- [ ] T085 [P] Write the Exports section of `docs/OPERATIONS.md` for FR-028: the file's name, layout, and order; every manifest field and `format_version` 1, matching [the contract](contracts/export-file.md); checking with `SHA256SUMS` on Linux (`sha256sum -c`), macOS (`shasum -a 256 -c`), and Windows (the PowerShell loop from quickstart scenario 10); recognizing an incomplete export (the ZIP doesn't open, `manifest.json` is missing or cut short, or `result` is `incomplete`); the browser's download list as the record of what was saved; the 10,000-message limit; what an export guarantees and that the manifest isn't signed; that an export holds mail and needs the same protection; that manifest values are untrusted text; and how to import an exported `.eml` again
- [ ] T086 [P] Update `README.md`: Slice 4 of 7 works, with export
- [ ] T087 Run quickstart scenarios 1 to 8, 11, and 12 in `specs/004-export-selected-mail/quickstart.md`, and record each result in the pull request
- [ ] T088 Do a manual screen reader pass through Chromium's accessibility tree over the row and page controls, the bar, Select all, and every export toast, and fix what it finds in `frontend/src/lib/components/SelectionBar.svelte`, `MessageRow.svelte`, `MessageTable.svelte`, `ListHeader.svelte`, `ResultsHeader.svelte`, or `Toasts.svelte`
- [ ] T089 Update the remaining risks in `specs/004-export-selected-mail/plan.md` with anything T080, T081, T087, or T088 found. Run `mise run check`, and report any check that couldn't run with the reason and remaining risk

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies. T003 needs `bsdtar` on the host before `mise run setup` passes.
- **Foundational (Phase 2)**: Depends on Setup. Blocks every story.
- **US1 skeleton (Phase 3)**: Depends on Foundational.
- **US1 manifest (Phase 4)**: Depends on Phase 3, for the snapshot and the manifest writer.
- **US1 selection (Phase 5)**: Depends on Phase 3, for the store and the bar. It can run beside Phase 4.
- **US4 (Phase 6)**: Depends on Phase 5, for the scoped selection.
- **US2 (Phase 7)**: Depends on Phase 4, because left-out entries and Incomplete live in the manifest, and on Phase 5, because the offer removes messages from the scoped selection.
- **US3 (Phase 8)**: Depends on Phases 6 and 7, so the access tests cover all five routes and every state.
- **Scale (Phase 9)**: T077 and T078 depend on Phase 7's run. T080 depends on Phase 6, for Select all.
- **Polish (Phase 10)**: Depends on Phases 8 and 9.

### User Story Dependencies

```text
Setup → Foundational → US1 skeleton ─┬→ US1 manifest ───────────┬→ US2 ─┬→ US3 ─┬→ Polish
                                     └→ US1 selection → US4 ────┘       │       │
                                                          └─────────────┴→ Scale┘
```

The plan builds every story on one walking skeleton, so no story is independent of Phase 3. Phases 4 and 5 touch separate layers: Phase 4 is Go in `internal/archive` and `internal/export`, and Phase 5 is the frontend.

### Within Each Phase

- Test support (T012, T063) comes before the tests that use it.
- Tests come first and fail until the phase's code is done.
- `archive` before `export`, `export` before `web`, `web` before `cmd/mailarkiv`, and `api.ts` before components.
- `frontend/DESIGN.md` changes come before the screen that follows them.

### Parallel Opportunities

- Setup: T002 to T008.
- Foundational: T009 to T012.
- US1 skeleton: T015 to T021 together. T023 beside T022.
- US1 manifest: T032 to T037 together.
- US1 selection: T041 and T042.
- US4: T047 to T051 together. T052 and T053 together.
- US2: T056 to T062 together, then T064 and T065 after T063.
- US3: T073 to T075.
- Scale: T077 and T078.
- Polish: T082, T083, T085, and T086.

---

## Parallel Examples

```bash
# Foundational tests and support:
Task: "Extend internal/identity/session_test.go"
Task: "Write internal/archive/retrieve_test.go"
Task: "Extend internal/archtest/archtest_test.go"
Task: "Write internal/exporttest/exporttest.go"

# User Story 1 skeleton tests:
Task: "Write internal/archive/snapshot_test.go"
Task: "Write internal/export/zip_test.go"
Task: "Write internal/export/export_test.go"
Task: "Write internal/web/exports_test.go"
Task: "Write TestExportRoundTrip in internal/web/exports_roundtrip_test.go"
Task: "Write frontend/src/lib/export/start.test.ts and poll.test.ts"
Task: "Write frontend/tests/e2e/export.spec.ts"

# User Story 2 tests:
Task: "Write internal/export/stop_test.go"
Task: "Write TestExportStopsWhenSessionEnds in internal/export/session_test.go"
Task: "Write internal/web/exports_incomplete_test.go"
Task: "Write TestCutFileHasNoManifest in internal/web/exports_cut_test.go"
Task: "Write cmd/mailarkiv/export_cut_test.go"
Task: "Write frontend/src/lib/export/store.test.ts and words.test.ts"

# User Story 2 end-to-end, after T063:
Task: "Write frontend/tests/e2e/export-cut.spec.ts"
Task: "Write frontend/tests/e2e/export-state.spec.ts"
```

---

## Implementation Strategy

### MVP First

Phases 1 to 3 give the walking skeleton: a row control, Export, a checked ZIP file in the browser's download list, and a toast that reports Sent. Stop there and run US1's independent test. It proves the two requests, the stored entries, and Chromium's download. Don't hand an export to anyone yet: the manifest has no history until Phase 4, and a cut or damaged file isn't reported until Phase 7.

### Incremental Delivery

Merge to `main` at each checkpoint, with `mise run check` passing. Each phase's tests protect what it added from the next. The slice is done when Phase 10's checkpoint passes and the pull request records quickstart scenarios 9 and 10.

### Parallel Team Strategy

1. Finish Setup, Foundational, and Phase 3 together.
2. Developer A takes Phase 4, then the Go side of Phase 7 (T056 to T061, T067 to T070). Developer B takes Phases 5 and 6, then the frontend side of Phase 7 (T062 to T066, T071, T072).
3. Both finish Phase 8. Developer A takes Phase 9 while Developer B starts Phase 10's screens.

---

## Notes

- `[P]` tasks touch different files and depend on no unfinished task.
- `[Story]` labels map each task to its story. Setup, Foundational, Scale, and Polish tasks have none.
- Commit after each task or logical group, with a Conventional Commits scope such as `feat(export): …`.
- Stop at any checkpoint to validate the phase on its own.
