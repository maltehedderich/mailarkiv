# Data Model: Permanently Delete a Message

This feature adds one migration with three tables. `archive` owns all of them. A deletion removes rows that exist today, keeps one new row for good, and keeps a second only until the deletion finishes.

## Modules

| Module | Change |
| ------ | ------ |
| `archive` | New: the catalog change, removal of the stored original, the retry task, the export hold, and the list of unfinished deletions. Capture locks the blob's directory. Recovery finishes removals of originals. `processed_seq` comes from a counter |
| `search` | Removes the index entries of unfinished deletions, excludes them from searches, skips a message deleted while a batch is built, and counts messages instead of subtracting numbers |
| `export` | Holds its messages until it ends |
| `processing` | Drops a message that was deleted while it was being read |
| `opstatus` | Categories `delete_not_saved` and `delete_unfinished`, a way to drop the events of a deleted message, and a way to log a failure without listing it |
| `web` | `DELETE /api/messages/{id}`, `deletions` in the status, the message row in the history answer, and the IDs in an export's `unknown_message` answer |
| `mailarkiv-search` | `remove` on `index`, `exclude` on `search`, protocol 2 |

No module gains an import. `archtest` adds the three tables to `archive`.

## Migration 0005

`internal/sqlitedb/migrations/0005_deletion.sql` creates the three tables and the two triggers, and fills the counter from the catalog. It changes no existing row or table.

### `deletion_audit` (owner: `archive`)

One row for each deletion, kept for good.

| Column | Type | Rules |
| ------ | ---- | ----- |
| `message_id` | INTEGER PRIMARY KEY | The deleted message's ID. No reference to `message`, which no longer has the row. The primary key allows one entry for each message |
| `account_id` | INTEGER NOT NULL REFERENCES `account` | Who confirmed the deletion |
| `deleted_at` | INTEGER NOT NULL | When the catalog change ran, in Unix milliseconds |

Two triggers, `BEFORE UPDATE` and `BEFORE DELETE`, raise `ABORT`, so no statement changes or removes an entry. The table holds nothing else: no subject, address, name, size, or hash.

### `deletion_pending` (owner: `archive`)

One row for each unfinished deletion.

| Column | Type | Rules |
| ------ | ---- | ----- |
| `message_id` | INTEGER PRIMARY KEY REFERENCES `deletion_audit` | The deleted message's ID |
| `content_hash` | TEXT NOT NULL | Finds the stored original. Removed with the row |
| `search_removed` | INTEGER NOT NULL | 0 or 1 |
| `blob_removed` | INTEGER NOT NULL | 0 or 1 |

A check keeps both from being 1: the step that finishes second deletes the row. The time shown as "since" is the audit entry's `deleted_at`.

### `processing_sequence` (owner: `archive`)

| Column | Type | Rules |
| ------ | ---- | ----- |
| `id` | INTEGER PRIMARY KEY | Always 1 |
| `last` | INTEGER NOT NULL | The last `processed_seq` given out. Only goes up |

The migration inserts the row with `COALESCE(MAX(processed_seq), 0)` from `message`. Recording a processing result adds 1 to `last` and gives the message that number, in the transaction that records the result.

## The catalog change

One transaction on the writer connection. Any failure rolls all of it back.

1. Check that the session is still active.
2. Read the message's `content_hash`, `processing_state`, and the sources that hold an entry for it. No row means Refused.
3. Set `message.latest_observation_id` to NULL, because the entry it names goes next.
4. Delete the message's rows in `source_observation`, `message_summary`, and `message_problem`.
5. Subtract 1 from `collected_message_count` for each source read in step 2, once for each source.
6. Delete the `message` row.
7. Insert the audit entry.
8. Insert the unfinished-deletion row, with `search_removed = 1` when the message is Not processed yet or Couldn't be read, and 0 otherwise.

The export hold is checked before the transaction and stays locked until it commits.

`message.id` is AUTOINCREMENT, so a later message never gets a deleted ID, also when the deleted one had the highest.

## States

A message, from the view of a deletion:

| State | In the catalog | Search entry | Stored original | Rows |
| ----- | -------------- | ------------ | --------------- | ---- |
| Archived | Yes | As indexed | Yes | `message` and its rows |
| Unfinished | No | Maybe | Maybe, at least one of the two | `deletion_audit`, `deletion_pending` |
| Deleted | No | No | No, unless a new message has the same bytes | `deletion_audit` |

Archived to Unfinished is the catalog change. Unfinished to Deleted happens when both flags would be 1. No transition goes back. The same bytes arriving later make a new message with a new ID.

## Removing a stored original

1. Open the leaf directory `blobs/ab/cd/`. If it doesn't exist, the step is done.
2. Take an exclusive `flock` on it, trying for up to 10 seconds. If that fails, leave the step for the next retry.
3. Ask whether any `message` row has the hash. If none, unlink `blobs/ab/cd/<hash>`, where a missing file counts as removed, and fsync the directory. If one has, leave the file: it belongs to that message.
4. Release the lock and mark `blob_removed`.

Capture takes a shared lock on the same directory, creating it first if needed, before it looks at the blob, and releases it after its commit or failure.

Empty directories stay.

## In memory

| State | Owner | Lasts |
| ----- | ----- | ----- |
| Held message IDs, with a count for each | `archive` | While exports that hold them haven't ended |
| IDs whose delete request is still waiting | `archive` | Until the request answers. The status screen leaves these out |
| IDs whose failure events are dropped | `opstatus` | Until the server stops |

## Validation

- A message ID in a delete request matches `^[1-9][0-9]*$` and fits in 64 bits. Anything else names no message.
- A delete request has no query string and no body.
