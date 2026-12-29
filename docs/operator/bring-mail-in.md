# Choose how to bring mail in

MailArkiv can collect mail from mailboxes, receive copies from a mail server, and import files. This page says which way fits your mail system, and what each way misses. Read it before you set up the first one. You can use several at once.

| Your mail is in                                          | Use                                                                                 | Good to know                                                                                                                              |
| -------------------------------------------------------- | ----------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------- |
| Mailboxes that take a user name and a password over IMAP | [Collect mail over IMAP](imap.md)                                                   | You add each mailbox by itself                                                                                                            |
| Your own Postfix                                         | [Receive mail over SMTP](smtp.md), then [Connect Postfix](smtp-postfix.md)          | Its `always_bcc` setting copies all mail, incoming and outgoing                                                                           |
| Exchange Server                                          | [Receive mail over SMTP](smtp.md), then [Connect Exchange Server](smtp-exchange.md) | The steps follow Microsoft's documentation. We haven't run them on a real server                                                          |
| Microsoft 365                                            | Journal reports in a mailbox elsewhere                                              | See [Microsoft 365](#microsoft-365)                                                                                                       |
| Google Workspace or Gmail                                | [Collect mail over IMAP](imap.md) with an app password                              | See [Google](#google)                                                                                                                     |
| Another archiver                                         | [Import from another archiver](import-archive.md)                                   | It has to export `.eml` files, in a tar, tar.gz, or ZIP file                                                                              |
| A few `.eml` files                                       | [Import single .eml files](import-files.md)                                         | One file at a time, in the browser                                                                                                        |
| PST, mbox, or Maildir files                              | Convert them to `.eml` files first, then [import those](import-archive.md)          | MailArkiv has no converter. It can't read PST, stores a whole mbox file as one message, and ignores files whose names don't end in `.eml` |

## What each way misses

|                         | IMAP                                                        | SMTP                                                              | Import              |
| ----------------------- | ----------------------------------------------------------- | ----------------------------------------------------------------- | ------------------- |
| Old mail                | Everything that is still in the folders you choose          | None. It starts with the next message                             | What the file holds |
| New mail                | What is still there at the next sync, about every 5 minutes | Every message that the mail server handles                        | None                |
| While MailArkiv is down | Mail waits in the mailbox                                   | The mail server tries again [for a limited time](smtp-outages.md) | Doesn't matter      |
| What you need           | The mailbox's password, and [the key](key.md)               | Control of the mail server, and a port that it can reach          | The file            |

- **To miss nothing,** use SMTP, or collect from a [journal mailbox](journal-reports.md#collecting-from-a-journal-mailbox) that nobody deletes from. From an ordinary mailbox, a message that someone deletes before the next sync is never archived.
- **To see Bcc recipients,** archive [journal reports](journal-reports.md): messages in which a mail server lists the sender and every recipient of another message, and attaches it. Other copies usually don't name them.
- **To add old mail to SMTP,** turn SMTP on first. Then import an export, or collect the mailboxes over IMAP and choose every folder that you want. When a mailbox's first sync has finished, press **Remove** on its source. The messages stay in the archive.
- **Expect some messages twice.** MailArkiv stores identical bytes only once. But the copy in a mailbox and the copy that the mail server sends usually differ in their headers, so MailArkiv archives both. If you leave IMAP on beside SMTP, that happens to new mail all the time.

## Microsoft 365

Exchange Online takes only OAuth 2.0 sign-ins over IMAP, which MailArkiv doesn't have. Have it send [journal reports](journal-reports.md) instead. They cover new mail only, from the day you turn them on. Older mail has to come from an export, as `.eml` files.

To set up the reports:

1. Create a mailbox for the reports at another provider or on your own mail server. Microsoft [doesn't allow an Exchange Online mailbox](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) for this. Create a second one, also outside Microsoft 365, for reports that can't be delivered, the [alternate journaling mailbox](smtp-outages.md).
2. Enter the second mailbox in Exchange Online, which otherwise refuses the rule in the next step: "Before you create a journal rule, you must specify an email account to receive journal reports that can't be delivered to the journal destination." The setting applies to the whole tenant, so look at what is there first, in [Exchange Online PowerShell](https://learn.microsoft.com/en-us/powershell/exchange/connect-to-exchange-online-powershell):

   ```powershell
   Get-TransportConfig | Format-List JournalingReportNdrTo
   ```

   An unset value is empty or `<>`. If you see a mail address instead, the undeliverable reports of every journal rule in the tenant go there. If that mailbox is outside Microsoft 365 and you can open it, keep it instead of your second one, and skip the next command. If not, ask whoever set it up before you replace it.

   Set the address of your second mailbox in place of `SECOND-MAILBOX`:

   ```powershell
   Set-TransportConfig -JournalingReportNdrTo "SECOND-MAILBOX"
   ```

   Run the first command again, which must now show your address.

   Use the mailbox that is set there for nothing else: Microsoft [doesn't journal](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) messages that people send to it.
3. [Create a journal rule](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/manage-journaling) that sends the reports to the first mailbox.
4. [Collect that mailbox as a journal mailbox](journal-reports.md#collecting-from-a-journal-mailbox), and restrict who can send to it. How to do that depends on the provider that has the mailbox.

MailArkiv never deletes from a mailbox, so give the first one a rule that removes old reports. Leave enough time to notice when collection stops.

We haven't tested this with a real tenant, and neither have we tested sending the reports straight to MailArkiv over SMTP. Before you rely on it, pick some messages that people sent and received in one day, and [search](search.md) for each of them in the archive.

## Google

Google [refuses ordinary passwords over IMAP](https://knowledge.workspace.google.com/admin/sync/transition-from-less-secure-apps-to-oauth) and accepts only OAuth and app passwords. MailArkiv has no OAuth, so create an app password for the mailbox and enter that one. We haven't tested this with a Google account. **Connect** tells you at once whether the sign-in works.
