# HTTP API changes

This adds one kind of history entry to [the Slice 2 API](../../002-imap-incremental-archive/contracts/http-api.md), [the Slice 3 API](../../003-search-preview/contracts/http-api.md), and [the Slice 4 API](../../004-export-selected-mail/contracts/http-api.md). No route, status, or other field changes. As in earlier slices, this API serves the web interface and isn't published.

## Changed: history entries

A history entry appears as `latest` in every message row and in `observations` of `GET /api/messages/{id}`. It is now one of three kinds. The first two don't change:

```json
{ "source_type": "manual_import", "observed_at": "…", "account_email": "admin@example.test", "file_name": "q3.eml" }
```

```json
{
  "source_type": "imap_collection",
  "observed_at": "…",
  "source": { "id": 3, "name": "Anna", "host": "imap.example.test", "user_name": "anna@example.test", "removed": false },
  "folder": "INBOX",
  "received_at": null
}
```

The new kind:

```json
{
  "source_type": "archive_import",
  "observed_at": "2026-12-11T15:20:41.907Z",
  "source_label": "MailArchiva",
  "archive_name": "export.tar.gz",
  "entry_path": "ab/cd/1234.eml"
}
```

| Field | Rule |
| ----- | ---- |
| `observed_at` | When the import stored the entry, in UTC with milliseconds |
| `source_label` | The label as stored: 1 to 100 characters, no control characters |
| `archive_name` | The archive file's recorded name: 1 to 1,000 characters |
| `entry_path` | The entry's recorded path: 1 to 1,000 characters |

All three strings are exact stored values. They may hold bidirectional characters, HTML, and `../`. The interface shows them as untrusted text.

Rows with `latest` of this kind come from `GET /api/messages`, `GET /api/processing-problems`, `POST /api/search`, the `message` in `POST /api/imports` answers, and the rows of a `POST /api/exports` 409 answer.

## Client parsing

The client parses each entry strictly by `source_type`. An `archive_import` entry with any of its three names missing, not a string, or empty is a parse error, as a malformed entry of the other two kinds is. An unknown `source_type` is a parse error too: the server and the page ship in one binary.

## What the interface shows

| Place | Shows |
| ----- | ----- |
| History drawer, entry name | `entry_path` in full |
| History drawer, details | Imported from: `source_label`. Archive: `archive_name` |
| A row's name when the message has no summary | `source_label` in medium weight, then `entry_path` in regular weight, as a collection shows its source and folder |
| Message view header before processing has read the message | `source_label`, then `entry_path` |
| A row's accessible name, and download toasts, where one line of text names the message | `source_label`, a comma, and `entry_path` |
