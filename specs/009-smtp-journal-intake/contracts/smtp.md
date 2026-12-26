# Contract: the SMTP port

What a sending mail server sees. The limits are in [research.md](../research.md#5-limits-on-connections-and-time).

## Announced

`EHLO` answers `mailarkiv` and `PIPELINING`, `8BITMIME`, `SMTPUTF8`, `ENHANCEDSTATUSCODES`, `SIZE 150000000`, and, until the connection is encrypted, `STARTTLS`.

`CHUNKING`, `BINARYMIME`, `AUTH`, and `DSN` aren't announced or supported.

Encryption needs TLS 1.3, or TLS 1.2 with [one of the accepted cipher suites](../research.md#9-tls-and-certificates).

## Replies

Replies hold no text other than this. None repeats an address, a path, or an error.

| When | Reply | Counted on Status as |
| ---- | ----- | -------------------- |
| No source allows the network | `421 4.7.1 Not accepted from this network. Try again later.`, sent before any command is read, then closed | Turned away |
| More than 50 connections | `421 4.3.2 Too many connections. Try again later.`, then closed | Only logged |
| Connection accepted | `220 mailarkiv ESMTP` | |
| `HELO` | `250 mailarkiv` | |
| `STARTTLS` | `220 2.0.0 Ready to start TLS`. Anything sent before the handshake closes the connection | |
| The TLS handshake fails or takes over 1 minute | No SMTP reply. The connection is closed | `tls_failed` |
| `MAIL` without encryption | `451 4.7.0 Encryption is required. Use STARTTLS.` | `no_encryption` |
| `MAIL` with a declared `SIZE` over the limit | `552 5.3.4 The message is too large.` | Only logged, as `too_large` |
| `MAIL` | `250 2.1.0 OK` | |
| `RCPT` with an address of no source | `451 4.7.1 Address not accepted. Try again later.` | `unknown_address` |
| `RCPT` with the address of a source that doesn't allow the network | The same reply | `network_not_allowed` |
| `RCPT` | `250 2.1.5 OK` | |
| 101st recipient | `452 4.5.3 Too many recipients.` | |
| `DATA` | `354 End data with <CR><LF>.<CR><LF>` | |
| Stored, or stored before | `250 2.0.0 Archived` | |
| Over the limit once received | `552 5.3.4 The message is too large.` | Only logged, as `too_large` |
| Empty | `554 5.6.0 The message is empty.` | Only logged, as `empty` |
| Address replaced, source removed, or network taken off the list during the transfer | `451 4.7.1 Address not accepted. Try again later.` | `unknown_address` or `network_not_allowed` |
| Disk full | `452 4.3.1 Not enough storage. Try again later.` | `storage_full` |
| Any other storage failure | `451 4.3.0 The message wasn't stored. Try again later.` | `storage_write_failed` or `catalog_write_failed` |
| `RSET` or `NOOP` | `250 2.0.0 OK` | |
| `VRFY` | `252 2.5.0 Can't check addresses.` | |
| `QUIT` | `221 2.0.0 Bye`, then closed | |
| A command out of order, such as `DATA` without an accepted recipient | `451 4.5.1 Out of order. Try again later.` | |
| A command that can't be read | `451 4.5.2 Can't read the command. Try again later.` | Only logged, as `unreadable_command` |
| An unknown command, `AUTH`, or `BDAT` | `502 5.5.1 Not supported.` | |
| A command line over 4,096 bytes | `421 4.5.2 Line too long. Try again later.`, then closed | Only logged, as `unreadable_command` |
| Outside `DATA`: no command for 5 minutes, or one hour on one connection | `421 4.4.2 Timed out. Try again later.`, then closed | |
| During `DATA`: the sender closes the connection, sends nothing for 5 minutes, or reaches one hour on the connection | No reply. The connection is closed | `interrupted` |
| The server is stopping | `421 4.3.2 Shutting down. Try again later.`, then closed | |

## Rules

- `250 2.0.0 Archived` is sent only after the message and all its history entries are flushed to disk.
- A handshake cut because the server is stopping doesn't count as `tls_failed`, and a message cut for that reason doesn't count as `interrupted`.
- Only a message over the limit and an empty one get a permanent refusal. `502` refuses a command, not a message.
- One reply covers every accepted recipient of a delivery. A refused recipient doesn't affect the others.
- The part of a recipient before the last `@` decides, without quotes and ignoring case. The domain isn't checked.
- `MAIL` accepts whatever stands between `<` and `>`, because a permanent refusal over an unusual sender would lose the message.
- `MAIL` parameters other than `SIZE` are ignored, because none changes what is stored. An unreadable `SIZE` is ignored too, and the limit still applies to the message itself.
- The envelope sender is recorded as sent. Bytes that aren't UTF-8 are replaced with `U+FFFD`.

## `serve` settings

| Flag | Meaning |
| ---- | ------- |
| `--smtp-listen ADDR` | Opens the SMTP port. Without it, no port |
| `--smtp-cert PATH`, `--smtp-key PATH` | Certificate chain and key in PEM. Both or neither, and only with `--smtp-listen`. Anything else is a usage error, exit code 2 |

`startup failed` gains two causes: `smtp_port` and `smtp_certificate`.

## Log lines

| `level` | `msg` | Fields |
| ------- | ----- | ------ |
| INFO | `smtp listening` | `addr`, `certificate`: `files` or `temporary` |
| WARN | `delivery refused` | `reason`, `source_id` when known. `reason` is one from Status, or `too_large`, `empty`, `too_many_connections`, or `unreadable_command`. `error` for `tls_failed` and `interrupted`. The command itself is never logged, because it can hold an address |
| ERROR | `delivery not stored` | `category`, `error` |
| ERROR | `certificate not loaded` | `error`, once for each changed pair of files |

No line holds a source address, an envelope address, or message content. A connection that was turned away gets no line.
