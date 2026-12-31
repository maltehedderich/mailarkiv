# The log

The log says what MailArkiv did and what went wrong. This page lists its lines, and the next step for each failure `category`. Read it when you have a line to explain, or to choose lines for an alert.

Read the log with `docker compose logs mailarkiv` or `journalctl -u mailarkiv`. It has no mail addresses, subjects, or other [content](#what-the-log-leaves-out).

## Failures

The log is JSON lines on stderr, one object per event, with `time`, `level`, and `msg`. Failures have `"msg":"failure"` and a `category`:

| `category`                | Next step                                                                                              |
| ------------------------- | ------------------------------------------------------------------------------------------------------ |
| `storage_full`            | Free disk space, then import the file again                                                            |
| `storage_write_failed`    | Fix the storage location, such as its permissions, then import the file again                          |
| `catalog_write_failed`    | Import the same file again. If this repeats, check the rest of the log                                 |
| `stored_original_missing` | Import the original again, or delete the message. See [Check integrity](integrity.md)                  |
| `stored_original_damaged` | Import the original again, or delete the message. See [Check integrity](integrity.md)                  |
| `temp_file_not_removed`   | Check the permissions on `tmp/`. The file is harmless, and recovery tries again at the next start      |
| `message_too_large`       | Keep the message in its mailbox. See [Collect mail over IMAP](imap.md#the-rest-of-the-mailbox-goes-on) |
| `message_removed`         | None. See [Collect mail over IMAP](imap.md#the-rest-of-the-mailbox-goes-on)                            |

Where they apply, entries carry `message_id` and `content_hash`. Recovery logs `recovery finished` with its counts and `duration_ms`, and one `unreferenced original` line for each.

Failed syncs have [their own lines](imap.md#in-the-log).

## Integrity checks

An integrity check logs:

| `level`       | `msg`                      | Fields                                                                                                                                                    | When                                                                         |
| ------------- | -------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------- |
| INFO          | `integrity check started`  | `total`                                                                                                                                                   | Someone started a check                                                      |
| INFO          | `integrity check finished` | `missing_original`, `damaged_original`, `unreferenced_original`, `catalog_damaged`, `duration_ms`, and `omitted_findings` when there were more than 1,000 | It ended, with exact counts                                                  |
| ERROR or WARN | `integrity finding`        | `category`. For an original also `content_hash` and `size`, and for a message's original `message_id` and `captured_at`                                   | Once for each of the first 1,000 findings. WARN for an unreferenced original |
| ERROR         | `integrity check stopped`  | `cause`: `permission_denied`, `storage_unreadable`, or `storage_error`                                                                                    | It couldn't read the catalog or the stored originals                         |

A check that a shutdown cuts short logs no end and reports nothing.

## Search and the index

Search and index failures have `"msg":"search failure"`, a `category`, and the internal IDs and closed causes in the third column. Each repeat logs its own line.

| `category`                      | What happened                                                                                                                                                                        | Next step                                                                                   |
| ------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------- |
| `search_process_stopped`        | The search process exited or crashed. `exit_status` or `signal`                                                                                                                      | None if it passes. If it repeats, check the rest of the log                                 |
| `search_process_did_not_start`  | It couldn't be started. `cause` is `missing`, `not_executable`, or `bad_hello`, the last when it gave no valid first answer within 10 seconds, as a program from another build would | Install `mailarkiv-search` from the same build beside `mailarkiv`                           |
| `search_process_did_not_answer` | A call passed its time limit. `operation` names it. Indexing sends the batch again                                                                                                   | If it repeats, check the rest of the log and the host's free memory                         |
| `index_write_failed`            | A batch couldn't be saved. `generation_id`, `first_message_id`, `last_message_id`, and `cause`: `no_space`, `permission_denied`, or `other`                                          | Fix the index location, such as its permissions. The batch is sent again with growing waits |
| `index_maintenance_failed`      | Merging index files failed. `generation_id`                                                                                                                                          | If search shows Needs rebuild, start a rebuild                                              |
| `index_needs_rebuild`           | The index was marked Needs rebuild. `cause`: `search_process_stopped`, `index_maintenance_failed`, or `index_damaged`                                                                | Start a rebuild on the status screen                                                        |
| `low_disk_space`                | Free space where the index lives fell below 2 GiB. `free_bytes`                                                                                                                      | Free disk space                                                                             |
| `rebuild_failed`                | A rebuild stopped with an error other than low disk space or a restart. `rebuild_id`, `generation_id`. The old index keeps answering                                                 | Start the rebuild again. If it repeats, check the rest of the log                           |

## SMTP intake

SMTP intake logs:

| `level` | `msg`                          | Fields                                                                                                                                                                                                                                               | When                                                                                 |
| ------- | ------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------ |
| INFO    | `smtp listening`               | `addr`, and `certificate`: `files` or `temporary`                                                                                                                                                                                                    | The SMTP port is open                                                                |
| WARN    | `delivery refused`             | `reason`: `unknown_address`, `network_not_allowed`, `no_encryption`, `tls_failed`, `interrupted`, `too_large`, `empty`, `too_many_connections`, or `unreadable_command`. `source_id` when it's known, and `error` for `tls_failed` and `interrupted` | Each refused delivery. The last four reasons are only in the log                     |
| ERROR   | `delivery not stored`          | `category`: `storage_full`, `storage_write_failed`, or `catalog_write_failed`, and `error`                                                                                                                                                           | A message arrived and couldn't be stored. The mail server tries again                |
| ERROR   | `certificate not loaded`       | `error`                                                                                                                                                                                                                                              | Your certificate's files changed and can't be used. Once for each change             |
| ERROR   | `smtp connection not accepted` | `error`                                                                                                                                                                                                                                              | The system couldn't hand over a new connection, for example with too many files open |

A connection from a network that no source allows has no log line. The status screen counts it.

## Sign-in through an identity provider

**Enterprise edition.** The server also logs:

| `level`       | `msg`                      | Fields                                                                                                                                                                                               | When                                                                                                                                                                                                    |
| ------------- | -------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| INFO          | `license`                  | `state`: `none`, or `valid` with `id` and `expires`                                                                                                                                                  | At start                                                                                                                                                                                                |
| WARN          | `license`                  | `state`: `expiring` or `expired`, with `id` and `expires`, and for `expiring` also `days_left`                                                                                                       | At start, and once a day from 30 days before the last day                                                                                                                                               |
| ERROR         | `license`                  | `state`: `rejected`, with `error` and `reason`: `missing`, `unreadable`, `invalid`, or `no_public_key`                                                                                               | At start. See [Put the new license in place](enterprise-license.md#put-the-new-license-in-place)                                                                                                        |
| INFO or WARN  | `provider sign-in`         | `state` and `passwords`, each `on` or `off`. While `state` is `off` also `reason`: `license_none`, `license_expired`, or `license_rejected`                                                          | At start when a provider is connected, and when the license changes it. With both `off`, nobody can sign in                                                                                             |
| INFO          | `provider sign-in started` | None                                                                                                                                                                                                 | Each time MailArkiv sends someone to the provider. No other line follows when the sign-in works, or when [the provider stops the person](identity-provider-problems.md#when-the-provider-stops-someone) |
| WARN or ERROR | `provider sign-in failed`  | `reason`: see [Why a provider sign-in failed](identity-provider-problems.md#why-a-provider-sign-in-failed). `provider_code` when the provider sent a standard error code, and `error` for `internal` | Each sign-in through the provider that MailArkiv refused or that didn't finish                                                                                                                          |

## The access log

**Enterprise edition.** Who opened or searched what isn't in this log but in [the access log](access-log.md), which people read in the browser. This log has only lines about the access log itself:

| `level`      | `msg`                            | Fields                                                                                     | When                                                                                                                                      |
| ------------ | -------------------------------- | ------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------- |
| INFO or WARN | `access log`                     | `state`: `on`, `closed`, or `off`. `days` unless it's `off`, and `reason` unless it's `on` | At start when `MAILARKIV_ACCESS_LOG_DAYS` is set, and when the license ends. See [Turn it on](access-log.md#turn-it-on)                   |
| ERROR        | `request failed`                 | `route` and `error`                                                                        | Among other failures, each request that MailArkiv [refused because it couldn't record it](access-log.md#when-mailarkiv-refuses-a-request) |
| ERROR        | `access record not saved`        | `route` and `error`                                                                        | MailArkiv did what was asked, but its record is missing, has no outcome, or doesn't name what was imported or added                       |
| ERROR        | `old access records not removed` | `error`                                                                                    | Records that are too old couldn't be removed. MailArkiv tries again in an hour                                                            |

## Other lines about search and processing

| `level` | `msg`                           | Fields                                    | When                                                                    |
| ------- | ------------------------------- | ----------------------------------------- | ----------------------------------------------------------------------- |
| INFO    | `search process started`        | `restarts`                                | Each start of the search process                                        |
| INFO    | `search state`                  | `state`, `indexing`                       | Each change of the search or indexing state                             |
| INFO    | `rebuild started`               | `rebuild_id`, `generation_id`             | An administrator started a rebuild                                      |
| INFO    | `rebuild finished`              | `rebuild_id`, `generation_id`, `messages` | The new index replaced the old one                                      |
| WARN    | `search process log`            | `log_level`, `target`                     | The search process reported a warning or error, without its text        |
| ERROR   | `search process panic`          | `location`                                | The search process panicked, at that source file and line               |
| WARN    | `search process output ignored` | `lines`                                   | It wrote other lines to its standard error, which aren't logged         |
| ERROR   | `processing_worker_stopped`     | `message_id`, `exit`                      | A parse worker died or passed 60 seconds                                |
| WARN    | `processing skipped`            | `message_id`, `category`                  | A stored original was missing or damaged. Its failure is logged as well |
| WARN    | `reread skipped`                | `message_id`, `category`                  | A worker stopped on a message read again. Its earlier result stays      |

## What the log leaves out

Neither the log nor the status screen contains subjects, mail addresses, the secret addresses of SMTP sources, names, message text, attachment or file names, search words or filters, passwords, the setup code, session tokens, account addresses, or the user IDs, tokens, and client secret of an identity provider or of Google. That includes anything the search process reports: it sends only closed codes and source locations. Processing results and problems aren't logged. Attempts to sign in with a password, successful sign-ins, and successful requests aren't logged. The enterprise edition can record those requests and sign-ins in [the access log](access-log.md).
