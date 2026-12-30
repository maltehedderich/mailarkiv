# Contract: HTTP API and export manifest

Every route needs a session, and the general rules for answers, times, and errors apply. `GET /api/sources` lists both kinds of source. The other existing `/api/sources` routes stay for IMAP sources only, and their answers just gain `type`. IMAP and SMTP sources have separate IDs, so an ID is unique only together with its `type`.

## The source list

`GET /api/sources` gains `intake`, a `type` for each source, and the SMTP sources:

```json
{
  "collection": "available",
  "intake": "listening",
  "sources": [
    { "type": "imap", "id": 3, "name": "Accounts" },
    {
      "type": "smtp",
      "id": 3,
      "name": "Office Postfix",
      "networks": ["192.0.2.10/32", "2001:db8::/64"],
      "journal_reports": false,
      "created_at": "2026-12-23T09:00:00.000Z",
      "archived": 1284,
      "last_delivery_at": "2026-12-23T15:04:05.000Z",
      "quiet": false
    }
  ]
}
```

- `type` is `imap` or `smtp`. An IMAP source keeps all its fields, which the example leaves out.
- Sources are sorted by name, then type, then ID.
- `intake` is `listening` or `off`. It is independent of `collection`, which is about the key for IMAP passwords.
- `last_delivery_at` is `null` before the first delivery.
- `quiet` is computed by the server when it answers.

## SMTP sources

| Route | Answer |
| ----- | ------ |
| `POST /api/sources/smtp` | 201, the source with its address. 409 `intake_off` without an SMTP listen address |
| `GET /api/sources/smtp/{id}` | 200, the source with its address |
| `PATCH /api/sources/smtp/{id}` | 200, the source with its address. Fields left out stay |
| `POST /api/sources/smtp/{id}/replace-address` | 200, the source with its new address. No body |
| `DELETE /api/sources/smtp/{id}` | 204 |

Each answer with a source has the fields of its list entry and two more, which the list leaves out:

- `"address": "k7q2…"`, the 26 characters before the `@`.
- `"refused": [{ "reason": "unknown_address", "last_at": "2026-12-23T15:04:05.000Z" }]`, one entry for each reason why deliveries were refused since the source was added and the server started. It holds the refusals that name this source and those that name none. It is empty once the source has delivered.

A removed or unknown ID gets 404 `not_found`. Changing, replacing, and removing also work while intake is off.

`POST` and `PATCH` take:

```json
{ "name": "Office Postfix", "networks": ["192.0.2.10", "2001:db8::/64"], "journal_reports": false }
```

`journal_reports` is `false` when `POST` leaves it out. A broken rule gets 400 `invalid_fields` with `name`, `networks`, or `journal_reports`.

## Message history

`observations`, and `latest` in list rows, gain a kind:

```json
{
  "source_type": "smtp_delivery",
  "observed_at": "2026-12-23T15:04:05.000Z",
  "source": { "id": 3, "name": "Office Postfix", "removed": false },
  "envelope_sender": "anna@example.test"
}
```

`envelope_sender` is `null` when the sender gave none.

## Status

`GET /api/status` gains `smtp`:

```json
{
  "smtp": {
    "intake": "listening",
    "quiet": [
      {
        "id": 3,
        "name": "Office Postfix",
        "last_delivery_at": null,
        "since": "2026-12-22T09:00:00.000Z"
      }
    ],
    "refused": [
      {
        "reason": "network_not_allowed",
        "source_id": 3,
        "source_name": "Office Postfix",
        "count": 12,
        "last_at": "2026-12-23T15:04:05.000Z"
      }
    ],
    "turned_away": { "count": 841, "last_at": "2026-12-23T15:04:05.000Z", "last_address": "198.51.100.7" },
    "certificate_problem": { "since": "2026-12-23T03:00:00.000Z" },
    "certificate_expiry": { "expires_at": "2027-01-02T03:00:00.000Z", "expired": false }
  }
}
```

- `since` of a quiet source is its last delivery, or when it was added.
- `source_id` and `source_name` are `null` when the source isn't known.
- `turned_away`, `certificate_problem`, and `certificate_expiry` are `null` when there is nothing to show.
- The problem count adds each `quiet` and each `refused` entry once, plus 1 each for `certificate_problem` and `certificate_expiry`. `turned_away` never counts.

## Export manifest

`history` gains a kind, which [ADR 0012](../../../docs/adr/0012-export-file-format.md) allows without a new `format_version`:

```json
{
  "kind": "smtp_delivery",
  "recorded_at": "2026-12-23T15:04:05.000Z",
  "source": { "name": "Office Postfix", "removed": false },
  "envelope_sender": "anna@example.test"
}
```

It never holds the source address or the allowed networks.
