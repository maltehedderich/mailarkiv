# Export file, format version 1

This is a published contract. Recipients of an export and later slices rely on it. The operator guide repeats it for readers outside the project (FR-028), and ADR 0012, `docs/adr/0012-export-file-format.md`, records why it has this shape. A change must keep every version 1 field readable as written here, or raise `format_version` (FR-011).

## Name

`mailarkiv-export-<YYYYMMDD>T<HHMMSS>Z.zip`, from the export's start time in UTC, such as `mailarkiv-export-20261206T140322Z.zip`.

## Layout

```text
messages/<sha256>.eml     one per exported message, in list order
SHA256SUMS
manifest.json             always last
```

- Entries come in exactly this order (FR-005). The list's order is newest first by list date, then first archive time, then MailArkiv message ID.
- `<sha256>` is the original's SHA-256 in lowercase hex, which is also its MailArkiv content hash. A message appears at most once.
- Each `.eml` file holds the stored original's bytes, unchanged.
- There are no directory entries. Names are ASCII.

## ZIP properties

| Property | Value |
| -------- | ----- |
| Compression | None (method 0, stored) for every entry |
| Local headers | CRC-32 and both sizes filled in. No data descriptors (flag bit 3 clear) |
| ZIP64 | Only past 4 GiB: in the central directory for entries that start past it, and in the end records |
| Modified time | The export's start time, in the MS-DOS field and the extended timestamp field |
| Attributes | Internal attributes 0 (binary). No Unix mode |
| Entries | At most 10,002 |

## `SHA256SUMS`

One line per `.eml` file in the ZIP, in the same order, and nothing else:

```text
ea9449bf0c51d4d8c8f0a7b1e7f0e2a0d3b6c5a4f3e2d1c0b9a8f7e6d5c4b3a2  messages/ea9449bf0c51d4d8c8f0a7b1e7f0e2a0d3b6c5a4f3e2d1c0b9a8f7e6d5c4b3a2.eml
```

The hash in lowercase hex, two spaces, the path, and a line feed. UTF-8 with no byte order mark. `sha256sum -c SHA256SUMS` and `shasum -a 256 -c SHA256SUMS` check it in the extracted folder. A message that was left out has no line.

## `manifest.json`

UTF-8 JSON with no byte order mark, indented with two spaces, ending in a line feed.

```json
{
  "format": "mailarkiv-export",
  "format_version": 1,
  "mailarkiv_version": "2026.12.0",
  "export_id": "5Vq0cXJ3m1o4b2s9n8k7aA",
  "started_at": "2026-12-06T14:03:22.418Z",
  "exported_by": "admin@example.test",
  "result": "incomplete",
  "counts": { "selected": 3, "exported": 2, "left_out": 1 },
  "messages": [
    {
      "path": "messages/ea9449bf….eml",
      "sha256": "ea9449bf…",
      "size": 18234,
      "message_id": 17,
      "first_archived_at": "2026-11-02T08:15:01.002Z",
      "status": "exported",
      "history": [
        {
          "kind": "import",
          "recorded_at": "2026-11-02T08:15:01.002Z",
          "account_email": "admin@example.test",
          "file_name": "q3.eml"
        },
        {
          "kind": "collection",
          "recorded_at": "2026-11-03T06:00:12.250Z",
          "source": {
            "name": "Anna's mailbox",
            "server": "imap.example.com",
            "user_name": "anna",
            "removed": false
          },
          "folder": "INBOX",
          "received_at": "2026-11-02T08:14:55.000Z"
        }
      ]
    },
    {
      "path": null,
      "sha256": "0b1c2d3e…",
      "size": 9001,
      "message_id": 12,
      "first_archived_at": "2026-10-28T17:40:09.511Z",
      "status": "left_out_original_damaged",
      "history": [ … ]
    }
  ]
}
```

### Top level

| Field | Type | Meaning |
| ----- | ---- | ------- |
| `format` | string | Always `mailarkiv-export` |
| `format_version` | integer | `1` |
| `mailarkiv_version` | string | The server's release, such as `2026.12.0`. A build without a release version gives what Go recorded: a pseudo-version with the commit, which ends in `+dirty` for a build with uncommitted changes, or `(devel)` |
| `export_id` | string | The ID the server log uses for this export |
| `started_at` | time | When the export started |
| `exported_by` | string | The exporting administrator's email address |
| `result` | string | `complete` when every selected message is in the file, otherwise `incomplete` |
| `counts.selected` | integer | Messages selected, 1 to 10,000 |
| `counts.exported` | integer | `.eml` files in the ZIP |
| `counts.left_out` | integer | `selected` minus `exported` |
| `messages` | list | One entry per selected message, in list order |

### Message entry

| Field | Type | Meaning |
| ----- | ---- | ------- |
| `path` | string or null | The file's path in the ZIP. Null when it was left out |
| `sha256` | string | The original's SHA-256, lowercase hex |
| `size` | integer | The original's size in bytes |
| `message_id` | integer | MailArkiv's internal message ID |
| `first_archived_at` | time | When MailArkiv first archived these bytes |
| `status` | string | `exported`; `left_out_original_missing` when the stored original was gone; `left_out_original_damaged` when it couldn't be read or didn't match its hash |
| `history` | list | Every import and collection of these bytes up to `started_at`, oldest first |

### History entry

| Field | Type | Meaning |
| ----- | ---- | ------- |
| `kind` | string | `import` or `collection` |
| `recorded_at` | time | When MailArkiv recorded it |
| `account_email` | string | Import only. The importing administrator's address |
| `file_name` | string or null | Import only. The file name the browser sent, or null when it sent none |
| `source.name` | string | Collection only. The source's name when the export started |
| `source.server` | string | Collection only. The mail server's host name |
| `source.user_name` | string | Collection only. The user name MailArkiv signs in with |
| `source.removed` | boolean | Collection only. True when the source was removed before the export started. Its names stay |
| `folder` | string | Collection only. The IMAP folder's name |
| `received_at` | time or null | Collection only. When the mail server says it received the message, or null when it didn't say |

### Values

- Times are RFC 3339 in UTC with milliseconds and the `Z` offset, such as `2026-12-06T14:03:22.418Z`.
- Strings are the recorded values exactly. JSON escapes control characters, and decoding gives back the recorded string. MailArkiv doesn't shorten, clean, or mark anything, as its screens do.
- Names come from importers, mail servers, and IMAP folders. They can hold any character, including control and bidirectional characters, HTML, and `../`. Treat them as untrusted text. They never form a path in the ZIP.
- A reader must ignore fields it doesn't know, so that a later version can add fields without raising `format_version`.

## An incomplete file

An export is complete only when all of these hold:

1. The ZIP file opens. A file cut anywhere lacks the ZIP's end records, which come after `manifest.json`.
2. `manifest.json` is present and is valid JSON. A file cut before its last byte has none, or one cut short.
3. `result` is `complete`.

A file that fails 1 or 2 is unusable and the export must run again. A file that passes both with `result` `incomplete` holds every message whose `status` is `exported`, and names the others.

## What it guarantees

The `.eml` files are the originals' bytes as archived, and their hashes are the hashes MailArkiv checked them against while it wrote the file. The manifest isn't signed. It can't show that nobody changed the file after it left MailArkiv.
