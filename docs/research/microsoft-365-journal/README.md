# Microsoft 365 journal trial

On 2026-12-29, Exchange Online delivered journal reports from a test tenant straight to MailArkiv, with no mail server in between. This page records how it behaved, for whoever maintains [Connect Microsoft 365](../../operator/smtp-microsoft-365.md) or changes [SMTP intake](../../adr/0020-smtp-journal-intake-inside-the-server.md).

The trial isn't finished: the test of a long outage has no results yet, and [a few smaller points](#still-open) are missing.

## Setup

- MailArkiv 2026.12.7 (commit `5a8b4ed`) in a container, reachable from the internet on port 25.
- A tenant that has only its `onmicrosoft.com` domain, and an address outside it for test messages.
- One journal rule with the scope `Global` and no recipient, so it covers everyone.
- An address for undeliverable reports (`JournalingReportNdrTo`) outside the tenant.

## Messages

These are the messages whose history we looked at. The delay runs from the message's `Date` header until MailArkiv stored the report.

| Message | Reports | Delay | Report size in bytes | Envelope recipients in the report |
| --- | --- | --- | --- | --- |
| To one mailbox in the tenant | 1 | 1 s | 16,531 | The mailbox, as To |
| To one mailbox in the tenant, with a second in Bcc | 1 | 1 s | 17,158 | Both, the second as Bcc |
| To the outside address, with a mailbox in the tenant in Bcc | 2 | 2 h 33 min and 2 h 34 min | 18,701 and 15,729 | One report has only the outside address, as To. The other has only the mailbox, as Bcc |
| From the outside address to a mailbox in the tenant | 1 | 14 s | 37,818 | The mailbox, without To, Cc, or Bcc ("Type unknown") |
| To a Microsoft 365 group | 1 | 2 s | 16,594 | Only the group's address |

The third message was sent while MailArkiv 2026.12.6 ran, which Exchange Online couldn't deliver to. [Retries](#retries) explains its delay.

MailArkiv showed the message inside each of these reports. It does that only for a report with an `X-MS-Journal-Report` or `X-WM-Journal-Report` header, so Exchange Online sets one of them.

## Session tickets

Exchange Online couldn't deliver to MailArkiv 2026.12.6. It closed each connection during the TLS handshake, and MailArkiv logged `tls_failed` with `EOF`. That happened with the temporary certificate, a self-signed RSA one, and one from Let's Encrypt.

With TLS 1.3, Go sends a session ticket [before the sender has finished the handshake](https://go.dev/issue/70232). The message trace doesn't show the failed handshake. Each failed try has the reason `451 4.7.0 Encryption is required. Use STARTTLS.`, which is MailArkiv's answer to a sender that goes on without encryption. An administrator who sees it in the trace should look for `tls_failed` in MailArkiv's log.

Version 2026.12.7 sends no tickets, and the report of the next message we sent was stored one second after the message's date.

## Certificates and TLS

Exchange Online accepted both certificates we tried with 2026.12.7. Neither comes from an authority it could check:

| Certificate | Report arrived | TLS version | Cipher suite |
| --- | --- | --- | --- |
| MailArkiv's temporary one (ECDSA) | Yes | 1.3 | `TLS_AES_128_GCM_SHA256` |
| Self-signed, RSA with 2048 bits | Yes | 1.3 | `TLS_AES_128_GCM_SHA256` |

It offered the same in both handshakes: TLS 1.3 and 1.2, and signatures with RSA and ECDSA. For TLS 1.2, the offer includes ECDSA suites that MailArkiv takes (`0xc02b` and `0xc02c`), although [Microsoft's list](https://learn.microsoft.com/en-us/purview/technical-reference-details-about-encryption) has only RSA ones. So an ECDSA certificate should work over TLS 1.2 too, but no connection used that version.

## Networks

The two deliveries we captured came from `40.93.77.4` and `40.93.77.7`. Both are in `40.92.0.0/15`, which Microsoft [lists for port 25](https://learn.microsoft.com/en-us/microsoft-365/networking/urls-and-ip-address-ranges).

In the 12 minutes between them, one address outside Microsoft's networks connected as well. MailArkiv turned it away before TLS.

## Envelope sender

The SMTP sender of each report we looked at was the address in `JournalingReportNdrTo`. It was neither empty nor in the tenant's domain. We found no Microsoft page that says so.

## Split reports

Exchange Online made two reports of the message that went to the outside address and to a mailbox in the tenant. Each lists only its own recipients, so MailArkiv shows two rows, and only both together name everyone who got the message. Microsoft [describes this](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) as by design.

## Microsoft 365 groups

The report of a message to a Microsoft 365 group (`GroupMailbox` in Exchange Online PowerShell) lists the group's address and none of its members. The archive then doesn't show who was in the group. We found no Microsoft page about it.

## Retries

Exchange Online kept the reports it couldn't deliver to 2026.12.6 and delivered all six after the upgrade, without anyone sending the messages again. The message trace (`Get-MessageTraceDetailV2`) has a time for each try:

| Try | Wait before it | Reports |
| --- | --- | --- |
| Second | 14 to 16 minutes | 6 |
| Third | 17 to 19 minutes | 4 |
| Fourth and fifth | 59 to 61 minutes | 4 |

No report needed more than five tries, so the waits after that aren't known yet.

## Still open

- **A long outage:** whether Exchange Online tries as often after a `421`, when it gives up, and whether the report can be archived from the alternate mailbox.
- **A distribution group:** whether the report lists the members and names the group they were expanded from.
- **Report headers:** their names, whether `X-OriginatorOrg` is on every report, and whether the `To` header has the source's address.
- **Report size:** how much larger a report is than the message in it.
- **Refusals and processing problems** over the whole trial.
- **The tenant's plan,** and whether the envelope sender's domain has an `MX` or `A` record.
