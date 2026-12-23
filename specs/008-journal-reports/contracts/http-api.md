# Contract: HTTP API changes

Every route keeps its path, authentication, and limits. The frontend ships in the same binary, so both sides change together. Values from mail are untrusted text.

## `GET /api/messages/{id}/content`

Gains `journal`. It is `null` unless the result shown is a journaled message, so it is also `null` for a report shown as received and for a message that isn't processed or couldn't be read.

```json
{
  "journal": {
    "sender": "sender@example.com",
    "on_behalf_of": null,
    "recipients": [
      {
        "type": "bcc",
        "address": "dl-bcc-member@example.com",
        "redirection": { "kind": "expanded", "address": "dl-bcc@example.com" }
      },
      { "type": "recipient", "address": "user-unk@example.com", "redirection": null }
    ]
  }
}
```

| Field | Values |
| ----- | ------ |
| `sender` | The envelope sender as written, without angle brackets. `null` when the report gives `<>` or nothing |
| `on_behalf_of` | The same, or `null` when there is none |
| `recipients` | At least one, in the envelope's order |
| `recipients[].type` | `to`, `cc`, `bcc`, or `recipient` |
| `recipients[].redirection` | `null`, or `kind` (`expanded` or `forwarded`) and the address the sender wrote |

When `journal` isn't `null`:

- `subject`, `from`, `to`, `cc`, `bcc`, `date_header`, `list_date`, `date_reason`, `encrypted`, `html`, `text`, and `attachments` describe the journaled message. `to`, `cc`, and `bcc` hold its header's addresses, not the envelope's.
- `content_hash` and `size` still describe the stored report.
- A part number in `problems` or `attachments` names a part of the journaled message.

`problems[].kind` gains `malformed_journal_report` and `unknown_envelope_line`, both with `position` and `declared_type` `null`. [Reading a journal report](journal-envelope.md#outcomes) says when each applies.

## `GET /api/messages/{id}/text`, `/html`, and `/attachments/{position}`

No change in form. They answer from the same message as `/content`: the journaled message when the recorded result is unwrapped, and otherwise the report. A position that the current result doesn't list still answers 404.

## Unchanged

The message list, search, Select all, history, original download, export, and deletion keep their requests and answers. Rows show the journaled message's sender, subject, date, and attachment mark in the existing fields. Search takes no new filter. An original download and an exported file are the report's bytes, and the export manifest doesn't change.

## `POST /api/sources`

Gains the optional field `journal_mailbox`, `true` or `false`. A missing field means `false`.

## `PATCH /api/sources/{id}`

Gains the optional field `journal_mailbox`. A missing field keeps the stored setting. Changing it doesn't sign in to the mail server and doesn't start a sync.

For both, a value other than `true` or `false`, `null` included, answers 400:

```json
{ "error": "invalid_fields", "fields": ["journal_mailbox"] }
```

It saves nothing. This check comes before the other fields' rules, so the answer names only this field.

`POST /api/sources/check` and `POST /api/sources/{id}/check` don't take the field.

## Sources in answers

`GET /api/sources`, `GET /api/sources/{id}`, and every answer that returns a source gain `journal_mailbox`, `true` or `false`.

## `GET /api/status`

`processing` gains `rereads`, the number of messages waiting to be read again. It is always present, and 0 when none wait. It includes messages that were skipped because their original is missing or damaged or their worker stopped, which wait for the next start. It doesn't add to the problem count.
