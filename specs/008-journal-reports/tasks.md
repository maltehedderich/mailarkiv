# Tasks: Show the message inside journal reports

**Input**: Design documents from `specs/008-journal-reports/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Included, because the plan names a check for each [credible failure](plan.md#credible-failures). Tests come right after the code they check, since a Go package with a test for a missing function doesn't build. Expected values come from the spec and [the envelope contract](contracts/journal-envelope.md), never from running the code.

**Organization**: One phase per user story. Stories 2, 3, and 4 share priority P2, so they follow the plan's [delivery order](plan.md#delivery-order): 1, 2, 4, 3. Labels keep the spec's numbers.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel with the other [P] tasks next to it: different files, and nothing unfinished it depends on
- **[Story]**: The user story the task belongs to
- Paths are relative to the repository root

## Rules for every task

- **One migration.** Every phase edits the same new file, `internal/sqlitedb/migrations/0007_journal_reports.sql`. It isn't released until the pull request merges. Delete any local data directory that an earlier phase's build opened, because its catalog already counts as version 7.
- **Each checkpoint passes `mise run check`.** Report any check that couldn't run, and why.
- **No requirement numbers in code or test comments.** `AGENTS.md` forbids `FR-…`, `SC-…`, and story numbers there. Give the reason instead.
- **Synthetic data only.** Nothing from the real WorkMail report enters the repository.

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: The synthetic reports that every story and the quickstart use

- [X] T001 Create the seven fixtures of [quickstart.md](quickstart.md#setup-for-the-manual-scenarios) in `internal/mailparse/testdata/journal/`, with LF line endings like `internal/mailparse/testdata/plain/`:
  - `journaled.eml`: From, To, Cc, Subject, and Date headers, a Message-ID that starts with `<journaled@`, a text body with a word found nowhere else, and one named attachment.
  - `exchange.eml`: an empty `X-MS-Journal-Report:` header, `multipart/mixed`, the envelope as `text/plain`, and `journaled.eml` byte for byte as a 7bit `message/rfc822` part, so quickstart scenario 6 can replace `<journaled@` in it. The report's own From is a journaling address found nowhere else, and its Date and Subject differ from the journaled message's. The envelope has `Sender` (an address other than the journaled From), `On-Behalf-Of`, `Subject`, `Message-ID`, and one recipient line each for plain `To`, `To … Expanded:`, `Cc … Forwarded:`, `Bcc`, and `Recipient`.
  - `workmail.eml`: the same with `X-WM-Journal-Report` and the same envelope recipients.
  - The `Bcc`, expanded, and forwarded addresses are in both envelopes and in no header of `journaled.eml`.
  - `no-message.eml` (marker, no attached message), `two-messages.eml`, `unreadable-envelope.eml` (no `Sender` line), and `unknown-line.eml` (a good report with one extra envelope line).

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: `reread` and `index_update` replace `mime_recheck`, and one function replaces a result ([research](research.md#one-queue-for-each-job)). Nothing changes for users, except that a recheck now replaces the whole result.

**⚠️ CRITICAL**: No story can start before this phase is done. It lands as its own commit, such as `refactor(archive): …`, and T002 to T006 only build together.

- [X] T002 Create `internal/sqlitedb/migrations/0007_journal_reports.sql` with two `STRICT` tables: `reread` (`message_id INTEGER PRIMARY KEY REFERENCES message (id)`) and `index_update` (`id INTEGER PRIMARY KEY AUTOINCREMENT`, `message_id INTEGER NOT NULL UNIQUE REFERENCES message (id)`). Copy `mime_recheck` rows with stage `parse` to `reread` and rows with stage `index` to `index_update`, then drop `mime_recheck`. Update the table list in `TestSchemaTables` in `internal/sqlitedb/sqlitedb_test.go`, and in `internal/testkit/archtest/archtest_test.go` replace `mime_recheck` with both tables, owned by `internal/archive`
- [X] T003 Rename `internal/archive/recheck.go` to `internal/archive/reread.go` and rewrite it:
  - `Rereads(ctx, limit, skip)` lists `reread`, newest message first, leaving out messages with a `problem_item` at stage `parse`, which the retry handles.
  - `replaceResult(ctx, tx, id, result)` replaces the state, list date, summary, and problems, keeps `processed_seq`, deletes the message's `reread` row, and reports whether the state, list date, or summary changed.
  - `RecordReread(ctx, id, result)` does nothing when the `reread` row is gone. Otherwise it calls `replaceResult` and queues a search update only when something changed.
  - `queueIndexUpdate(ctx, tx, id)` runs `INSERT OR REPLACE INTO index_update (message_id)`, so a newer request gets a new `id`.
  - `IndexUpdates(ctx, limit)` returns each update's `id` with its `ProcessedMessage`, in message ID order as today.
  - `FinishIndexUpdates(ctx, updateIDs)` deletes by `index_update.id`. It moves the message's `problem_item` from `refresh` to `done` only when it deleted a row, so finishing a replaced request can't complete a newer retry.
- [X] T004 In `internal/archive/operations.go`, make `RecordRetry` use `replaceResult` and always `queueIndexUpdate`, make `Retries` leave out messages in `index_update`, and make `startIn` delete from `reread` and `index_update` before the message row
- [X] T005 In `internal/processing/background.go`, call `Rereads` and `RecordReread` in place of `MIMERechecks` and `RecordMIMERecheck`, and rename the `recheck` variables and the log message to match. An unreadable or stopped reread is still skipped, as today
- [X] T006 In `internal/search/indexer.go`, read `IndexUpdates` in `indexUntilFailure`, and have `refreshDocuments` pass the `index_update` IDs of the messages it sent to `FinishIndexUpdates`
- [X] T007 Move existing tests to the new names and tables: `internal/processing/background_test.go`, `internal/search/indexer_test.go` (`correctSummaries`, `TestMIMEIndexUpdate`), `internal/archive/operations_test.go`, and `internal/web/problems_test.go`. `TestMIMEUpgrade` must drop the two new tables before it sets `user_version=4`, and must now expect the subject read from the original (`Saved`, not `Preserved`), because reading again replaces the whole result. `catalogState` counts both queues, and `TestDeleteMessageInAnyState` puts a row for each processed message in both and expects them gone
- [X] T008 [P] Add `TestIndexUpdateReplaced` in `internal/archive/reread_test.go`: read an update, queue the same message again, finish the first by its ID, and expect the second to remain. With a retry at stage `refresh`, expect it to become `done` only when the second is finished
- [X] T009 [P] Add `TestMigrateVersion6Catalog` in `internal/archive/migrate_test.go`, after the pattern of `TestMigrateVersion3Catalog`: a catalog with messages in every state, all three entry types, and `mime_recheck` rows of both stages. After opening, every other table is unchanged, `parse` rows are in `reread`, and `index` rows are in `index_update`

**Checkpoint**: `mise run check` passes. Retries, deletion, and the version 5 recheck work as before.

---

## Phase 3: User Story 1 - Read and find imported journal mail (Priority: P1) 🎯 MVP

**Goal**: An imported report shows its journaled message in the list, page, preview, attachments, and search. The stored report doesn't change.

**Independent Test**: Import `exchange.eml`, `workmail.eml`, and `journaled.eml`. All three show the same sender, subject, date, body, and attachments. A search for a body word finds all three, a search in From for the journaling address finds none, and a downloaded report has its file's SHA-256 hash.

### The parser

- [X] T010 [P] [US1] Add the kinds `malformed_journal_report` and `unknown_envelope_line` to `internal/mailparse/problems.go`, and to `TestKindWords` in `internal/mailparse/problems_test.go`
- [X] T011 [P] [US1] Create `internal/mailparse/journal.go` with the marker check and the envelope parser. The markers are `X-MS-Journal-Report` and `X-WM-Journal-Report`, tested for presence in the top-level header, since the value can be empty. `Envelope` holds an optional sender, an optional on-behalf-of address, and recipients. A recipient has a type from the closed set `to`, `cc`, `bcc`, `recipient`, an address, and an optional redirection (`expanded` or `forwarded`, and its address). The parser follows [Envelope text](contracts/journal-envelope.md#envelope-text), [Lines](contracts/journal-envelope.md#lines), and [Recipient lines](contracts/journal-envelope.md#recipient-lines), and reports whether the envelope is readable and whether it has an unknown line
- [X] T012 [US1] Add `TestEnvelope` in `internal/mailparse/journal_test.go`, with a case for each rule in the contract: the MS-XJRNL example, every line name (`Sent` and `Received` included), any order and any letter case, CRLF and LF, angle brackets, `<>` as sender, an X.500 name with commas, a folded line, a second `Sender`, a line without a colon, a recipient line without an address, `, Expanded:` with nothing after it, no `Sender`, no recipient, and an envelope over 2,000,000 bytes whose last incomplete line is dropped
- [X] T013 [US1] In `internal/mailparse/parse.go`, add an `unwrap` parameter to `Read`, `ReadView`, and `AttachmentContent`, and an `Envelope` field to `Message` that is nil unless the message was unwrapped. With `unwrap`, parse the report, apply [Outcomes](contracts/journal-envelope.md#outcomes) in order, and parse the one attached message with the existing `parse` code, so it gets its own 1,000 parts, 20 levels, and 2,000,000 bytes per body. Unwrap only the outermost report. Add the report's own problems to the journaled message's through `problemList`, with position `""` and no declared type, so a kind both have appears once. The envelope is the first `text/plain` part in document order, even when it's marked as an attachment
- [X] T014 [US1] In `internal/mailparse/journal_test.go`, add:
  - `TestReportOutcomes`: every row of the contract's outcomes table with both markers, plus a marker only in a part's header, a lowercase marker, an attached message in base64, and a journaled message with an unreadable header
  - `TestJournaledMessageLimits`: a journaled message with 1,001 parts, one with 21 levels, one with a body over 2,000,000 bytes, and a report inside a report, whose inner report stays an attached message
  - `TestJournaledMessageMatches`: `exchange.eml` and `workmail.eml` read with `unwrap` equal `journaled.eml` read alone, apart from `Envelope`. Every file in `testdata/plain` and `testdata/malformed` gives the same result with and without `unwrap`

### Trust and results

- [X] T015 [US1] In `internal/sqlitedb/migrations/0007_journal_reports.sql`, add `unwrapped INTEGER NOT NULL DEFAULT 0 CHECK (unwrapped IN (0, 1))` to `message_summary`, and rebuild `message_problem` with the two new kinds in its `CHECK`, every row kept. Cover both in `TestMessageSummaryRules` and `TestMessageProblemRules` in `internal/sqlitedb/sqlitedb_test.go`. `TestMIMEUpgrade` in `internal/processing/background_test.go` must also drop the `unwrapped` column before it sets `user_version=4`
- [X] T016 [US1] Create `internal/archive/trust.go` with one SQL condition for "this message is trusted" and `Trusted(ctx, id)`. For now a message is trusted when at least one `source_observation` row is `manual_import` or `archive_import`. Add `TestTrust` in `internal/archive/trust_test.go`: each entry type alone, and an import beside a collection in either order
- [X] T017 [US1] In `internal/archive/processed.go`, add `Unwrapped` to `Summary`, `summaryColumns`, `summaryRow`, and `insertResult`, and put the new kinds after the existing nine in `kindOrder`. In `internal/archive/retrieve.go`, have `OpenVerified` also return the recorded `unwrapped` in `Original`, false without a summary. Extend `TestReadMessage` in `internal/archive/processed_test.go` for the flag and the order

### Readers

- [X] T018 [US1] In `internal/processing/worker.go` and `internal/processing/pool.go`, add `unwrap` to `workerRequest`, pass it to `mailparse` for all four operations, and return the envelope inside `readAnswer.Message`. Extend `TestWorkerRead`, `TestWorkerBodies`, and `TestWorkerAttachment` in `internal/processing/worker_test.go` with `exchange.eml`, with and without the flag
- [X] T019 [US1] In `internal/processing/background.go`, unwrap when `archive.Trusted` says so now, for first processing, rereads, and retries, and set `Summary.Unwrapped` when the answer has an envelope. In `internal/processing/read.go`, unwrap by the recorded result instead: `Read` takes the flag from its caller, `Viewer.Content` uses the `Summary` it just read, and `Text`, `HTML`, and `Attachment` use `Original.Unwrapped`. In `internal/search/indexer.go`, `document` passes `message.Summary.Unwrapped`
- [X] T020 [US1] Create `internal/processing/journal_test.go`:
  - `TestImportedReport`: both good reports get the summary and list date of `journaled.eml`. The three broken ones show as received, Processed with problems, with `malformed_journal_report`. `unknown-line.eml` shows its journaled message with `unknown_envelope_line`
  - `TestUntrustedReport`: a collected `exchange.eml` and a collected `no-message.eml` show as received with no journal problem, and `Processor.Read` returns no envelope address
  - `TestReadersFollowTheResult`: process a collected report, then make it trusted by adding a `manual_import` row and a `reread` row by SQL. The row, page, text, HTML, attachments, and `Processor.Read` all stay the report's until the reread is recorded, and then all change

### Proof that the report stays whole and private

- [X] T021 [P] [US1] Add `exchange.eml` to `roundTripSamples` in `internal/web/roundtrip_test.go`, so the download test compares its SHA-256 hash. In `TestExportRoundTrip` in `internal/web/exports_roundtrip_test.go`, record that message's result as unwrapped before the export, and adjust the state counts the test expects from the list
- [X] T022 [P] [US1] Extend `TestNoMarkersInLogOrStatus` in `cmd/mailarkiv/markers_test.go`: import a good report, one with no attached message, and one with an unknown line, with a marker in each envelope field and in the unknown line. Wait until they are processed and indexed, then check the log and Status

### Interface and documents

- [X] T023 [P] [US1] Add both kinds to `PROBLEM_KINDS` in `frontend/src/lib/api/messages.ts`, and "Malformed journal report" and "Unknown line in the journal envelope" to `PROBLEM_NAMES` in `frontend/src/lib/message/words.ts`. Cover both in `frontend/src/lib/api/messages.test.ts`
- [X] T024 [P] [US1] Write `docs/adr/0019-journal-report-trust.md` in the format of ADR 0016: trust comes from a message's history, is checked when a result is recorded, and isn't stored. `archive` owns the journal mailbox setting, and `collect` changes it through `archive` inside its own transaction. Take the rejected alternatives from [research](research.md#trust)
- [X] T025 [P] [US1] Update `docs/OPERATIONS.md`. In Processing: how a report is recognized and shown, both problem kinds and their causes, and the separate limits for the report and its journaled message. In Search: attached messages aren't searched, except the one in a trusted report. In Messages and Exports: Download and export return the report

**Checkpoint**: `mise run check` passes, and quickstart scenarios 1 (without the envelope facts and the To searches) and 2 work by hand.

---

## Phase 4: User Story 2 - See and search who received a message (Priority: P2)

**Goal**: The message page shows the envelope, and From, To, and Words find its addresses.

**Independent Test**: Import reports whose envelopes hold addresses found nowhere else. Search for each address in To and in Words, and read the envelope on the page.

- [X] T026 [P] [US2] In `internal/processing/read.go`, have `Read` add every envelope recipient and redirection address to `Recipients`, and the envelope's sender and on-behalf-of address to `From`, beside the header's own. A value with `@` and no spaces goes in as an address, and any other as a name. Extend `TestReadForIndex` in `internal/processing/background_test.go`, with an X.500 name and an empty sender
- [X] T027 [US2] Add `TestJournalSearch` in `internal/search/journal_test.go`, against the real search program:
  - an address found only on a `Bcc` line, only after `Expanded:`, and only after `Forwarded:` is found in To and in Words
  - for `To: <mailbox>, Forwarded: <alias>` with only the alias in the journaled To header, the mailbox is found in To
  - an envelope sender that differs from the From header is found in From, and so is the From header's address. The journaling address is not
  - a report collected from an unmarked source matches none of its envelope addresses
  - after the report is deleted, its `Bcc` address finds nothing
- [X] T028 [US2] In `internal/processing/read.go`, give `Parsed` the envelope, nil unless unwrapped. In `internal/web/view.go`, add `journal` to `contentJSON` as in [the API contract](contracts/http-api.md#get-apimessagesidcontent): `null` unless the result shown is a journaled message, `sender` and `on_behalf_of` as text or `null`, `recipients` in the envelope's order, `type` one of `to`, `cc`, `bcc`, or `recipient`, and `redirection` `null` or `kind` (`expanded` or `forwarded`) with `address`. In `internal/web/content_test.go`, add `journal` to every expected answer in `TestContent`, and add cases for an unwrapped report and for a report shown as received
- [X] T029 [P] [US2] In `frontend/src/lib/api/messages.ts`, add `journal` to `parsedEntries` as a nullable object with picklists for `type` and `kind`, at least one recipient, and camel-case names. In `frontend/src/lib/api/messages.test.ts`, cover `null`, a full envelope, an empty sender, no recipients (refused), and an unknown type (refused). Add the field to the fixtures in `frontend/src/lib/message/load.test.ts` and `frontend/src/lib/message/view.test.ts`
- [X] T030 [US2] Add the envelope's words from [the data model](data-model.md#words) to `frontend/src/lib/message/words.ts`: the sentence "This message came in a journal report. Download original saves the report.", the labels, "(no sender)", "Type unknown" for `recipient`, and "expanded from" and "forwarded from"
- [X] T031 [US2] In `frontend/src/lib/components/MessageHeader.svelte`, show the sentence, then the facts Envelope sender, On behalf of (only when there is one), and Envelope recipients, when `parsed.journal` isn't null. Every value goes through `UntrustedText` with `full`. The recipients fold with `foldAddresses`, as To does. Read `frontend/DESIGN.md` first and use existing patterns
- [X] T032 [US2] Create `frontend/tests/e2e/journal.spec.ts`: import `exchange.eml` and `workmail.eml` from `internal/mailparse/testdata/journal/` with `importRead`. Check the row, the body, the attachment, the sentence, each recipient's type and redirection, a To search for the `Bcc` address, and that the deletion dialog names the journaled message. Compare the downloaded file with the fixture
- [X] T033 [P] [US2] In `docs/OPERATIONS.md`, describe the envelope facts in Messages, why "Envelope sender" isn't the SMTP sender, and in Search which envelope addresses From, To, and Words match

**Checkpoint**: `mise run check` passes, and all of quickstart scenario 1 works by hand.

---

## Phase 5: User Story 4 - See earlier reports after an upgrade (Priority: P2)

**Goal**: Reports imported with an earlier version show their journaled messages after an upgrade, without another import, and Status counts what is left.

**Independent Test**: Open a data directory from the previous version that holds imported reports, kill the server partway, and start it again. The count continues to 0 and every report shows its journaled message.

- [X] T034 [US4] In `internal/sqlitedb/migrations/0007_journal_reports.sql`, fill `reread` with every message whose summary has `has_attachments = 1` and whose history has a `manual_import` or `archive_import` entry. Use `INSERT OR IGNORE`, because a leftover recheck may already be queued
- [X] T035 [US4] In `internal/archive/migrate_test.go`, add `TestMigrateVersion5Catalog` and extend `TestMigrateVersion6Catalog`. Compare every table before and after, and expect in the queue: imported messages with the attachment mark and leftover `parse` rows, each once. Not in it: messages that were only collected, have no attachment mark, aren't processed yet, or couldn't be read
- [X] T036 [US4] In `internal/processing/background.go`, treat the two unreadable cases of a reread differently. An answer from the worker is recorded, even when it says Couldn't be read. A worker that stopped, or a missing or damaged original, keeps the result and the `reread` row, and the message is skipped until the next start or a restored original. Log only the message ID and a category
- [X] T037 [US4] Create `internal/processing/reread_test.go`:
  - `TestRereadKeepsResult`: with a missing original, a damaged one, and a worker that stops, the earlier result and the queue row stay and the message isn't tried again. A new `Processor` with the original back records the new result. An unreadable answer is recorded and leaves the queue
  - `TestCapturesBeforeRereads`: with rereads waiting, a new capture is processed before the next batch of them
  - an unchanged result adds no `index_update` row
- [X] T038 [P] [US4] Add `Rereads` to `ProcessingCounts` in `internal/archive/processed.go`, counted in the same snapshot as the rest, and extend `TestProcessingCounts` in `internal/archive/processed_test.go`
- [X] T039 [US4] In `internal/web/status.go`, add `rereads` to `processingJSON`, always present, and leave the problem count as it is. Update `noProcessing` and the other expected answers in `internal/web/status_test.go`, with one case above 0
- [X] T040 [US4] In `frontend/src/lib/api/status.ts`, add `rereads: count`, with cases in `frontend/src/lib/api/status.test.ts`. In `frontend/src/routes/(app)/status/+page.svelte`, show "Waiting to be read again" in the Processing facts, and check it in `frontend/tests/e2e/status.spec.ts`
- [X] T041 [US4] Add `TestRereadCrash` in `cmd/mailarkiv/crash_test.go`, and `processing` to `statusAnswer` in `cmd/mailarkiv/process_test.go`. Import several reports and stop the server. Through `sqlitedb`, give them the results they'd have as received and queue them in `reread`. Kill the server with `after-processing-commit=kill`. After a restart, expect no message lost or read twice, the count to fall to 0, and every report to show its journaled message
- [X] T042 [P] [US4] In `docs/OPERATIONS.md`, Processing and Status: what is read again after the upgrade, that it runs after new captures and continues after a restart, what Status counts, what happens when an original is missing, and that an earlier marked message without any attachment isn't read again. Fold the version 5 paragraph into this, and keep the `#processing` heading that `docs/adr/0003-mail-libraries.md` links to

