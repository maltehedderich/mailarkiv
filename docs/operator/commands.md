# Commands and options

This page lists every command of the `mailarkiv` program, every option, and what the exit codes mean. Use it to look one up. The linked pages say when you need a command and how to use it.

## Run a command

- **As a Linux service:** put `sudo -u mailarkiv` before the command, and use `--data-dir /var/lib/mailarkiv`.
- **In the container:** put `docker compose exec mailarkiv` before the command, and use `--data-dir /data`. There are four exceptions:
  - `backup` needs `--stdout`, and `-T` after `exec`. Without `-T`, a terminal can change the bytes. See [Back up the archive](backup.md).
  - `restore` needs an empty volume, so it runs in a container of its own. See [Restore a backup](restore.md).
  - `key create` runs before the server does, also in a container of its own. See [Install with Docker](container.md).
  - `account create` can run before the server does too. See [Use the account commands](accounts.md#use-the-account-commands).

Run `account`, `import`, `backup`, and `restore` as the user that owns the data directory. Anyone else, including root, gets "Run this as the user that owns the data directory." The first three also work while the server runs.

Options go before the email address, path, or file. After it, they count as wrong arguments.

To see the list for the release you have, run `mailarkiv` without a command. It prints the usage text and exits with code 2.

## Commands

```text
mailarkiv serve --data-dir DIR [OPTIONS]
mailarkiv account create --data-dir DIR EMAIL
mailarkiv account create --no-password --data-dir DIR EMAIL
mailarkiv account set-password --data-dir DIR EMAIL
mailarkiv account disable --data-dir DIR EMAIL
mailarkiv account enable --data-dir DIR EMAIL
mailarkiv key create --data-dir DIR PATH
mailarkiv key create --stdout
mailarkiv import --data-dir DIR --source LABEL FILE
mailarkiv backup --data-dir DIR --output PATH
mailarkiv backup --data-dir DIR --stdout
mailarkiv restore --data-dir DIR --input FILE
mailarkiv restore --data-dir DIR --stdin
```

| Command                | What it does                                                                                                                                               | Read more                                         |
| ---------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------- |
| `serve`                | Runs the server. It takes [more options](#options-of-serve)                                                                                                | [Startup and crash recovery](startup.md)          |
| `account create`       | Creates an account, and the data directory if it's missing. With `--no-password`, it can sign in only through [an identity provider](identity-provider.md) | [Accounts and passwords](accounts.md)             |
| `account set-password` | Sets a new password and ends the account's sessions                                                                                                        | [Accounts and passwords](accounts.md)             |
| `account disable`      | Ends the account's sessions and refuses its sign-ins                                                                                                       | [Accounts and passwords](accounts.md)             |
| `account enable`       | Undoes `account disable`                                                                                                                                   | [Accounts and passwords](accounts.md)             |
| `key create`           | Writes a new key to `PATH`, outside the data directory. With `--stdout`, prints it instead                                                                 | [The IMAP password key](key.md)                   |
| `import`               | Imports a tar, tar.gz, or ZIP file of `.eml` files. `--source` is a label for where they came from                                                         | [Import from another archiver](import-archive.md) |
| `backup`               | Writes a backup to the new file in `--output`. With `--stdout`, writes it to standard output                                                               | [Back up the archive](backup.md)                  |
| `restore`              | Unpacks the backup in `--input` into a new or empty data directory. With `--stdin`, reads it from standard input                                           | [Restore a backup](restore.md)                    |

## Options of serve

| Option               | Without it                            | What it sets                                                                               |
| -------------------- | ------------------------------------- | ------------------------------------------------------------------------------------------ |
| `--data-dir DIR`     | The server doesn't start              | [The data directory](storage.md), which holds the whole archive                            |
| `--listen ADDR`      | `127.0.0.1:8080`                      | The address and port of the web interface. `:8080` listens on every address of the machine |
| `--key-file PATH`    | `MAILARKIV_KEY_FILE` counts           | [The IMAP password key](key.md). Without either, MailArkiv collects nothing over IMAP      |
| `--smtp-listen ADDR` | No SMTP port opens                    | The address and port for [mail over SMTP](smtp.md#turn-intake-on)                          |
| `--smtp-cert PATH`   | A temporary certificate at each start | [Your certificate](smtp-certificate.md) and its chain, in PEM                              |
| `--smtp-key PATH`    | A temporary certificate at each start | The private key of that certificate, in PEM                                                |

`--smtp-cert` and `--smtp-key` work only together, and only with `--smtp-listen`. If you set both `MAILARKIV_KEY_FILE` and `--key-file`, `--key-file` counts. `MAILARKIV_SETUP_CODE` holds the optional [setup code](accounts.md#set-a-setup-code) for the first account. It has no option. MailArkiv reads no other environment variable, except for the enterprise edition's [settings for an identity provider](identity-provider-settings.md) and `MAILARKIV_ACCESS_LOG_DAYS` for [the access log](access-log.md#turn-it-on).

MailArkiv has no configuration file. Both setups pass some options for you. Make your changes in the place that the table names, where an upgrade doesn't undo them:

| Setup            | What it passes                                                                                       | Where to change it                                                                                  |
| ---------------- | ---------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------- |
| The systemd unit | `--data-dir /var/lib/mailarkiv`, and `--key-file` with `/etc/mailarkiv/mailarkiv.key`                | A drop-in. See [Changing the service](linux-service.md#changing-the-service)                        |
| The container    | The image passes `--data-dir /data` and `--listen :8080`. The Compose file sets `MAILARKIV_KEY_FILE` | `command` in a `compose.override.yaml`. See the example in [Turn intake on](smtp.md#turn-intake-on) |

Your own line replaces the whole command. Start it with `serve`, and repeat the options that you want to keep.

## Exit codes

| Code | Meaning                                                                                                                                                          |
| ---- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0    | The command did what you asked. For `serve`, it was stopped with SIGTERM or SIGINT                                                                               |
| 1    | The command refused or stopped, and standard error says why. For `serve`, look up the `cause` in [Startup](startup.md#startup)                                   |
| 2    | The arguments were wrong. The usage text follows, and nothing changed                                                                                            |
| 3    | Only `backup` and `import`: it finished, but left something out. See the codes of [a backup](backup.md#exit-codes) and [an import](import-archive.md#exit-codes) |
