# Data Model: Show the message inside journal reports

The stored report is the only source of truth. This feature stores one flag per result, one row per marked source, and two work queues. The envelope and the journaled message are read from the report each time and never stored.

## Migration 0007

One file, `internal/sqlitedb/migrations/0007_journal_reports.sql`. `archive` owns every table in it.

| Change | Why |
| ------ | --- |
| `message_summary` gains `unwrapped INTEGER NOT NULL DEFAULT 0 CHECK (unwrapped IN (0, 1))` | Says which message the stored result describes |
| `message_problem` is rebuilt with two more kinds in its `CHECK` | SQLite can't change a `CHECK` in place |
| `journal_source` is created, empty | Existing sources start unmarked |
| `reread` and `index_update` are created | They replace `mime_recheck` |
| `mime_recheck` rows with stage `parse` go to `reread`, and rows with stage `index` to `index_update`. Then `mime_recheck` is dropped | Work left from an earlier upgrade isn't lost |
| `reread` gets the [upgrade candidates](#what-enters-the-queue) | FR-015 |

An older binary refuses the upgraded catalog, as after every migration.

## Tables

### `journal_source`

A row means the source is marked as a journal mailbox.

| Column | Type | Rule |
| ------ | ---- | ---- |
| `imap_source_id` | `INTEGER PRIMARY KEY` | References `imap_source (id)` |

Removing a source keeps its `imap_source` row, so its setting stays too (FR-013). Adding the same mailbox again makes a new source, unmarked unless the form says otherwise.

### `reread`

Messages to parse again. One row per message, however many reasons there are.

| Column | Type | Rule |
| ------ | ---- | ---- |
| `message_id` | `INTEGER PRIMARY KEY` | References `message (id)` |

### `index_update`

Messages whose search document no longer matches their result.

| Column | Type | Rule |
| ------ | ---- | ---- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Never reused. The indexer deletes by it |
| `message_id` | `INTEGER NOT NULL UNIQUE` | References `message (id)`. A newer request replaces the row, under a new `id` |

Deleting a message deletes its rows from both queues in the same transaction, before the message row.

## Trust

A message is trusted when at least one of its `source_observation` rows is:

- `manual_import`,
- `archive_import`, or
- `imap_collection` from a source in `journal_source`.

Trust is computed when it's needed and never stored. When SMTP capture exists, its entry type joins the list.

Below, a message *has a result* in any state but Not processed yet, Couldn't be read included.

| Event | Trust can change | Queued in the same transaction |
| ----- | ---------------- | ------------------------------ |
| A source is marked or unmarked | For its messages with no other trusted entry | Each of those that has a result |
| A message already in the archive is imported, or collected from a marked source | From untrusted to trusted | The message, if it has a result |
| A message is processed for the first time | No earlier result exists | Nothing. Processing uses the trust at that time |

Saving a source without changing the setting queues nothing.

## Results

### What a result records

| Value | Where | For an unwrapped report |
| ----- | ----- | ----------------------- |
| State | `message.processing_state` | From the journaled message's problems and the report's |
| List date | `message.list_date` | From the journaled message's Date header |
| Sender, subject, date header, attachment mark | `message_summary` | From the journaled message |
| Unwrapped | `message_summary.unwrapped` | 1 |
| Problems | `message_problem` | The journaled message's, plus the report's on the whole message |

A message that couldn't be read has no summary, so it counts as not unwrapped.

### Who reads what

| Reader | Unwraps when |
| ------ | ------------ |
| First processing, reading again, an administrator's retry | The message is trusted now |
| Index, message page, text, preview, attachments | The recorded result is unwrapped |
| Download, export | Never |

### Recording

Every result carries the trust it was read with. In one transaction, recording:

1. Computes trust again. If it differs, it changes nothing, and the message stays where it was queued.
2. Replaces the state, list date, summary, and problems. The first result also gets the next `processed_seq`. A later one keeps the number it has.
3. Removes the message's `reread` row, if there is one.
4. For a reread, puts the message in `index_update` if its state, list date, or summary changed, `unwrapped` included. An administrator's retry always does, as today.

## Reading again

### What enters the queue

- **At the upgrade:** messages whose summary has `has_attachments = 1` and whose history has an import. No source is marked yet, so only imports are trusted.
- **Later:** messages with a result whose trust changed, as in [Trust](#trust).

### How a queued message leaves it

```mermaid
stateDiagram-v2
    [*] --> Waiting: queued
    Waiting --> [*]: result recorded
    Waiting --> Waiting: trust changed while reading
    Waiting --> Skipped: original missing or damaged, or worker stopped
    Skipped --> Waiting: next start, or an import restores an original
    Waiting --> [*]: message deleted
    Skipped --> [*]: message deleted
```

- Processing takes administrator retries first, then new captures, then rereads, newest message first.
- Skipped is kept in memory. The row stays, so Status still counts the message, and the earlier result still shows.
- A message with a retry waiting is left to the retry.

## Envelope

What `mailparse` returns beside an unwrapped message. [The envelope contract](contracts/journal-envelope.md) has the rules.

| Field | Type |
| ----- | ---- |
| Sender | Text, or none |
| On behalf of | Text, or none |
| Recipients | One or more: a type (To, Cc, Bcc, Recipient), an address, and optionally a redirection (Expanded or Forwarded) with its address |

In the search document, recipients and redirection addresses join `to`, and the sender and on-behalf-of address join `from`. A value with `@` and no spaces goes in as an address, and any other as a name.

## Problem kinds

Both are on the whole message, with no declared type. They come after the existing nine in the order the page uses.

| Kind | Name on the page | When |
| ---- | ---------------- | ---- |
| `malformed_journal_report` | Malformed journal report | A trusted message with a marker shows as received |
| `unknown_envelope_line` | Unknown line in the journal envelope | A journaled message shows, and its envelope has a line MailArkiv doesn't know |

## Words

| Place | Text |
| ----- | ---- |
| Message page, sentence | This message came in a journal report. Download original saves the report. |
| Message page, labels | Envelope sender, On behalf of, Envelope recipients |
| Message page, no envelope sender | (no sender) |
| Message page, recipient types | To, Cc, Bcc, and Type unknown for `Recipient` |
| Message page, redirection | expanded from, forwarded from |
| Source form, checkbox | Journal mailbox |
| Source form, help | Mark this only if the mailbox receives nothing but journal reports from your own mail server. MailArkiv then shows the message inside each report. In any other mailbox, anyone could send a forged report. |
| Source page, fact | Journal mailbox: Yes or No |
| Status, Processing | Waiting to be read again |
