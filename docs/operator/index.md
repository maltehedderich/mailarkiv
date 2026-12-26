# Operator guide

This guide is for the person who runs MailArkiv on a server. It covers installing it, accounts, bringing mail in, search, exports, deletion, backups, upgrades, the status screen, HTTPS, and the [limits](limits.md). If you have an error message or a log line, start with [Find the cause of a problem](troubleshooting.md).

MailArkiv stores the exact bytes of every message it gets. Mail comes in four ways:

- [Imports](import-files.md) of single `.eml` files in the browser.
- [Archive files](import-archive.md) imported on the server: a whole tar, tar.gz, or ZIP file of `.eml` files.
- [IMAP collection](imap.md) from mailboxes.
- [SMTP](smtp.md), when a mail server sends a copy of every message it handles.

You can [search](search.md) the archive and [preview](messages.md) each message without running code or loading anything from the internet. You can save attachments, download the original bytes, [export](export.md) selected messages as a ZIP file with a manifest, and permanently [delete](delete.md) messages. A trusted [journal report](journal-reports.md) shows as the message inside it.

MailArkiv [backs up](backup.md) the archive to one tar file while it runs, restores that file into a new data directory, and [checks every stored original](integrity.md) on request.

## Install

- [What you need](requirements.md): the system, memory, and disk MailArkiv needs, and the browsers it's tested in
- [Run the container image](container.md): start MailArkiv with Docker Compose, with the first account and the key
- [Run MailArkiv as a Linux service](linux-service.md): install a release without containers, and run it with systemd
- [Build from source](build-from-source.md): build and install a version that has no Linux archive, or your own changes
- [HTTPS and the reverse proxy](https.md): reach MailArkiv from other machines, with settings for nginx
- [Accounts and passwords](accounts.md): create, disable, and enable accounts, and set their passwords
- [The key](key.md): create, back up, and replace the key that encrypts the saved IMAP passwords

## Bring mail in

- [Imports and what a result means](import-files.md): import single `.eml` files in the browser, and what each of the six results means
- [Importing an archive file](import-archive.md): import a tar, tar.gz, or ZIP file of `.eml` files on the server
- [Collect mail over IMAP](imap.md): add a mailbox, how often it's checked, and what each state and problem of a mailbox means
- [Receive mail over SMTP](smtp.md): have a mail server send MailArkiv a copy of every message it handles
- [The certificate for SMTP](smtp-certificate.md): replace the temporary certificate with your own, and renew it
- [Send copies from Postfix](smtp-postfix.md): the Postfix settings, and what changes with a relay in front
- [Send journal reports from Exchange Server](smtp-exchange.md): the connector, the contact, and the journal rule
- [When copies can't be delivered](smtp-outages.md): how long each mail server keeps trying, and what to do after an outage
- [Journal reports](journal-reports.md): when MailArkiv shows the message inside a report, and how to collect reports from a mailbox

## Use the archive

- [Search](search.md): how words and filters match, what search covers, and its limits
- [Messages, the preview, and attachments](messages.md): what the preview blocks, and how to save attachments and originals
- [Exports](export.md): save up to 10,000 messages as one ZIP file, and check it
- [The export file](export-file.md): what the ZIP file holds, and every field of `manifest.json`
- [Deleting messages](delete.md): remove messages for good, see who deleted what, and what deletion leaves behind

## Keep it running

- [Find the cause of a problem](troubleshooting.md): look up an error message, a log line, or a state on screen
- [Upgrade MailArkiv](upgrade.md): move to a newer version, the free space that needs, and how to go back
- [Startup and recovery](startup.md): what the server does at each start, and what each `startup failed` cause means
- [The status screen](status.md): what each section shows, and what the problem count adds up
- [Processing](processing.md): how messages are read, and what to do with ones that couldn't be
- [The search index](search-index.md): rebuild or delete the index, and what stops it
- [Storage](storage.md): what the data directory holds, and which filesystems are safe
- [Back up the archive](backup.md): write the whole archive to one tar file while the server runs
- [Restore a backup](restore.md): unpack a backup into a new data directory, and what to do afterwards
- [Check integrity](integrity.md): compare every stored original with its hash, and act on what the check finds

## Reference

- [The log](logs.md): what each failure category means for you, and the log lines about integrity checks, SMTP, search, and processing
- [Supported size](supported-size.md): the 5,000,000 messages MailArkiv was tested with, and the measurements
- [Limits](limits.md): what MailArkiv doesn't protect, encrypt, or check
