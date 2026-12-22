# Implementation Plan: Show the message inside journal reports

**Branch**: `email-journal` | **Date**: 2026-12-22 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/008-journal-reports/spec.md`

## Summary

The parse worker learns to open a journal report: it parses the report, checks the marker, the envelope, and that there is exactly one attached message, then parses that message with the same code and limits as any other. The list, page, search, preview, and attachments then use it. The stored report never changes.

Processing unwraps a report only when its history makes it trusted: an import, or a collection from an IMAP source marked as a journal mailbox. The result records whether it was unwrapped, and every reader follows that record, so a message changes in one step. When trust changes, and once after the upgrade, affected messages join a queue and are read again in the background.

The worst failure is a crafted report from an ordinary mailbox that shows as archived mail. The next is a message that keeps an old result after its trust changed. Most of the checks below aim at these two.

This needs one migration and no new dependency. The search program and its index don't change, so no rebuild is needed.

## Technical Context

**Language/Version**: Go 1.27.3 in `go.mod`. TypeScript 6.0.3, Svelte 5.61.0, SvelteKit 3.5.2. The Rust search program doesn't change.

**Primary Dependencies**: None new. enmime 2.5.0 parses both messages, `modernc.org/sqlite` 1.64.0 holds the catalog, and Valibot 1.6.0 checks API answers.

**Storage**: Migration 0007: a column on `message_summary`, two problem kinds, and the tables `journal_source`, `reread`, and `index_update`, which replace `mime_recheck`. The envelope isn't stored. [data-model.md](data-model.md) has the details.

**Testing**: `go test -race` with real SQLite, originals, parse workers, and search program. The IMAP test double for collection. The `faults` build for crashes. Vitest for schemas and words, Playwright with axe for the pages. All reports are synthetic.

**Target Platform**: Linux on amd64 and arm64, with macOS for development ([ADR 0010](../../docs/adr/0010-platforms.md)).

**Project Type**: Web service with an embedded single-page interface.

**Performance Goals**: The spec sets none. From ADR 0009's 3.2 ms per message, reading 1,000,000 messages again takes about 28 minutes, plus indexing those that changed.

**Constraints**: 60 seconds per message for the report and its journaled message together. Each has its own 1,000 parts and 20 levels. New captures are processed first. No envelope value in logs, Status, or errors.

**Scale/Scope**: Up to 5,000,000 messages. Changes in `mailparse`, `processing`, `archive`, `collect`, `web`, and one function in `search`; four screens; one ADR.

No open clarifications. [research.md](research.md) has the decisions.

## Constitution Check

*Gate result: passes before research and again after design, with no exceptions. Version 1.0.0.*

| Principle | How this plan complies |
| --------- | ---------------------- |
| I. User value, YAGNI | Scope is the spec's. The setting is a present need (FR-013). The marker list holds the two markers in use. One replacement function serves retries and rereads, and one queue table serves each job, so the version 5 recheck doesn't stay as a second way |
| II. Modular architecture | `archive` owns trust and all three new tables, and no other module's SQL touches them. `collect` sets a source's mark through `archive`'s interface. `mailparse` still imports no module and is told whether to unwrap. No import in `archtest` changes |
| III. Explicit contracts and failures | Recipient types, redirections, and problem kinds are closed sets. The envelope is parsed once, in the worker. A line that can't be read becomes a problem, never a silent gap. A result read under outdated trust is refused, not stored |
| IV. Security and privacy | Trust is checked on the server when a result is recorded, and defaults to off. Hostile bytes stay in the worker, under both limits. Logs and Status get IDs and counts. No new dependency |
| V. Test according to risk | Failures are ranked below, each checked at the lowest layer that catches it. One existing expectation changes because FR-016 changes the behavior ([research](research.md#replacing-the-result)) |
| VI. Small batches | [Seven steps](#delivery-order), each verifiable. The structural change to the queues comes first, as its own commit |
| Governance | ADR 0018 records the trust rule and the shared transaction. Every required check is named with its layer |

## Credible failures

Ranked by harm first, then likelihood. Expected values come from the spec and [the envelope contract](contracts/journal-envelope.md).

| # | Failure | Likelihood | Harm | Check | Layer |
| --- | ------- | ---------- | ---- | ----- | ----- |
| 1 | A report from an unmarked mailbox shows its attachment as archived mail | Medium | Critical | `TestTrust` covers each entry type alone and mixed, a marked, unmarked, and removed source, and an import beside an unmarked source. `TestUntrustedReport` processes a crafted report and expects it as received, with no journal problem, and no match for its envelope addresses | Integration |
| 2 | Trust changes while a message is read, and the outdated result is stored | Low | Critical | `TestRecordRefusesOutdatedTrust` changes the source between the read and the record, for first processing, a reread, and a retry. Each stores nothing and stays queued | Integration |
| 3 | A message whose trust changed is never read again | Medium | High | `TestSetJournalSource` marks and unmarks a source whose messages have every mix of entries, and compares the queue. `TestCaptureQueuesReread` imports a collected report. `TestSourceSettingIsAtomic` fails the edit's transaction and expects neither the setting nor the queue | Integration |
| 4 | Search keeps an unmarked source's envelope addresses, because a second change is lost while the first is being indexed | Medium | High | `TestIndexUpdateReplaced` replaces a request while its batch is in flight and expects the new one to remain. `TestJournalSearch` marks and unmarks against the real search program | Integration |
| 5 | A crafted journaled message gets past the limits and hangs or kills workers | Medium | High | `TestJournaledMessageLimits`: 1,001 parts, 21 levels, a body over 2,000,000 bytes, and a report inside a report. The existing worker tests cover the 60 seconds | Unit |
| 6 | The upgrade loses rows or doesn't finish | Low | High | `TestMigrateVersion5Catalog` and `TestMigrateVersion6Catalog` compare every table and the queue. `TestRereadCrash` kills the server after a commit, and expects Status to count what is left and the rest to finish. Quickstart scenario 4 | Integration, process, manual |
| 7 | A recipient is missing or a broken report goes unnoticed | Medium | High | `TestReportOutcomes` covers every row of the contract's [outcomes](contracts/journal-envelope.md#outcomes), with both markers. `TestEnvelope` covers each rule in the contract: every line name, any order, brackets, X.500 names with commas, folded lines, unknown lines, and a cut envelope | Unit |
| 8 | The list, page, and search show different messages | Medium | High | `TestReadersFollowTheResult` changes trust without processing and expects the row, page, bodies, attachments, and index document all to stay, then all to change | Integration |
| 9 | A download or export returns something other than the report | Low | Critical | The export round trip and the download test each gain a report and compare SHA-256 | Integration |
| 10 | Deleting a queued message fails, or leaves its envelope searchable | Medium | High | `TestDeleteMessageInAnyState` gains rows in both queues. `TestJournalSearch` deletes a report and searches for its `Bcc` address | Integration |
| 11 | Envelope values reach the log or Status | Low | High | `TestNoMarkersInLogOrStatus` gains a good report, a broken one, and one with an unknown line, with markers in each envelope field | Process |
| 12 | A journaled message reads differently than on its own, or ordinary mail changes | Low | Medium | `TestJournaledMessageMatches` compares each good report with its journaled message read alone. The existing parser corpus runs with and without unwrapping and expects the same result | Unit |
| 13 | A missing original or a stopped worker replaces a good result | Low | Medium | `TestRereadKeepsResult`, for missing, damaged, and stopped, then a restart | Integration |
| 14 | Rereads delay new mail | Medium | Medium | `TestCapturesBeforeRereads` | Integration |
| 15 | An edit changes the setting by accident, or a wrong value passes | Medium | Medium | `TestJournalMailboxField`: missing, `true`, `false`, `null`, and a string, for add and edit. `form.test.ts` sends the field only when it changed | Integration, unit |
| 16 | The page doesn't show the envelope, or can't be used by keyboard, at 360 px, or with a screen reader | Medium | Medium | `journal.spec.ts` imports both reports and reads the page and results, then marks and unmarks a source. `screens.spec.ts` adds the page and the form to its axe and width checks | End to end |
| 17 | Marking a large source blocks other writers | Low | Medium | Quickstart scenario 6 | Manual |
| 18 | Real WorkMail reports differ from MS-XJRNL | Medium | Medium | Quickstart scenario 7, by the owner | Manual |

## Required checks

No command changes, so `AGENTS.md` stays as it is.

| Command | Runs for this feature | Layer |
| ------- | --------------------- | ----- |
| `mise run lint` | Go and frontend changes | Static |
| `mise run typecheck` | The new API fields and components | Static |
| `mise run audit` | No dependency changes | Static, needs network |
| `mise run search:test` | Unchanged | Unit, integration |
| `mise run server:test` | Rows 1 to 15, and `archtest` with the new tables | Unit, integration, process, fuzz |
| `mise run frontend:test` | Schemas for the envelope, source, and status fields; words; the form | Unit |
| `mise run test:e2e` | `journal.spec.ts` and the added screens | End to end |
| `mise run check` | All of the above. CI gates on it | |

This planning change adds only documents under `specs/008-journal-reports/`. Per `AGENTS.md`, its check is a review against the constitution, of local links, and of scope across the documents.

## Project Structure

### Documentation (this feature)

```text
specs/008-journal-reports/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── http-api.md
│   └── journal-envelope.md
├── checklists/requirements.md
└── tasks.md             # Created by /speckit-tasks
```

### Source Code (repository root)

```text
internal/
├── mailparse/           # journal.go: markers, the envelope, unwrapping. parse.go: the unwrap flag
│                        # problems.go: two kinds. testdata/journal/: synthetic reports
├── processing/          # worker.go: the flag and the envelope in the answer
│                        # background.go: rereads. read.go: who unwraps, envelope addresses
├── archive/             # trust.go: the rule, SetJournalSource, JournalSources
│                        # recheck.go becomes reread.go: both queues, replacing a result
│                        # capture.go, operations.go, processed.go, retrieve.go: use them
├── sqlitedb/migrations/ # 0007_journal_reports.sql
├── search/indexer.go    # Finishes index updates by their ID
├── collect/             # The setting in input, add, edit, and load
├── web/                 # sources.go, view.go, status.go: the new fields
└── testkit/archtest/    # Owners of the new tables
cmd/mailarkiv/           # Process tests: markers, restart
frontend/src/
├── lib/api/             # messages.ts, sources.ts, status.ts
├── lib/message/         # words.ts
├── lib/sources/         # form.ts
├── lib/components/      # MessageHeader, AddSource, EditSource, SourceFacts, the setting's field
└── routes/(app)/status/
frontend/tests/e2e/      # journal.spec.ts, screens.spec.ts
```

**Structure Decision**: The same Go module and frontend package, with no new Go package. Unwrapping belongs to `mailparse`, and trust to `archive`.

## Delivery order

The steps are commits on one branch, merged as one pull request. So migration 0007 is written once, and no release can hold half of the feature. Each step passes `mise run check` and updates the operator guide for what it adds.

| Step | Delivers | Verified by |
| ---- | -------- | ----------- |
| 1. Queues | `reread` and `index_update` replace `mime_recheck`. One function replaces a result. No new behavior, except that a recheck now replaces the whole result | Existing tests, row 4's first test |
| 2. Walking skeleton | An imported report shows its journaled message in the list, page, preview, attachments, and search. Trust from imports, `unwrapped`, the envelope parser, both problem kinds, ADR 0018 | User story 1. FR-001 to FR-008, FR-011, FR-012. SC-001, SC-002, SC-006. Rows 1, 5, 7 to 9, 11, 12 |
| 3. Envelope | Envelope facts on the page, and envelope addresses in From, To, and Words | User story 2. FR-009, FR-010, FR-018. SC-003. Rows 7, 11 |
| 4. Upgrade | The candidates in migration 0007, and the count on Status | User story 4. FR-015 to FR-017. SC-005. Rows 6, 13, 14 |
| 5. Journal mailboxes | The setting in the API, forms, and source page. Trust changes from sources and captures, and refusing outdated results | User story 3. FR-013, FR-014. SC-004. Rows 1 to 4, 10, 15 |
| 6. Pages | Keyboard, 360 px, axe, both themes | Row 16 |
| 7. Completion | Quickstart scenarios 4 to 7, with results in the pull request. README and the "not built yet" lines | FR-019. SC-005, SC-007. Rows 6, 17, 18 |

## Changes to other documents

| Document | Change | Step |
| -------- | ------ | ---- |
| `docs/adr/0018-journal-report-trust.md` (new) | Trust comes from the history, is checked when a result is recorded, and isn't stored. `archive` owns the source setting and writes it in `collect`'s transaction | 2 |
| `docs/OPERATIONS.md`, Processing | How reports are recognized and shown, both problem kinds and their causes, limits for the report and its journaled message, reading again, what Status counts, and the [gap](#remaining-risks) for earlier marked messages without an attachment. The version 5 paragraph is folded into this | 2, 4 |
| `docs/OPERATIONS.md`, Search and Messages | Envelope addresses in From, To, and Words. Attached messages are still not searched, except the one in a trusted report. Download and export return the report | 2, 3 |
| `docs/OPERATIONS.md`, sources | The setting, when to use it, why imports are trusted, and how to restrict who can send to a journal mailbox | 5 |
| `docs/OPERATIONS.md`, opening and "What this version doesn't promise" | Drop journal reports from "not built yet". Correct the lines on attached messages and general reprocessing | 7 |
| `README.md` | Move journal reports from planned to working | 7 |
| `docs/PRODUCT.md`, `docs/ARCHITECTURE.md` | Already describe the feature and agree with this plan. Read again before merging | 7 |
| `frontend/DESIGN.md` | No change. The page and forms use existing patterns | |

## Remaining risks

- **Earlier marked messages without any attachment** aren't read again after the upgrade. They show as received, as they should, but don't appear on Processing problems. [Research](research.md#which-messages) gives the cost of closing this.
- **An envelope is only as good as the server that wrote it.** MS-XJRNL copies the subject into the same text without escaping. If a server lets a line break through, a sender could add a recipient line. MailArkiv can't tell it from a real one.
- **Imports are trusted whole.** A crafted report in an imported mailbox export is unwrapped. The spec accepts this, and the operator guide says so.
- **Memory.** A worker now holds the report and the decoded journaled message together, and has no memory limit. Quickstart scenario 6 measures it at the largest size.
- **An open page can go stale.** If a message is read again while its page is open, a saved attachment comes from the new result. It may be another file or give 404. The file name comes from the server, so it always matches the bytes.
- **A long import delays rereads.** They wait until no new capture is left to process.
- **No real Exchange report has been checked**, and the WorkMail one has a single recipient and only ASCII text.

## Complexity Tracking

No exceptions.
