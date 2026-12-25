# Research: Receive journal mail over SMTP

Checks ran on 2026-12-23 on macOS with Go 1.27.3 and `go-smtp` v0.26.0, the newest release. Requirement numbers refer to [spec.md](spec.md).

## 1. Our own receive-only SMTP server instead of `go-smtp`

**Decision (confirmed by the maintainer, 2026-12-25):** Write a small server in `internal/smtpserver`. It speaks only what a journal sender needs: `EHLO`, `HELO`, `STARTTLS`, `MAIL`, `RCPT`, `DATA`, `RSET`, `NOOP`, `VRFY`, and `QUIT`. No `AUTH`, no `BDAT`, no client. It uses the standard library alone. A new ADR 0022 records this and changes ADR 0003 and ADR 0020, which chose `go-smtp`.

**Rationale:** `go-smtp` v0.26.0 breaks FR-013 and FR-014. A throwaway test module showed:

| Sent to `go-smtp` v0.26.0 | Result | Can our code work around it? |
| ------------------------- | ------ | ---------------------------- |
| `BDAT 100 LAST`, 40 bytes, then an orderly TLS close | The backend gets 40 bytes and no error, so a cut message is stored as complete | No. The backend can't see the declared length, and the server always announces `CHUNKING` |
| A message ending in `\r\r\n` over `DATA` | The end is never noticed. The sender times out and tries again until it gives up | No |
| A `BDAT` chunk that stalls | `554 5.0.0 Error: transaction failed: read tcp 127.0.0.1:54016->…: i/o timeout`: a permanent refusal with internal details | Only by cutting the connection |
| A message of exactly the size limit over `DATA` | Refused | Yes, by announcing one byte more |
| `SIZE` over the limit in `MAIL` | Refused by the library without asking the backend, so we can't log it | No |
| A 3,000-byte line | `DATA`: read error. `BDAT`: `500`, a permanent refusal | Yes, by raising the limit for commands too |

