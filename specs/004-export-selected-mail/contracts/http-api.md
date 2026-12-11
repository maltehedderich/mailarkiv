# HTTP API changes

This adds to [the Slice 1 API](../../001-import-browse-retrieve/contracts/http-api.md) and the [Slice 2](../../002-imap-incremental-archive/contracts/http-api.md) and [Slice 3](../../003-search-preview/contracts/http-api.md) changes, which still apply: the response headers, JSON errors, times in RFC 3339 UTC with milliseconds, `Content-Length` on JSON answers, 500 `internal_error`, and the server timeouts. The API serves MailArkiv's own interface and isn't published. The Go server and the frontend change together. The export file is published; [export-file.md](export-file.md) defines it.

## Access

Every new route is `SignedIn`, with the default 401 `no_session` for a caller without a valid session, including the file route. A redirect there would make the browser save the sign-in page as the export. Non-GET requests pass through `http.CrossOriginProtection` before the session check, as before. `TestEveryRouteDeniesWithoutSession` covers the new routes because it reads the route table.

| Method | Path | Purpose |
| ------ | ---- | ------- |
| POST | `/api/exports` | Check a selection and start an export |
| GET | `/api/exports/{id}` | Read an export's state |
| GET | `/api/exports/{id}/file` | Fetch the export's file, once |
| GET | `/api/messages/ids` | Every message's ID and size, for Select all on the full list |
| POST | `/api/search/ids` | Every matching message's ID and size, for Select all on a search |

`ServeMux` matches the literal `/api/messages/ids` before the pattern `/api/messages/{id}`.

No route puts message IDs, search words, or filters in its address. The server logs no request body.

## Words on the wire

| Field | Values |
| ----- | ------ |
| `state` | `waiting`, `sending`, `sent`, `incomplete`, `stopped`, `not_started` |
| `reason` (stopped) | `transfer_broke`, `no_progress`, `session_ended`, `server_stopped`, `read_failed` |
| `reason` (not started) | `browser_did_not_fetch` |
| `reason` (left out, unavailable) | `stored_original_missing`, `stored_original_damaged` |