**Checkpoint**: `mise run check` passes.

---

## Phase 6: User Story 3 - Collect from a journal mailbox (Priority: P2)

**Goal**: An administrator marks an IMAP source as a journal mailbox, and its reports show their journaled messages. Reports from any other mailbox stay as received.

**Independent Test**: Collect `exchange.eml` from an unmarked source, mark the source, then unmark it. The row, page, and search change each time without a new sync.

### Trust that changes

- [X] T043 [US3] In `internal/sqlitedb/migrations/0007_journal_reports.sql`, create `journal_source` (`imap_source_id INTEGER PRIMARY KEY REFERENCES imap_source (id)`, `STRICT`), empty, so existing sources start unmarked. Update `TestSchemaTables` in `internal/sqlitedb/sqlitedb_test.go`, the owner in `internal/testkit/archtest/archtest_test.go`, and the reset in `TestMIMEUpgrade` in `internal/processing/background_test.go`
- [X] T044 [US3] In `internal/archive/trust.go`:
  - An `imap_collection` entry from a source in `journal_source` now also makes a message trusted.
  - `SetJournalSource(ctx, tx, sourceID, journal)` works in the caller's transaction. It adds or removes the row, and puts each of the source's messages that has a result and no other trusted entry in `reread`. It does nothing when the setting stays the same.
  - `JournalSources(ctx, sourceIDs)` answers like `CollectedCounts`.
