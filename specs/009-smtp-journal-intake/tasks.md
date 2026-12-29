# Tasks: Receive journal mail over SMTP

**Input**: Design documents from `specs/009-smtp-journal-intake/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/http-api.md](contracts/http-api.md), [contracts/smtp.md](contracts/smtp.md), [quickstart.md](quickstart.md)

**Tests**: Included, because the plan names a check for each [risk](plan.md#risks-and-checks). Tests come right after the code they check, since a Go package with a test for a missing function doesn't build. Expected values come from the spec and the contracts, never from running the code.

**Organization**: One phase per user story, in the order of the plan's [slices](plan.md#slices). Phase 7 is slice 5, which makes stories 1 to 4 usable for an operator. Story 5 follows it, because its trial needs a finished guide.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel with the tasks next to it: different files, and nothing unfinished it depends on
- **[Story]**: The user story the task belongs to
- Paths are relative to the repository root

## Rules for every task

- **One migration.** Phases 2 and 3 edit the same new file, `internal/sqlitedb/migrations/0008_smtp_intake.sql`. It isn't released until the pull request merges. Delete any local data directory that an earlier phase's build opened, because its catalog already counts as version 8.
- **Each checkpoint passes `mise run check`.** Report any check that couldn't run, and why. On macOS, tests in `_linux_test.go` files count as not run until CI passes.
- **No requirement numbers in code or test comments.** `AGENTS.md` forbids `FR-…`, `SC-…`, and story numbers there. Give the reason instead.
- **No source address, envelope address, or message content** in a log line or in the text of an error that gets logged.
- **Synthetic data only.** Use `example.test` addresses and documentation networks such as `192.0.2.0/24`.
- **Line endings in fixtures.** The files in `internal/mailparse/testdata/journal/` use bare `LF`. An SMTP message always ends in `CR LF`, so such a file can't arrive unchanged. Convert it to `CR LF` first, and compare with an import of the converted bytes.

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Record the one exception to the constitution before any code relies on it

- [X] T001 Write `docs/adr/0022-own-smtp-receiver.md` in the format of `docs/adr/0019-journal-report-trust.md`: MailArkiv has its own receive-only SMTP server on the standard library. Give the `go-smtp` v0.26.0 faults, the rejected alternatives, and the risk from [research 1](research.md#1-our-own-receive-only-smtp-server-instead-of-go-smtp), and the end-of-message rule from [research 2](research.md#2-reading-a-message-byte-for-byte). The decision's date is 2026-12-25
- [X] T002 Change what chose `go-smtp`: the SMTP row and a dated amendment in `docs/adr/0003-mail-libraries.md`, the first paragraph of the decision in `docs/adr/0020-smtp-journal-intake-inside-the-server.md`, and the "Email protocols" row in `docs/ARCHITECTURE.md`. Each links to ADR 0022

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Free the name `journal_source` before a second kind of source needs one ([research 7](research.md#7-trust)). Nothing changes for users.

**⚠️ CRITICAL**: No story can start before this phase is done. It lands as its own commit, such as `refactor(archive): …`, and both tasks only build together.

- [X] T003 Create `internal/sqlitedb/migrations/0008_smtp_intake.sql` with `ALTER TABLE journal_source RENAME TO imap_journal_source`. In `internal/archive/trust.go`, use the new table name in the `trusted` condition, and rename `SetJournalSource` to `SetIMAPJournalSource` and `JournalSources` to `IMAPJournalSources`. Update the callers in `internal/collect/edit.go` and `internal/collect/sources.go`
- [X] T004 Move the tests to the new names: `internal/archive/trust_test.go`, `internal/collect/edit_test.go`, `internal/search/journal_test.go`, the table list of `TestSchemaTables` in `internal/sqlitedb/sqlitedb_test.go`, `assertJournalUpgrade` in `internal/archive/migrate_test.go`, `tableOwners` in `internal/testkit/archtest/archtest_test.go`, and the `DROP TABLE` list of `TestMIMEUpgrade` in `internal/processing/background_test.go`

**Checkpoint**: `mise run check` passes. Journal mailboxes work as before, also on a catalog from version 7.

---

## Phase 3: User Story 1 - Archive a mail server's copies (Priority: P1) 🎯 MVP

**Goal**: An administrator adds an SMTP source, enters its address in their mail server, and sees new mail arrive in the archive.

**Independent Test**: Start the server with `--smtp-listen`, add a source, and deliver a message to its address. It's in the list, its download has the hash of what was sent, and its history names the source, the time, and the envelope sender. Then deliver a synthetic Exchange report to a second source that is marked as sending journal reports, and see the message inside it.

This phase already requires encryption, a correct address, and an allowed network for every message. Story 2 adds the rest of the defense.

### The protocol

- [X] T005 [US1] Create `internal/smtpserver/data.go` with an `io.Reader` over a message after `DATA`. Only `CR LF . CR LF` ends it, and the `CR LF` of the `DATA` command counts as the first one, so `.` `CR LF` straight away is an empty message. The message keeps its last `CR LF`. The reader removes one leading dot from a line that follows `CR LF` and changes nothing else. When the connection ends early it returns `io.ErrUnexpectedEOF`, never `io.EOF`, and both ends repeat on later reads. Add the rule `"internal/smtpserver": {}` to `allowedImports` in `internal/testkit/archtest/archtest_test.go`, because a parser of untrusted input imports no other module
- [X] T006 [US1] Create `internal/smtpserver/data_test.go`, and add its fuzz run to `server:test` in `mise.toml`:
  - `TestDataReader`: dots at line starts, bare `CR` and `LF`, 8-bit bytes, a line of 1,000,000 bytes, a message ending in `CR CR LF`, an empty message, and the end mark split across reads at every position
  - Every other line ending around the final dot (`LF . LF`, `LF . CR LF`, `CR . CR`, `CR LF . LF`, `CR LF . CR`) doesn't end the message, and what follows it stays part of the message
  - A connection cut at every byte before the end mark gives `io.ErrUnexpectedEOF`
  - `FuzzDataReader`: encoding any message and reading it back gives the same bytes, and any raw input ends exactly at its first `CR LF . CR LF`. Run it with `-fuzztime 10s`, like `FuzzBoundaryScanner`, and name both in the task's description
- [X] T007 [US1] Create `internal/smtpserver/replies.go`, `internal/smtpserver/session.go`, and `internal/smtpserver/server.go`:
  - The commands `EHLO`, `HELO`, `STARTTLS`, `MAIL`, `RCPT`, `DATA`, `RSET`, `NOOP`, `VRFY`, and `QUIT`, in any letter case, with [the announced extensions](contracts/smtp.md#announced), [the replies](contracts/smtp.md#replies), and [the rules](contracts/smtp.md#rules). Replies are a closed list of constants, so no error text can reach a sender
  - A command line is at most 4,096 bytes. A longer one gets `421 4.5.2 Line too long. Try again later.` and closes the connection
  - `STARTTLS` closes the connection if anything arrived before the handshake, and afterwards forgets all session state. TLS 1.2 is the oldest version, with only the ECDHE suites that use AES-GCM or ChaCha20-Poly1305
  - The caller supplies the certificate for each handshake and an interface with two questions: may this recipient receive from this address, and store this message. Storing answers with a closed outcome. In this phase, anything but stored gets `451 4.3.0 The message wasn't stored. Try again later.` Before it replies, the server reads the message to its end mark, because a failed capture stops reading early
  - The connecting address is a `netip.Addr` after `Unmap` and `WithZone("")`, because `netip.Prefix.Contains` is false for an address with a zone
  - Stopping closes the port and every connection, and returns only after every delivery has returned