[The data model](../data-model.md#states) says when each applies.

## POST `/api/exports`

```json
{ "message_ids": [17, 12, 9] }
```

The body is at most 256 KiB, read with the existing `decodeBody`, so a body that isn't one JSON object with only `message_ids` answers 400 `invalid_fields`, as on other routes. `message_ids` is decoded as a list of raw values first. It holds 1 to 10,000 positive whole numbers that fit in 64 bits, each written without sign, fraction, exponent, or leading zero, and none repeated. Any break of these rules refuses the whole request; nothing is checked, logged, or started.

| Status | Body | When |
| ------ | ---- | ---- |
| 201 | Below | Every message exists and its original has its recorded size |
| 400 | `{ "error": "no_messages" }` | The list is empty |
| 400 | `{ "error": "too_many_messages" }` | More than 10,000 |
| 400 | `{ "error": "bad_message_id" }` | `message_ids` is missing or not a list, or an entry isn't a number as above |
| 400 | `{ "error": "repeated_message_id" }` | An ID appears twice |
| 409 | `{ "error": "unknown_message" }` | An ID names no message |
| 409 | Below | Some originals are missing or have another size |
| 403 | `{ "error": "cross_origin" }` | From another site |

201:

```json
{
  "export": {
    "id": "5Vq0cXJ3m1o4b2s9n8k7aA",
    "file_name": "mailarkiv-export-20261206T140322Z.zip",
    "file_address": "/api/exports/5Vq0cXJ3m1o4b2s9n8k7aA/file",
    "started_at": "2026-12-06T14:03:22.418Z",
    "state": "waiting",
    "selected": 3,
    "done": 0,
    "exported": 0,
    "left_out": [],
    "bytes_sent": 0,
    "reason": null
  }
}
```

409 `originals_unavailable`, with each failed message as a row, so the page can name it the way the list does. `row` is the Slice 3 message row.

```json
{
  "error": "originals_unavailable",
  "messages": [
    { "reason": "stored_original_missing", "row": { "id": 12, "content_hash": "…", "size": 9001, "…": "…" } }
  ]
}
```

The page then offers to export the others. Accepting removes these IDs from the selection and sends a new POST.

## GET `/api/exports/{id}`

Any signed-in administrator may read an export whose ID they have.

| Status | Body | When |
| ------ | ---- | ---- |
| 200 | `{ "export": … }` as in the 201 | The export is known |
| 404 | `{ "error": "not_found" }` | Unknown, malformed, or dropped after 1,000 newer exports finished |

`done` counts messages written or left out. `left_out` lists `{ "id": 12, "reason": "stored_original_damaged" }` in list order. `reason` is set only in `stopped` and `not_started`.

The page polls every second while the state is `waiting` or `sending`. A 404 for an export the tab started means MailArkiv restarted, and the page shows Stopped and says so. An answer without the `MailArkiv-Response` marker, or none, means the page can't reach MailArkiv; it says it can't show the export's progress and keeps trying after 1, 2, 5, then every 10 seconds. A 401 opens sign-in, as on every screen.

## GET `/api/exports/{id}/file`

The page starts it by clicking `<a href="{file_address}" download>`, so the browser saves the answer itself.

The request claims the export when all of these hold, and the claim happens once:

- the ID names an export in `waiting`,
- the request carries the session that started it,
- 60 seconds haven't passed since `started_at`,
- `Sec-Fetch-Site` is `same-origin`, or absent, as from a client that isn't a browser.

A `Sec-Fetch-Site` of `cross-site`, `same-site`, or `none` answers 403 `cross_origin`. Any other failed condition answers 404 `not_found`, so a caller can't tell an unknown export from another session's, a second fetch, or a late one. Neither answer has `Content-Disposition`, and neither holds a byte of mail or manifest.

The claimed answer:

| Header | Value |
| ------ | ----- |
| Status | 200 |
| `Content-Type` | `application/zip` |
| `Content-Disposition` | `attachment; filename="mailarkiv-export-20261206T140322Z.zip"` |
| `Content-Length` | Absent, so HTTP/1.1 sends the body chunked |
| `Cache-Control` | `no-store`, from the `/api/` rule |
| `Content-Security-Policy` | The global policy, with `frame-ancestors 'none'` |

The headers go out and are flushed before the first entry. Each write first moves the write deadline 60 seconds ahead. Any failure after the headers ends the connection with `http.ErrAbortHandler`, so the body ends without its last chunk. A `Range` header is ignored; there is no `Accept-Ranges`.

## GET `/api/messages/ids`

| Status | Body | When |
| ------ | ---- | ---- |
| 200 | `{ "messages": [ { "id": 17, "size": 18234 } ] }` | 10,000 messages or fewer, in list order |
| 409 | `{ "error": "too_many_messages", "total": 12811 }` | More |

## POST `/api/search/ids`

The body is `POST /api/search`'s body without `page`, with the same rules and the same 400 `invalid_fields` answer.

| Status | Body | When |
| ------ | ---- | ---- |
| 200 | `{ "messages": [ … ], "not_included": 3, "full_list": false }` | 10,000 results or fewer, in list order |
| 409 | `{ "error": "too_many_results", "total": 10312 }` | More |
| 422, 503 | As `POST /api/search` | The search took too long, or search is unavailable |

`not_included` counts what the search couldn't see yet, as in `POST /api/search`, so the page can say those messages aren't selected. `full_list` is true when the words had no terms and every filter was empty; the answer is then `GET /api/messages/ids`'s.

## Unchanged answers

`GET /api/status` and the problem count show the failure events exports record, with the Slice 1 categories. Message rows don't change.
