# MailArkiv documentation

MailArkiv is a self-hosted email archive for Linux. This documentation covers installing it, bringing mail in, searching and exporting the archive, backups, and upgrades. If MailArkiv is new to you, begin with the [Quick start](quick-start.md). If you have an error message or a log line, look it up in [Troubleshooting](troubleshooting.md).

MailArkiv stores the exact bytes of every message it gets. Mail comes in four ways, and [one of them fits your mail system](bring-mail-in.md) best:

- [IMAP collection](imap.md) from mailboxes.
- [SMTP](smtp.md), when a mail server sends a copy of every message it handles.
- [Archive files](import-archive.md) imported on the server: a whole tar, tar.gz, or ZIP file of `.eml` files.
- [Imports](import-files.md) of single `.eml` files in the browser.

You can [search](search.md) the archive and [preview](messages.md) each message without running code or loading anything from the internet. You can save attachments, download the original bytes, [export](export.md) selected messages as a ZIP file with a manifest, and permanently [delete](delete.md) messages. A trusted [journal report](journal-reports.md) shows as the message inside it.

MailArkiv [backs up](backup.md) the archive to one tar file while it runs, restores that file into a new data directory, and [checks every stored original](integrity.md) on request.

MailArkiv has a public and an [enterprise edition](identity-provider.md). What only the enterprise edition has is marked **Enterprise edition.** Everything else here applies to both.

If these pages don't answer your question, [ask it on GitHub](troubleshooting.md#ask-a-question-or-report-a-bug).

## Get started

- [Quick start](quick-start.md): start MailArkiv on one computer, archive a message, and find it again
- [System requirements](requirements.md): the system, memory, and disk MailArkiv needs, the 5,000,000 messages it was tested with, and the browsers it's tested in
- [Install with Docker](container.md): start MailArkiv with Docker Compose, with the key and the first account
- [Install on Linux without Docker](linux-service.md): install a release without containers, and run it with systemd
- [Build from source](build-from-source.md): build and install a version that has no Linux archive, or your own changes

## Set up

- [Set up HTTPS](https.md): reach MailArkiv from other machines, with settings for nginx
- [Accounts and passwords](accounts.md): create the first account in the browser, create, disable, and enable others, and set their passwords
- [Sign in through an identity provider](identity-provider.md): **Enterprise edition.** Connect Cloudflare Access or another OpenID Connect provider
- [Renew the enterprise license](enterprise-license.md): **Enterprise edition.** See its last day, what stops after it, and how to put a new file in place
- [Keep an access log](access-log.md): **Enterprise edition.** Record who opened, searched, downloaded, or deleted mail, and find out who saw a message
- [The IMAP password key](key.md): create, back up, and replace the key that encrypts the saved IMAP passwords and the access to Google mailboxes
- [Security](security.md): what MailArkiv doesn't protect, encrypt, or check

## Bring mail in

- [Choose how to bring mail in](bring-mail-in.md): which way fits your mail system, and what each way misses
- [Collect mail over IMAP](imap.md): add a mailbox, how often it's checked, and what each state and problem of a mailbox means
- [Collect Gmail and Google Workspace mailboxes](google-mailboxes.md): create the OAuth client at Google, add a mailbox, and connect it again
- [Receive mail over SMTP](smtp.md): have a mail server send MailArkiv a copy of every message it handles
- [Connect Postfix](smtp-postfix.md): the Postfix settings, and what changes with a relay in front
- [Connect Exchange Server](smtp-exchange.md): the connector, the contact, and the journal rule
- [Connect Microsoft 365](smtp-microsoft-365.md): the DNS records, Microsoft's networks, and the journal rule
- [Journal reports](journal-reports.md): when MailArkiv shows the message inside a report, and how to collect reports from a mailbox
- [Use your own SMTP certificate](smtp-certificate.md): replace the temporary certificate with your own, for example from Let's Encrypt with Certbot, and renew it
- [Avoid losing mail in an outage](smtp-outages.md): how long each mail server keeps trying, and what to do after an outage
- [Import from another archiver](import-archive.md): import a tar, tar.gz, or ZIP file of `.eml` files on the server
- [Import single .eml files](import-files.md): import a file in the browser, and what each of the six results means

## Use the archive

- [Search](search.md): how words and filters match, what search covers, and its limits
- [View messages and attachments](messages.md): what the preview blocks, and how to save attachments and originals
- [Export messages](export.md): save up to 10,000 messages as one ZIP file, and check it
- [Delete messages](delete.md): remove messages for good, see who deleted what, and what deletion leaves behind

## Back up and maintain

- [Back up the archive](backup.md): write the whole archive to one tar file while the server runs
- [Restore a backup](restore.md): unpack a backup into a new data directory, and what to do afterwards
- [Upgrade MailArkiv](upgrade.md): move to a newer version, the free space that needs, and how to go back
- [Check integrity](integrity.md): compare every stored original with its hash, and act on what the check finds
- [The data directory](storage.md): what it holds, and which filesystems are safe

## Solve problems

- [Troubleshooting](troubleshooting.md): look up an error message, a log line, or a state on screen
- [Fix sign-in through an identity provider](identity-provider-problems.md): **Enterprise edition.** Let people in while the provider is down, and what each reason in the log means
- [The status screen](status.md): what each section shows, and what the problem count adds up
- [Processing](processing.md): how messages are read, and what to do with ones that couldn't be
- [The search index](search-index.md): rebuild or delete the index, and what stops it
- [Startup and crash recovery](startup.md): what the server does at each start, and what each `startup failed` cause means

## Reference

- [Commands and options](commands.md): every command, every option, and what the exit codes mean
- [Identity provider settings](identity-provider-settings.md): **Enterprise edition.** Every environment variable, the automatic redirect, and passwords beside the provider
- [Access log records](access-log-records.md): **Enterprise edition.** Every action the access log records, what each outcome means, and the columns of its CSV file
- [The log](logs.md): what each failure category means for you, and the log lines about integrity checks, SMTP, sign-in through a provider, the access log, search, and processing
- [Export file format](export-file.md): what the ZIP file holds, and every field of `manifest.json`
