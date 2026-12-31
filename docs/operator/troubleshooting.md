# Troubleshooting

Look up an error message, a log line, or a state on screen, and go to the page with the fix. Messages are quoted exactly, so you can search this page for the words you see.

## The server doesn't start

The log has a line with `"msg":"startup failed"`, a `cause`, and usually an `error`. Read it with `docker compose logs mailarkiv` or `journalctl -u mailarkiv`.

| What you see                                                                           | What it means                                                                 | The fix                                                                                                  |
| -------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------- |
| `"cause":"lock"` or `"cause":"storage"`, with `permission denied`, in the container    | The directory mounted at `/data` doesn't belong to user 65532                 | "Directories instead of volumes" in [Install with Docker](container.md)                                  |
| `"cause":"lock"` or `"cause":"storage"`, with `permission denied`, as a Linux service  | The data directory doesn't belong to the server's user                        | [Set up the server](linux-service.md#set-up-the-server)                                                  |
| `"cause":"storage"` and `holds an unfinished restore`                                  | A restore into this directory stopped partway                                 | [An unfinished restore](restore.md#an-unfinished-restore)                                                |
| `"cause":"storage"` with another `error`                                               | The data directory can't be created, written, or read                         | [Startup](startup.md#startup), [The data directory](storage.md)                                          |
| `"cause":"catalog"` and `the catalog is newer than this binary`                        | A newer version has updated the catalog                                       | [Go back to the previous version](upgrade.md#go-back-to-the-previous-version)                            |
| `"cause":"catalog"` at the first start after an upgrade, with a full disk              | The catalog's update ran out of space                                         | [Space for an upgrade](upgrade.md#space-for-an-upgrade)                                                  |
| `"cause":"catalog"` with another `error`                                               | The catalog can't be opened, and may be damaged                               | [Restore a backup](restore.md)                                                                           |
| `"cause":"lock"` and `another server may hold`                                         | Another MailArkiv server uses this data directory                             | [Startup](startup.md#startup)                                                                            |
| `"cause":"port"`                                                                       | The address in `--listen` is taken or not valid                               | [Changing the service](linux-service.md#changing-the-service)                                            |
| `"cause":"smtp_port"`                                                                  | The address in `--smtp-listen` is taken, not valid, or not allowed            | [Turn intake on](smtp.md#turn-intake-on)                                                                 |
| `"cause":"smtp_certificate"`                                                           | Your certificate's files can't be used                                        | [Use your own SMTP certificate](smtp-certificate.md)                                                     |
| `"cause":"key"` with `reason` `missing`, `unreadable`, `invalid`, or `inside_data_dir` | The key file can't be used                                                    | [The IMAP password key](key.md), and for its owner in the container, [Install with Docker](container.md) |
| `"cause":"setup_code"`                                                                 | `MAILARKIV_SETUP_CODE` is set and empty                                       | [Set a setup code](accounts.md#set-a-setup-code)                                                         |
| `"cause":"sign_in"`                                                                    | A setting for the identity provider is missing or wrong, and `error` names it | [Identity provider settings](identity-provider-settings.md)                                              |
| `"cause":"access_log"`                                                                 | `MAILARKIV_ACCESS_LOG_DAYS` is wrong, and `error` says which values it takes  | [Turn on the access log](access-log.md#turn-it-on)                                                       |
| `"cause":"workers"`                                                                    | The processes that read mail couldn't be started                              | [Startup](startup.md#startup)                                                                            |
| `status=217/USER` from systemd                                                         | The `mailarkiv` user is missing                                               | [Set up the server](linux-service.md#set-up-the-server)                                                  |
| `status=226/NAMESPACE` from systemd                                                    | `/var/lib/mailarkiv` is missing                                               | [Set up the server](linux-service.md#set-up-the-server)                                                  |

## Signing in

| What you see                                                           | What it means                                                      | The fix                                                                                             |
| ---------------------------------------------------------------------- | ------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------- |
| "This address uses plain HTTP, so the browser won't keep the sign-in." | MailArkiv needs HTTPS at every address except `localhost`          | [Set up HTTPS](https.md)                                                                            |
| Safari returns to the sign-in page on `localhost`                      | Safari may refuse the session cookie over plain HTTP               | [Browsers](requirements.md#browsers)                                                                |
| The sign-in page on a new archive, where you expected setup            | Setup is closed, usually because the archive has an account        | [Create the first account](accounts.md#create-the-first-account)                                    |
| "This archive already has an account, so none was created here."       | Someone created one after you opened the page                      | [Create the first account](accounts.md#create-the-first-account)                                    |
| "That setup code isn't right."                                         | The code isn't the one in `MAILARKIV_SETUP_CODE`                   | [Set a setup code](accounts.md#set-a-setup-code)                                                    |
| "Too many wrong setup codes."                                          | 10 wrong codes within 15 minutes blocked setup                     | [Set a setup code](accounts.md#set-a-setup-code)                                                    |
| "Too many failed sign-ins for this address."                           | 10 failed tries within 15 minutes blocked the address              | [Accounts and passwords](accounts.md)                                                               |
| "That email address and password don't match."                         | One of them is wrong, or the account is disabled                   | [Accounts and passwords](accounts.md)                                                               |
| "Your session ended. Sign in again to continue."                       | 12 hours passed, or the password was set or the account disabled   | [Accounts and passwords](accounts.md)                                                               |
| **Not imported** or **Session ended** in a notification                | The session ended before MailArkiv answered (after 2026.12.10)     | Import the file again, or check what you did last and repeat it if needed                           |
| "but MailArkiv didn't accept it." after a sign-in at the provider      | MailArkiv refused the person, and the log has the `reason`         | [Why a provider sign-in failed](identity-provider-problems.md#why-a-provider-sign-in-failed)        |
| The provider refuses the person on its own page                        | The provider stopped them, so MailArkiv's log has no reason        | [When the provider stops someone](identity-provider-problems.md#when-the-provider-stops-someone)    |
| "but this browser didn't keep the sign-in."                            | The browser blocks MailArkiv's cookies                             | Allow cookies for MailArkiv's address, and sign in again                                            |
| "didn't finish. Try again. If this repeats, check the server log."     | The sign-in took too long, was interrupted, or failed a check      | [Why a provider sign-in failed](identity-provider-problems.md#why-a-provider-sign-in-failed)        |
| "MailArkiv couldn't reach" and the provider's name                     | The provider is down, or the server can't connect to it            | [Let people in](identity-provider-problems.md#let-people-in-when-the-provider-or-the-license-fails) |
| "Password sign-in is off on this server."                              | An identity provider is connected, and passwords are off beside it | [Passwords beside the provider](identity-provider-settings.md#passwords-beside-the-provider)        |
| "Nobody can sign in right now."                                        | The license isn't valid, and passwords are off                     | [Let people in](identity-provider-problems.md#let-people-in-when-the-provider-or-the-license-fails) |
| "Nobody can sign in through the provider." under **License**           | The license has expired, or its file can't be used                 | [Renew the enterprise license](enterprise-license.md)                                               |

## The access log

| What you see                                                       | What it means                                                         | The fix                                                                            |
| ------------------------------------------------------------------ | --------------------------------------------------------------------- | ---------------------------------------------------------------------------------- |
| "couldn't record", as in "MailArkiv couldn't record the download." | MailArkiv refused the request, because it couldn't save its record    | [When MailArkiv refuses a request](access-log.md#when-mailarkiv-refuses-a-request) |
| "The access log is closed, because the license has ended."         | MailArkiv still records, but nobody can read the log                  | [When the license ends](access-log.md#when-the-license-ends)                       |
| "This server doesn't keep an access log."                          | It's the public edition, or the access log is off                     | [Turn it on](access-log.md#turn-it-on)                                             |
| `access record not saved` in the log                               | MailArkiv did what was asked, but its record is missing or incomplete | [The access log's own lines](logs.md#the-access-log)                               |

## Commands

| What you see                                                                    | What it means                                                          | The fix                                                   |
| ------------------------------------------------------------------------------- | ---------------------------------------------------------------------- | --------------------------------------------------------- |
| "Run this as the user that owns the data directory."                            | You ran the command as root or as another user                         | [Accounts and passwords](accounts.md)                     |
| "That data directory holds no archive."                                         | The path after `--data-dir` is wrong                                   | [Import from another archiver](import-archive.md)         |
| "That data directory holds an unfinished restore. Remove it and restore again." | A restore into this directory stopped partway                          | [An unfinished restore](restore.md#an-unfinished-restore) |
| A list of all commands that starts with `Usage:`, and exit code 2               | An option is wrong, missing, or after the email address, path, or file | [Run a command](commands.md#run-a-command)                |
| Exit code 3 from `backup`                                                       | The backup is usable, but it lacks some originals                      | [Exit codes of a backup](backup.md#exit-codes)            |
| Exit code 3 from `import`                                                       | The import finished and rejected at least one entry                    | [The report](import-archive.md#the-report)                |
| "The import stopped:" and a reason                                              | The import couldn't go on. What it stored before stays                 | [When it stops](import-archive.md#when-it-stops)          |
| "That isn't a MailArkiv backup."                                                | The file is something else, or it's still compressed                   | [Restore a backup](restore.md)                            |

## Imports in the browser

| What you see                                               | What it means                                                     | The fix                                     |
| ---------------------------------------------------------- | ----------------------------------------------------------------- | ------------------------------------------- |
| **Failed**, "The reverse proxy's upload limit refused it." | The proxy accepts only smaller uploads                            | [nginx](https.md#nginx)                     |
| **Failed** with another reason                             | MailArkiv couldn't store the file                                 | [Failures in the log](logs.md#failures)     |
| **Unconfirmed**                                            | The browser got no answer, so the file may or may not be archived | [Import single .eml files](import-files.md) |
| **Refused**                                                | The file is empty, too large, or not a mail                       | [Import single .eml files](import-files.md) |

## IMAP sources

The problem shows on the source's page and on the status screen.

| What you see                                                                                           | What it means                                                                                                          | The fix                                                                            |
| ------------------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------- |
| "Collection needs the server's key, and the server started without one."                               | No mailbox is collected, and none can be added                                                                         | [The IMAP password key](key.md)                                                    |
| **Needs attention**, **Sign-in rejected**, `sign_in_rejected`                                          | The mail server refused the user name or password                                                                      | [Stops until you act](imap.md#mailarkiv-stops-until-you-act)                       |
| **Needs attention**, **Stored sign-in can't be read**, `password_unreadable`                           | The key is missing or not the one the sign-in was saved with. Releases up to 2026.12.10 say **Password can't be read** | [Stops until you act](imap.md#mailarkiv-stops-until-you-act)                       |
| **Daily limit reached**, `daily limit reached`                                                         | MailArkiv stopped before Google suspends the account, and goes on by itself                                            | [The daily limit](google-mailboxes.md#the-daily-limit)                             |
| **Needs attention** on a Google mailbox, and `invalid_grant` or `invalid_client` as the server's reply | Google ended the access, or doesn't accept the client                                                                  | [Connect a mailbox again](google-mailboxes.md#connect-a-mailbox-again)             |
| "Google won't accept this address.", or an error on Google's own page                                  | The OAuth client doesn't fit MailArkiv's address or the account                                                        | [When the sign-in doesn't work](google-mailboxes.md#when-the-sign-in-doesnt-work)  |
| "Google sent you back without access to a mailbox." or "This sign-in at Google is over."               | The sign-in at Google wasn't finished                                                                                  | [When the sign-in doesn't work](google-mailboxes.md#when-the-sign-in-doesnt-work)  |
| **Server not reachable**, `server_not_reachable`                                                       | MailArkiv can't connect to the mail server                                                                             | [Tries the sync again](imap.md#mailarkiv-tries-the-sync-again)                     |
| **Secure connection failed**, `secure_connection_failed`                                               | Often a certificate from an authority of your own                                                                      | [Trust another certificate authority](imap.md#trust-another-certificate-authority) |
| **Timed out**, `timed_out`                                                                             | The mail server didn't answer in time                                                                                  | [Tries the sync again](imap.md#mailarkiv-tries-the-sync-again)                     |
| **Server error**, `server_error`                                                                       | The mail server answered with an error                                                                                 | [Tries the sync again](imap.md#mailarkiv-tries-the-sync-again)                     |
| **Storage full**, **Storage write failed**, or **Catalog write failed**                                | MailArkiv couldn't store a message                                                                                     | [Tries the sync again](imap.md#mailarkiv-tries-the-sync-again)                     |
| **Folder unavailable**, `folder_unavailable`                                                           | A chosen folder was renamed or deleted, or can't be opened                                                             | [The rest goes on](imap.md#the-rest-of-the-mailbox-goes-on)                        |
| **Message unavailable**, `message_unavailable`                                                         | The mail server didn't return one message                                                                              | [The rest goes on](imap.md#the-rest-of-the-mailbox-goes-on)                        |
| **Message too large**, `message_too_large`                                                             | A message is over 150,000,000 bytes                                                                                    | [The rest goes on](imap.md#the-rest-of-the-mailbox-goes-on)                        |
| **Removed before it was archived**, `message_removed`                                                  | A message was deleted before MailArkiv got it                                                                          | [The rest goes on](imap.md#the-rest-of-the-mailbox-goes-on)                        |
| "Renumbered by the server"                                                                             | MailArkiv collected the folder again                                                                                   | [What a sync does](imap.md#what-a-sync-does)                                       |

## SMTP

The first rows are answers that a mail server logs. The names in bold are on the status screen, and the words after them are the `reason` in MailArkiv's log.

| What you see                                                                                          | What it means                                                                                    | The fix                                                                                                                                         |
| ----------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| `451 4.7.0 Encryption is required. Use STARTTLS.`, **No encryption**, `no_encryption`                 | The mail server delivers without encryption                                                      | [Encryption in Postfix](smtp-postfix.md), [Exchange Server](smtp-exchange.md), [Microsoft 365](smtp-microsoft-365.md#check-that-reports-arrive) |
| `421 4.7.1 Not accepted from this network. Try again later.`                                          | No source allows the address that the connection comes from                                      | [Add the mail server](smtp.md#add-the-mail-server), [Real addresses in a container](smtp.md#real-addresses-in-a-container)                      |
| `451 4.7.1 Address not accepted. Try again later.` and **Network not allowed**, `network_not_allowed` | The source with this address doesn't allow the mail server's network                             | [Add the mail server](smtp.md#add-the-mail-server)                                                                                              |
| `451 4.7.1 Address not accepted. Try again later.` and **Unknown address**, `unknown_address`         | No source has this address, perhaps because it was replaced                                      | [Changing the address](smtp.md#changing-the-address)                                                                                            |
| `552 5.3.4 The message is too large.`, `too_large`                                                    | The message is over 150,000,000 bytes, and the mail server gives up on it                        | "Large messages" in [Connect Postfix](smtp-postfix.md)                                                                                          |
| `Server certificate not verified` in Postfix's queue                                                  | Postfix checks MailArkiv's certificate and doesn't trust it                                      | "Checking the certificate" in [Connect Postfix](smtp-postfix.md)                                                                                |
| **Encryption failed**, `tls_failed`                                                                   | The two servers couldn't agree on an encrypted connection                                        | [Use your own SMTP certificate](smtp-certificate.md), [Microsoft 365](smtp-microsoft-365.md#check-that-reports-arrive)                          |
| **Delivery interrupted**, `interrupted`                                                               | The connection ended before the whole message had arrived                                        | [Avoid losing mail in an outage](smtp-outages.md)                                                                                               |
| **No delivery yet**                                                                                   | The source waits for its first delivery. Releases up to 2026.12.10 say **Nothing delivered yet** | [Wait for the first delivery](smtp.md#wait-for-the-first-delivery)                                                                              |
| **Quiet**                                                                                             | A source had no delivery for 24 hours                                                            | [Avoid losing mail in an outage](smtp-outages.md)                                                                                               |
| **Certificate not loaded**, `certificate not loaded`                                                  | Your certificate's files changed and can't be used                                               | [Use your own SMTP certificate](smtp-certificate.md)                                                                                            |
| **Certificate expires soon** or **Certificate expired**                                               | Your certificate wasn't renewed, or the new files didn't reach MailArkiv                         | [Use your own SMTP certificate](smtp-certificate.md)                                                                                            |
| "SMTP intake is off, because the server started without an SMTP listen address."                      | No mail server can deliver                                                                       | [Turn intake on](smtp.md#turn-intake-on)                                                                                                        |

## Search

| What you see                                      | What it means                                                    | The fix                                                                    |
| ------------------------------------------------- | ---------------------------------------------------------------- | -------------------------------------------------------------------------- |
| **Unavailable**                                   | The search process isn't running. The rest of MailArkiv works    | [The search process](search-index.md#the-search-process)                   |
| **Unavailable** and "Search process didn't start" | `mailarkiv-search` is missing, or it's from another build        | [Install a release](linux-service.md#install-a-release-without-containers) |
| **Needs rebuild**                                 | The index is damaged or failed repeatedly                        | [Needs rebuild](search-index.md#needs-rebuild)                             |
| **Paused**                                        | Less than 2 GiB is free where the index lives                    | [Low disk space](search-index.md#low-disk-space)                           |
| "A rebuild needs", then two sizes                 | There isn't room for a second index beside the current one       | [Rebuild](search-index.md#rebuild)                                         |
| "This search took too long."                      | The search passed its limit of 10 seconds                        | [Limits of search](search.md#limits)                                       |
| `Search is removing deleted messages.`            | A deletion is still being cleaned up                             | [Progress of a deletion](delete.md#progress)                               |
| A message is missing from the results             | It isn't read or indexed yet, couldn't be read, or doesn't match | [Processing](processing.md), [Search](search.md)                           |

## Originals

| What you see                      | What it means                                            | The fix                         |
| --------------------------------- | -------------------------------------------------------- | ------------------------------- |
| **Missing original**              | A message's stored file is gone                          | [Check integrity](integrity.md) |
| **Damaged original**              | A stored file can't be read or has changed               | [Check integrity](integrity.md) |
| **Unreferenced original**         | No message uses this stored file. It's harmless          | [Check integrity](integrity.md) |
| **Catalog damaged**               | The catalog can't be read in full or contradicts itself  | [Check integrity](integrity.md) |
| "This message wasn't downloaded." | The original failed its check, or the download broke off | [Check integrity](integrity.md) |

## The log

Each value of `category`. The status screen shows most of them by name, such as **Storage full**.

| What you see                           | What it means                                           | The fix                                                                    |
| -------------------------------------- | ------------------------------------------------------- | -------------------------------------------------------------------------- |
| `storage_full`                         | The disk that holds the archive is full                 | [Failures](logs.md#failures)                                               |
| `storage_write_failed`                 | MailArkiv couldn't write to the data directory          | [Failures](logs.md#failures)                                               |
| `catalog_write_failed`                 | MailArkiv couldn't write to the catalog                 | [Failures](logs.md#failures)                                               |
| `stored_original_missing`              | A message's stored file is gone                         | [Check integrity](integrity.md)                                            |
| `stored_original_damaged`              | A stored file can't be read or has changed              | [Check integrity](integrity.md)                                            |
| `unreferenced_original`                | No message uses this stored file. It's harmless         | [Check integrity](integrity.md)                                            |
| `catalog_damaged`                      | The catalog can't be read in full or contradicts itself | [Check integrity](integrity.md)                                            |
| `temp_file_not_removed`                | A leftover file stays in `tmp/`. It's harmless          | [Failures](logs.md#failures)                                               |
| `message_too_large`, `message_removed` | A message in a mailbox won't be archived                | [The rest goes on](imap.md#the-rest-of-the-mailbox-goes-on)                |
| `search_process_stopped`               | The search process ended or crashed                     | [Search and the index](logs.md#search-and-the-index)                       |
| `search_process_did_not_start`         | The search process couldn't be started                  | [Install a release](linux-service.md#install-a-release-without-containers) |
| `search_process_did_not_answer`        | The search process took too long                        | [Search and the index](logs.md#search-and-the-index)                       |
| `index_write_failed`                   | New messages couldn't be saved to the index             | [Search and the index](logs.md#search-and-the-index)                       |
| `index_maintenance_failed`             | Merging the index's files failed                        | [Needs rebuild](search-index.md#needs-rebuild)                             |
| `index_needs_rebuild`                  | The index is damaged or failed repeatedly               | [Needs rebuild](search-index.md#needs-rebuild)                             |
| `low_disk_space`                       | Less than 2 GiB is free where the index lives           | [Low disk space](search-index.md#low-disk-space)                           |
| `rebuild_failed`                       | A rebuild stopped. The old index still answers          | [Search and the index](logs.md#search-and-the-index)                       |

## Ask a question or report a bug

If this documentation doesn't have the answer, ask in [Q&A](https://github.com/maltehedderich/mailarkiv/discussions/categories/q-a) on GitHub. If MailArkiv does something wrong, open an [issue](https://github.com/maltehedderich/mailarkiv/issues). You need a GitHub account for both, and everyone can read what you write.

Say how you installed MailArkiv, what you did, what you expected, and what happened instead. Add the error message or the log line, and the version, which the log names in the line with `"msg":"listening"`.

Leave out real mail, mail addresses, and passwords. MailArkiv's log [has none of them](logs.md#what-the-log-leaves-out), but a mail server's log usually names senders and recipients.

Report a security problem [privately](https://github.com/maltehedderich/mailarkiv/security/advisories/new) instead.
