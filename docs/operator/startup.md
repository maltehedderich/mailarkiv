# Startup and crash recovery

This page lists what the server does each time it starts, and how it recovers after a crash. Read it when the server doesn't start: the log then has a `startup failed` line with a `cause`, and each cause is explained here.

## Startup

At each start, `serve`:

1. Creates the data directory if it's missing, readable only by its user.
2. Takes the lock on `<data-dir>/lock`, so a second server on the same directory refuses to start.
3. Checks that it can write to `tmp/` and `blobs/`.
4. Opens the catalog and updates its tables.
5. Runs recovery. See [Recovery](#recovery).
6. Creates `index/` if it's missing, and removes any index directory the catalog doesn't name.
7. Starts the parse workers. See [Processing](processing.md).
8. Opens the SMTP port when `--smtp-listen` is set, and logs `smtp listening` with the address in `addr`. `certificate` is `files` or `temporary`.
9. Starts listening, and logs `listening` with the address in `addr` and the release in `version`, such as `2026.12.9`. A build from source without a release version logs what Go recorded, as for [`mailarkiv_version`](export-file.md#manifestjson).
10. Starts processing and the search process in the background, so a slow or failing search process doesn't delay serving.

If a step fails, the server exits with code 1 and logs `startup failed` with a `cause`:

| `cause`            | What failed                                                                                                                                              |
| ------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `storage`          | The data directory, `tmp/`, or `blobs/` can't be created, written, or read                                                                               |
| `catalog`          | The catalog can't be opened or updated, or a newer version of MailArkiv wrote it                                                                         |
| `lock`             | Another server holds the lock on this data directory, or the lock file can't be created                                                                  |
| `port`             | The listen address is taken or not valid                                                                                                                 |
| `smtp_port`        | The SMTP listen address is taken or not valid, or the server isn't allowed to use its port. Ports below 1024 need [a capability](smtp.md#turn-intake-on) |
| `smtp_certificate` | The files of [your own certificate](smtp-certificate.md) are missing, unreadable, or don't belong together                                               |
| `key`              | The key file can't be used. `reason` says why: `missing`, `unreadable`, `invalid`, or `inside_data_dir`                                                  |
| `setup_code`       | `MAILARKIV_SETUP_CODE` is set and empty. Give it [a code](accounts.md#set-a-setup-code), or remove it                                                    |
| `sign_in`          | **Enterprise edition.** [A setting for the identity provider](identity-provider-settings.md) is missing or wrong. `error` names it                       |
| `access_log`       | **Enterprise edition.** A setting for the access log is wrong. `error` says which values it takes                                                        |
| `workers`          | The server couldn't start its own program again as a [parse worker](processing.md#parse-workers). `error` has the system's reason                        |

Code 2 means the arguments were wrong, and the usage text follows.

Steps 6 and 10 never stop startup. If `index/` can't be created, the server runs without search, which shows Unavailable with Index write failed until a restart after the cause is fixed.

## Recovery

At each start, before it accepts imports, the server:

- Removes leftover files in `tmp/` from imports that never finished. An import command running at that moment loses the file of its entry in progress and stops, and running it again stores that entry. A running backup's catalog copy stays; one a killed backup left goes.
- Finds unreferenced originals: stored files with no catalog entry, usually left by a crash between storing the file and writing its catalog entry.

Recovery never deletes a stored original. The status screen lists each unreferenced original by hash and size. It needs no action. Importing the same file again uses the stored copy.

Only a [deletion's](delete.md) cleanup removes an original. While that cleanup is pending, recovery doesn't list the original as unreferenced, and the deleted message is never reported as missing or damaged. Recovery resumes unfinished cleanup at each start.
