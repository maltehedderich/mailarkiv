# Journal reports

A journal report is a message that a mail server sends about another one: a text that lists the sender and every recipient, the envelope, with the message attached. This page explains when MailArkiv shows the attached message in the report's place, and how to collect reports from a mailbox. Read it if you archive mail from Exchange Server, Exchange Online, or AWS WorkMail. With Exchange Online, a report [doesn't always name everyone](smtp-microsoft-365.md#what-the-reports-list).

Those three share [Microsoft's format](https://learn.microsoft.com/en-us/openspecs/exchange_server_protocols/ms-xjrnl/1972c2c4-edcc-467c-a3ee-199ff0a2342d). MailArkiv recognizes a report by its `X-MS-Journal-Report` or `X-WM-Journal-Report` header, and shows and searches the attached message in its place. The row, the page, the preview, and the attachments are the attached message's. The stored original is still the report.

This happens only for a message MailArkiv trusts, which has at least one of these in its history:

- An import, from the browser or from [the import command](import-archive.md). You choose what to import, so imports are trusted whole. If someone sent a made-up report to a mailbox and you import an export of that mailbox, MailArkiv shows the message inside the made-up report.
- A collection from a source marked as a [journal mailbox](#collecting-from-a-journal-mailbox).
- A delivery over SMTP from a source marked with [**Sends journal reports**](smtp.md#add-the-mail-server).

Anyone can send a made-up report to an ordinary mailbox, so a report collected only from there shows as received, with the message inside it as an attachment. The same goes for a delivery from a source that isn't marked, because a mail server that sends plain copies passes on mail from anyone. [ADR 0019](../adr/0019-journal-report-trust.md) gives the reasons.

When a processed message becomes trusted, or stops being trusted, MailArkiv reads it again in the background. Reports imported with an earlier version are [read again](processing.md#reading-messages-again-after-an-upgrade) after the upgrade.

Two problems put a trusted report on **Processing problems**:

| Problem                              | Cause                                                                                                                                                                                                                                | What shows              |
| ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------- |
| Malformed journal report             | The report has no attached message, more than one, or one that is empty or whose header can't be read. Or it has no envelope text, or one without a `Sender` line or any recipient. Or it passes the limit on parts or nesting depth | The report, as received |
| Unknown line in the journal envelope | The envelope has a line MailArkiv doesn't know, a second `Sender` or `On-Behalf-Of` line, or a recipient line without an address. The rest of the envelope is read                                                                   | The attached message    |

The limits on parts, nesting depth, and body size in [Parse workers](processing.md#parse-workers) apply to the report and to the attached message separately. The time limit covers both together. Only the first 2,000,000 bytes of the envelope are read. A report attached to a report isn't opened. It shows as the message it is.

## Collecting from a journal mailbox

To archive every message as your mail server handles it, have the server send its journal reports to a mailbox of their own. Add that mailbox as a source and check **Journal mailbox**. MailArkiv then shows the message inside each report it collects there.

The setting covers every folder of the source, and MailArkiv can't tell a made-up report from a real one. Anyone who can send to a marked mailbox can put a message in the archive with a sender, date, and recipients they made up. Before you check the box:

- **Use the mailbox for nothing else.** Don't mark a mailbox that people also write to.
- **Restrict who can send to it.** Let the receiving mail server accept mail for the address only from the system that sends the reports, and refuse everyone else. For a journaling mailbox on Exchange Server, [Microsoft recommends](https://learn.microsoft.com/en-us/exchange/policy-and-compliance/journaling/journaling) accepting messages only from the Microsoft Exchange recipient, which you set in the Exchange Management Shell:

  ```powershell
  Set-Mailbox "Journaling Mailbox" -AcceptMessagesOnlyFromSendersOrMembers "Microsoft Exchange" -RequireSenderAuthenticationEnabled $true
  ```

- **Keep the address private.** This doesn't replace the restriction, because an address can leak or be guessed.

For this setting and for **Sends journal reports** alike, you can change your choice later with **Edit** on the source's page. MailArkiv then reads the source's processed messages again from their stored originals, in the background and without a new sync or delivery. With millions of messages, saving the change can take up to 2 minutes, and new mail waits until it's done. Until its turn comes, a message keeps its earlier result. **Waiting to be read again** on the status screen counts the messages left. A message that is trusted for another reason, such as an import, isn't affected. Removing the source keeps its setting, so its messages keep showing as they do.
