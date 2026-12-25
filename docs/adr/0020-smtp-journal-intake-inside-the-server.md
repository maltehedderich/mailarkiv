# ADR 0020: Receive SMTP journals inside the server

**Status:** Adopted, 2026-12-23. Amended 2026-12-25: our own SMTP server replaces `go-smtp`, and journal reports are trusted only from a source marked as sending them.

## Context

A mail server journals by sending a copy of every message to an SMTP address. MailArkiv needs an endpoint for those copies, and it may answer `250` only after the message is durably stored.

The endpoint's network needs differ from the archive's. The archive listens only locally, behind a reverse proxy. Microsoft 365 and Google Workspace deliver from the internet to port 25. A Postfix or Exchange Server on the same network can deliver over a LAN or VPN. So intake could run inside the server, in a second process, in a separate service, or at a cloud provider that the archive collects from.

## Decision

**Intake is a module of the server.** It listens only when the operator sets an SMTP listen address. Without one, the server opens no SMTP port. It receives mail with our own SMTP server ([ADR 0022](0022-own-smtp-receiver.md)) and stores each message through the same capture code as imports and IMAP collection.

**A site that can't expose the archive puts a mail relay in front.** Postfix on a small public host accepts the journal address and forwards over a VPN. SMTP is already the interface between the two, so MailArkiv ships no gateway of its own.

**A source is identified by its address and its sender's network.** Each journal source gets a long random recipient address and a list of allowed sender networks, and a delivery must match both. The address is a credential, so it stays out of logs, and an administrator can replace it. The network list alone isn't enough, because Microsoft 365 sends every tenant's mail from the same addresses. Another tenant could otherwise deliver a forged journal report, and MailArkiv would show the message inside it as archived mail, because it trusts the reports of a source marked as sending them. A source that isn't marked isn't trusted, because a plain copy can be mail from anyone ([ADR 0019](0019-journal-report-trust.md)).

**Allowed senders get transient refusals, and everyone else is turned away at connection.** When an allowed sender uses an unknown address or no encryption, or storage fails, a `4xx` reply keeps its copies queued.

We rejected:

- **A separate receiver service.** It would need its own durable store before it could answer `250`, and then its own status, upgrades, and protocol for handing messages over. Senders already queue mail while the archive restarts. The constitution asks for a distinct current purpose before adding a service, and a relay covers the network one.
- **A second process on the same data directory,** like the import command ([ADR 0015](0015-bulk-import-runs-as-a-host-command.md)). It could read the whole archive, so it isolates nothing. Its failures wouldn't reach the status screen, and a server start would remove the temp file of the delivery in progress.
- **Azure as a cloud receiver.** Azure Communication Services only sends mail.

**Other cloud receivers are left for later, not rejected.** Cloudflare Email Routing or Amazon SES could take the deliveries for MailArkiv to collect, so the archive would need only outbound access. Their size limits, 25 MiB and 40 MB, are enough for many sites. MailArkiv would have to warn about the limit during setup, because the service refuses a larger message before MailArkiv sees it, and MailArkiv can't report a message it never saw. We leave them out for now because each needs its own collection code, and the provider handles all the organization's mail. SES also adds headers to the stored copy and reports the SMTP envelope separately. Reconsider when a user asks for one.

## Checks on 2026-12-22

These come from documentation and source code. No real Microsoft 365 or Google Workspace tenant has delivered to MailArkiv yet.

- Exchange Online retries an unavailable journaling mailbox [for up to 24 hours](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling), then sends the report to the alternate journaling mailbox. If that fails too, the report is lost. [Another Microsoft page](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/configure-journaling) says it retries until `MessageExpirationTimeout` and then sends no non-delivery report.
- Gmail retries a `4xx` reply [for 8 days](https://support.google.com/a/answer/7276605?hl=en) and doesn't retry a `5xx`. Postfix keeps undelivered mail [for 5 days](https://www.postfix.org/TUNING_README.html) by default.
- An Exchange team article says [any Office 365 tenant that knows a server's host name or IP address can send to it](https://techcommunity.microsoft.com/blog/exchange/advanced-office-365-routing-locking-down-exchange-on-premises-when-mx-points-to-/609238) when the server allows Exchange Online's addresses.
- SES stores received mail in S3 [up to 40 MB](https://docs.aws.amazon.com/ses/latest/dg/quotas.html) and [adds authentication and scan headers](https://docs.aws.amazon.com/ses/latest/dg/receiving-email-concepts.html) to that copy. Cloudflare [rejects inbound messages over 25 MiB](https://developers.cloudflare.com/email-service/platform/limits/). A [Microsoft Q&A answer](https://learn.microsoft.com/en-us/answers/questions/5815310/does-azure-supports-inbound-email-service-like-aws) says Azure has no inbound mail service.

## Consequences

- An archive that is down stops intake. With Microsoft 365, an outage longer than about a day depends on the alternate journaling mailbox, so the setup guide must require one.
- The SMTP parser reads input from the network in the process that holds the archive and the IMAP password key. Unlisted senders are dropped before any SMTP command is read. Message size, connections, and time per connection need limits.
- A journal report can name the journaling address in its `To` header, so a download or an export of the report can reveal it. We accept that, because the originals must stay byte-exact. The allowed networks still apply, and an administrator can replace the address.
- A relay answers `250` before MailArkiv has the message, so until it forwards the message, its queue holds the only copy. MailArkiv sees only the relay's network, so the relay has to check who sends to it. Both are the operator's responsibility, and the setup guide must say so.
- A relay adds a `Received` header. The stored bytes are then the relay's copy. In a journal report, the header goes on the report, and the original attached to it doesn't change.
- A Microsoft 365 journal can also go to an IMAP mailbox outside Microsoft 365, which MailArkiv collects without an open port. MailArkiv never deletes from a mailbox, so that mailbox needs its own expiry rule.
- Revisit this decision if one installation has to receive for several organizations, or if operators can't run a relay where they need one.