- [X] T045 [US3] In `internal/archive/capture.go`, have `commit` compare trust before and after it records the entry. When trust changed and the message has a result, put it in `reread` in the same transaction, and fire the capture signal so processing wakes. This covers imports, archive imports, and collections
- [X] T046 [US3] Extend `internal/archive/trust_test.go`:
  - `TestTrust`: a marked, an unmarked, and a removed marked source, a message in a marked and an unmarked source, and an import beside an unmarked source
  - `TestSetJournalSource`: mark and unmark a source whose messages have every mix of entries and states, and compare the queue. Saving the same setting queues nothing
  - `TestCaptureQueuesReread`: import a processed collected report, and collect one again from a marked source. A message without a result, or already trusted, isn't queued
- [X] T047 [US3] Refuse results read under outdated trust. Add `Trusted` to `ProcessingResult` in `internal/archive/processed.go`. `RecordProcessed`, `RecordReread` (`internal/archive/reread.go`), and `RecordRetry` (`internal/archive/operations.go`) compute trust again in their transaction and, if it differs, change nothing, so the message stays where it was queued. `internal/processing/background.go` sets `Trusted` to the value it read with, for a stopped worker too. Test helpers that record results for imports now need the right value: `record` in `internal/archive/processed_test.go`, `recordProcessed` in `internal/web/helpers_test.go`, and direct calls in `internal/archive/operations_test.go`, `internal/processing/background_test.go`, `internal/search/indexer_test.go`, and `internal/web/problems_test.go`
- [X] T048 [US3] Add `TestRecordRefusesOutdatedTrust` in `internal/archive/trust_test.go`: change the source between reading trust and recording, for first processing, a reread, and a retry. Each stores nothing and stays queued, and recording with the current trust then works

