# Data Model: Import an Archive File

This feature adds one migration and no table. `source_observation` gains a third kind of history entry, `archive_import`, with three columns. Originals are stored as before. The import's counts, rejections, and stop live only in the command's memory and its output.

## Modules

| Module | Change |
| ------ | ------ |
| `bulkimport` | New. Recognizes the archive file's format, reads its entries, records names, parses the label, stores each `.eml` entry through `archive`, and keeps the counts, rejections, and stop. Uses `archive`, `opstatus`, and `fault`. Owns no table |
| `archive` | New `StoreArchiveEntry`. `ArchiveImportMeta` for the call and `ArchiveImportEntry` in history and the snapshot. Still owns `source_observation` |
| `processing` | Looks for new messages every 5 seconds while idle |
| `web` | `archive_import` in the history entry JSON |
| `export` | `archive_import` in the manifest |
| `cmd/mailarkiv` | The `import` command: flags, refusals, signals, the report, the stop lines, and escaping |

`archtest` adds `internal/bulkimport` with those three imports, adds it to `cmd/mailarkiv`, and keeps it out of every other module. No table changes owner.

## Migration 0004

`internal/sqlitedb/migrations/0004_archive_import.sql` rebuilds `source_observation` in one transaction, as [migration 0002](../002-imap-incremental-archive/data-model.md#migration-0002) did: create `source_observation_new`, copy every row with its ID, drop the old table, rename the new one, and create its indexes. Earlier catalogs hold no archive imports, so the new columns are NULL in every copied row. The runner turns foreign keys off around the file and runs `PRAGMA foreign_key_check` before the commit.

`message.latest_observation_id` keeps its reference text, which then names the rebuilt table, and every row keeps its ID, so each message's latest entry is still the same one.

## `source_observation` (owner: `archive`), widened

| Column | Type | Rules |
| ------ | ---- | ----- |
| `id` | INTEGER PRIMARY KEY | Unchanged |
| `message_id` | INTEGER NOT NULL REFERENCES `message` | Unchanged |
| `source_type` | TEXT NOT NULL | `manual_import`, `imap_collection`, or `archive_import` |
| `observed_at` | INTEGER NOT NULL | Import, collection, or archive import time, in Unix milliseconds |
| `account_email` | TEXT | Imports only, and required for them. Unchanged |
| `file_name` | TEXT | Imports only. Unchanged |
| `imap_source_id` | INTEGER REFERENCES `imap_source` | Collections only, and required for them. Unchanged |
| `imap_folder_id` | INTEGER REFERENCES `imap_folder` | Collections only, and required for them. Unchanged |
| `received_at` | INTEGER | Collections only. Unchanged |
| `source_label` | TEXT | New. Archive imports only, and required for them. The label, 1 to 100 characters with no control characters after trimming. Compared exactly |
| `archive_name` | TEXT | New. Archive imports only, and required for them. The archive file's recorded name, 1 to 1,000 characters |
| `entry_path` | TEXT | New. Archive imports only, and required for them. The entry's recorded path, 1 to 1,000 characters |

The table is `STRICT`. CHECK constraints tie each column to its type:

- `(source_type = 'manual_import') = (account_email IS NOT NULL)`
- `(source_type = 'imap_collection') = (imap_source_id IS NOT NULL)`, and the same for `imap_folder_id`
- `(source_type = 'archive_import') = (source_label IS NOT NULL)`, and the same for `archive_name` and `entry_path`
- `file_name IS NULL OR source_type = 'manual_import'`
- `received_at IS NULL OR source_type = 'imap_collection'`

The catalog doesn't check the label's or the names' length or characters. `bulkimport` enforces them before any write, and the snapshot refuses a value that isn't valid UTF-8.

| Index | Columns | Purpose |
| ----- | ------- | ------- |
| `source_observation_by_message` | `(message_id, id)` | History and the entry count. Unchanged |
| `source_observation_once_per_folder` | UNIQUE `(imap_folder_id, message_id) WHERE imap_folder_id IS NOT NULL` | At most one entry per folder and message. Unchanged |
| `source_observation_by_source` | `(imap_source_id, message_id) WHERE imap_source_id IS NOT NULL` | Whether an entry is a source's first for a message. Unchanged |
| `source_observation_once_per_label` | UNIQUE `(source_label, message_id) WHERE source_label IS NOT NULL` | New. At most one archive import entry per label and message |

### Archive entry commit

`StoreArchiveEntry(ctx, body, meta)` reads the first 4,096 bytes of `body`. A read error there gives `Dropped`. A head that fails capture's check gives `Refused` with `EmptyFile` or `NoMailHeader`, and the rest of the entry is left unread. Otherwise it runs capture, with the context's cancellation removed, and commits in one transaction:

1. `INSERT INTO message … ON CONFLICT (content_hash) DO NOTHING`, then read the message's ID. Unchanged from capture.
2. `INSERT INTO source_observation (message_id, source_type, observed_at, source_label, archive_name, entry_path) VALUES (?, 'archive_import', ?, ?, ?, ?) ON CONFLICT (source_label, message_id) WHERE source_label IS NOT NULL DO NOTHING`.
3. If step 2 added a row, set `message.latest_observation_id` to it.

The caller wraps `body` in `io.LimitReader(…, archive.MaxSize+1)`, so capture sees the 150,000,001st byte of an entry that is too large and refuses it with `TooLarge`. The [Slice 1 outcome table](../001-import-browse-retrieve/data-model.md#import-outcome) applies unchanged, except that an entry is added only when step 2 adds one.

## Archive import entry

The history entry that `archive` returns, in history and in the snapshot:

| Field | Type | Rule |
| ----- | ---- | ---- |
| `ObservedAt` | time, UTC, milliseconds | When capture committed it |
| `SourceLabel` | string | As stored |
| `ArchiveName` | string | As stored |
| `EntryPath` | string | As stored |

## Recorded names

`bulkimport` records the archive file's name and each entry path the same way:

| Step | Rule |
| ---- | ---- |
| Source | The archive file: `filepath.Base(FILE)` as typed. An entry: `tar.Header.Name` after PAX and GNU long names, or `zip.File.Name` |
| UTF-8 | `strings.ToValidUTF8(name, "\uFFFD")`: each run of invalid bytes becomes one U+FFFD |
| Length | At most 1,000 characters. A longer name keeps its first 499 characters, then `…`, then its last 500 |
| Use | Recorded and printed only. Never joined to a path, opened, or created |

The report prints the recorded form, escaped as [contracts/cli.md](contracts/cli.md#escaping) says.

## Label

| Step | Rule |
| ---- | ---- |
| Trim | Whitespace (`unicode.IsSpace`), U+200B, and U+FEFF at both ends, as IMAP source names |
| Valid | The text as typed is valid UTF-8. After trimming: 1 to 100 characters, none of them a control character (`unicode.IsControl`) |
| Compare | Exactly, as stored. `MailArchiva` and `mailarchiva` are two labels |

## Closed sets

Each is a closed type in `bulkimport`, like `archive.Reason`. An unknown value panics.

### Entry outcome

| Entry | Outcome | Counted as |
| ----- | ------- | ---------- |
| Folder | Skipped | Not counted |
| Not a regular file: symbolic link, hard link, character device, block device, FIFO, PAX global header, GNU sparse file (type `S`, or a `GNU.sparse.` PAX record), any other type | Skipped | Ignored |
| Regular file whose name doesn't end in `.eml`, ignoring case | Skipped | Ignored |
| Regular `.eml` file, capture `Stored` with `Archived` | Stored | Imported |
| Regular `.eml` file, capture `Stored` with `AlreadyArchived` or `Restored` | Stored or replaced | Duplicate |
| Regular `.eml` file, rejected below | Nothing stored | Rejected |

### Rejection reasons

| Reason | From | Words |
| ------ | ---- | ----- |
| `empty` | `Refused{EmptyFile}` | `empty` |
| `no_mail_header` | `Refused{NoMailHeader}` | `no header line` |
| `too_large` | `Refused{TooLarge}` | `larger than 150,000,000 bytes` |
| `damaged` | ZIP only: `Dropped` from a CRC, format, decompression, or early-end error; or an error opening the entry other than an unsupported method | `damaged or cut short` |
| `unsupported` | ZIP only: bit 0 of the entry's flags set (encrypted), or `zip.ErrAlgorithm` | `compressed or encrypted in a way MailArkiv can't read` |

### Stop reasons

| Reason | From | Words | Entry named |
| ------ | ---- | ----- | ----------- |
| `archive_damaged` | Tar: `Dropped` from damaged content or an error from the next header. Tar.gz that changed after its check: the same, or a gzip checksum or format error after the tar's end | `the archive ends early or is damaged` | When an entry was in progress |
| `read_failed` | Reading FILE failed, a `*fs.PathError`, in any format | `the archive file couldn't be read: <cause>` | When an entry was in progress |
| `storage_full` | `Failed{StorageFull}` | `the data directory's disk is full` | Yes |
| `storage_write_failed` | `Failed{StorageWriteFailed}`, including a temp file that a server start removed | `a stored original couldn't be written` | Yes |
| `catalog_write_failed` | `Failed{CatalogWriteFailed}` | `the catalog couldn't be written` | Yes |
| `catalog_read_failed` | `StoreArchiveEntry` returned an error | `the catalog couldn't be read` | Yes |
| `interrupted` | The context was cancelled before the next entry | `it was interrupted` | No |

### Exit codes

| Code | When |
| ---- | ---- |
| 0 | Every entry was read, and none was rejected |
| 3 | Every entry was read, and at least one was rejected |
| 1 | The import stopped, or the command refused before reading entries |
| 2 | Wrong arguments |

## Report

Kept in the command's memory and printed once.

| Field | Type | Rule |
| ----- | ---- | ---- |
| `Imported`, `Duplicates`, `Rejected`, `Ignored` | int | Counts of entries, as in the entry outcome table |
| `Rejected` list | `[]Rejection` | Entry path and reason of the first 1,000 rejected entries, in archive order. Its length equals the `Rejected` count, up to 1,000 |
| `Stop` | `*Stop` | Reason, the entry path in progress or nil, and the cause for `read_failed`. Nil when every entry was read |

## Log

The command writes JSON lines to its stderr only from `archive` and its own `opstatus`, as `serve` writes them: `"import failed"` with the error, and `"failure"` with the category. They hold no entry path, archive file name, label, or content. `bulkimport` and the command log nothing themselves. The server's log and status screen get nothing from an import.

## Bounds

| Bound | Value |
| ----- | ----- |
| Entry size | 150,000,000 bytes. At most 150,000,001 read |
| Head read before capture | 4,096 bytes |
| Label | 1 to 100 characters |
| Recorded name | 1 to 1,000 characters |
| Rejections kept and listed | 1,000 |
| Progress interval | 10 seconds |
| Processing poll while idle | 5 seconds |
| Archive import entries per label and message | 1 |
