# Data model: Receive journal mail over SMTP

Migration `0008_smtp_intake.sql` takes the catalog from version 7 to 8. Times are integer Unix milliseconds in UTC, and tables are `STRICT`, as elsewhere. Each table has one owning module, declared in `internal/testkit/archtest`.

## Stored

### `smtp_source` (owner: `intake`)

| Column | Type | Rule |
| ------ | ---- | ---- |
| `id` | INTEGER PRIMARY KEY | Rows are never deleted, so IDs aren't reused |
| `name` | TEXT NOT NULL | 1 to 100 characters after trimming, as for an IMAP source |
| `address_key` | TEXT, unique | The 26 lowercase characters before the `@`. NULL exactly when `removed_at` is set |
| `created_at` | INTEGER NOT NULL | |
| `removed_at` | INTEGER | |

Replacing the address overwrites `address_key`. The old one isn't kept.

### `smtp_source_network` (owner: `intake`)

| Column | Type | Rule |
| ------ | ---- | ---- |
| `source_id` | INTEGER NOT NULL → `smtp_source` | |
| `network` | TEXT NOT NULL | A canonical prefix such as `192.0.2.0/24` or `2001:db8::1/128` |

Primary key: both columns. Removing a source deletes its rows.

Rules for the input, 1 to 100 networks per source:

- A single address becomes a `/32` or `/128`.
- Host bits are cleared: `192.0.2.7/24` is saved as `192.0.2.0/24`.
- An IPv4 address or range written as IPv6 (`::ffff:192.0.2.1`, `::ffff:192.0.2.0/120`) becomes IPv4. A connecting address is treated the same way.
- Refused: a `/0`, an address with a zone, and a repeat of a network already in the list. This is checked after the changes above, so `::ffff:0:0/96`, which becomes `0.0.0.0/0`, is refused too.

### `imap_journal_source` (owner: `archive`), renamed

In version 7 this table is called `journal_source`. The migration renames it with `ALTER TABLE`, and its column and rows stay. The new name shows that it covers only IMAP sources.

### `smtp_journal_source` (owner: `archive`)

| Column | Type | Rule |
| ------ | ---- | ---- |
| `smtp_source_id` | INTEGER PRIMARY KEY → `smtp_source` | A row marks a source as sending journal reports |

A removed source keeps its row. `intake` sets it through `archive`, in the transaction that saves the source ([ADR 0019](../../docs/adr/0019-journal-report-trust.md)).

### `smtp_source_delivery` (owner: `archive`)

| Column | Type | Rule |
| ------ | ---- | ---- |
| `smtp_source_id` | INTEGER PRIMARY KEY → `smtp_source` | No row until the first delivery |
| `messages` | INTEGER NOT NULL | Messages with an entry from this source. Deleting a message lowers it |
| `last_delivery_at` | INTEGER NOT NULL | The latest confirmed delivery, repeats included. Deleting messages doesn't change it |

### `source_observation` (owner: `archive`), rebuilt

`source_type` gains `smtp_delivery`. Two new columns:

| Column | Type | Rule |
| ------ | ---- | ---- |
| `smtp_source_id` | INTEGER → `smtp_source` | Set exactly for `smtp_delivery` |
| `envelope_sender` | TEXT | Only for `smtp_delivery`. NULL means that the sender gave none (`<>`). Valid UTF-8 |

A new unique index on (`smtp_source_id`, `message_id`) allows one entry per source and message. Existing rows, their IDs, and the other indexes stay.

`observed_at` is the time of the first delivery.

## Trust

A message is trusted when at least one of its entries is one of these:

- an import from the browser or the command
- a collection from an IMAP source in `imap_journal_source`
- a delivery from an SMTP source in `smtp_journal_source` (new)

Marking or unmarking an SMTP source queues its affected messages in `reread`, as for a journal mailbox.

## In memory

These start empty at each start. No stored fact depends on them.

| Value | Fields |
| ----- | ------ |
| Active sources | ID, address, networks, for deciding on connections and recipients. Loaded at the start and after each change |
| Refused delivery | Reason, source ID if known, count, latest time. One per reason and source |
| Turned away | Count, latest time, latest network address. One for the server |
| Certificate | The one in use, both files' size and change time, and the problem since when, if the last load failed |

**Refusal reasons:** `unknown_address`, `network_not_allowed`, `no_encryption`, `tls_failed`, `interrupted`, `storage_full`, `storage_write_failed`, `catalog_write_failed`. Messages that are too large or empty, connections above the limit, and unreadable commands are only logged.

## States of a source

A source is active or removed. Removal can't be undone. While it's active, it is quiet when 24 hours have passed since `last_delivery_at`, or since `created_at` if it has none. It is also quiet when that time is in the future, because it comes from a clock that was ahead. The next confirmed delivery ends that.

## States of a delivery

| Step | What a crash or failure leaves |
| ---- | ------------------------------ |
| Receiving into a temp file | Nothing in the archive. Recovery removes the file |
| Original in place, not committed | An unreferenced original. The retry uses it |
| Committed, `250` not sent | Message and entries. The retry updates only the last delivery time |
| `250` sent | Message and entries |