### The setting

- [X] T049 [US3] In `internal/collect/input.go`, `internal/collect/sources.go`, and `internal/collect/edit.go`, add the setting to `SourceInput` (a boolean) and `EditInput` (nil keeps the stored value), and `JournalMailbox` to `Source`. `save` and `Edit` call `archive.SetJournalSource` inside their own transaction, `load` reads `JournalSources`, and `Add` sets it on the source it returns. `signsIn` ignores the setting. Removing a source leaves it as it is
- [X] T050 [US3] Add `TestSourceSettingIsAtomic` in `internal/collect/edit_test.go`: a trigger that aborts inserts into `reread` makes an edit of the name and the setting fail, and the name, the setting, and the queue all stay. Also check that changing only the setting doesn't sign in or start a sync, and that a removed source keeps its row in `journal_source`
- [X] T051 [US3] In `internal/web/sources.go`, accept `journal_mailbox` in `POST /api/sources` and `PATCH /api/sources/{id}`, and return it with every source. Check it before the other fields: anything but `true` or `false`, `null` included, answers 400 with `{"error":"invalid_fields","fields":["journal_mailbox"]}` and saves nothing. The two check routes don't take the field. In `internal/web/sources_test.go`, add `TestJournalMailboxField` (missing, `true`, `false`, `null`, and a string, for add and edit) and the field to the expected answers
- [X] T052 [US3] Extend `TestJournalSearch` in `internal/search/journal_test.go`: mark the source of a collected report and expect its `Bcc` address in To, then unmark it and expect no match in From or To. When the same report was also imported, unmarking changes nothing

