# Contract: Reading a journal report

What MailArkiv accepts as a journal report, and what it does with each part. The format is [MS-XJRNL](https://learn.microsoft.com/en-us/openspecs/exchange_server_protocols/ms-xjrnl/1972c2c4-edcc-467c-a3ee-199ff0a2342d). Tests take their expected values from this page and the spec.

## Outcomes

For a **trusted** message, the first row that matches decides:

| Report | Shows | Problem on the whole message |
| ------ | ----- | ---------------------------- |
| No marker in the top-level header | As received | None |
| More than 1,000 parts or 20 levels, so its attached messages can't be counted | As received | `malformed_journal_report`, beside the existing kind for the bound |
| No `message/rfc822` part, or more than one | As received | `malformed_journal_report` |
| No `text/plain` part, or an envelope that isn't [readable](#readable) | As received | `malformed_journal_report` |
| A journaled message whose header can't be read | As received | `malformed_journal_report` |
| Anything else | The journaled message | `unknown_envelope_line` when the envelope has a line MailArkiv doesn't know. Problems in the report's own parts, under their existing kinds |

A message that **isn't trusted** shows as received and never gets either journal kind, whatever its header says.

The markers are `X-MS-Journal-Report` and `X-WM-Journal-Report`, compared without case. Any value counts, an empty one included. A marker in a part's header doesn't count.

Only the outermost report is unwrapped. A journaled message that is itself a report shows as a message with an attached message.

## Envelope text

1. The envelope is the first `text/plain` part in document order, whether or not it's marked as an attachment, decoded to UTF-8.
2. The first 2,000,000 bytes are read. If there is more, the last, incomplete line is dropped and the message gets `body_cut`.
3. Lines end in CRLF or LF. Blank lines are skipped. A line that starts with a space or tab continues the line before it.
4. A line is a name, a colon, and a value. Names compare without case. Spaces around the value are dropped.

## Lines

Any order. "Ignored" lines are accepted and not used.

| Name | Used as | Count |
| ---- | ------- | ----- |
| `Sender` | Envelope sender. `<>` or nothing means there is no sender | Exactly 1 |
| `On-Behalf-Of` | On-behalf-of address. `<>` or nothing means there is none | 0 or 1 |
| `To`, `Cc`, `Bcc`, `Recipient` | A recipient of that type | 1 or more in total |
| `Subject`, `Message-ID`, `Label`, `Mailbox`, `SentUtc`, `Sent`, `ReceivedUtc`, `Received` | Ignored | Any |

These count as a line MailArkiv doesn't know:

- Any other name, or a line with no colon.
- A second `Sender` or `On-Behalf-Of` line. The first one is used.
- A recipient line without an address. It adds no recipient.
- `, Expanded:` or `, Forwarded:` with nothing after it. The recipient stays, without a redirection.

## Recipient lines

```text
To: member@example.com
To: member@example.com, Expanded: list@example.com
Cc: <new@example.com>, Forwarded: <old@example.com>
Bcc: [EX:/o=Example, Inc/ou=First/cn=Recipients/cn=member]
```

- The value splits at `, Expanded:` or `, Forwarded:`, compared without case. No other comma splits it.
- The address before the split received the message. The address after it is the one the sender wrote: a distribution list that was expanded, or a mailbox that forwards.
- Angle brackets around a whole address are dropped. Nothing else is changed, so a value that isn't an email address shows as written.

## Readable

An envelope is readable when it has a `Sender` line and at least one recipient. A missing `Subject` or `Message-ID` isn't a problem.

## Example

Adapted from section 3 of MS-XJRNL:

```text
Sender: sender@example.com
Subject: Sample Message
Message-ID: <12345@example.com>
To: dl-to-member1@example.com, Expanded: dl-to@example.com
Cc: fwd@example.com, Forwarded: user@example.com
Bcc: dl-bcc-member@example.com, Expanded: dl-bcc@example.com
Recipient: user-unk@example.com
```

| Type | Address | Redirection |
| ---- | ------- | ----------- |
| To | `dl-to-member1@example.com` | Expanded from `dl-to@example.com` |
| Cc | `fwd@example.com` | Forwarded from `user@example.com` |
| Bcc | `dl-bcc-member@example.com` | Expanded from `dl-bcc@example.com` |
| Recipient | `user-unk@example.com` | None |

A search in To finds the message by any of the seven addresses in the table. A search in From finds it by `sender@example.com`.
