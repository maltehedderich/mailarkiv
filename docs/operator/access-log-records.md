# Access log records

**Enterprise edition.** This page lists every action that [the access log](access-log.md) records, what each outcome means, what isn't recorded, and the columns of the CSV file. Read it when you aren't sure what a record says, or to write a program that reads the file.

A record holds the time, who acted, the action, its outcome, and the number of the message, mailbox, mail server, or account it was about. It never holds a subject, a file name, an address, or search words. The screen and the CSV file look up account addresses and the names of mailboxes and mail servers when you read them.

## Actions

The first column is the name in the CSV file. The second is what the screen shows, with the message, mailbox, or account in place of the general word.

| `action`                      | On the screen                         | When                                                                                                                  |
| ----------------------------- | ------------------------------------- | --------------------------------------------------------------------------------------------------------------------- |
| `message_open`                | Opened a message                      | Someone opened a message or its history. Opening it again within a minute counts once                                 |
| `original_download`           | Downloaded a message                  | Someone downloaded the original                                                                                       |
| `attachment_download`         | Downloaded an attachment of a message | The record doesn't say which attachment                                                                               |
| `export_download`             | Exported messages                     | The browser fetched the ZIP file. It names every selected message, also those [left out](export-file.md) of the file  |
| `search`                      | Searched the archive                  | Each page of results, and **Select all** on them. Search words aren't recorded                                        |
| `message_import`              | Imported a file                       | Someone imported a file in the browser. It names the message once that is stored                                      |
| `message_delete`              | Deleted messages                      | Someone confirmed a deletion, of one message or a selection                                                           |
| `processing_retry`            | Retried processing of messages        | On Processing problems                                                                                                |
| `sign_in_password`            | Signed in with a password             |                                                                                                                       |
| `sign_in_provider`            | Signed in through a provider          |                                                                                                                       |
| `sign_out`                    | Signed out                            | Someone chose **Sign out**. A session that ends by itself leaves no record                                            |
| `account_create`              | Created an account                    | An [account command](accounts.md#use-the-account-commands), or the person who set up the first account in the browser |
| `account_set_password`        | Set the password of an account        | An account command                                                                                                    |
| `account_disable`             | Disabled an account                   | An account command                                                                                                    |
| `account_enable`              | Enabled an account                    | An account command                                                                                                    |
| `account_blocked`             | 10 wrong passwords blocked an account | Only for an address that has an account                                                                               |
| `imap_source_add`             | Added a mailbox                       |                                                                                                                       |
| `imap_source_edit`            | Changed a mailbox                     | The record doesn't say what was changed                                                                               |
| `imap_source_pause`           | Paused a mailbox                      |                                                                                                                       |
| `imap_source_resume`          | Resumed a mailbox                     |                                                                                                                       |
| `imap_source_sync`            | Started a sync of a mailbox           | Someone pressed **Sync now**. Syncs that MailArkiv starts itself aren't recorded                                        |
| `imap_source_remove`          | Removed a mailbox                     |                                                                                                                       |
| `imap_source_sign_in`         | Signed in at Google for a mailbox     | A sign-in at Google came back to MailArkiv. It names the mailbox only if that was connected again (after 2026.12.10)  |
| `oauth_client_save`           | Saved the Google client               | The record doesn't say what was changed (after 2026.12.10)                                                            |
| `smtp_source_add`             | Added a mail server                   |                                                                                                                       |
| `smtp_source_edit`            | Changed a mail server                 | The record doesn't say what was changed                                                                               |
| `smtp_source_replace_address` | Replaced the address of a mail server |                                                                                                                       |
| `smtp_source_remove`          | Removed a mail server                 |                                                                                                                       |
| `access_log_open`             | Opened the access log                 | Turning its pages within a minute counts once                                                                         |
| `access_log_download`         | Downloaded the access log             |                                                                                                                       |
| `recording_on`                | Recording turned on                   | The server started with the access log on, and it was off before                                                      |
| `recording_off`               | Recording turned off                  | The server started with the access log off, and it was on before                                                      |
| `integrity_check_start`       | Started an integrity check            |                                                                                                                       |
| `search_rebuild_start`        | Started an index rebuild              |                                                                                                                       |

## Who acted

| `actor`  | On the screen         | Who it is                                                                                                  |
| -------- | --------------------- | ---------------------------------------------------------------------------------------------------------- |
| `person` | The account's address | Whoever was signed in with that account                                                                    |
| `host`   | Command on the server | Whoever ran an account command. MailArkiv can't tell who, so look in the server's own logs, such as sudo's |
| `server` | MailArkiv             | MailArkiv itself                                                                                           |

## Outcomes

| `outcome` | On the screen | What it means                                                                                                          |
| --------- | ------------- | ---------------------------------------------------------------------------------------------------------------------- |
| `done`    | Done          | It worked                                                                                                              |
| `refused` | Refused       | MailArkiv said no, for example because the message isn't in the archive any more or an export was using it             |
| `failed`  | Failed        | Something went wrong in MailArkiv. The server log has the reason                                                       |
| `cut`     | Cut off       | The connection ended before everything had arrived. Treat what it was about as seen                                    |
| `unknown` | Unknown       | It was still going on when you opened the page, or the server stopped before it ended. Treat what it was about as seen |

A deletion is `done` once MailArkiv has accepted it. [Progress](delete.md#progress) says what happens after that.

## What isn't recorded

- **Message lists.** The lists of messages and of processing problems show senders and subjects without a record. So do the results of a search, whose record doesn't say which messages it found.
- **The status screen,** the pages of mailboxes and mail servers, and connection tests.
- **A single wrong password.** Strangers could fill the log with them.
- **Mail that arrives by itself,** over IMAP or SMTP.
- **Other commands on the server,** such as `import`, `backup`, and `restore`, and anyone who reads the files directly.
- **IP addresses.**

## Columns of the CSV file

The file is `mailarkiv-access-log.csv`, in UTF-8 with a byte order mark and commas. The first line has the names of the columns. The newest record comes first.

| Column                | What it holds                                                                                               |
| --------------------- | ----------------------------------------------------------------------------------------------------------- |
| `record_id`           | The record's number. MailArkiv never uses a number twice                                                    |
| `recorded_at_utc`     | When it began, in UTC, such as `2027-01-04 08:00:00`                                                        |
| `actor`               | `person`, `host`, or `server`                                                                               |
| `account_email`       | The person's address, or empty if no person acted                                                           |
| `action`              | A name from [Actions](#actions)                                                                             |
| `outcome`             | A name from [Outcomes](#outcomes)                                                                           |
| `message_id`          | The message's number, as in a link such as `/?open=17`, or empty. A record about several has a row for each |
| `messages`            | How many messages the record is about                                                                       |
| `about_account_email` | The account that was created, changed, or blocked                                                           |
| `source_type`         | `imap` or `smtp`                                                                                            |
| `source_id`           | The number of the mailbox or mail server                                                                    |
| `source_name`         | Its name now, or the last one it had. Empty if there was never one with that number                         |

- With a filter by message, the file has only that message's rows. `messages` still says how many the action was about.
- An address or name that starts with `=`, `+`, `-`, `@`, or a tab has an apostrophe in front, so that a spreadsheet doesn't run it as a formula.
- If the download breaks off, the browser reports it as failed. Don't use what it saved.
