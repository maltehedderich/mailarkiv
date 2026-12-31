# Choose how to bring mail in

MailArkiv can collect mail from mailboxes, receive copies from a mail server, and import files. This page says which way fits your mail system, and what each way misses. Read it before you set up the first one. You can use several at once.

| Your mail is in                                          | Use                                                                                    | Good to know                                                                                                                              |
| -------------------------------------------------------- | -------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------- |
| Mailboxes that take a user name and a password over IMAP | [Collect mail over IMAP](imap.md)                                                      | You add each mailbox by itself                                                                                                            |
| Your own Postfix                                         | [Receive mail over SMTP](smtp.md), then [Connect Postfix](smtp-postfix.md)             | Its `always_bcc` setting copies all mail, incoming and outgoing                                                                           |
| Exchange Server                                          | [Receive mail over SMTP](smtp.md), then [Connect Exchange Server](smtp-exchange.md)    | It sends journal reports, which also name Bcc recipients                                                                                  |
| Microsoft 365                                            | [Receive mail over SMTP](smtp.md), then [Connect Microsoft 365](smtp-microsoft-365.md) | It sends journal reports. If it can't reach MailArkiv, see [Microsoft 365](#microsoft-365)                                                |
| Google Workspace or Gmail                                | [Collect Gmail and Google Workspace mailboxes](google-mailboxes.md)                    | You create an OAuth client at Google once, and each owner signs in there. See [Google](#google)                                           |
| Another archiver                                         | [Import from another archiver](import-archive.md)                                      | It has to export `.eml` files, in a tar, tar.gz, or ZIP file                                                                              |
| A few `.eml` files                                       | [Import single .eml files](import-files.md)                                            | One file at a time, in the browser                                                                                                        |
| PST, mbox, or Maildir files                              | Convert them to `.eml` files first, then [import those](import-archive.md)             | MailArkiv has no converter. It can't read PST, stores a whole mbox file as one message, and ignores files whose names don't end in `.eml` |

## What each way misses

|                         | IMAP                                                                           | SMTP                                                              | Import              |
| ----------------------- | ------------------------------------------------------------------------------ | ----------------------------------------------------------------- | ------------------- |
| Old mail                | Everything that is still in the folders you choose                             | None. It starts with the next message                             | What the file holds |
| New mail                | What is still there at the next sync, about every 5 minutes                    | Every message that the mail server handles                        | None                |
| While MailArkiv is down | Mail waits in the mailbox                                                      | The mail server tries again [for a limited time](smtp-outages.md) | Doesn't matter      |
| What you need           | The mailbox's password or its owner's sign-in at Google, and [the key](key.md) | Control of the mail server, and a port that it can reach          | The file            |

- **To miss nothing,** use SMTP, or collect from a [journal mailbox](journal-reports.md#collecting-from-a-journal-mailbox) that nobody deletes from. From an ordinary mailbox, a message that someone deletes before the next sync is never archived.
- **To see Bcc recipients,** archive [journal reports](journal-reports.md): messages in which a mail server lists the sender and every recipient of another message, and attaches it. Other copies usually don't name them.
- **To add old mail to SMTP,** turn SMTP on first. Then import an export, or collect the mailboxes over IMAP and choose every folder that you want. When a mailbox's first sync has finished, press **Remove** on its source. The messages stay in the archive.
- **Expect some messages twice.** MailArkiv stores identical bytes only once. But the copy in a mailbox and the copy that the mail server sends usually differ in their headers, so MailArkiv archives both. If you leave IMAP on beside SMTP, that happens to new mail all the time.

## Microsoft 365

Exchange Online takes only OAuth 2.0 sign-ins over IMAP, which MailArkiv has for Google but not for Microsoft. Have it send [journal reports](journal-reports.md) instead. They cover new mail only, from the day you turn them on. Older mail has to come from an export, as `.eml` files.

**Straight to MailArkiv:** Exchange Online can deliver the reports over SMTP, if it can reach MailArkiv on port 25. See [Connect Microsoft 365](smtp-microsoft-365.md).

**Through a mailbox elsewhere,** if it can't reach MailArkiv:

1. Create a mailbox for the reports at another provider or on your own mail server. Microsoft [doesn't allow an Exchange Online mailbox](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) for this. Create a second one, also outside Microsoft 365, for reports that can't be delivered.
2. [Enter the second mailbox](smtp-microsoft-365.md#set-the-mailbox-for-undeliverable-reports) in Exchange Online.
3. [Create the journal rule](smtp-microsoft-365.md#create-the-journal-rule), with the address of the first mailbox as `-JournalEmailAddress`.
4. [Collect that mailbox as a journal mailbox](journal-reports.md#collecting-from-a-journal-mailbox), and restrict who can send to it. How to do that depends on the provider that has the mailbox.

MailArkiv never deletes from a mailbox, so give the first one a rule that removes old reports. Leave enough time to notice when collection stops.

Either way, pick some messages that people sent and received in one day, and [search](search.md) for each of them in the archive.

## Google

Google [refuses ordinary passwords over IMAP](https://knowledge.workspace.google.com/admin/sync/transition-from-less-secure-apps-to-oauth) and accepts only OAuth and app passwords. MailArkiv can use both:

- **With OAuth,** the mailbox's owner signs in at Google, and you need no password. It takes a client that you create at Google once, and an address for MailArkiv that Google accepts. See [Collect Gmail and Google Workspace mailboxes](google-mailboxes.md). Releases up to 2026.12.10 don't have this.
- **With an app password,** you need no client. The owner creates the password at Google, unless the organization doesn't allow it. Then [add the mailbox over IMAP](imap.md#add-a-mailbox) with the server `imap.gmail.com`, and enter that password. **Connect** tells you at once whether the sign-in works.

You can't switch a source from one to the other. Remove it and add the mailbox again. MailArkiv stores no message twice.

Either way, a mailbox of more than 2 GB takes [several days](google-mailboxes.md#the-daily-limit) at first. Neither way copies mail as it arrives. To miss nothing in Google Workspace, have it send copies [over SMTP](smtp.md).
