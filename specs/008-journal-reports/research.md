# Research: Show the message inside journal reports

Each section records a decision, why it was made, and what else was weighed. Facts about MailArkiv come from the code at commit `f22372b`. Facts about the format come from [MS-XJRNL](https://learn.microsoft.com/en-us/openspecs/exchange_server_protocols/ms-xjrnl/1972c2c4-edcc-467c-a3ee-199ff0a2342d), read on 2026-12-22.

## Reading a report

### Where unwrapping happens

**Decision**: In `mailparse`, inside the parse worker. The worker request gains one flag, `unwrap`. With it, `mailparse` parses the report, checks FR-001 and FR-002, then parses the attached message with the same function it uses for every message. It returns the journaled message with the envelope beside it, or the report as received.

**Rationale**:

- Every reader already goes through the worker: processing, the index, the view, both bodies, and attachments. One flag gives all of them the same message, so the list can't show one thing and the preview another.
- Parsing the attached message with the same function runs `scanParts` on its bytes, so it gets its own 1,000 parts, 20 levels, and 2,000,000 bytes per body (FR-006). Skipping that step would let a crafted attachment past both bounds; enmime didn't finish a message 5,000 levels deep within 300 s ([ADR 0009](../../docs/adr/0009-parse-worker-processes.md)).
- One request is one 60-second limit, so the limit covers the report and the journaled message together.
- `mailparse` imports no other module, so it can't decide trust. The caller passes the decision in.

**Alternatives considered**:

- Storing the journaled message as an original or a message of its own. The spec rules it out, and it would need a second hash, history, and deletion path.
- A second worker request for the attached message. It doubles the time limit and sends the bytes to the server and back.

### What enmime gives us

**Decision**: No change to enmime or its version (2.5.0).

**Rationale**: A throwaway program ran synthetic reports through enmime with MailArkiv's parser options on 2026-12-22:

| Report | Result |
| ------ | ------ |
| Marker with an empty value, with or without a trailing space | The header is present with an empty value, so the check must test presence, not content |
| Marker in lowercase with a value | Found under the canonical name |
| Attached message in 7bit and in base64 | The part's content is byte-identical to the attached message |
| Envelope in UTF-8, and in ISO-8859-1 with quoted-printable and a soft line break inside an address | Decoded to UTF-8, with the address whole |
| Report cut inside the attached message | One attached message with the bytes that arrived, and a missing-boundary warning on the report |
| Marker only in a part's header | Not in the top-level header, so it doesn't count |

### The envelope's grammar

**Decision**: [The envelope contract](contracts/journal-envelope.md) sets the rules. It follows MS-XJRNL, with these additions to the spec's list:

- **`Sent:` and `Received:` are accepted too.** MS-XJRNL 2.1.8 and 2.1.9 allow them, and its product notes say Exchange 2007 writes them instead of `SentUtc:` and `ReceivedUtc:`. FR-003 says every MS-XJRNL line must be accepted, but its list leaves these two out. Without them, every Exchange 2007 report would get a processing problem.
- **Addresses can be X.500 names** in the form `[EX:/o=…/cn=…]`. They can hold commas, so a recipient line is split only at `, Expanded:` or `, Forwarded:`, never at a plain comma.
- **Field names compare without case**, as ABNF strings do.
- **A line that starts with a space or tab continues the line before it**, so a folded subject isn't taken for an unknown line.

MS-XJRNL has no localized form ("Versioning and Localization: None"), so the English names are enough. It also allows the original as an Outlook `.msg` file. FR-002 requires `message/rfc822`, so such a report shows as received with a problem.

### Problems of the report itself

**Decision**: Two new problem kinds, both on the whole message: `malformed_journal_report` (FR-005) and `unknown_envelope_line` (FR-004). When a report is unwrapped, problems found in the report's own parts are kept under their existing kinds, moved to the whole message.

**Rationale**: A part number on the page must name a part of the message shown. A report cut short may have cut the journaled message, so dropping its warning would hide a loss. "Whole message: Message cut short" is true of the stored file and needs no third kind. A report that passes the part or depth bound counts as malformed, because its attached messages can't be counted.

**Alternatives considered**: One kind per cause, such as no attached message or two. The administrator does the same thing for each, download the report and look, and the operator guide lists the causes.

## Trust

### Where the setting lives

**Decision**: `archive` owns a table, `journal_source`, with one row for each marked source. `collect` calls `archive.SetJournalSource(ctx, tx, sourceID, journal)` inside the transaction that adds or edits the source. [ADR 0019](plan.md#changes-to-other-documents) records this and the trust rule.

**Rationale**:

- Trust is a question about a message's history, and `archive` owns the history. `archive` can't import `collect`, and a module reaches another's data only through its interface.
- The setting and the queue entries for affected messages must commit together. If they didn't, a crash between them would leave a marked source whose reports are never read again.
- `collected_message_count` is already an `archive` table keyed by source ID, which `collect` reads through `archive`.
- Sharing a transaction across modules is new here. Both use the same writer connection, and only `archive` code touches `archive` tables, so principle II holds.

**Alternatives considered**:

- A column on `imap_source`. `archive` would have to read another module's table on every trust check.
- Two transactions, source first. A failure in between saves half an edit, while `Edit` promises to change everything together.

### Current trust and recorded result

**Decision**: Processing decides by the message's **current** trust. The list, the view, and the index follow the **recorded** result: a column `unwrapped` on `message_summary` says whether the stored result is the journaled message's.

**Rationale**: FR-016 says a message keeps its earlier result until the new one replaces all of it at once. If the view checked trust itself, the page would switch as soon as a source was marked, while the row and the index still showed the report. The column is written with the row it describes, so the two can't disagree.

The envelope isn't stored. The view and the index read it from the report, as they already do for full header values and bodies. So there is nothing extra to delete (FR-018).

### Trust that changes while a message is read

**Decision**: Each result carries the trust it was read with. The transaction that records it computes trust again. If they differ, it changes nothing and the message stays queued.

**Rationale**: Reading can take 60 seconds, and an administrator can unmark a source in that time. This covers all three recording paths: first processing, reading again, and an administrator's retry. It also covers a report that is imported while its collected copy is still being read for the first time, when there is no earlier result to queue.

## Reading again

### Which messages

**Decision**: Two rules.

| Event | Queued |
| ----- | ------ |
| Upgrade | Every trusted message whose summary has the attachment mark |
| Trust changes, by marking or unmarking a source or by a new history entry | Every message with a result whose trust changed. A message not processed yet needs no entry, because its first result uses the trust at that time |

**Rationale**: A message with an attached message always has the attachment mark, because `mailparse` lists every `message/rfc822` part as an attachment. So the upgrade rule finds every well-formed report (SC-005) without opening a file. For a changed source no filter is needed: a journal mailbox holds only reports.

[ADR 0009](../../docs/adr/0009-parse-worker-processes.md) measured 3.2 ms per typical message, about 600 a second with two workers. At that rate, 1,000,000 candidates take about 28 minutes, against more than 2 hours for all of a 5,000,000-message archive. Actual reports take longer, because each is parsed twice and then indexed again.

**The gap**: a marked message with no attachment at all, archived before the upgrade, isn't read again. It already shows as received, which is right, but it doesn't get the `malformed_journal_report` problem. The operator guide will say so. FR-015 asks for messages that "could be a report", and this one can't be shown as one.

**Alternatives considered**:

- Reading every trusted message again. It closes the gap, and costs hours on a large archive for messages that change nothing.
- Scanning every stored file's header for a marker first. It also closes the gap, but it opens every original and puts a second header reader outside the worker.

### One queue for each job

**Decision**: Migration 0007 replaces `mime_recheck` with two tables: `reread` holds messages to parse again, and `index_update` holds messages whose search document is out of date. Each `index_update` row has an ID that is never reused, and the indexer deletes by that ID.

**Rationale**: `mime_recheck` has one row per message with a stage, `parse` or `index`. That worked for a one-time check. Now a message can change again while its search update waits, and one row would lose one of the two jobs:

- Queueing a new read would overwrite the pending search update.
- The indexer deletes by message ID when a batch commits. If the message changed while the batch was in flight, it would delete the newer request, and search would keep the old document. For an unmarked source, that means envelope addresses stay searchable.

With an ID per request, finishing the old one leaves the new one in place. A SQLite check confirmed that `INSERT OR REPLACE` on the unique message ID gives a new, higher ID.

**Alternatives considered**: Not reading a message again while its search update waits, as retries do today. That ties trust to the search process: with indexing paused for lack of disk space, an unmarked source's reports would stay unwrapped.

### Replacing the result

**Decision**: Reading again replaces the state, summary, list date, `unwrapped`, and problems in one transaction, and keeps `processed_seq`. It queues a search update only when the state, summary, list date, or `unwrapped` changed. The leftover rechecks of the version 5 upgrade use the same path.

**Rationale**: `RecordRetry` already replaces everything, and `RecordMIMERecheck` only parts. One replacement function serves both. An unchanged message needs no search update, because the same bytes read the same way give the same document. That keeps the upgrade from indexing every message with an attachment again.

`TestMIMEUpgrade` asserts that a recheck keeps the old subject. FR-016 changes that behavior, so the expectation changes with it.

### When the report can't be read

**Decision**: As rechecks do today: a missing or damaged original, or a worker that stops, leaves the result and the queue row alone, and the message is skipped until the next start (FR-017). An answer from the worker is recorded, even when it says Couldn't be read.

**Rationale**: The parser gives the same answer every time, so a message whose header can't be read would otherwise stay in the queue forever and Status would never reach 0.

## Search

**Decision**: No change to the search program, its protocol, or `SCHEMA_VERSION`, so no rebuild. Envelope recipients join the document's `to` list. The envelope sender and on-behalf-of address join `from`.

**Rationale**: Both are already lists of `{name, address}`, and both feed Words. The issue expected a new schema, but nothing needs to tell an envelope address from a header one. A value without `@` goes in as a name, as MailArkiv already does for a header that isn't an address list, so its words can be found.

**Alternatives considered**: Separate envelope fields with their own filters. No requirement asks to search the envelope alone.

## Catalog cost

**Decision**: Fill and extend the queue with plain `INSERT … SELECT` statements inside the migration and the edit transaction.

**Rationale**: Measured on 2026-12-22 with SQLite 3.54.0 on the macOS development host, on synthetic tables with 5,000,000 messages and `synchronous=FULL`:

| Statement | Rows queued | Time |
| --------- | ----------- | ---- |
| Upgrade candidates | 1,200,000 | 1.0 s |
| Marking a source with 1,000,000 messages | 1,000,000 | 0.84 s |

Other writers wait up to 5 s for the catalog (`busy_timeout`), so marking a large source doesn't fail a running import. MailArkiv uses `modernc.org/sqlite`, which is slower than the C library, and the test tables are narrower than the real ones. [Quickstart scenario 6](quickstart.md#6-scale) measures the real thing.

## The message page

**Decision**: The header's facts gain a sentence saying that the message came in a journal report and that Download original returns the report, then Envelope sender, On behalf of, and Envelope recipients. The recipients fold like To does.

**Rationale**: FR-009 asks for these facts, and the message header already shows every address in full through components that isolate untrusted text. "Envelope sender" doesn't claim to be the SMTP sender. In the real WorkMail report it equals the From header, not the Return-Path.

**Alternatives considered**: A separate section or a drawer. Bcc recipients are why an administrator opens a journaled message, so they belong with To and Cc.
