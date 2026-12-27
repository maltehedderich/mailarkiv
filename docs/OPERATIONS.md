# The operator guide has moved

It's now the [MailArkiv documentation](operator/index.md), a set of short pages.

<!-- Released versions link to the next three headings. Don't rename or remove them. -->

## The key

[The IMAP password key](operator/key.md) says how to create, back up, and replace the key that encrypts the saved IMAP passwords. [Collect mail over IMAP](operator/imap.md) says how to add a mailbox.

## Receive mail over SMTP

[Receive mail over SMTP](operator/smtp.md) says how to have a mail server send MailArkiv a copy of every message.

## Startup

[Startup and crash recovery](operator/startup.md#startup) lists what the server does at each start, and what each `startup failed` cause means.

## Everything else

| Section of the old guide               | Now in                                                                                                                            |
| -------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| What you need                          | [System requirements](operator/requirements.md)                                                                                   |
| Run the container image                | [Install with Docker](operator/container.md)                                                                                      |
| Install a release without containers   | [Install on Linux without Docker](operator/linux-service.md#install-a-release-without-containers)                                 |
| Build from source                      | [Build from source](operator/build-from-source.md)                                                                                |
| Set up the server                      | [Install on Linux without Docker](operator/linux-service.md#set-up-the-server), [Startup and crash recovery](operator/startup.md) |
| Accounts and passwords                 | [Accounts and passwords](operator/accounts.md)                                                                                    |
| Imports and what a result means        | [Import single .eml files](operator/import-files.md)                                                                              |
| Importing an archive file              | [Import from another archiver](operator/import-archive.md)                                                                        |
| Processing                             | [Processing](operator/processing.md), [Journal reports](operator/journal-reports.md)                                              |
| Search                                 | [Search](operator/search.md)                                                                                                      |
| Messages, the preview, and attachments | [View messages and attachments](operator/messages.md)                                                                             |
| Exports                                | [Export messages](operator/export.md), [Export file format](operator/export-file.md)                                              |
| Deleting messages                      | [Delete messages](operator/delete.md)                                                                                             |
| The search index                       | [The search index](operator/search-index.md)                                                                                      |
| Supported size                         | [System requirements](operator/requirements.md#supported-size)                                                                    |
| Storage                                | [The data directory](operator/storage.md), [Upgrade MailArkiv](operator/upgrade.md#space-for-an-upgrade)                          |
| Backup and restore                     | [Back up the archive](operator/backup.md), [Restore a backup](operator/restore.md)                                                |
| Recovery                               | [Startup and crash recovery](operator/startup.md#recovery)                                                                        |
| Check integrity                        | [Check integrity](operator/integrity.md)                                                                                          |
| Status screen and log                  | [The status screen](operator/status.md), [The log](operator/logs.md)                                                              |
| HTTPS and the reverse proxy            | [Set up HTTPS](operator/https.md)                                                                                                 |
| Browsers                               | [System requirements](operator/requirements.md#browsers)                                                                          |
| Limits                                 | [Security](operator/security.md)                                                                                                  |
