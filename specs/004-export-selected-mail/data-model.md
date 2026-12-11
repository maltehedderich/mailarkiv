# Data Model: Export Selected Mail

This slice adds no migration and no table. Exports live in the server's memory, selections in the tab's `sessionStorage`, and the export file only in the browser's download. The catalog, the originals, and the history stay as Slices 1 to 3 left them; exports only read them.

## Modules

| Module | Change |
| ------ | ------ |
| `export` | New. Owns export records in memory, the run that writes the ZIP file, the manifest, and the two log lines. Uses `archive`, `collect`, `identity`, and `fault`. Owns no table |
| `archive` | New reads: `Snapshot`, `CheckStored`, `ListSizes`, `Sizes`. `Original` gains `CRC32`, computed in the same pass as the hash |
| `identity` | `Session` gains `Key`. New `SessionActive` |
| `search` | New `MatchingIDs(ctx, query, max)`: one call to the search process with offset 0 and limit `max`. The caller passes 10,000 |
| `web` | Five routes, and the file answer's headers and deadlines |
| `cmd/mailarkiv` | `serve` builds `export` and registers its `Stop` with `http.Server.RegisterOnShutdown` |

`archtest` adds `internal/export` with those four imports, adds it to `web` and `cmd/mailarkiv`, and keeps it out of every other module. No table changes owner.

## Export

One run from a POST that passed its checks to its outcome. It exists only while the server runs.

| Field | Type | Rule |
| ----- | ---- | ---- |
| `ID` | 22 characters | 16 random bytes from `crypto/rand` in unpadded base64url. Never reused |
| `AccountID` | int64 | The administrator who started it |
| `AccountEmail` | string | Their stored, lowercase address, for the manifest only. Never logged |
| `SessionKey` | `identity.SessionKey` | The SHA-256 of the starting session's token. Only this session may fetch the file |
| `StartedAt` | time, UTC, milliseconds | When the POST's checks passed. Names the file and the manifest's `started_at` |
| `Items` | `[]Item` | The snapshot, in list order. 1 to 10,000 |
| `State` | `State` | Below |
| `Done` | int | Messages written or left out so far |
| `Exported` | int | Messages written |
| `LeftOut` | `[]LeftOut` | ID and reason, in list order |
| `BytesSent` | int64 | Bytes of the ZIP file written to the connection |
| `Reason` | `StopReason` or `NotStartedReason` | Set only in Stopped and Not started |

The snapshot is dropped once the export leaves Sending or Waiting, so a finished record holds only counts and left-out IDs. Of the finished records, the newest 1,000 are kept.

### States

| State | API word | Page shows | Enters when |
| ----- | -------- | ---------- | ----------- |
| Waiting | `waiting` | Sending, 0 sent | The POST's checks passed |
| Sending | `sending` | Sending, `done` of `selected` | The browser's file request claimed it |
| Sent | `sent` | Sent | The last byte of the file was written and flushed, and nothing was left out |
| Incomplete | `incomplete` | Incomplete | The same, with at least one message left out |
| Stopped | `stopped` | Stopped | A write failed, 60 s passed without progress, the session ended, the server stopped while the export waited or sent, or an original failed partway through its entry |
| Not started | `not_started` | Not started | 60 s passed with no file request |

```text
Waiting ──file request──▶ Sending ──last byte──▶ Sent or Incomplete
   │                         │
   ├──60 s──▶ Not started    └──failure──▶ Stopped
   │
   └──shutdown──▶ Stopped
```

Sent, Incomplete, Stopped, and Not started are final. A selection refused at the POST never becomes a record; the page shows it as Not started from the POST's answer.

