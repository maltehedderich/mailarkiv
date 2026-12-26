# ADR 0019: Trust a journal report by its message's history

**Status:** Adopted, 2026-12-22. Amended 2026-12-25: a delivery over SMTP is trusted only from a source marked as sending journal reports.

## Context

Exchange Server, Exchange Online, and AWS WorkMail put each journaled message inside a report, whose envelope names every recipient, Bcc included. Administrators want to see the message, not the report around it.

Anyone can write such a report and send it to an ordinary mailbox. Shown as the message inside, it would put a forged message in the archive that never passed the receiving server's SPF, DKIM, and DMARC checks, with Bcc recipients the sender made up. Nothing in the report's bytes proves which server wrote it, so MailArkiv has to go by how the message arrived. An administrator chooses each import. An IMAP mailbox takes mail from anyone, unless the administrator set it up to receive only journal reports. A mail server that delivers over SMTP either wraps each message in a report of its own or sends a plain copy, and a plain copy can be mail from anyone, with a crafted report in it.

## Decision

**Trust comes from the message's history.** A message is trusted when at least one entry in its history is an import, a collection from a source marked as a journal mailbox, or an SMTP delivery from a source marked as sending journal reports. Other entries don't take that away: the same bytes also arriving in an ordinary mailbox don't make an import less trustworthy.

**Trust isn't stored.** `archive` holds the rule as one SQL condition over the history. Processing asks it when it reads a message for a new result, and the transaction that records the result asks again. If the answer changed in between, nothing is recorded and the message stays queued, because reading can take 60 seconds and an administrator can unmark a source in that time.

**Everything else follows the recorded result.** The message's summary says whether it describes the message inside the report. The list, the page, the preview, the attachments, and the search index all go by that. When trust changes, they keep showing the earlier result until a new one replaces it whole.

**`archive` owns the setting,** in one table for IMAP sources and one for SMTP sources, each keyed by source ID. `collect` and `intake`, which own the sources, change the setting through `archive`, inside the transaction that adds or edits the source. The setting, the source, and the queue entries for the affected messages commit together. Otherwise a crash could leave a marked source whose reports are never read again.

We rejected:

- **A column on `imap_source` or `smtp_source`:** `archive` would read another module's table on every trust check.
- **Two transactions, the source first:** a failure between them saves half an edit, while editing a source promises to change everything together.
- **Trusting every SMTP delivery,** because an administrator allowed the mail server. Postfix with `always_bcc` copies incoming mail too, so a stranger's crafted report would be unwrapped.
- **One table for both kinds of source:** their IDs overlap, so each row would need the kind as well, and the database couldn't check that the source exists.
- **A view that checks trust itself:** the page would switch as soon as a source was marked, while the row and the index still showed the report.

## Checks on 2026-12-22

- The same synthetic report, collected from an ordinary mailbox, shows as received, with its own sender and the message inside it as an attachment. Imported, it shows as the message inside it.
- A collected report was then imported and queued to be read again. Until that read, the row, the page, the preview, the attachments, and the text for search all still gave the report. After it, all of them gave the message inside.
- Imported through the API, `exchange.eml` from `internal/mailparse/testdata/journal/` downloads with the SHA-256 hash of the file.

## Consequences

An import can't be taken back, but a source can be unmarked, so a message can lose trust as well as gain it. Marking or unmarking a source queues its processed messages to be read again, except those another entry already makes trusted. So does a new history entry that makes a processed message trusted.

`archive` can't start that reading when the setting changes, because `collect` or `intake` commits the transaction. Processing finds the queue at its next poll, within 5 seconds when it is idle.

A marked source is trusted whole, like an import. MailArkiv can't check that only the mail server writes to the mailbox, or that only it can send from the networks an SMTP source allows. So the forms and the operator guide say when to mark [a mailbox](../operator/journal-reports.md#collecting-from-a-journal-mailbox) and [a mail server](../operator/smtp.md#add-the-mail-server).

Imports are trusted whole. If an imported mailbox export holds a crafted report, MailArkiv shows the message inside it.

Sharing a transaction between two modules is new here. Both use the same writer connection, and only `archive` code touches `archive` tables.
