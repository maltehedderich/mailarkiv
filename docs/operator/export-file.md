# Export file format

An export is a ZIP file that holds the selected messages, a checksum for each, and a manifest of where they came from. This page describes every file in it and every field of `manifest.json`. Read it to write a program that reads exports, or to look up what a manifest says.

The file is named `mailarkiv-export-<YYYYMMDD>T<HHMMSS>Z.zip`, from the export's start time in UTC, such as `mailarkiv-export-20261206T140322Z.zip`. Its entries come in this order:

```text
messages/<sha256>.eml     one per exported message, in the list's order
SHA256SUMS
manifest.json             always last
```

- The list's order is newest first by list date, then first archive time, then MailArkiv message ID.
- `<sha256>` is the original's SHA-256 in lowercase hex, which is also its content hash in MailArkiv. A message appears at most once. Each `.eml` file holds the stored original's bytes, unchanged. For a [journal report](journal-reports.md), that is the report, not the message shown in its place.
- Entries are stored without compression, have ASCII names, and carry no Unix permissions. There are no directory entries. Each entry's modified time is the export's start time in UTC, so some tools show it shifted by your time zone.
- A file over 4 GiB uses ZIP64, which `unzip` and `bsdtar` on Linux open.

`SHA256SUMS` has one line per `.eml` file, in the same order: the hash, two spaces, and the path. A message that was left out has no line.

## `manifest.json`

The manifest is UTF-8 JSON, indented with two spaces. This guide describes format version 1. A later version keeps every field below readable as written here, or raises `format_version`. A reader must ignore fields it doesn't know, and skip history entries whose `kind` it doesn't know.

```json
{
  "format": "mailarkiv-export",
  "format_version": 1,
  "mailarkiv_version": "2026.12.0",
  "export_id": "5Vq0cXJ3m1o4b2s9n8k7aA",
  "started_at": "2026-12-06T14:03:22.418Z",
  "exported_by": "admin@example.test",
  "result": "incomplete",
  "counts": { "selected": 2, "exported": 1, "left_out": 1 },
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

| Field               | Meaning                                                                                                                                                                                                                      |
| ------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `format`            | Always `mailarkiv-export`                                                                                                                                                                                                    |
| `format_version`    | `1`                                                                                                                                                                                                                          |
| `mailarkiv_version` | The server's release, such as `2026.12.0`. A build from source without a release version gives what Go recorded: a pseudo-version with the commit, which ends in `+dirty` for a build with uncommitted changes, or `(devel)` |
| `export_id`         | The ID the log uses for this export                                                                                                                                                                                          |
| `started_at`        | When the export started. The manifest describes the archive as it was then                                                                                                                                                   |
| `exported_by`       | The exporting administrator's email address                                                                                                                                                                                  |
| `result`            | `complete` when every selected message is in the file, otherwise `incomplete`                                                                                                                                                |
| `counts`            | `selected`, from 1 to 10,000; `exported`, the `.eml` files in the ZIP; and `left_out`, the difference                                                                                                                        |
| `messages`          | One entry per selected message, in the list's order                                                                                                                                                                          |

Each entry in `messages`:

| Field               | Meaning                                                                                                                                                                             |
| ------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `path`              | The file's path in the ZIP, or null when it was left out                                                                                                                            |
| `sha256`            | The original's SHA-256, lowercase hex                                                                                                                                               |
| `size`              | The original's size in bytes                                                                                                                                                        |
| `message_id`        | MailArkiv's internal message ID, as the log and the status screen use it                                                                                                            |
| `first_archived_at` | When MailArkiv first archived these bytes                                                                                                                                           |
| `status`            | `exported`; `left_out_original_missing` when the stored original was gone; `left_out_original_damaged` when it couldn't be read or didn't match its hash                            |
| `history`           | Every import, collection, archive file import, and SMTP delivery of these bytes up to `started_at`, oldest first. The message's history drawer shows the same entries, newest first |

Each entry in `history` has `kind`, `import`, `collection`, `archive_import`, or `smtp_delivery`, and `recorded_at`, when MailArkiv recorded it. An import adds:

| Field           | Meaning                                                   |
| --------------- | --------------------------------------------------------- |
| `account_email` | The importing administrator's address                     |
| `file_name`     | The file name the browser sent, or null when it sent none |

A collection adds:

| Field              | Meaning                                                                       |
| ------------------ | ----------------------------------------------------------------------------- |
| `source.name`      | The source's name when the export started                                     |
| `source.server`    | The mail server's host name                                                   |
| `source.user_name` | The user name MailArkiv signs in with                                         |
| `source.removed`   | True when the source was removed before the export started. Its names stay    |
| `folder`           | The IMAP folder's name                                                        |
| `received_at`      | When the mail server says it received the message, or null when it didn't say |

An [archive file import](import-archive.md) adds:

| Field          | Meaning                                                               |
| -------------- | --------------------------------------------------------------------- |
| `source_label` | The label given with `--source`, such as the old archiver's name      |
| `archive_name` | The archive file's name, without its folder                           |
| `entry_path`   | The entry's path inside the archive file, as the archive file gave it |

```json
{
  "kind": "archive_import",
  "recorded_at": "2026-12-11T15:20:41.907Z",
  "source_label": "MailArchiva",
  "archive_name": "export.tar.gz",
  "entry_path": "ab/cd/1234.eml"
}
```

An [SMTP delivery](smtp.md) adds:

| Field             | Meaning                                                                     |
| ----------------- | --------------------------------------------------------------------------- |
| `source.name`     | The source's name when the export started                                   |
| `source.removed`  | True when the source was removed before the export started. Its name stays  |
| `envelope_sender` | The sender the mail server gave for the delivery, or null when it gave none |

```json
{
  "kind": "smtp_delivery",
  "recorded_at": "2026-12-23T15:04:05.000Z",
  "source": { "name": "Office Postfix", "removed": false },
  "envelope_sender": "anna@example.test"
}
```

The manifest never holds a source's secret address or its allowed networks. An exported journal report itself [can name the address](smtp.md#add-the-mail-server).

Times are UTC with milliseconds and a `Z`, such as `2026-12-06T14:03:22.418Z`. Strings are the recorded values exactly. MailArkiv doesn't shorten, clean, or mark them as its screens do.
