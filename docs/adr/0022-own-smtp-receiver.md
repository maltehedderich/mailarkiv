# ADR 0022: Receive SMTP with our own server

**Status:** Adopted, 2026-12-25

## Context

[ADR 0003](0003-mail-libraries.md) chose `go-smtp` for SMTP intake before any intake code existed. A sending mail server drops its copy once it reads `250`, so the receiver must confirm only complete messages, accept every message whatever its bytes, and store exactly those bytes.

`go-smtp` v0.26.0, the newest release, fails at this in two ways that code around it can't fix:

- **It passes on a cut message as complete.** A sender announced 100 bytes with `BDAT 100 LAST`, sent 40, and closed the encrypted connection in the regular way. Our code got the 40 bytes and no error. It can't see the announced length, and the library always offers `BDAT`.
- **It never accepts a message that ends in `CR CR LF`.** It misses the end and keeps waiting. The sender times out and tries again until it gives up.

## Decision

**MailArkiv has its own SMTP server on Go's standard library,** in `internal/smtpserver`. It only receives, and it knows only the commands a journal sender needs: `EHLO`, `HELO`, `STARTTLS`, `MAIL`, `RCPT`, `DATA`, `RSET`, `NOOP`, `VRFY`, and `QUIT`. It has no client, no `AUTH`, and no `BDAT`. A sender may use `BDAT` only when the server announces `CHUNKING` ([RFC 3030](https://www.rfc-editor.org/rfc/rfc3030)), so without it senders use `DATA`.

**Only `CR LF . CR LF` ends a message.** The server removes one leading dot from a line that follows `CR LF`, because the sender added it, and changes nothing else. A bare `CR` or `LF`, 8-bit bytes, and lines of any length stay as sent. If the connection ends before the end mark, nothing is stored.

[RFC 5321](https://www.rfc-editor.org/rfc/rfc5321#section-4.1.1.4) forbids taking `LF . LF` as the end. If two servers disagree about where a message ends, one message can hide a second, forged one (SMTP smuggling). `DotReader` in Go's `net/textproto` isn't an option either, because it turns `CR LF` into `LF`.

**Exception to principle IV of the constitution:** it names protocol handling as a reason for a dependency. We write our own because the one we chose loses some messages and passes on cut ones as complete.

We rejected:

- **`go-smtp` with workarounds.** The two faults above have none.
- **A patched fork through `replace` in `go.mod`.** Go ignores a `replace` in a module that another one imports. The enterprise edition ([ADR 0021](0021-sign-in-routes-from-another-program.md)) imports this repository, so it would get the unpatched library without a warning.
- **A patched copy in this repository.** We would maintain its client and its `LMTP`, `AUTH`, and `BDAT` code, and use none of it.
- **Waiting for a release that fixes them.** None is announced.

## Checks on 2026-12-23

A throwaway test module ran `go-smtp` v0.26.0 with Go 1.27.3 on macOS:

| Sent | Result | Can our code work around it? |
| ---- | ------ | ---------------------------- |
| `BDAT 100 LAST`, 40 bytes, then an orderly TLS close | Passed on as a complete message of 40 bytes ([#333](https://github.com/emersion/go-smtp/issues/333)) | No |
| A message ending in `CR CR LF` over `DATA` | The end is never noticed ([#335](https://github.com/emersion/go-smtp/issues/335)) | No |
| `SIZE` over the limit in `MAIL` | Refused without asking our code, so we can't log it | No |
| A `BDAT` chunk that stalls | A permanent refusal, `554`, that shows the sender internal addresses and the error text | Only by cutting the connection |
| A message of exactly the size limit over `DATA` | Refused ([#325](https://github.com/emersion/go-smtp/issues/325)) | Yes, by announcing one byte more |
| A line of 3,000 bytes | A read error over `DATA`, a permanent refusal over `BDAT` | Yes, by raising the limit for commands too |

[#332](https://github.com/emersion/go-smtp/issues/332) adds that the result of an aborted `BDAT` transfer can answer the next one. All four issues were still open on 2026-12-25.

## Consequences

- The parser is ours to get right, and a mistake in it can lose or damage mail. Its tests therefore need senders we didn't write, Go's `net/smtp` client and a real Postfix, and a fuzz run of the message reader in `mise run server:test`.
- The parser reads untrusted input, so `internal/smtpserver` imports no other module of MailArkiv. It asks its caller whether a recipient may receive and hands over the message to store.
- Nobody upstream fixes faults or adds extensions for us. A sender that needs more than these commands needs a change here.