- [X] T008 [US1] Create `internal/smtpserver/session_test.go` against a fake backend that records what it stores: the standard library's `net/smtp` client delivers a message byte for byte, two messages on one connection stay apart, commands sent ahead get their replies in order, one refused recipient doesn't affect the others, quotes and letter case in the local part, an empty and a non-ASCII sender, `MAIL` parameters, `AUTH`, `BDAT`, an unreadable command, a command out of order, plain text sent after `STARTTLS`, TLS 1.1, and TLS 1.2 with an AES-CBC suite

### The catalog and the capture

- [X] T009 [US1] Create `internal/intake/network.go`, which parses the allowed networks into `[]netip.Prefix`, "1 to 100 networks per source". "A single address becomes a `/32` or `/128`." "Host bits are cleared: `192.0.2.7/24` is saved as `192.0.2.0/24`." "An IPv4 address or range written as IPv6 (`::ffff:192.0.2.1`, `::ffff:192.0.2.0/120`) becomes IPv4." "Refused: a `/0`, an address with a zone, and a repeat of a network already in the list. This is checked after the changes above, so `::ffff:0:0/96`, which becomes `0.0.0.0/0`, is refused too." Cover each rule in `internal/intake/network_test.go`, with a repeat after host bits are cleared, an IPv4 range written as IPv6, and `::ffff:0:0/96`. Add `internal/intake` to `allowedImports` in `internal/testkit/archtest/archtest_test.go`, with `internal/archive`, `internal/opstatus`, `internal/smtpserver`, and `internal/sqlitedb`
- [X] T010 [US1] Extend `internal/sqlitedb/migrations/0008_smtp_intake.sql` with the `STRICT` tables of [the data model](data-model.md#stored), and declare their owners in `tableOwners` in `internal/testkit/archtest/archtest_test.go`:
  - `smtp_source` (`internal/intake`): `id` INTEGER PRIMARY KEY ("Rows are never deleted, so IDs aren't reused"), `name` TEXT NOT NULL ("1 to 100 characters after trimming, as for an IMAP source"), `address_key` TEXT, unique ("The 26 lowercase characters before the `@`. NULL exactly when `removed_at` is set", as a `CHECK`), `created_at` INTEGER NOT NULL, and `removed_at` INTEGER
  - `smtp_source_network` (`internal/intake`): `source_id` INTEGER NOT NULL → `smtp_source`, and `network` TEXT NOT NULL ("A canonical prefix such as `192.0.2.0/24` or `2001:db8::1/128`"), with both as the primary key
  - `smtp_journal_source` (`internal/archive`): `smtp_source_id` INTEGER PRIMARY KEY → `smtp_source`
  - `smtp_source_delivery` (`internal/archive`): `smtp_source_id` INTEGER PRIMARY KEY → `smtp_source`, `messages` INTEGER NOT NULL, `last_delivery_at` INTEGER NOT NULL
  - `source_observation`, rebuilt as in `0004_archive_import.sql`: `source_type` also allows `smtp_delivery`, `smtp_source_id` INTEGER → `smtp_source` ("Set exactly for `smtp_delivery`"), `envelope_sender` TEXT ("Only for `smtp_delivery`. NULL means that the sender gave none (`<>`). Valid UTF-8"), all four existing indexes, and a unique index on (`smtp_source_id`, `message_id`) where the source is set
  - In `internal/sqlitedb/sqlitedb_test.go`, extend `TestSchemaTables`, `TestSourceTypeAcceptsImportCollectionAndArchiveImport` (rename it), and `TestObservationColumnsMatchTheirType`, and add a test for the `smtp_source` rules. `TestMIMEUpgrade` in `internal/processing/background_test.go` must also drop the four new tables before it sets `user_version=4`
- [X] T011 [US1] Add `TestMigrateVersion7Catalog` in `internal/archive/migrate_test.go`, after the pattern of `TestMigrateVersion6Catalog`: a catalog with an import, a collection, an archive import, a marked journal mailbox, and a removed source. After opening, every row and ID is unchanged, `journal_source` is `imap_journal_source` with the same rows, and the new tables are empty. Add the two new columns to what the version 5 and 6 tests expect
- [X] T012 [US1] Add `DeliveryEntry` with the time, the source ID, and a nullable envelope sender to the closed `Entry` interface in `internal/archive/archive.go`, and read it in `entryColumns`, `entryRow`, `targets`, and `entry` in `internal/archive/catalog.go`. In `internal/archive/snapshot.go`, refuse an envelope sender that isn't valid UTF-8, as for the other text columns. Extend `TestSnapshotReadsHistory` and `TestSnapshotRefusesInvalidUTF8` in `internal/archive/snapshot_test.go`
- [X] T013 [US1] In `internal/archive/trust.go`, let the `trusted` condition also accept a delivery from a source in `smtp_journal_source`, and add `SetSMTPJournalSource` and `SMTPJournalSources` beside the IMAP functions, sharing their code. In `internal/archive/trust_test.go`, extend `TestTrust` with a marked, an unmarked, and a removed marked SMTP source, a delivery beside a collection and beside an import, and an IMAP and an SMTP source with the same ID of which only one is marked. Run `TestSetJournalSource` and `TestCaptureQueuesReread` for both kinds
- [X] T014 [US1] Create `internal/archive/delivered.go` with `StoreDelivered`, a third kind of capture after the pattern of `internal/archive/collected.go`. It takes the body, the envelope sender, and the IDs of all accepted sources, without repeats:
  - In the capture's one transaction it adds an entry for each source with `ON CONFLICT … DO NOTHING`, sets `latest_observation_id` only when it added one, raises `messages` only for an added entry, and sets `last_delivery_at` for every source. `last_delivery_at` follows the clock, also back
  - It refuses an empty message, doesn't check for a mail header, and gives `Dropped` when the body ends with an error. A failure is logged here as `delivery not stored` at ERROR with `category` and `error`, because the returned `Failed` holds only the category. It adds no event to `opstatus`, because intake counts it
  - `DeliveryCounts(ctx, sourceIDs)` returns `messages` and `last_delivery_at` for each source, as `CollectedCounts` does
- [X] T015 [US1] Create `internal/archive/delivered_test.go`: new bytes, the same delivery again (one entry, one count, a newer time, nothing else changed), two sources in one delivery, one source that has the message already and one that doesn't, the same bytes from an import and a collection, the same bytes on two connections at once (extend the pattern of `internal/archive/concurrent_test.go`), a message without a mail header, an empty one, one of exactly 150,000,000 bytes and one byte more, a body cut short that leaves no temp file, and each storage failure of `TestStoreCollectedStorageFailure`
- [X] T016 [US1] In `startIn` in `internal/archive/operations.go`, lower `smtp_source_delivery.messages` for each source of a deleted message, and leave `last_delivery_at`. Extend `TestDeleteMessageInAnyState` and `TestConcurrentDeletions` in `internal/archive/operations_test.go`, and `TestDeleteAndRecapture` in `internal/archive/collected_test.go` with a message that is delivered again after its deletion

### Sources and deliveries

- [X] T017 [US1] Create `internal/intake/intake.go` and `internal/intake/sources.go` with the module, and `internal/intake/sources_test.go`:
  - `Open` loads the active sources (ID, address, networks) into memory. It gets the catalog, the archive, a logger, a clock, and whether an SMTP listen address is set
  - `Add` takes a name, networks, and whether the sender sends journal reports. It answers a typed error when intake is off, and one that names `name` or `networks` when a rule is broken, as `InvalidFieldsError` does in `internal/collect/input.go`. The name has "1 to 100 characters after trimming, as for an IMAP source". The address is 26 lowercase characters from `crypto/rand.Text`. Source, networks, and the journal report setting (through `archive.SetSMTPJournalSource`) commit in one transaction, and only then does the source enter memory
  - `Sources` and `Source` return a source with its networks, setting, message count, and last delivery. Only `Source` and `Add` return the address
  - `Labels` gives the name and whether the source was removed for the history and the manifest, as `internal/collect/labels.go` does
- [X] T018 [US1] Create `internal/intake/deliver.go`, which answers `smtpserver`'s two questions, and `internal/intake/deliver_test.go`. A recipient is accepted when its local part, in lowercase, is an active source's address and one of that source's networks contains the connecting address. Compare with every source in constant time. Storing calls `archive.StoreDelivered`, with bytes of the sender that aren't UTF-8 replaced by `U+FFFD` and `<>` as no sender. Only `Stored` counts as stored. Every other result, and an error from `StoreDelivered` (as the `row-read` fault gives), maps to a failure
- [X] T019 [P] [US1] Create `internal/intake/certificate.go`, which makes a temporary ECDSA P-256 certificate in memory at each start, and `internal/intake/certificate_test.go`. No file is written
- [X] T020 [US1] In `internal/cli/serve.go`, add `--smtp-listen ADDR`. Open the port after recovery and before the web port, and log `smtp listening` with `addr` and `certificate` set to `temporary` before `listening`, so whoever waited for `listening` can read the address. A port that can't be opened exits with cause `smtp_port`. The catalog closes only after the SMTP server has stopped. Without the flag, no port opens and the module still answers for its sources. Add the flag to the usage text in `internal/cli/cli.go`, and `internal/intake` and `internal/smtpserver` to `internal/cli` in `allowedImports` in `internal/testkit/archtest/archtest_test.go`
- [X] T021 [US1] Add a delivery helper to a new `internal/testkit/testutil/smtp.go`: it sends raw bytes over `STARTTLS`, accepts any certificate, and returns the reply to each step. Go's `net/smtp` turns a bare `LF` into `CR LF`, so the helper writes the message itself. In `internal/cli/serve_test.go`, add the `smtp_port` cause, and check that a server without the flag logs no `smtp listening`

### The API, the history, and the manifest

- [X] T022 [US1] Add `Intake` to `Deps` and `server` in `internal/web/web.go`, required also when intake is off, and create `internal/web/smtp_sources.go` with `POST /api/sources/smtp` and `GET /api/sources/smtp/{id}` as in [the contract](contracts/http-api.md#smtp-sources). In `internal/web/sources.go`, `listSources` gains `intake` and the SMTP sources without their addresses, sorted by name, then type, then ID, and every IMAP answer gains `type`. `decodeJournalMailbox` has its field name built in, so give it the name, for `journal_reports`. Leave `quiet` to story 4. Allow `internal/intake` for `internal/web` in `internal/testkit/archtest/archtest_test.go`, and pass the module in `internal/cli/serve.go`
- [X] T023 [US1] Give the harness in `internal/web/web_test.go` an intake module with a listening option. In `internal/web/access_test.go`, `routePath`, `requestBody`, and `sourceState` need an SMTP source and its tables, so the tests that run every route cover the new ones. Create `internal/web/smtp_sources_test.go`: adding with and without `journal_reports`, each rule's 400 `invalid_fields` with the right field, 409 `intake_off`, 404 `not_found`, the list's order and its IMAP and SMTP source with the same ID, and that only the source's own answers hold the address. Add `type` to the expected answers in `internal/web/sources_test.go`. In a new `internal/cli/smtp_test.go`, start the real binary with `--smtp-listen 127.0.0.1:0`, add a source over the API, deliver a message with dots at line starts, bare `LF`, and 8-bit bytes, and compare the download with what was sent
- [X] T024 [US1] In `encodeEntries` in `internal/web/messages.go`, add the kind `smtp_delivery` from [the contract](contracts/http-api.md#message-history), with a `null` sender when there was none and `removed` for the source. Cover both in `internal/web/messages_test.go`
- [X] T025 [US1] Add the manifest's kind from [the contract](contracts/http-api.md#export-manifest): `Intake` in `Config` and the labels in `readHistory` in `internal/export/export.go`, `writeHistory` in `internal/export/manifest.go`, the rule in `internal/testkit/archtest/archtest_test.go`, and the strict decoder in `internal/testkit/exporttest/exporttest.go`. Pass the module in `internal/cli/serve.go`, `internal/web/web_test.go`, and `internal/export/export_test.go`. Extend `TestManifestHistory` in `internal/web/exports_manifest_test.go`, and check that the file contains neither the source's address nor its networks
- [X] T026 [P] [US1] In `internal/processing/journal_test.go`, add `TestDeliveredReport`: `exchange.eml` and `workmail.eml`, converted to `CR LF`, delivered by a marked source, give the same sender, subject, date, bodies, attachments, and envelope as an import of the same bytes into a second archive. An ordinary message from a marked source shows as any other message. In `internal/search/journal_test.go`, find a delivered report by its `Bcc` address

### The interface

- [X] T027 [P] [US1] In `frontend/src/lib/api/sources.ts`, parse `intake` and a list that varies by `type`. Create `frontend/src/lib/api/smtp-sources.ts` for adding and reading a source, with the outcomes `intake_off`, `not_found`, and `invalid_fields`, and export it from `frontend/src/lib/api.ts`. In `frontend/src/lib/api/messages.ts`, add the `smtp_delivery` entry. Cover them in `frontend/src/lib/api/sources.test.ts`, a new `frontend/src/lib/api/smtp-sources.test.ts`, and `frontend/src/lib/api/messages.test.ts`
- [X] T028 [US1] Show an SMTP entry with the source's name, "removed" where it applies, and the envelope sender or "No sender given", in `frontend/src/lib/components/HistoryDrawer.svelte`, `EntryName.svelte`, `MessageHeader.svelte`, and `DeleteMessage.svelte` in the same folder, and in `entryName` in `frontend/src/lib/format/row.ts` with a case in `frontend/src/lib/format/row.test.ts`. The last `{:else}` in `DeleteMessage.svelte` assumes an archive import, so make it explicit. Every value goes through `UntrustedText`
- [X] T029 [US1] In `frontend/src/routes/(app)/sources/+page.svelte`, list both kinds, keyed by type and ID, with each SMTP source's message count and last delivery, or "Nothing delivered yet". Only IMAP sources make the page reload itself. The buttons are **Add a mailbox** (primary) and **Add a mail server**, which works without the key file. With intake off, a notice says so and links to the guide, and the second button is gone. Put the link beside `KEY_GUIDE_URL` in `frontend/src/lib/sources/describe.ts`. Read `frontend/DESIGN.md` first
- [X] T030 [US1] Create `frontend/src/lib/components/AddMailServer.svelte`, a drawer opened by the address `/sources?add=smtp`, with one step. `frontend/src/routes/(app)/sources/+page.svelte` opens the mailbox drawer for any `add` today, so limit that to `/sources?add`. The fields: name, networks (one per line), and the journal report box, off by default. Its text says to turn it on only for a server that wraps every message in a report, and not for Postfix or Google Workspace. Reuse `ModalDrawer`, `FormField`, and `isValidName` and `trimSourceField` from `frontend/src/lib/sources/form.ts`. Saving opens the source's page
- [X] T031 [US1] Create `frontend/src/routes/(app)/sources/smtp/[id]/+page.ts` and `+page.svelte` beside it: the address with a copy button after the pattern of `frontend/src/lib/components/FullHash.svelte`, a line that says any domain leading to this server works after the `@`, the last delivery or "Nothing delivered yet", the message count, the networks, and whether the sender sends journal reports. An unknown ID shows the same state as an unknown mailbox
- [X] T032 [US1] Replace "Add a source" with "Add a mailbox" where it means a mailbox: `frontend/src/lib/components/AddSource.svelte`, `frontend/src/routes/(app)/+page.svelte`, `README.md`, `docs/DEVELOPMENT.md`, `docs/OPERATIONS.md`, and the specs `sources.spec.ts`, `sources-manage.spec.ts`, `sources-states.spec.ts`, and `sources-screens.spec.ts` in `frontend/tests/e2e/`. Two sentences already say "mailbox", so "add a source" becomes "add it under Sources" there: the note in `frontend/src/lib/components/EditSource.svelte`, and the link in `frontend/src/routes/(app)/import/+page.svelte`, which `frontend/tests/e2e/import-flow.spec.ts` finds by its text
- [X] T033 [US1] Start the section "Receive mail over SMTP" in `docs/OPERATIONS.md` with what the notice links to: the `--smtp-listen` flag, and adding a mail server on Sources. Phase 7 completes it. Renaming the heading breaks the link
- [X] T034 [US1] Add an SMTP option to `ServerOptions` in `frontend/tests/e2e/support/server.ts`, which passes `--smtp-listen 127.0.0.1:0` and reads the port from the log again after each restart, and a sender to a new `frontend/tests/e2e/support/smtp.ts`. Create `frontend/tests/e2e/smtp-sources.spec.ts`: add a mail server on a server without a key file, copy its address, deliver a message, and see it in the list, in the history with source and sender, and in the source's count. Then restart without the option, and see the notice and the source still listed
- [X] T035 [US1] Extend `visitSourceScreens` in `frontend/tests/e2e/sources-screens.spec.ts` with the drawer, its field problems, the new page before and after a delivery, the list with both kinds, and the notice, so all of them meet the contrast rules and fit 360 px. Add the history of a delivery to `visitEveryScreen` in `frontend/tests/e2e/screens.spec.ts`

**Checkpoint**: `mise run check` passes, and [quickstart story 1](quickstart.md#story-1-archive-copies) works by hand.

---

## Phase 4: User Story 2 - Keep everyone else out (Priority: P1)

**Goal**: Only the administrator's own mail server can put mail in the archive, and a stranger's mail that it copies there can't pass as something else.

**Independent Test**: Deliver from a network that isn't allowed, to a wrong address, and without encryption. Nothing is stored. A crafted report through a source of plain copies shows as received. After the address is replaced, the old one stops working at once.

### Refusing

- [X] T036 [US2] In `internal/smtpserver/server.go`, ask first whether any source allows the connecting address, and if none does, send `421 4.7.1 Not accepted from this network. Try again later.` and close before reading any command. Such a connection holds no slot, and its write has a short deadline, so a stranger can't keep it open. Answer the question in `internal/intake/deliver.go` from the active sources in memory. Without a source, every connection is turned away. A connection that was turned away gets no log line
- [X] T037 [US2] Create `internal/intake/refusals.go`, the one place that records a refusal. For now it logs `delivery refused` at WARN with `reason` and, when known, `source_id`, for `unknown_address`, `network_not_allowed`, and `no_encryption`. `smtpserver` reports a refusal it decided itself, such as `MAIL` without encryption, through its interface. The reply to an unknown address and to a source that doesn't allow the network is the same constant
- [X] T038 [US2] In `internal/intake/deliver.go`, check again when the last byte has arrived that every accepted source still has that address and allows that network. Wrap the body in a reader that returns an error instead of `io.EOF` when one doesn't, so the capture gives `Dropped` and nothing is stored, and reply `451 4.7.1 Address not accepted. Try again later.` From this check until `StoreDelivered` returns, hold a read lock that editing, replacing, and removing take for writing before they open their transaction. Otherwise a delivery to the old address could commit after the replacement was confirmed. Release it on every path, and take it only once per delivery
- [X] T039 [US2] Create `internal/smtpserver/refusal_test.go` and extend `internal/intake/deliver_test.go`:
  - Every combination of an allowed, another source's, and an unlisted network with a correct, a wrong, a replaced, and another source's address, with and without encryption, for IPv4, IPv6, and an IPv4 address that connects as IPv6. Only the correct combination stores anything
  - The replies for an unknown address and a network that isn't allowed are the same bytes. The log tells them apart, with no address in it
  - A replacement, a removal, and a network taken off the list, each during a transfer: nothing is stored, and the change takes effect. The same changes against a delivery that is committing, under the race detector

### Managing a source

- [X] T040 [US2] Create `internal/intake/edit.go` with `Edit` (fields left out stay), `ReplaceAddress` ("Replacing the address overwrites `address_key`. The old one isn't kept."), and `Remove` (sets `removed_at`, clears `address_key`, deletes the network rows, and keeps the messages, the history, and the `smtp_journal_source` row), and `internal/intake/edit_test.go`. Each commits first, then changes the active sources, and works while intake is off. `Edit` changes the journal report setting through `archive.SetSMTPJournalSource` in its transaction, so a failure leaves everything as it was
- [X] T041 [US2] Add `PATCH` and `DELETE /api/sources/smtp/{id}` and `POST /api/sources/smtp/{id}/replace-address` in `internal/web/web.go` and `internal/web/smtp_sources.go` as in [the contract](contracts/http-api.md#smtp-sources). In `internal/web/smtp_sources_test.go`, cover each field alone and left out, broken rules, a removed source's 404 on every route, and all three with intake off. Add the routes' bodies to `requestBody` in `internal/web/access_test.go`
- [X] T042 [P] [US2] In `internal/processing/journal_test.go`, extend `TestUntrustedReport` with a crafted report from an unmarked SMTP source: it shows as received, with the message inside it as an attachment. Mark the source and expect the message inside after the reread, unmark it and expect the report again, and remove a marked source and expect no change
- [X] T043 [US2] Add the three calls to `frontend/src/lib/api/smtp-sources.ts` and `frontend/src/lib/api/smtp-sources.test.ts`. Create `frontend/src/lib/components/EditMailServer.svelte` for the name, the networks, and the journal report box. Move the fields it shares with `AddMailServer.svelte` into a component of their own
- [X] T044 [US2] In `frontend/src/routes/(app)/sources/smtp/[id]/+page.svelte`, add **Edit**, **Replace address**, and **Remove**. The last two ask first with `ConfirmDialog`. Replacing says that copies already queued for the old address will be refused, and that a second source avoids a gap. Removing says that messages and history stay. `frontend/src/lib/components/RemoveSource.svelte` has text for mailboxes only, so give it the text for a mail server or keep it apart
- [X] T045 [US2] In `frontend/tests/e2e/smtp-sources.spec.ts`, replace an address and see the old one refused and the new one work, change the networks, and remove the source and see its name in a message's history. Add the edit drawer and both dialogs to `frontend/tests/e2e/sources-screens.spec.ts`

**Checkpoint**: `mise run check` passes, and [quickstart story 2](quickstart.md#story-2-keep-others-out) works by hand, apart from what it expects on Status.

---

## Phase 5: User Story 3 - Lose nothing when something fails (Priority: P1)

**Goal**: When the disk fills up, the server crashes, or the operator restarts it, the sending server keeps its copies and delivers them later.

**Independent Test**: Make storage fail and kill the server at each step of a delivery. Then send again, and compare the archive with what was sent.

### Replies and limits

- [X] T046 [US3] Give each outcome its reply from [the contract](contracts/smtp.md#replies) in `internal/smtpserver/session.go` and `internal/intake/deliver.go`: `552` over the limit, `554` for an empty message, `452` for a full disk, and `451` for any other storage failure. `MAIL` with a declared `SIZE` over 150,000,000 gets `552` at once. In `internal/intake/refusals.go`, log `too_large`, `empty`, and `unreadable_command` as `delivery refused`. `archive` has already logged a storage failure, so don't log it again. Only an error that `StoreDelivered` returns, as from `row-read`, is logged here, as `delivery not stored` at ERROR with the category `catalog_write_failed` and the error
- [X] T047 [US3] In a new `internal/smtpserver/reply_test.go` and `internal/intake/deliver_test.go`, check the exact reply for every row of the contract's table except those for connections, time, the 101st recipient, and stopping, which T049 and T055 check. Only a message over the limit and an empty one get a permanent refusal, and the only other `5xx` is `502` for a command that MailArkiv doesn't support. Include `RCPT` and `DATA` sent ahead of a refused `MAIL`, a message over the limit whose sender keeps writing until the end mark, and the next message on the same connection after each refusal
- [X] T048 [US3] In `internal/smtpserver/server.go` and `internal/smtpserver/session.go`, add [the limits](research.md#5-limits-on-connections-and-time) as constants: 50 connections from allowed networks, 5 minutes for the next command or data, 1 minute for the TLS handshake, 1 hour for one connection, and 100 recipients. Replies have a write deadline too. Report `too_many_connections` and `tls_failed`, the second with its error, to `internal/intake/refusals.go`. In `internal/intake/deliver.go`, report `interrupted` with its error for each source of a delivery whose body breaks off, whichever side ended it
- [X] T049 [US3] Create `internal/smtpserver/limits_test.go`. Run the time limits in a `testing/synctest` bubble over `net.Pipe`, so the constants stay constants: a silent client before and after `EHLO`, during `DATA` (closed without a reply), and in the handshake, a client that sends one byte every 4 minutes until the hour is over, the 51st connection, a free slot after one closes, and the 101st recipient. Cut the connection after each command and inside a message, with and without an orderly TLS close. Nothing of a cut message is stored. Check the contract's exact reply for each limit. In `internal/intake/deliver_test.go`, a body that breaks off is logged as `interrupted` for one source and for each of two, and one that fails the second check of its address isn't
- [X] T050 [US3] Make stopping gentle in `internal/smtpserver/server.go` and `internal/cli/serve.go`: on SIGTERM, close the port, send idle connections `421 4.3.2 Shutting down. Try again later.`, give deliveries in progress the same 5 seconds as HTTP requests, then cut their connections. The catalog closes only after every delivery has returned. A handshake cut by stopping isn't reported as `tls_failed`, and a message cut by it isn't reported as `interrupted`

### The operator's certificate

- [X] T051 [US3] Add `--smtp-cert PATH` and `--smtp-key PATH` in `internal/cli/serve.go` and the usage text in `internal/cli/cli.go`: "Both or neither, and only with `--smtp-listen`. Anything else is a usage error, exit code 2". Files that can't be used at startup exit with cause `smtp_certificate`. `smtp listening` then logs `certificate` as `files`. In `internal/intake/certificate.go`, compare both files' size and change time for each new connection and load them again when they differ. If that fails, keep the earlier certificate, remember since when, and log `certificate not loaded` once for each changed pair of files
- [X] T052 [US3] In `internal/intake/certificate_test.go`, cover a renewal, a renewal that arrives one file at a time, a broken file and its repair, a deleted file, one log line for many connections, and connections that keep working through each. In `internal/cli/serve_test.go`, cover each wrong combination of the three flags, and the cause for a missing file and for a key that doesn't match its certificate. A certificate problem never puts the key's content in the log

### Proof with the real binary

- [X] T053 [US3] Add `TestDeliverCrashMatrix` in `internal/cli/crash_test.go`, after the pattern of `TestCollectCrashMatrix`: crash at every fault point of the capture during a delivery to two sources. Before the retry, a delivery that got `250` is there with its hash. After the retry the message is there once, with one entry and a count of 1 for each source, and no temp file is left
- [X] T054 [P] [US3] In `internal/cli/smtp_test.go`, add `TestDeliverStorageFailures` for the faults of `TestStorageFailures` and `row-read`: each gets its `4xx`, the reply has no path or error text, and the log has the category. With a full disk, send 20 messages, expect 20 temporary refusals, start again without the fault, send them again, and find all 20
- [X] T055 [US3] In `internal/cli/smtp_test.go`, add `TestShutdownDuringDelivery` after the pattern of `TestShutdownDuringSync` in `internal/cli/serve_test.go`: a stalled delivery can't hold the process past the grace period, gets no `250`, and leaves nothing. One that finishes within the grace period is confirmed and stored. An idle connection gets `421 4.3.2 Shutting down. Try again later.`, and the log has no `interrupted`
- [X] T056 [P] [US3] In `internal/cli/syscall_linux_test.go`, extend `TestCaptureSyscallOrder` with a delivery: `250 2.0.0 Archived` is written to the socket only after the flush of the file, its directory, and the catalog

**Checkpoint**: `mise run check` passes. Stories 1 to 3 are complete, and intake is safe to use.

---

## Phase 6: User Story 4 - Notice when mail stops arriving (Priority: P2)

**Goal**: An administrator sees that a source has gone quiet, or that its deliveries are refused, early enough to fix it before the sender gives up.

**Independent Test**: On a test clock, let a source go 24 hours without a delivery. Cause each kind of refusal, and read Sources and Status.

- [X] T057 [US4] In `internal/intake/refusals.go`, count what [the data model](data-model.md#in-memory) lists: refused deliveries by reason and source with a count and the latest time, and one entry for the connections turned away with a count, the latest time, and the latest network address. The reasons are a closed set: `unknown_address`, `network_not_allowed`, `no_encryption`, `tls_failed`, `interrupted`, `storage_full`, `storage_write_failed`, `catalog_write_failed`. `too_large`, `empty`, `too_many_connections`, and `unreadable_command` are only logged. All of it starts empty at each start. A storage failure or an interruption of a delivery to two sources counts for each
- [X] T058 [US4] Create `internal/intake/report.go`, which Status and the problem count read: the quiet sources, the refusals with their sources' names, the turned-away connections, and the certificate problem. A source is quiet as in [the data model](data-model.md#states-of-a-source), computed from stored times at each read, also while intake is off, because the mail stops then too. Reading the report compares the certificate files again, so a bad renewal shows before the next delivery
- [X] T059 [US4] Create `internal/intake/report_test.go` on the fake clock from `internal/testkit/testutil/clock.go`: a source one millisecond before and at 24 hours, with and without a delivery, after the catalog was closed and opened again, after a repeated delivery, and after its messages were deleted. A removed source is never quiet. Cause each of the eight reasons once and one of them many times, a message over the limit that is logged but not listed, and a certificate problem that ends with its repair
- [X] T060 [US4] Add `smtp` to the answer in `readStatus` and to `problemCount` in `internal/web/status.go` as in [the contract](contracts/http-api.md#status): each `quiet` and each `refused` entry counts once, `certificate_problem` adds 1, and `turned_away` never counts. Add `quiet` to SMTP sources in `internal/web/smtp_sources.go`
- [X] T061 [US4] Extend the expected answers in `internal/web/status_test.go` and `internal/web/smtp_sources_test.go`, and add a case with every kind of entry whose sum matches the count that `GET /api/session` gives. Add the same terms to `statusAnswer` and `problems` in `internal/cli/process_test.go`
- [X] T062 [P] [US4] Parse `smtp` in `frontend/src/lib/api/status.ts` and `quiet` in `frontend/src/lib/api/sources.ts`, with cases in `frontend/src/lib/api/status.test.ts` and `frontend/src/lib/api/sources.test.ts`. Create `frontend/src/lib/status/smtp.ts` and `frontend/src/lib/status/smtp.test.ts` with a name, a meaning, and a next step for each reason, as a `Record` over the closed set like `frontend/src/lib/status/categories.ts`. The steps for storage failures say that the sender tries again by itself. The step for `tls_failed` names the TLS versions and the certificate, and says that the log has the exact error. The step for `interrupted` says that it's harmless if the next try worked. Otherwise it names a slow or faulty connection, and the limits of 5 minutes without data and 1 hour for a connection
- [X] T063 [US4] In `frontend/src/routes/(app)/status/+page.svelte`, list quiet sources, refusals, and the certificate problem under Problems, each with its count, time, source, and next step. The text for a quiet source says that this can be normal, such as on a weekend. Add the section **SMTP intake** with whether it's listening, and the connections turned away with the latest time and network address
- [X] T064 [US4] Mark a quiet source in `frontend/src/routes/(app)/sources/+page.svelte` and `frontend/src/routes/(app)/sources/smtp/[id]/+page.svelte`, with the same words from `frontend/src/lib/status/smtp.ts`
- [X] T065 [US4] In `frontend/tests/e2e/smtp-sources.spec.ts`, deliver to a wrong address and without encryption, and find both on Status with a next step and in the problem count. Move the source to another network, and find the connection turned away with its address and outside the count. Answer `GET /api/status` and `GET /api/sources` with a quiet source and a certificate problem in `frontend/tests/e2e/screens.spec.ts` and `frontend/tests/e2e/sources-screens.spec.ts`, so those screens are checked too

**Checkpoint**: `mise run check` passes, and [quickstart stories 2 and 4](quickstart.md#story-2-keep-others-out) work by hand, Status included.

---

## Phase 7: An operator can run it

**Purpose**: The guide, the changed documents, and a real mail server as the sender. Stories 1 to 4 merge with this phase, because intake isn't usable without the guide.

### Documents

- [X] T066 Complete "Receive mail over SMTP" in `docs/OPERATIONS.md`. It covers:
  - Turning intake on, with port 25: a drop-in with `AmbientCapabilities=CAP_NET_BIND_SERVICE` for the shipped unit, and for the shipped Compose file a `command` that repeats the image's own from `Dockerfile` and adds `--smtp-listen :2525`, with the port `25:2525`. Neither shipped file changes
  - The temporary certificate, the operator's files and their renewal, their permissions, and the oldest TLS version. In a container, mount the directory that holds the files, and the targets of any symbolic links, such as Certbot's. A file mounted alone, as the shipped Compose file mounts the key, keeps its old content after a renewal replaces it on the host, and MailArkiv can't notice
  - Postfix with `always_bcc`, a `transport_maps` entry that sends the address's domain to MailArkiv's host and port, and encryption, through `smtp_tls_security_level = may` or an `smtp_tls_policy_maps` entry for that destination. Postfix before 3.11 doesn't encrypt by default, and MailArkiv then refuses every copy
  - Exchange Server from Microsoft's documentation, with a sentence that says nobody has tested it. Which senders send journal reports, and when to check the box
  - What a plain copy lacks: Bcc recipients and the members of a mailing list
  - An alternate journaling mailbox, required for Exchange Server and Microsoft 365, and importing the reports that land there in the browser
  - How long each sender keeps trying (Exchange Online 24 hours, Exchange Server 2 days, Postfix 5 days), what quiet means, that sources also turn quiet while intake is off until they are removed, and `postqueue -f` after a long outage
  - A message over the limit: Postfix drops it without contacting MailArkiv, and only Postfix's own log shows it
  - Checking that MailArkiv sees the senders' real network addresses in a container, and why allowing a gateway's address would let everyone connect
  - A mail relay in front, and its duty to check who sends to it
  - Changing an address without a gap, through a second source
  - When a journal mailbox over IMAP is the simpler choice
- [X] T067 Update the rest of `docs/OPERATIONS.md`: the causes `smtp_port` and `smtp_certificate` in Startup, stopping in Run it as a service, SMTP sources in Journal reports, the manifest's `smtp_delivery` fields, the problem count, the **SMTP intake** section, and the four log lines in Status screen and log, the source addresses in a backup, and Microsoft 365 as not yet tested in What this version doesn't promise. For the upgrade to version 8, name the free space it needs. Measure it with the Go driver on a catalog of 5,000,000 entries, because the 483 MB in [research 8](research.md#8-upgrading-the-catalog) came from another one
- [X] T068 [P] Update `docs/ARCHITECTURE.md` (only the envelope sender is recorded, only a marked SMTP source is trusted, and the limits), `docs/PRODUCT.md` (the same trust rule, and SMTP capture as present), and `README.md` (the status paragraph and Planned features)
- [X] T069 [P] Amend `docs/adr/0019-journal-report-trust.md` with the case of a marked SMTP source and the setting's second table, and `docs/adr/0020-smtp-journal-intake-inside-the-server.md` where it calls every SMTP capture trusted. Give the reason: a plain copy can be mail from anyone

### Checks

- [X] T070 [P] Create `scripts/postfix-test.sh`, in the style of `scripts/smoke-test-image.sh`, with an image and a message count. It builds a small Postfix image, puts it on one Docker network with MailArkiv, and adds a source over the API for that network. Postfix gets the same `transport_maps` and TLS settings as in the guide:
  - One message through `always_bcc` arrives with the temporary certificate, and its download ends with the bytes that were given to Postfix. Postfix adds headers above them
  - With MailArkiv stopped, the messages pile up in Postfix's queue. After a start and `postqueue -f`, all of them are in the archive, each once, and the queue is empty. The script prints how long that took and fails after 1 hour
  - It removes its containers, network, and volumes on every exit, and needs only Docker, bash, and curl
- [X] T071 Add the task `postfix:test` to `mise.toml`, with an optional message count that defaults to 200 and the image `mailarkiv:dev`, a row under "Tasks outside `check`" in `docs/DEVELOPMENT.md`, and a step after `mise run image:test` in the image job of `.github/workflows/check.yml`. In the checks table of `AGENTS.md`, add the task to the row for `scripts/`, and a row for `internal/smtpserver/` with `mise run server:test` and this task
- [X] T072 [P] In `internal/cli/markers_test.go`, add a run with SMTP deliveries, each kind of refusal, a replaced address, a storage failure, and an export. Neither the current nor the replaced address, an envelope address, or message content is in the log or Status, and no source address or network is in the manifest. The answers of `GET /api/sources` don't hold an address either
- [X] T082 Read `internal/smtpserver/`, `internal/intake/`, and the changed parts of `internal/archive/` and `frontend/src/` once more for unused code, stale comments, and requirement or story numbers in comments
- [X] T073 Run these tasks from `mise.toml`: `mise run check`, `mise run image:build`, `mise run image:test`, and `mise run postfix:test`, and compare every row of the plan's [risk table](plan.md#risks-and-checks) with the test that covers it. Add any test that is missing
- [ ] T074 On a Linux host with systemd and Docker, which an agent on macOS can't stand in for, follow only the pages in `docs/operator/`, once with the shipped `deploy/mailarkiv.service` and once with the shipped `deploy/compose.yaml`. With Postfix on the same network, the first message shows within 15 minutes. With 1,000 messages in the archive, `kill -9` the server process by its ID on the host, and deliveries work again within 1 minute. In the container, with a certificate set up from the guide, replace its files with new ones by renaming, and see a new connection get the new certificate without a restart. Correct the guide wherever it wasn't enough
- [X] T075 Run `mise run postfix:test 5000` from `mise.toml` once, and record the time in the pull request. It must stay under 1 hour

**Checkpoint**: Stories 1 to 4 are ready to merge. CI has run the Linux tests and the Postfix test on both platforms.

---

## Phase 8: User Story 5 - Archive Microsoft 365 directly (Priority: P3)

**Goal**: An administrator with Microsoft 365 has Exchange Online deliver journal reports over the internet, with no mail server in between.

**Independent Test**: Follow the guide with a real tenant, and find each test message in the archive, also after an outage longer than Exchange Online's retries.

This phase needs a person with a Microsoft 365 tenant (a free trial will do), a public port 25, and a DNS record. An agent can prepare T076 and finish T079 to T081, but not run the trial.

- [X] T076 [US5] Draft the setup in `specs/009-smtp-journal-intake/trial.md`: DNS, port 25, the allowed networks of Exchange Online, the journal rule, the alternate journaling mailbox, and a list of what to record: the envelope, the headers including `X-OriginatorOrg`, the TLS behavior with an RSA and with an ECDSA certificate, the report sizes, and what happens after a temporary refusal
- [ ] T077 [US5] Check the tenant and do runs A and B in `specs/009-smtp-journal-intake/trial.md`, and write the results to `docs/research/microsoft-365-journal/README.md` without names, addresses, tenant IDs, or message content. Include a message with a Bcc recipient, whose recipient the archive must show. Comparing a day of real mail is left to the first user with a real tenant
- [ ] T078 [US5] In run C of the same trial, have MailArkiv turn Exchange Online away for longer than it retries, then import the missed report from the alternate mailbox by following `docs/operator/smtp-outages.md`. Add what happened to `docs/research/microsoft-365-journal/README.md`
- [ ] T079 [US5] Compare the results with the assumptions in `specs/009-smtp-journal-intake/spec.md` and `specs/009-smtp-journal-intake/research.md`. For each one that didn't hold, add a task here with its test before changing code
- [X] T085 [US5] Send no TLS session tickets in `internal/smtpserver/server.go`, with a test in `internal/smtpserver/session_test.go`. In the trial on 2026-12-29, Exchange Online closed each connection during the handshake (`tls_failed`, `EOF`), with the temporary certificate, a self-signed RSA one, and one from Let's Encrypt. Go [sends a ticket too early for it](https://go.dev/issue/70232)
- [X] T086 [US5] Repeat run A with a build that has T085. Only a report from Exchange Online shows that the tickets were the cause, and that it accepts the temporary certificate
- [ ] T080 [US5] In `docs/operator/smtp-microsoft-365.md`, say what the trial left out, and that a long outage is untested until T078 has passed. The rest of the page has been in the guide since #104: the setup, the kind of certificate to use, and why the secret address matters when every tenant sends from the same networks
- [ ] T081 [P] [US5] Update what `docs/PRODUCT.md`, `README.md`, and `docs/adr/0020-smtp-journal-intake-inside-the-server.md` say about a real tenant

**Checkpoint**: Until T078 has passed, the guide says that a long outage is untested.

---

## Phase 9: Polish & Cross-Cutting Concerns

**Purpose**: Leave only what lasts

- [ ] T083 Check that everything lasting from `specs/009-smtp-journal-intake/` is in an ADR, `docs/ARCHITECTURE.md`, or `docs/operator/`, then delete the folder and any link to it
- [ ] T084 Run `mise run check`, and check the local links in `docs/` and `README.md`

---

## Dependencies & Execution Order

T082 keeps its number but belongs to phase 7, before T073, so the code is read once more before phases 1 to 7 merge.

### Phases

| Phase | Needs | Why |
| ----- | ----- | --- |
| 1 Setup | Nothing | |
| 2 Foundational | Nothing | Can run beside phase 1 |
| 3 Story 1 | 2 | The migration and the trust functions |
| 4 Story 2 | 3 | Sources and deliveries must exist |
| 5 Story 3 | 3, and T037 from story 2 | Storage failures are logged where refusals are |
| 6 Story 4 | 4 and 5 | It counts every reason, and the certificate problem |
| 7 Operator | 3 to 6 | The guide describes finished behavior |
| 8 Story 5 | 7 | The trial follows the guide |
| 9 Polish | 7, and 8 if the trial goes ahead | |

Each story is tested on its own, but none is independent of story 1. Stories 1 to 3 must not be released without each other.

### Within story 1

- T005 to T008 (the protocol) and T009 to T016 (the catalog) don't depend on each other. T017 needs T009, T010, T013, and T014. T018 needs T007 and T017. T019 needs T009, whose import rule lets the module exist. T020 needs T018 and T019.
- T022 needs T017. T023 needs T021 and T022, because its delivery test adds a source over the API. T024 and T025 need T012 and T017. T026 needs T013 and T014.
- T027 needs only the contract. T028 to T031 need T027, and T034 needs all of them and T022.

### Files that several tasks share

`internal/testkit/archtest/archtest_test.go` (T004, T005, T009, T010, T020, T022, T025), `internal/cli/serve.go` (T020, T022, T025, T050, T051), `internal/web/web_test.go` (T023, T025), `internal/intake/deliver.go` (T018, T036, T038, T046, T048), `internal/smtpserver/server.go` (T007, T036, T048, T050), and `docs/OPERATIONS.md` (T032, T033, T066, T067). Do these one after another, also when the tasks around them run at once.

---

## Parallel Example: User Story 1

```text
Stream A, the protocol:       T005 → T006 → T007 → T008
Stream B, the catalog:        T009 → T010 → T011, T012 → T013 → T014 → T015 → T016
Stream C, the interface:      T027 → T028 → T029 → T030 → T031, against the contract
After T009:                   T019
Then, together:               T017 → T018 → T020 → T021, and T026
Then:                         T022 → T023 → T024 → T025, T032 → T033 → T034 → T035
```

## Parallel Example: User Story 2

```text
Stream A, refusing:           T036 → T037 → T038 → T039
Stream B, managing:           T040 → T041, then T043 → T044 → T045
Any time:                     T042
```

T038 and T040 share one lock. Agree on it before both start.

## Parallel Example: User Story 3

```text
Stream A, replies and limits: T046 → T047 → T048 → T049 → T050
Stream B, the certificate:    T051 → T052
After T046, together:         T053, T054, T056
After T050:                   T055
```

## Parallel Example: User Story 4

```text
Stream A, the server:         T057 → T058 → T059 → T060 → T061
Stream B, the interface:      T062 → T063 → T064, against the contract
Then:                         T065
```

## Parallel Example: Phase 7 and User Story 5

T068, T069, T070, and T072 can run at once. T066 and T067 change the same file, so they follow each other. In story 5, T081 can run beside T080 once the results are in.

---

## Implementation Strategy

### MVP first

Phases 1 to 3 are the smallest version that shows the feature: a real delivery ends up in the list. Try it with [quickstart story 1](quickstart.md#story-1-archive-copies) and stop there if the approach doesn't hold up. Don't release it. Failures aren't told apart yet, nothing limits time or connections, and no guide explains it.

### Incremental delivery

1. Phases 1 and 2, as commits of their own: the decision, and a rename without a change in behavior.
2. Story 1: copies arrive. Checkpoint.
3. Story 2: everyone else stays out. Checkpoint.
4. Story 3: nothing gets lost. Checkpoint, and intake is safe to use.
5. Story 4: silence shows. Checkpoint.
6. Phase 7: an operator can run it. Merge phases 1 to 7 as one pull request.
7. Story 5 in a second pull request, when a tenant is available, and phase 9 with it. If no trial is planned at the first merge, run phase 9 then, and move T076 to T081 and FR-027's list to an issue, so the spec folder doesn't outlive its work.

---

## Notes

- Commit after each task or group that builds, with a scope such as `feat(intake): …`. Structural changes get their own commits.
- [plan.md](plan.md#slices) puts the journal report setting and trust into the slice for story 2. Here, marking a source when it's added is part of story 1, because that story's third acceptance scenario needs it. Changing the mark later stays in story 2.
- `quiet` joins the API with story 4, so until then the answers lack that one field of the contract.
