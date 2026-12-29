# Feature Specification: Receive journal mail over SMTP

**Feature Branch**: `smtp-journal`

**Created**: 2026-12-23

**Status**: Draft

**Input**: [Issue #2](https://github.com/maltehedderich/mailarkiv/issues/2), [ADR 0020](../../docs/adr/0020-smtp-journal-intake-inside-the-server.md), and a check on 2026-12-23 of what has changed since the issue was written

A mail server can send a copy of every message it handles to an archive. Today MailArkiv can collect those copies only from a mailbox, so the operator has to run that mailbox and clear it out. After this change, the mail server delivers straight to MailArkiv, which confirms each message only once it is safely stored.

Terms in this spec:

- **SMTP source**: a mail server that an administrator allows to deliver to MailArkiv.
- **Source address**: the address that the mail server sends its copies to. MailArkiv makes it up, and it works like a password.
- **Journal report**: a message that wraps the archived message and lists its recipients. Exchange Server, Exchange Online, and AWS WorkMail send these.
- **Plain copy**: the message itself, as Postfix's `always_bcc` or Google Workspace sends it.
- **Temporary refusal**: an answer that makes the sender keep the message and try again. A permanent refusal makes it give up.

## What changed since the issue

Since #32, every sender named in the issue can already journal into a mailbox that MailArkiv collects over IMAP. SMTP intake is still worth building because it removes that mailbox, its expiry rule, and the wait for the next sync. The mailbox remains the simpler choice for a site that can't open a port, and the guide says so.

ADR 0020's main decisions stand: intake runs inside the server, is off by default, and accepts a delivery only from an allowed network to a secret address. This spec changes these points:

| Issue or ADR | This spec | Why |
| ------------ | --------- | --- |
| Receive with `go-smtp` | MailArkiv's own receive-only server (FR-013, FR-014) | `go-smtp` v0.26.0 stores some cut messages as complete and never accepts others ([research 1](research.md#1-our-own-receive-only-smtp-server-instead-of-go-smtp)) |
| Every SMTP capture is trusted, so its journal reports are unwrapped | Only a source marked as sending journal reports is trusted (FR-017) | A plain copy can be mail from anyone. An outsider could mail a made-up report to a Postfix user, and the archive would show the forged message inside it. [ADR 0019](../../docs/adr/0019-journal-report-trust.md) prevents this for mailboxes |
| Create a self-signed certificate that a sender can pin | Use a temporary certificate, or the operator's files (FR-004) | Nothing to store, show, or renew. An operator who wants the sender to check the archive's identity supplies a certificate |
| Count repeats on the history entry, comparing bytes, sender, and recipients | One entry per source and message, with no count (FR-015) | Collection and archive file imports already work this way, and nobody needs the count |
| Record the envelope's recipients | Record only its sender (FR-016) | The only recipient MailArkiv accepts is the source address, which must stay secret |
| Status shows when each source last delivered | Sources shows it, and Status lists the quiet ones (FR-019, FR-020) | IMAP sources already work this way |
| Resend reports from the alternate journaling mailbox | Import them in the browser (FR-025) | Imports already work and are trusted. Resending needs that mailbox's server on the allowed list, and nobody has tested it |
| Try a real Microsoft 365 tenant before the spec | Try it before story 5 (FR-027) | No trial has happened, and stories 1 to 4 don't depend on it |

## Scope

In scope: deliveries from Postfix and Exchange Server over a LAN or VPN, then straight from Microsoft 365 over the internet.

Out of scope:

- Requesting certificates from Let's Encrypt or another authority.
- A separate receiver service, and collecting from cloud mail services such as Amazon SES.
- Testing Google Workspace and AWS WorkMail as senders. They use the same path, but the guide makes no promise about them.
- Recording who received a plain copy. Postfix can add each recipient to the archive address, Bcc included, so this is a good follow-up.
- Checking which Microsoft 365 tenant sent a report by its `X-OriginatorOrg` header. The trial records whether the header is there.
- Unwrapping a report attached to a non-delivery report.
- Email or other alerts, and pausing an SMTP source. A paused source would refuse mail until its sender gave up.

## User Scenarios & Testing _(mandatory)_

Stories 1 to 3 ship together, because intake isn't safe to use without all three.

### User Story 1 - Archive a mail server's copies (Priority: P1)

An administrator adds an SMTP source, enters its address in their mail server, and sees new mail arrive in the archive.

**Why this priority**: This is the feature. The other stories protect it or extend it.

**Independent Test**: Point a Postfix server on the same network at a source, send a message through it, and find the message in the list. Deliver a synthetic Exchange report to a second source that is marked as sending journal reports.

**Acceptance Scenarios**:

1. **Given** a server started with an SMTP listen address, **When** the administrator adds a source with a name and an allowed network, **Then** its page shows the source address and says that nothing has been delivered yet.
2. **Given** a Postfix server set up with that address, **When** someone sends a message through it, **Then** the message appears in the list, its download has the bytes Postfix sent, and its history names the source, the time, and the envelope sender.
3. **Given** a source marked as sending journal reports, **When** a report is delivered to it, **Then** the list, the message page, and search show the message inside, as they do for the same report when it's imported.
4. **Given** a server started without an SMTP listen address, **When** the administrator opens Sources, **Then** it says that SMTP intake is off and how to turn it on, and no SMTP port is open.

---

### User Story 2 - Keep everyone else out (Priority: P1)

Only the administrator's own mail server can put mail in the archive, and mail from strangers that it copies there can't pass as something else.

**Why this priority**: The port may face the internet, and a forged message in an archive is worse than a missing one.

**Independent Test**: Deliver from a network that isn't allowed, to a wrong address, without encryption, and with a crafted report through a source of plain copies. Check that the first three store nothing and the fourth shows as received.

**Acceptance Scenarios**:

1. **Given** a connection from a network that no source allows, **When** it opens, **Then** MailArkiv closes it before reading any command.
2. **Given** a connection from an allowed network, **When** it delivers to an unknown address, or to the address of a source that doesn't allow this network, **Then** nothing is stored and the refusal is temporary.
3. **Given** a connection from an allowed network, **When** it tries to deliver without encryption, **Then** nothing is stored and the refusal is temporary.
4. **Given** a source that isn't marked as sending journal reports, **When** a crafted report is delivered to it, **Then** it shows as received, with the message inside it as an attachment.
5. **Given** a source address that may have leaked, **When** the administrator replaces it, **Then** the old address stops working at once and the source keeps its name, messages, and history.

---

### User Story 3 - Lose nothing when something fails (Priority: P1)

When the disk fills up, the server crashes, or the operator restarts it, the sending server keeps its copies and delivers them later.

**Why this priority**: Once MailArkiv confirms a message, the sender deletes its copy.

**Independent Test**: Make storage fail and kill the server at each step of a delivery. Then let the sender retry, and compare the archive with what was sent.

**Acceptance Scenarios**:

1. **Given** a full disk, **When** a message is delivered, **Then** the sender gets a temporary refusal that reveals nothing about the server's files, and the message arrives by retry once there is space.
2. **Given** a server killed before it confirmed a delivery, **When** the sender retries, **Then** the archive holds the message once, with one history entry for that source.
3. **Given** a server killed after it confirmed a delivery, **When** it starts again, **Then** the message is there, byte for byte.
4. **Given** the shipped systemd unit or Compose file, **When** the server process dies, **Then** it starts again and accepts deliveries without anyone's help.

---

### User Story 4 - Notice when mail stops arriving (Priority: P2)

An administrator sees that a source has gone quiet, or that its deliveries are refused, early enough to fix it before the sender gives up.

**Why this priority**: Exchange Online gives up after a day and Exchange Server after two. MailArkiv can't see mail that never reaches it, so silence is the only sign.

**Independent Test**: Let a source go 24 hours without a delivery on a test clock, cause each kind of refusal, and read Sources and Status.

**Acceptance Scenarios**:

1. **Given** a source whose last delivery was more than 24 hours ago, **When** the administrator opens any page, **Then** the problem count includes it, and Status lists it with the time of its last delivery.
2. **Given** a quiet source, **When** its next message arrives, **Then** Status no longer lists it.
3. **Given** refused deliveries from an allowed network, **When** the administrator opens Status, **Then** it shows each reason, how often it happened, when it last happened, and what to do.
4. **Given** a wrong allowed network, **When** the mail server tries to connect, **Then** Status shows that connections were turned away and the network address of the latest one, so the administrator can correct the source.

---

### User Story 5 - Archive Microsoft 365 directly (Priority: P3)

An administrator with Microsoft 365 has Exchange Online deliver journal reports over the internet, with no mail server in between.

**Why this priority**: It needs a public port, a DNS record, and a real tenant to test with. Until then, a mailbox outside Microsoft 365 or a mail relay in front covers these sites.

**Independent Test**: Follow the guide with a real tenant and find each test message in the archive, also after an outage longer than Exchange Online's retries.

**Acceptance Scenarios**:

1. **Given** a real tenant set up from the guide, **When** a user sends a message with a Bcc recipient, **Then** the archive shows the message and lists that recipient.
2. **Given** a tenant with an alternate journaling mailbox, **When** MailArkiv is unreachable for longer than Exchange Online retries, **Then** the administrator can archive the missed reports from that mailbox by following the guide.

### Edge Cases

- **Delivery to two sources at once**: Each source gets its history entry before MailArkiv confirms. If one address is wrong, only that recipient is refused.
- **Same message from two sources, or from a source and an import**: One message with one entry for each.
- **Same message on two connections at the same time**: One message with one entry.
- **No envelope sender**: Journal reports and bounces can have none. The history says so.
- **Message over 150,000,000 bytes**: The refusal is permanent, because a retry can't succeed. It is logged, and Status doesn't list it. A sender that obeys the announced limit drops the message without contacting MailArkiv, so only that sender's log shows it. Exchange then sends the report to the alternate journaling mailbox, if there is one.
- **Message without a mail header, or damaged**: It is stored and shows under Processing problems, as in collection. Only an empty message is refused.
- **Ordinary message to a source marked as sending journal reports**: It shows as any other message.
- **Deleted message delivered again**: It is archived as a new message, as with every other way in.
- **Senders that all seem to come from one address**: Some container setups replace each sender's address with the gateway's. Allowing the gateway would then let everyone connect. The guide says how to check.
- **Copies queued for a replaced or removed address**: They are refused until their sender gives up. To change an address without a gap, the administrator adds a second source, switches the mail server, and removes the first source once nothing is queued for it.
- **Low disk space**: Indexing already pauses at 2 GiB free, so intake continues until the disk is full.

## Requirements _(mandatory)_

### Functional Requirements

#### Listening and encryption

- **FR-001**: MailArkiv MUST open an SMTP port only when the operator sets an SMTP listen address. Without one, Sources MUST say that SMTP intake is off, existing SMTP sources MUST stay listed, and none can be added.
- **FR-002**: When the SMTP listen address or the operator's certificate files can't be used at startup, the server MUST refuse to start and log the cause, as it does for its other settings.
- **FR-003**: MailArkiv MUST accept mail only over an encrypted connection (STARTTLS).
- **FR-004**: The operator MUST be able to supply a certificate and its key as files. MailArkiv MUST use renewed files for new connections without a restart. If the renewed files can't be used, it MUST keep the earlier certificate and list the problem on Status. Status MUST also list the certificate in use, and count it as a problem, once less than a quarter of its lifetime is left, but at most 30 days before it expires, and after it has expired. Without files, it MUST use a temporary certificate that it creates at each start.

#### Sources

- **FR-005**: An administrator MUST be able to add an SMTP source with a name, one or more allowed networks (IPv4 or IPv6, single addresses or ranges), and whether its sender sends journal reports. That setting MUST be off by default, and the form MUST say to turn it on only for a server that wraps every message in a report, not for Postfix or Google Workspace. MailArkiv MUST refuse a range that covers every address.
- **FR-006**: Each source MUST get its own address. The part before the `@` MUST come from at least 128 random bits. MailArkiv MUST check only that part, ignoring case, so the operator can use any domain that leads to the server. An administrator MUST be able to see the address on the source's page and replace it. Before replacing it, MailArkiv MUST say that copies already queued for the old address will be refused.
- **FR-007**: An administrator MUST be able to change a source's name, networks, and journal report setting, and to remove the source. After removal its address MUST stop working, and its messages and history MUST stay.

#### Who can deliver

- **FR-008**: MailArkiv MUST close a connection from a network that no source allows before it reads any command. A mail server MUST be able to treat this as a temporary failure.
- **FR-009**: MailArkiv MUST accept a delivery only when its recipient is a source's current address and the connection comes from one of that source's networks. Otherwise it MUST store nothing and refuse temporarily. The refusal MUST be the same for an unknown address and for a source that doesn't allow the network.
- **FR-010**: MailArkiv MUST limit messages to 150,000,000 bytes and announce that limit to senders. It MUST also limit simultaneous connections and the time each may take, and refuse temporarily above those two limits.
- **FR-011**: MailArkiv MUST accept 8-bit content and non-ASCII addresses and headers, because a sender returns such mail as undeliverable when the receiver doesn't support it.

#### Storing

- **FR-012**: MailArkiv MUST confirm a delivery (`250`) only after the message and its history entry would survive a power loss.
- **FR-013**: Every failure that a retry can fix MUST give a temporary refusal. No answer to a sender may contain internal details, such as file paths or error texts.
- **FR-014**: The stored original MUST be the exact message the sender transmitted, with no header added. MailArkiv MUST store every message that isn't empty and is within the size limit, whatever it contains.
- **FR-015**: A source MUST have at most one history entry per message. MailArkiv MUST confirm a repeated delivery and update the source's last delivery time, and MUST add nothing else.
- **FR-016**: A history entry MUST hold the source, the time, and the envelope sender. It MUST NOT hold the source address.

#### Showing

- **FR-017**: A message MUST count as trusted under ADR 0019 when it was delivered by a source marked as sending journal reports. A delivery from any other SMTP source MUST NOT make it trusted. Changing the setting MUST have the same effect as changing it on a journal mailbox, and a removed source MUST keep its last setting.
- **FR-018**: The history drawer and the export manifest MUST show SMTP entries with the source's name and the envelope sender. The manifest MUST NOT contain a source address or the allowed networks, and programs that read today's manifests MUST still work.

#### Sources and Status

- **FR-019**: Sources MUST list SMTP sources beside mailboxes, each with the number of messages it archived and its last delivery time. That time MUST survive a restart.
- **FR-020**: A source is quiet when 24 hours have passed since its last delivery, or since it was added if it has none. Sources MUST mark it, and Status MUST list it under Problems and count it, until its next delivery or its removal. This also applies while intake is off, because the mail stops then too. The text MUST say that this can be normal, such as on a weekend.
- **FR-021**: Status MUST list deliveries from allowed networks that failed since the latest start, by reason: unknown address, a source that doesn't allow the network, no encryption, a failed TLS handshake, a storage failure, or a message that broke off before it was complete. Each reason MUST have a count, the latest time, a next step, and the source when it is known. A message refused because it is too large or empty, a connection above the limit, and a command that can't be read MUST only be logged. A message that breaks off because MailArkiv is stopping MUST NOT count.
- **FR-022**: Status MUST show how many connections were turned away since the latest start, and the time and network address of the latest. They MUST NOT count as problems, because scanners try every open mail port on the internet.
- **FR-023**: Logs MUST NOT contain a source address, an envelope address, or message content. A delivery from an allowed network that was refused or broke off MUST be logged with its reason. A reply that refuses no message, such as the one to an unknown command, needs no log line. A connection that was turned away MUST NOT get a log line of its own.

#### Operation and documentation

- **FR-024**: With the shipped systemd unit and Compose file, intake MUST resume by itself after the server process dies. When the server stops, a delivery in progress MUST be either stored and confirmed or left with its sender.
- **FR-025**: The operator guide MUST cover:
  - turning intake on, including port 25 with the shipped unit and Compose file, and certificates
  - Postfix and Exchange Server, and which of them sends journal reports
  - what a plain copy lacks: Bcc recipients and the members of a mailing list
  - an alternate journaling mailbox, which it MUST require for Exchange Server and Microsoft 365, and importing the reports that land there
  - how long each sender keeps trying, and what quiet means
  - checking that MailArkiv sees the senders' real network addresses in a container
  - a mail relay in front, and the relay's own duty to check who sends to it
  - when a journal mailbox over IMAP is the simpler choice
  - that a backup contains the source addresses
- **FR-026**: ADR 0003, ADR 0019, ADR 0020, `docs/ARCHITECTURE.md`, and `docs/PRODUCT.md` MUST be changed where they say that `go-smtp` receives the mail, that all SMTP captures are trusted, or that the envelope's recipients are recorded.
- **FR-027**: Before the guide describes direct delivery from Microsoft 365 as supported, a trial with a real tenant MUST record the envelope, the headers including `X-OriginatorOrg`, the TLS behavior with an RSA and with an ECDSA certificate, the report sizes, and what happens after a temporary refusal. No personal data from the trial may enter the repository.

### Key Entities

- **SMTP source**: A name, a secret address, one or more allowed networks, whether it sends journal reports, when it was added, when it last delivered, and whether it was removed.
- **Delivery entry**: A history entry of a message: the source, the time, and the envelope sender. At most one per source and message.
- **Refused delivery**: A reason, a count, the latest time, and the source when known. Kept until the next restart.

## Success Criteria _(mandatory)_

### Measurable Outcomes

- **SC-001**: An administrator with a running MailArkiv and a Postfix server on the same network sees the first delivered message in the list within 15 minutes, using only the guide.
- **SC-002**: With storage made to fail and the server killed at every step of a delivery, every confirmed message is in the archive with the SHA-256 hash of what was sent. After the sender's retries, each message is there once, with one entry per source.
- **SC-003**: Every delivery during a full disk is refused temporarily. Once space is free, all of them arrive without any change on the sender.
- **SC-004**: No delivery from a network that isn't allowed, to a wrong address, or without encryption stores anything. No crafted report delivered through a source of plain copies shows the message inside it.
- **SC-005**: A synthetic Exchange report and a synthetic WorkMail report delivered over SMTP show the same sender, subject, date, body, attachments, and envelope as when they are imported.
- **SC-006**: After the server process is killed, both shipped setups accept deliveries again within 1 minute, on an archive of 1,000 messages.
- **SC-007**: A source appears as quiet on Status once 24 hours pass without a delivery, also when the server restarted in between, and disappears from it after the next delivery.
- **SC-008**: After a one-day outage, a backlog of 5,000 synthetic messages is archived within 1 hour after its sender starts to deliver it. Postfix can wait up to 4,000 seconds between tries by default, so the guide says how to start it at once. The backlog is a day of mail for 50 people at the rate in `docs/PRODUCT.md`.
- **SC-009**: After a test run with deliveries, refusals, and an export, no source address appears in the log or the export's manifest.

## Assumptions

- **Senders keep refused mail and try again.** This is the riskiest assumption, and the documentation supports it:
  - Exchange Online retries [for up to 24 hours](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling). [Another Microsoft page](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/configure-journaling) adds that Microsoft disables a rule whose mailbox stays broken for two days after it contacts the customer.
  - Exchange Server retries [for 2 days by default](https://learn.microsoft.com/en-us/exchange/policy-and-compliance/journaling/journaling). An expired report is lost unless there is an alternate journaling mailbox.
  - Postfix retries [for 5 days](https://www.postfix.org/TUNING_README.html) by default.
- **24 hours is the right time for quiet.** It matches the shortest retry above. A very small site can see a false alarm on a quiet day, so the text says it can be normal. A setting can follow if users ask for one.
- **Postfix is tested for real, and Exchange Server isn't.** We have no Exchange Server, so the guide follows Microsoft's documentation, says so, and is checked with synthetic reports.
- **Postfix and Exchange Server accept a temporary certificate** unless the operator tells them to check it. The Postfix test confirms this for Postfix.
- **A sender's server is trusted with what it sends.** MailArkiv can't tell whether a report from a marked source is genuine, as with a journal mailbox.
- **Every administrator can manage SMTP sources and see their addresses**, as with other source settings.
- **A journal report can contain the source address** in its own `To` header, so a downloaded or exported original can reveal it. ADR 0020 accepts this.
