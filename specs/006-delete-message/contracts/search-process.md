# Search process protocol changes

This changes two requests of [the Slice 3 protocol](../../003-search-preview/contracts/search-process.md). Everything else, including frames, limits, and errors, stays.

## Version

The greeting says `"protocol": 2`. The server refuses any other greeting, so a search program from an earlier build is Search process didn't start, with cause `bad_hello`, and never answers a request it only half understands.

## `index` gains `remove`

```json
{ "id": 9, "op": "index", "generation": 3, "documents": [], "remove": [17, 18], "commit": true }
```

| Rule | Value |
| ---- | ----- |
| `remove` | Message IDs. Optional, empty by default. At most 500 |
| Order | The documents are added first, then every ID in `remove` is deleted, including a document added by this request or an earlier uncommitted one |
| An ID with no document | Does nothing |
| `commit: true` | The answer comes after the commit and the reader reload, so the next search doesn't find a removed message |

The answers don't change. A `write_failed` discards the uncommitted documents and removals, and the server sends them again.

The server sends removals to each open generation in a request with no documents and `commit: true`. It marks a deletion's search step done only when every generation in the catalog has committed its removal.

## `search` gains `exclude`

```json
{ "id": 10, "op": "search", "generation": 3, "words": "quartals", "…": "…", "exclude": [17] }
```

| Rule | Value |
| ---- | ----- |
| `exclude` | Message IDs that are neither in `ids` nor in `total`. Optional, empty by default. Limited only by the frame |
| `no_terms` | Unchanged: `exclude` isn't a term or a filter |

The server sends the IDs of the deletions that still wait for search, read before it writes the request. A search written before a catalog change may still count that message in `total`; its row is left out of the page.

## Faults

No point is added. `after-commit` stops the process after a removal's commit, as after any other.
