# Feature Specification: Show the message inside journal reports

**Feature Branch**: `email-journal`

**Created**: 2026-12-22

**Status**: Draft

**Input**: [Issue #32](https://github.com/maltehedderich/mailarkiv/issues/32), and a check of one real WorkMail report on 2026-12-22

A mail server that journals sends a report for each message: a short text listing who sent and received it, with the message itself attached. Today MailArkiv lists every report as mail from the journaling address, and search can't find the attached message's text. After this change, the list, the message page, and search show the attached message, and the stored report stays unchanged.

Terms in this spec:

- **Report**: the message the mail server sent to the archive. It is what MailArkiv stores.
- **Journaled message**: the message attached to the report. The issue calls it the original. This spec doesn't, because MailArkiv already uses "original" for the stored bytes, and here those are the report.
- **Envelope**: the report's text part, which lists the sender and every recipient, Bcc included.
- **Trusted**: allowed to be shown as its journaled message, under FR-012.

## Scope

In scope: reports in the [MS-XJRNL](https://learn.microsoft.com/en-us/openspecs/exchange_server_protocols/ms-xjrnl/1972c2c4-edcc-467c-a3ee-199ff0a2342d) format, which Exchange Server, Exchange Online, and AWS WorkMail send. They can arrive through a browser import, an archive file import, or IMAP collection.

Out of scope:

- Grouping several reports of the same journaled message, or a report with a copy of the message from a mailbox.
- Downloading the journaled message on its own.
- Rights-protected (IRM) messages, reports attached to non-delivery reports, and other journal formats.
- Checking DKIM signatures on the marker header.
- Showing or searching the envelope's `Label`, `Mailbox`, `SentUtc`, and `ReceivedUtc` lines. They stay in the downloaded report.
- Receiving journals over SMTP. That source counts as trusted once it exists.

## User Scenarios & Testing _(mandatory)_

### User Story 1 - Read and find imported journal mail (Priority: P1)

An administrator moves an archive that holds journal reports into MailArkiv, and finds and reads each journaled message as if it had been archived directly.

**Why this priority**: Without it, a journaled archive is a list of reports from one address, and its text can't be searched.

**Independent Test**: Import one WorkMail-marked and one Exchange-marked synthetic report. Compare the list, message page, and search with the same journaled message imported on its own.

**Acceptance Scenarios**:

1. **Given** an imported report with either marker, **When** the administrator opens the list and the message, **Then** both show the journaled message's sender, subject, and date, and the message page shows its body and attachments.
2. **Given** an imported report, **When** the administrator searches for a word from the journaled message's body, its sender's address, or the name of one of its attachments, **Then** the message is found. Searching From for the journaling address doesn't find it.
3. **Given** an imported report, **When** the administrator downloads or exports it, **Then** the file is the report, byte for byte.
4. **Given** an imported message with a marker and no attached message, two attached messages, or an unreadable envelope, **When** it is processed, **Then** it shows as received, appears in Processing problems, and can still be downloaded.
5. **Given** an imported message with an attached message and no marker, **When** it is processed, **Then** it shows as it does today.

---

### User Story 2 - See and search who received a message (Priority: P2)

An administrator looks for everyone who received a message, including Bcc recipients and members reached through a distribution list, and finds messages by any of those addresses.

**Why this priority**: The envelope is the only record of Bcc and of the mailbox a message was delivered to. It builds on story 1.

**Independent Test**: Import synthetic reports whose envelopes hold addresses that appear nowhere else, then search for each address and read the message page.

**Acceptance Scenarios**:

1. **Given** an address that appears only on a `Bcc` line, **When** the administrator searches for it in Words or in To, **Then** the message is found.
2. **Given** an address that appears only after `Expanded:` or `Forwarded:`, **When** the administrator searches for it in Words or in To, **Then** the message is found.
3. **Given** a line `To: <mailbox>, Forwarded: <alias>` where the journaled message's To header names only the alias, **When** the administrator searches To for the mailbox, **Then** the message is found. The real WorkMail report has this form.
4. **Given** an envelope sender that differs from the journaled message's From header, **When** the administrator searches From for either address, **Then** the message is found.
5. **Given** any unwrapped report, **When** the administrator opens it, **Then** the page shows the envelope's sender and each recipient with its type and any expansion or forwarding.

---

### User Story 3 - Collect from a journal mailbox (Priority: P2)

An administrator whose mail server journals into a mailbox marks that IMAP source as a journal mailbox. Reports from any other mailbox stay as received, because anyone can send a crafted one there.

**Why this priority**: It serves ongoing journaling, and its trust rule keeps a crafted email from passing as archived mail.

**Independent Test**: Collect a report from an unmarked source, mark the source, then unmark it, and compare the list, message page, and search after each step.

**Acceptance Scenarios**:

1. **Given** a source that isn't marked, **When** a report is collected from it, **Then** the report shows as received, with no processing problem about its journal format.
2. **Given** reports already collected from a source, **When** the administrator marks it, **Then** they show their journaled messages once MailArkiv has read them again, without another collection.
3. **Given** a marked source, **When** the administrator unmarks it, **Then** its reports show as received again, and addresses found only in their envelopes no longer match in From or To.
4. **Given** the same report was also imported, **When** the source is unmarked, **Then** the report still shows its journaled message.
5. **Given** a report collected from an unmarked source, **When** the same bytes are later imported, **Then** it shows its journaled message.
6. **Given** a marked source, **When** an ordinary message is collected from it, **Then** it shows as any other message, with no processing problem.

---

### User Story 4 - See earlier reports after an upgrade (Priority: P2)

An administrator who archived reports with an earlier version sees their journaled messages after upgrading, without importing or collecting them again.

**Why this priority**: The first users already have reports to import, and they shouldn't have to wait for this release to do it.

**Independent Test**: Upgrade a data directory that holds imported reports from the previous version, and restart the server partway through.

**Acceptance Scenarios**:

1. **Given** reports imported before the upgrade, **When** MailArkiv has read them again, **Then** they show their journaled messages.
2. **Given** reading again is under way, **When** the server restarts, **Then** it continues with the messages that are left.
3. **Given** reading again is under way, **When** the administrator browses, searches, imports, or collects, **Then** all of these work, and Status shows how many messages are left.

### Edge Cases

- **Empty sender**: A system message can have `<>` as its envelope sender. The envelope is still readable, and the page shows that there is no sender.
- **Journaled message without a usable date**: The existing list date rules apply to its Date header, so the row shows the archive time and says why.
- **Journaled message with an unreadable header**: The report shows as received, with a processing problem.
- **Damaged or oversized journaled message**: What can be read shows, with the same processing problems as when it's archived on its own.
- **Journaled message that is itself a report, or has its own attached messages**: Only the outer report is unwrapped. Attached messages stay attachments.
- **Encrypted journaled message**: It shows like any other encrypted message.
- **Envelope value that isn't an email address**: It shows as written and can be found in Words.
- **Several reports of one message**: Each is its own entry.
- **Message deleted, or its source marked and unmarked, while it waits to be read again**: A deleted message doesn't come back. The source's last setting decides the result.
- **Mail in an import that came from an ordinary mailbox**: It's trusted, because the administrator chose to import it. A crafted report in it would be unwrapped. The operator guide says so.

## Requirements _(mandatory)_

### Functional Requirements

#### Recognizing a report

- **FR-001**: MailArkiv MUST treat a trusted message as a report when its top-level header has `X-MS-Journal-Report` or `X-WM-Journal-Report`, whatever the header's value.
- **FR-002**: It MUST show the journaled message when the report has exactly one attached message (`message/rfc822`) and a readable envelope. The envelope is the report's first `text/plain` part after decoding. It is readable when it has a `Sender` line and at least one recipient line.
- **FR-003**: It MUST accept every MS-XJRNL line, in any order: `Sender`, `On-Behalf-Of`, `Subject`, `Message-ID`, `Label`, `Mailbox`, `To`, `Cc`, `Bcc`, `Recipient`, `SentUtc`, and `ReceivedUtc`. A recipient line can end in `, Expanded: <address>` or `, Forwarded: <address>`. Addresses can come with or without angle brackets. A missing `Subject` or `Message-ID` line isn't a problem, because the journaled message has its own.
- **FR-004**: When the envelope is readable but has a line it doesn't know, MailArkiv MUST still show the journaled message and MUST record a processing problem, so a missing recipient doesn't go unnoticed.
- **FR-005**: A trusted message with a marker that doesn't meet FR-002 MUST show as received, with a processing problem that names the journal report as the cause. A message that isn't trusted MUST NOT get a problem about its journal format.
- **FR-006**: The journaled message MUST be read under the same limits as a message archived on its own: 1,000 parts, 20 levels, and 2,000,000 bytes per body. The report's own parts are limited separately. The 60-second limit covers both together.
- **FR-007**: Only the outermost report MUST be unwrapped.

#### Showing and finding it

- **FR-008**: The list, message page, preview, attachment list, attachment downloads, and deletion confirmation MUST use the journaled message's header, bodies, and attachments. Its Date header sets the list date.
- **FR-009**: The message page MUST say that the message came in a journal report and that Download returns the report. It MUST show the envelope's sender, any on-behalf-of address, and each recipient with its type and any expansion or forwarding. It MUST NOT call the sender the SMTP sender: in the real WorkMail report it equals the From header, not the Return-Path.
- **FR-010**: Words and To MUST match every envelope recipient, including expanded and forwarded addresses. Words and From MUST match the envelope's sender and on-behalf-of address. Both filters MUST still match the journaled message's own header.
- **FR-011**: The report MUST stay the stored original. Its content hash, download, export, manifest entry, and history MUST NOT change.

#### Trust

- **FR-012**: A message MUST be trusted while at least one entry in its history is a browser import, an archive file import, or a collection from an IMAP source marked as a journal mailbox. Other entries don't take that trust away.
- **FR-013**: An administrator MUST be able to mark an IMAP source as a journal mailbox when adding or editing it. The setting MUST be off by default, including for existing sources, and the source's page MUST show it. The form MUST say to mark only a mailbox that receives nothing but reports from the administrator's own mail server. A removed source keeps its last setting.
- **FR-014**: When a message becomes trusted or stops being trusted, MailArkiv MUST read it again and show the matching result.

#### Reading earlier mail again

- **FR-015**: After the upgrade, MailArkiv MUST read again every trusted message that could be a report. No import or collection is needed.
- **FR-016**: Reading again MUST run in the background after new captures and continue after a restart. Status MUST show how many messages are left. Until a message's turn comes, it MUST keep its earlier result, and the new result MUST replace all of it at once.
- **FR-017**: When the stored report is missing or damaged, or can't be read in time, the earlier result MUST stay. MailArkiv tries again at the next start.

#### Privacy and documentation

- **FR-018**: Logs, Status, and error messages MUST NOT contain envelope values. Deleting a message MUST delete its envelope data.
- **FR-019**: The operator guide MUST explain how reports are shown and searched, what Download and export return, which sources are trusted and why, how to restrict who can send to a journal mailbox, the new processing problems, and reading again after the upgrade or a changed setting. Its statements that attached messages aren't searched and that there is no general reprocessing MUST be corrected. `docs/PRODUCT.md` and `docs/ARCHITECTURE.md` already describe this feature and MUST agree with what ships.

### Key Entities

- **Report**: A stored message with a journal marker. It has one history, which decides whether it is trusted.
- **Journaled message**: The message attached to a report. It is read from the stored report and never stored as a message of its own.
- **Envelope**: The sender, an optional on-behalf-of address, and one or more recipients. It is derived from the stored report, so it can be regenerated at any time.
- **Envelope recipient**: An address, its type (To, Cc, Bcc, or Recipient), and optionally the address it was expanded or forwarded from.
- **Journal mailbox setting**: A yes or no on each IMAP source.

## Success Criteria _(mandatory)_

### Measurable Outcomes

- **SC-001**: A synthetic WorkMail-marked report and a synthetic Exchange-marked report show the same sender, subject, date, body, and attachments as their journaled message does when it's imported on its own.
- **SC-002**: Every downloaded or exported report has the same SHA-256 hash as the report that was archived.
- **SC-003**: Searching for an address that appears only on a `Bcc` line, only after `Expanded:`, or only after `Forwarded:` finds the message in all three cases.
- **SC-004**: No report from an unmarked source shows its journaled message unless it was also imported or collected from a marked source. Marking and unmarking the source changes the result both ways without a new collection.
- **SC-005**: After an upgrade, every well-formed report imported earlier shows its journaled message, without another import, even when the server restarts partway through.
- **SC-006**: A marked message with no attached message, with two, or with an unreadable envelope appears in Processing problems in all three cases, and its download is byte-identical.
- **SC-007**: A real WorkMail report from the MailArchiva export, checked by hand, shows its journaled message and envelope correctly. Neither the report nor any personal data from it enters the repository.

## Assumptions

- **WorkMail follows MS-XJRNL.** The real report has the `X-WM-Journal-Report` marker, exactly two parts, and an envelope in the specified order. Its attached message comes out byte-identical and parses without problems. It has one recipient and only ASCII text, so `Bcc`, `Expanded`, `On-Behalf-Of`, several recipients, and non-ASCII subjects are still unconfirmed for WorkMail. No real Exchange report has been checked.
- **Test data is synthetic**, built from the MS-XJRNL format.
- **Every administrator can change the journal mailbox setting**, as with other source settings.
- **An import is a deliberate choice**, so everything in it is trusted, including mail from an earlier MailArkiv export.
- **Reading again could be slow.** The first processing of 5,000,000 messages took 6 hours with its index build, so the plan should find a cheap way to pick only messages that could be reports.
- **The search index may not need a new schema.** The issue expects one, but From and To already hold lists of addresses. The plan decides. If a rebuild is needed, the existing rebuild behavior applies.
