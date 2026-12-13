# HTTP API changes

This adds one route and changes three answers of [the Slice 2 API](../../002-imap-incremental-archive/contracts/http-api.md), [the Slice 3 API](../../003-search-preview/contracts/http-api.md), and [the Slice 4 API](../../004-export-selected-mail/contracts/http-api.md). As in earlier slices, this API serves the web interface and isn't published.

## New: `DELETE /api/messages/{id}`

Signed in only. Deletes one message.

`{id}` is a whole number from 1 with no sign and no leading zero. The request has no query string and no body. The cross-origin check of every state-changing route applies.

| Status | Body | When | The page shows |
| ------ | ---- | ---- | -------------- |
| 200 | `{ "outcome": "deleted" }` | The catalog, the search index, and storage no longer hold it | Deleted |
| 202 | `{ "outcome": "finishing" }` | The catalog change committed and a step is left, 25 s after the request arrived, or 4 s after the server began to stop | Finishing |
| 400 | `{ "error": "invalid_fields" }` | A query string or a body | |
| 401 | `{ "error": "no_session" }` | No session, or one that ended before the catalog change. Nothing changed | Sign-in, as on every route |
| 403 | `{ "error": "cross_origin" }` | From another site. Nothing changed | |
| 404 | `{ "error": "not_found" }` | The ID is malformed or names no message. Nothing changed, and no audit entry | Refused: not in the archive |
| 409 | `{ "error": "in_export" }` | An export that hasn't ended holds it. Nothing changed, and no audit entry | Refused: in an export |
| 500 | `{ "error": "catalog_write_failed" }` | The catalog change failed. Nothing was removed | Not deleted |
| 507 | `{ "error": "storage_full" }` | The same, because the disk is full | Not deleted |

The page shows Unconfirmed for every other case: no answer, a timeout, an answer without the `MailArkiv-Response` header, such as a proxy's 502 or 504, or a status and code not in this table.

A `GET` on the same path still returns the history. No `GET` or `HEAD` deletes anything. A list of IDs, a repeated ID in a query, or an ID in a body never deletes: they answer 404 or 400.

## Changed: `GET /api/messages/{id}`

Adds `message`, the row as the list writes it, read in the same transaction as the entries:

```json
{
  "id": 17,
  "content_hash": "…",
  "size": 48213,
  "observations": [ … ],
  "message": { "id": 17, "processing": "processed", "subject": "Quartalsbericht Q3", "sender": { … }, "list_date": "…", "size": 48213, "…": "…" }
}
```

## Changed: `POST /api/exports`

The 409 for an ID that names no message now lists those IDs, ascending:

```json
{ "error": "unknown_message", "message_ids": [12, 15] }
```

The request is still refused as a whole. An export never includes a message whose catalog change has committed.

## Changed: `GET /api/status`

Adds `deletions`, the unfinished deletions, oldest first. It is an empty list when there are none. A deletion whose request is still waiting isn't in it.

```json
{
  "deletions": [
    { "message_id": 17, "waits_for": ["search_entry", "stored_original"], "since": "2026-12-12T09:00:01.000Z" }
  ],
  "failures": [
    { "at": "…", "category": "delete_not_saved", "message_id": 18, "repeats": 1, "last_at": "…" }
  ]
}
```

| Field | Rule |
| ----- | ---- |
| `message_id` | The deleted message's ID |
| `waits_for` | One or both of `search_entry` and `stored_original`, in that order. Never empty |
| `since` | The audit entry's time |

`indexing.waiting`, `done`, and `to_do` keep their names and become counts of messages in the archive: `waiting` is the processed messages above the cursor, `done` those up to the building index's cursor, and `to_do` all processed messages. Before, they were differences of `processed_seq`, which now has gaps.

`failures` gains the category `delete_not_saved`, which carries `message_id` and no content hash. An unfinished deletion is in `deletions`, not in `failures`, so the problem count holds it once. The page heads the list with the name Delete unfinished and its next step, and the log uses the category `delete_unfinished`.

The client parses `deletions` strictly, like the rest of the status. The page and the server ship in one binary.

## Changed: `GET /api/session`

`problem_count` also counts each entry in `deletions`.

## Unchanged answers, new behavior

| Route | After the catalog change |
| ----- | ------------------------ |
| `GET /api/messages`, `GET /api/processing-problems` | Neither lists the message, and `total` doesn't count it |
| `GET /api/messages/{id}` and its `/content`, `/text`, `/html`, `/attachments/{position}`, `/original` | 404 `not_found`, as for an unknown ID. A download that had already opened the original may finish |
| `POST /api/search`, `POST /api/search/ids` | Neither returns the ID or counts it, also before the index entry is removed |
| `GET /api/sources`, `GET /api/sources/{id}` | Each source's message count no longer includes it |
