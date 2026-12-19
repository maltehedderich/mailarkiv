# Message deletion over HTTP

Use the existing session and cross-origin checks, response marker and [operation format](../../../internal/web/operations.go). These routes serve the web interface.

## Start a single deletion

`POST /api/messages/{id}/delete` takes one positive decimal message ID in the path. Reject query parameters, extra body fields and multiple targets. The browser generates and remembers the same kind of random request key used on Processing problems before submitting.

```json
{ "request_id": "f10c81f5588445cf9519c21c2f948bba" }
```

Require a key matching `^[a-zA-Z0-9_-]{20,64}$`. Pass the signed-in account and single target through the export guard to the archive. Accept any processing state. Keep both Processing problems actions restricted to messages that still have processing problems.

Return 202 after commit without waiting for cleanup. The snapshot can already be complete.

```json
{
  "id": "f10c81f5588445cf9519c21c2f948bba",
  "action": "delete",
  "total": 1,
  "done": 0,
  "remaining": 0,
  "original": 0,
  "worker": 0,
  "removed_ids": [17]
}
```

`removed_ids` describes catalog removal. Only `done == total` confirms cleanup. Replaying a matching request returns the same operation. A new key for an already deleted message is stale.

| Response | Meaning |
| --- | --- |
| 400 `invalid_fields` or `bad_request_id` | Invalid request or key |
| 401 `no_session` or 403 `cross_origin` | Access denied |
| 404 `not_found` | Invalid message path |
| 409 `stale_selection` with `removed_ids` | Target no longer exists |
| 409 `selection_busy` | Export, pending operation or conflicting key prevents acceptance |
| 500 `catalog_write_failed` | Use only for a known rollback. A failed response read after commit cannot establish rollback. |

## Follow progress

Use `GET /api/operations/{id}` with the original request key for all three actions.

| Start request | Eligible targets |
| --- | --- |
| `POST /api/messages/{id}/delete` | One message in any processing state |
| `POST /api/processing-problems/delete` | Selected messages with processing problems |
| `POST /api/processing-problems/retry` | Selected messages with processing problems |

Replace `GET /api/processing-problems/operations/{id}` in the server and bundled client together. Keep the existing session checks and saved request keys. Return 200 with the operation snapshot even after the message is gone. Return 404 `unknown_operation` for an absent key or another account's operation.

On timeout, proxy error, missing response marker, malformed reply or ambiguous server error, poll by the original key. A missing operation prompts a refresh and review. Never infer rollback from a lost reply or submit another deletion automatically.

## Related responses

- Use existing message and history data for confirmation. A failed preview must leave the action available using capture details.
- Extend the 409 `unknown_message` answer from `POST /api/exports` with `removed_ids`, the missing IDs from the request. Reject the entire export. The client validates these IDs against the selection before removing them and offering another export.
- Keep existing Status counts and [search behavior](search-process.md).