### The forms

- [X] T053 [P] [US3] In `frontend/src/lib/api/sources.ts`, add `journal_mailbox` to `sourceEntries`, send it in `addSource` (not in `connectionJSON`, which the check also uses), and send it in `changeJSON` when set. Leave it out of `SOURCE_FIELDS`, because the forms can only send a boolean. Cover this in `frontend/src/lib/api/sources.test.ts`
- [X] T054 [US3] Create `frontend/src/lib/components/JournalMailboxField.svelte`: a checkbox labelled "Journal mailbox" with the help text from [the data model](data-model.md#words), tied to it with `aria-describedby`. Use it in `frontend/src/lib/components/AddSource.svelte` in the step with the name and folders, unchecked on each opening and part of `dirty`, and in `frontend/src/lib/components/EditSource.svelte`. The edit sends the setting only when it differs, through a function in `frontend/src/lib/sources/form.ts` that `frontend/src/lib/sources/form.test.ts` covers
- [X] T055 [US3] In `frontend/src/lib/components/SourceFacts.svelte`, show "Journal mailbox: Yes" or "No" among the rows only the source's page has
- [X] T056 [US3] Extend `frontend/tests/e2e/journal.spec.ts`: collect `exchange.eml` from the test IMAP server with the box unchecked and see it as received. Check the box and see the journaled message without a new sync, then uncheck it and see the report as received again
- [X] T057 [P] [US3] In `docs/OPERATIONS.md`, where it describes adding a source: the setting, when to use it, why imports are trusted whole and a crafted report in an imported mailbox would be unwrapped, how to restrict who can send to a journal mailbox, and that changing the setting reads the source's messages again

**Checkpoint**: `mise run check` passes, and quickstart scenarios 3 and 5 work by hand.

---

## Phase 7: Polish & Cross-Cutting Concerns

**Purpose**: Accessibility of the new screens, the documents that describe the whole feature, and the manual scenarios

- [X] T058 [P] Add the page of an unwrapped report with more than six recipients to `visitEveryScreen` in `frontend/tests/e2e/screens.spec.ts`, folded and unfolded, so axe and the width check run at 1280 and 360 px in both themes. Unfold it by keyboard
- [X] T059 [P] In `frontend/tests/e2e/sources-screens.spec.ts`, check the box in the add form and the edit form by keyboard before the existing axe and width checks
- [X] T060 [P] Update `README.md` (move journal reports out of Planned features) and `docs/OPERATIONS.md`: drop journal reports from "not built yet" in the opening, and correct the lines on attached messages and general reprocessing in "What this version doesn't promise"
- [X] T061 [P] Read `docs/PRODUCT.md` and `docs/ARCHITECTURE.md` against what was built, and correct any difference
- [X] T062 Run [quickstart.md](quickstart.md) scenarios 1 to 5 on a fresh build, scenario 4 with a data directory from release 2026.12.2, and record the results in the pull request
- [X] T063 Run scenario 6 of [quickstart.md](quickstart.md#6-scale) and record its three measurements with the host in the pull request. If saving a marked source takes more than about 2 seconds, look again at the queue statement in `internal/archive/trust.go`
- [ ] T064 Owner only: run scenario 7 of [quickstart.md](quickstart.md#7-the-real-workmail-report) with the real WorkMail report, and record only that it passed or the kind of difference
- [X] T065 Run `mise run check` from `mise.toml` on the finished branch. On macOS, list the Linux-only tests as not run until CI passes on amd64 and arm64

---

## Dependencies & Execution Order

### Phase dependencies

```text
Phase 1 (T001) ─┐
Phase 2 (T002–T009) ─┴─> Phase 3: US1 ─┬─> Phase 4: US2 ─┬─> Phase 6: US3 ─> Phase 7
                                       └─> Phase 5: US4 ─┘
```

- **Phase 1 and Phase 2** don't depend on each other. Both must be done before US1.
- **US1** is the walking skeleton. Every other story needs its parser, trust rule, and `unwrapped` flag.
- **US2 and US4** both need only US1. They share `docs/OPERATIONS.md` and `internal/processing/`, but no function.
- **US3** needs US2, because T052 and T056 extend its search and browser tests, and US4, because T036 decides how a reread that fails is handled.
- **T064** needs the owner and the real report. It doesn't block review, but SC-007 stays open until it's done.

### Within each story

- **US1**: T010 and T011, then T012 to T014. T015, T016, T017 in order. T018 needs T013, and T019 needs T016 to T018. T020 to T022 need T019. T023 to T025 can go at any time after T010.
- **US2**: T026 then T027. T028 after T026, because both change `internal/processing/read.go`. T029, T030, T031 in order. T032 needs T028 and T031.
- **US4**: T034 then T035. T036 then T037. T038, T039, T040 in order, because the browser test needs the server's new field. T041 needs T036 and T039.
- **US3**: T043, T044, T045, T046 in order. T047 then T048. T049 needs T044, T050 and T051 need T049, and T052 needs T047. T054 and T055 need T053. T056 needs T051 and T054.

## Parallel Opportunities

| Phase | Together |
| ----- | -------- |
| 2 | T008 and T009, after T007 |
| 3, start | T010 and T011 |
| 3, end | T021, T022, T023, T024, and T025 |
| 4 | T026 (Go) and T029 (frontend), and T033 at any time |
| 5 | T034 to T035, T036 to T037, and T038 to T040 are three separate chains. T042 can run beside them |
| 6 | T053 to T055 beside T047 to T052, since the frontend only needs the contract. T054 and T055 can share the time after T053. T057 at any time |
| 7 | T058 to T061 |

```text
# User Story 1, once T019 is done:
T021 internal/web/roundtrip_test.go, internal/web/exports_roundtrip_test.go
T022 cmd/mailarkiv/markers_test.go
T023 frontend/src/lib/api/messages.ts, frontend/src/lib/message/words.ts
T024 docs/adr/0019-journal-report-trust.md
T025 docs/OPERATIONS.md

# User Story 2:
T026 internal/processing/read.go
T029 frontend/src/lib/api/messages.ts

# User Story 4:
T034 internal/sqlitedb/migrations/0007_journal_reports.sql
T036 internal/processing/background.go
T038 internal/archive/processed.go

# User Story 3, once T046 is done:
T047 internal/archive/processed.go and its callers
T053 frontend/src/lib/api/sources.ts, then T054 and T055 in frontend/src/lib/components/
```

## Implementation Strategy

### MVP first

1. T001, then Phase 2 as its own commit.
2. Phase 3. Stop at its checkpoint and import both synthetic reports by hand.

That is a useful product on its own: an imported journal archive can be read and searched. Bcc recipients, earlier reports, and journal mailboxes come next.

### Incremental delivery

Each phase ends in a commit or a few that pass `mise run check`. All of them merge as one pull request, so migration 0007 ships once and no release holds half of the feature.

1. Phases 1 and 2: no visible change
2. US1: imported reports show and can be searched
3. US2: envelope on the page, and Bcc in search
4. US4: earlier imports catch up after an upgrade
5. US3: journal mailboxes
6. Phase 7: accessibility checks, documents, and manual scenarios