The first, second, and fourth are open upstream as [#333](https://github.com/emersion/go-smtp/issues/333), [#335](https://github.com/emersion/go-smtp/issues/335), and [#325](https://github.com/emersion/go-smtp/issues/325). [#332](https://github.com/emersion/go-smtp/issues/332) adds that an aborted `BDAT` transfer's result can answer the next one. No release fixes them.

Leaving out `BDAT` is safe: [RFC 3030](https://www.rfc-editor.org/rfc/rfc3030) lets a sender use it only when the server announces `CHUNKING`. Exchange then uses `DATA`.

**Alternatives considered:**

- **`go-smtp` with workarounds:** the first two faults have none, and both damage or lose mail.
- **A patched fork through `replace` in `go.mod`:** Go ignores a `replace` in a module that another one imports. The enterprise build ([ADR 0021](../../docs/adr/0021-sign-in-routes-from-another-program.md)) imports this repository, so it would silently get the unpatched library.
- **A patched copy in this repository:** we would maintain its client, `LMTP`, `AUTH`, and `BDAT` code, which we don't use.
- **Wait for upstream:** no date, and the fixes proposed so far were closed or are in review.

**Risk:** the parser is ours to get right. The tests use the standard library's `net/smtp` client and a real Postfix as independent senders, and `mise run server:test` gains a 10-second fuzz run of the `DATA` reader, like the one for the boundary scanner.

## 2. Reading a message byte for byte

**Decision:** Only `CR LF . CR LF` ends a message. The reader removes one leading dot from a line that follows `CR LF`, and changes nothing else. Bare `CR`, bare `LF`, 8-bit bytes, and lines of any length stay as sent. A command line is limited to 4,096 bytes. When the connection ends before the end mark, nothing is stored.

**Rationale:** FR-014. Accepting `LF . LF` as an end would allow SMTP smuggling, where one message hides a second one.

**Alternative considered:** `net/textproto.Reader.DotReader` turns `CR LF` into `LF`, so the bytes would change.

## 3. Replies

**Decision:** Every reply comes from a fixed list in [contracts/smtp.md](contracts/smtp.md), so no error text can reach a sender. A message gets a permanent refusal in two cases: it is over the limit, or it is empty. Commands in the wrong order get a temporary refusal too.

An unreadable command gets one as well, because a permanent refusal of `MAIL` or `RCPT` makes the sender give up on the message.

**Rationale:** FR-013. With pipelining, a sender transmits `RCPT` and `DATA` before it reads the refusal of `MAIL`. If those got the usual `503`, some senders could treat the message as failed for good.

The server calls itself `mailarkiv`, never by its host name. Postfix refuses to deliver to a server that greets it with Postfix's own name ("loops back to myself"), which would happen when both run on one host.

## 4. Messages over the size limit

**Decision (maintainer, 2026-12-25):** Announce `SIZE 150000000`. A sender that still declares or sends more gets the permanent refusal `552`, and MailArkiv logs it. Status doesn't list it.

**Consequence:** Postfix compares the message with the announced limit and gives up without contacting MailArkiv ([`smtp_proto.c`](https://github.com/vdukhovni/postfix/blob/master/postfix/src/smtp/smtp_proto.c), "message size exceeds size limit"). MailArkiv then has nothing to log. The author isn't told either, because Postfix adds an `always_bcc` recipient with [`NOTIFY=NONE`](https://www.postfix.org/postconf.5.html#always_bcc). Only Postfix's own log shows the drop, and the guide says so.

**Alternative considered:** announce `SIZE` without a number, which [RFC 1870](https://www.rfc-editor.org/rfc/rfc1870) allows. MailArkiv would then see and could list every such message.

## 5. Limits on connections and time

**Decision:**

| Limit | Value | Reason |
| ----- | ----- | ------ |
| Connections from allowed networks | 50 | Postfix opens up to 20 to one destination, so two busy sources fit |
| Wait for the next command or data | 5 minutes | The minimum [RFC 5321](https://www.rfc-editor.org/rfc/rfc5321#section-4.5.3.2) asks for |
| TLS handshake | 1 minute | |
| One connection | 1 hour | 150 MB arrives in 20 minutes at 1 Mbit/s |
| Recipients per message | 100 | The minimum RFC 5321 asks for |

They are constants, because nobody has asked to change them. Connections from other networks are closed at once and don't count.

## 6. Storing a delivery

**Decision:** Add `archive.StoreDelivered`, a third kind of the existing capture. It takes all accepted sources of a delivery and writes their entries, message counts, and last delivery times in the capture's one transaction. A repeat adds no entry and only updates the time.

**Rationale:** FR-012, FR-015, and "delivery to two sources at once" then hold through one commit. `archive` already owns the per-source count for collections (`collected_message_count`), and the last delivery time joins it, so intake needs no second commit.

Just before the commit, when the last byte has arrived, intake checks again that each source still has that address and allows that network. A long transfer can't outlive a replaced address (story 2, scenario 5).

**Alternative considered:** intake updates its own table after the capture. That costs a second flush per message, and a crash in between loses the time.

## 7. Trust

**Decision:** `archive` keeps the journal report setting for SMTP sources in its own table, `smtp_journal_source`, and the trust condition gains a second `IN`. Migration `0008` renames the existing `journal_source` to `imap_journal_source`.

The functions split the same way: `SetJournalSource` becomes `SetIMAPJournalSource` and `SetSMTPJournalSource`, and `JournalSources` becomes `IMAPJournalSources` and `SMTPJournalSources`.

**Rationale:** ADR 0019 already decided that `archive` owns this setting. Two tables keep a real foreign key to each kind of source. Next to `smtp_journal_source`, the old name would read as the table for both kinds. The functions take only a source ID, and an IMAP source and an SMTP source can have the same one, so the name has to say which kind is meant.

**Alternative considered:** renaming the table in `0007`, which no release contains yet. A development catalog already at version 7 would skip the change and then lack the table.

## 8. Upgrading the catalog

**Decision:** Migration `0008` rebuilds `source_observation`, as `0002` and `0004` did, because SQLite can't widen a `CHECK` in place.

**Check:** a rebuild of 5,000,000 synthetic entries with their indexes took 9 s on this Mac with Python's SQLite 3.53.1, and the write-ahead log grew to 483 MB. The Go driver may be slower. The operator guide will name the space needed.

## 9. TLS and certificates

**Decision (maintainer, 2026-12-25):** TLS 1.2 is the oldest version accepted. With TLS 1.2, the server takes only ECDHE with AES-GCM or ChaCha20-Poly1305. Senders that support TLS 1.3 use it.

**Rationale:** Requiring TLS 1.3 would shut out every Exchange server that isn't set up for it, and its reports would expire after two days. Exchange Server has TLS 1.3 for SMTP only since [Subscription Edition CU1](https://eightwone.com/2026/12/10/exchange-se-cu1/) of December 2026, on Windows Server 2022 or later. For outgoing mail, the administrator must also set [`FrontendProxyEnabled`](https://learn.microsoft.com/en-us/exchange/plan-and-deploy/post-installation-tasks/security-best-practices/exchange-tls-configuration) on the send connector.

Go also allows AES-CBC with SHA-1 by default. Leaving it out costs no supported sender, because Windows has the AES-GCM suites [since Server 2016](https://learn.microsoft.com/en-us/windows/win32/secauthn/tls-cipher-suites-in-windows-10-v1607).

**Alternative considered:** TLS 1.3 only. It adds post-quantum key exchange, but a sender that supports it gets it anyway. It doesn't stop an attacker who intercepts the connection while the sender doesn't check the certificate. The limit can rise once Exchange sites have caught up.

**Decision:** `--smtp-cert` and `--smtp-key` name the files. Without them the server creates a P-256 certificate in memory at each start.

For each new connection, and each time Status or the problem count is read, the server compares both files' size and change time and loads them again if they differ. If that fails, it keeps the earlier certificate, and Status lists the problem until a load succeeds.

**Rationale:** FR-004. Reading the state from Status as well means a bad renewal shows before the next delivery, without a timer.

## 10. Turning intake on

**Decision:** The flag `--smtp-listen ADDR`. There are no environment variables: `deploy/compose.yaml` can replace the image's `command`, and the systemd unit already changes through `ExecStart`.

- **Port 25 with systemd:** a drop-in adds `AmbientCapabilities=CAP_NET_BIND_SERVICE`. The shipped unit stays without it.
- **Port 25 with Compose:** the server listens on 2525 in the container, published as `25:2525`, so it needs no capability.
- **Restart (FR-024):** the unit has `Restart=always` and the Compose file `restart: unless-stopped`, so neither changes.

## 11. The source address

**Decision:** 26 characters from `crypto/rand.Text`, in lowercase, about 130 random bits. The catalog stores it readable, because an administrator must see it again. The server compares it in constant time.

Its page shows the part before the `@` and says that any domain leading to the server works. MailArkiv doesn't know that domain and won't guess it.

## 12. Refusals and quiet sources

**Decision:** The intake module counts refusals in memory by reason and source, and Status reads them as it reads the search report. The problem count adds each such line once, not every repeat, because one queued message is refused again at every retry.

Messages that are too large or empty are only logged. The storage reasons are the three that exist already: `storage_full`, `storage_write_failed`, and `catalog_write_failed`, because each has another next step.

A failed TLS handshake counts as `tls_failed`. Otherwise a sender with an old TLS version, or one that rejects the certificate, would show only as a quiet source after 24 hours. The source is unknown, because the sender hasn't named a recipient yet. The next step names the TLS versions and the certificate as the two things to check, and the log has the exact error. Postfix with opportunistic TLS [tries again without encryption](https://www.postfix.org/TLS_README.html), so `no_encryption` can appear beside it.

A message that breaks off counts as `interrupted`, whichever side ended it. A large message on a slow or faulty connection can fail at every try, while smaller ones still arrive. The source is then never quiet, so nothing else would show the loss.

A source is quiet when 24 hours have passed since its last delivery, or since it was added. That is computed on each read from stored times, so a restart changes nothing. A stored time in the future comes from a clock that was ahead, so it doesn't count as recent.

## 13. Stopping

**Decision:** On SIGTERM the server closes the SMTP port and idle connections. A delivery in progress gets the same 5 seconds as HTTP requests, and then its connection is cut. The catalog closes only after every delivery has returned.

**Rationale:** FR-024. A delivery cut before its commit leaves nothing. One cut between commit and `250` is stored, the sender tries again, and the repeat adds nothing.

## Open until the trial (FR-027)

Exchange Online's envelope sender, its headers, TLS behavior, report sizes, and what it does after a `4xx`. Stories 1 to 4 don't depend on them.

The trial tries an RSA and an ECDSA certificate. [Microsoft's list](https://learn.microsoft.com/en-us/purview/technical-reference-details-about-encryption) for TLS 1.2 has only RSA suites. If it also applies to outgoing mail, an ECDSA certificate works only over TLS 1.3. The temporary certificate is ECDSA, and so are Certbot's by default. The guide then has to say which kind to use.