`StopReason` is one of `transfer_broke`, `no_progress`, `session_ended`, `server_stopped`, `read_failed`. `NotStartedReason` has one value, `browser_did_not_fetch`. [research.md](research.md#stopping) maps each to its cause.

### Item

One selected message as the snapshot read it.

| Field | Source |
| ----- | ------ |
| `MessageID` | `message.id` |
| `ContentHash` | `message.content_hash`, lowercase hex SHA-256 |
| `Size` | `message.size` |
| `FirstArchivedAt` | `message.first_archived_at` |
| `History` | Every `source_observation` row for the message, ordered by `id` ascending, which is oldest first. Each is an `archive.ImportEntry` or an `archive.CollectionEntry` with its `collect.Label` |

A collection entry's label holds the source's name, host, user name, and whether it was removed, and the folder's name, as the history drawer shows them. A removed source keeps its labels.

### Left out

| Reason | Found by | Failure event |
| ------ | -------- | ------------- |
| `stored_original_missing` | `OpenVerified` when the export reaches the message | Stored original missing |
| `stored_original_damaged` | `OpenVerified`: the file can't be read or doesn't match its hash | Stored original damaged |

A message refused by the check before the download isn't left out; it was never in a record.

## Manifest entry

Built from an `Item` and the run's result. [contracts/export-file.md](contracts/export-file.md) has the JSON.

| Field | From |
| ----- | ---- |
| `path` | `messages/<ContentHash>.eml`, or null when left out |
| `sha256` | `ContentHash` |
| `size` | `Size` |
| `message_id` | `MessageID` |
| `first_archived_at` | `FirstArchivedAt` |
| `status` | `exported`, `left_out_original_missing`, or `left_out_original_damaged` |
| `history` | `History`, oldest first |

## Archive additions

| Method | Returns | Rule |
| ------ | ------- | ---- |
| `Snapshot(ctx, ids)` | `[]Item` in list order without labels, or `*UnknownMessagesError` with the unknown IDs | One read transaction. IDs pass as one JSON array to `json_each`. Every string is checked for valid UTF-8 |
| `CheckStored(ctx, items)` | `[]Unavailable` with ID and reason | Stats each original. A missing file is Stored original missing, a size other than `Size` is Stored original damaged. Records a failure event for each |
| `ListSizes(ctx, max)` | Every message's ID and size in list order, and the total | Returns only the total when it is larger than `max`. The caller passes 10,000 |
| `Sizes(ctx, ids)` | ID and size for each ID that exists | For the IDs a search returned |
| `OpenVerified` (changed) | `Original` with `CRC32` | The hash pass feeds SHA-256 and CRC-32 through one `io.MultiWriter` |

## Identity additions

| Name | Rule |
| ---- | ---- |
| `SessionKey` | `[32]byte`, the SHA-256 of a session's token, which is the `session` table's key |
| `Session.Key` | Set by `LookupSession` |
| `SessionActive(ctx, key)` | True while the row exists and hasn't expired. Sign-out, expiry, and a password change all end it, as before |

## Selection

Kept by the page, in `sessionStorage`, one per tab.

| Field | Rule |
| ----- | ---- |
| `scope` | `{ kind: "list" }` or `{ kind: "search", query }`, where `query` is the search's words and filters in the form the search form already sends, without `page` |
| `messages` | Map from message ID to size. At most 10,000 |

| Event | Effect |
| ----- | ------ |
| A row's control, or the page control | Adds or removes rows. An addition that would pass 10,000 adds nothing and says why |
| Select all | Replaces the selection with the answer of `GET /api/messages/ids` or `POST /api/search/ids` |
| Another page, opening a message and going back, another screen and back, reload | No change |
| Words or filters change, or switching between the list and a search | Empties it and takes the new scope |
| Clear, sign-out | Empties it |
| Export | No change |
| The POST answers 409 `originals_unavailable` and the administrator accepts the offer | Removes the named messages |

## Export in the page

The tab keeps its exports' IDs, start times, file names, and last known states in `sessionStorage`, and shows each in a toast until it is dismissed. Polling stops at a final state. Sign-out drops them.

## Failure categories

No new category. An export records Stored original missing and Stored original damaged, with the message's internal ID and content hash, from the check before the download, the check of each original, and a read that fails partway through an entry. They show on the status screen and count in the problem count, as Slice 1 defined. A transfer that the browser or network broke records nothing.

## Log

| Message | Fields |
| ------- | ------ |
| `export started` | `export_id`, `account_id`, `selected` |
| `export ended` | `export_id`, `account_id`, `selected`, `exported`, `left_out`, `bytes_sent`, `outcome`, `reason`, `left_out_ids` |

`outcome` is the state's API word. `reason` is the stop or not-started reason, `originals_unavailable` for a POST refused by the check before the download, or empty. `slog` adds the time. Neither line holds an address, a name, a subject, a file name, or search words.

A POST whose body breaks the syntax rules, or that names an unknown message, starts no export and logs nothing. `Stop` logs the end line of each export it ends, once.

## Bounds

| Bound | Value | Source |
| ----- | ----- | ------ |
| Messages per export | 1 to 10,000 | FR-003 |
| POST body | 256 KiB | 10,000 IDs of up to 19 digits, with commas and the field name |
| Window for the file request | 60 s from the start | FR-024 |
| No progress | 60 s, `export.NoProgress`, the same bound as `web`'s `transferStall` for imports and single downloads | FR-019 |
| Largest entry | 150,000,000 bytes, `archive.MaxSize` | Slice 1 |
| Finished records kept | 1,000 | This plan |
| Poll interval | 1 s, then 2, 5, and 10 s while MailArkiv can't be reached | This plan |
| Server memory during one export | Under 100 MB above idle | SC-007 |
