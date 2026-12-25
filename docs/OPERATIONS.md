# Operator guide

This guide is for the person who runs MailArkiv on a server. It covers installing it, accounts, bringing mail in, search, exports, deletion, backups, the status screen, HTTPS, and the [limits](#limits).

MailArkiv stores the exact bytes of every message it gets. Mail comes in four ways:

- [Imports](#imports-and-what-a-result-means) of single `.eml` files in the browser.
- [Archive files](#importing-an-archive-file): a whole tar, tar.gz, or ZIP file of `.eml` files, imported on the server.
- [IMAP collection](#the-key) from mailboxes.
- [SMTP](#receive-mail-over-smtp), when a mail server sends a copy of every message it handles.

You can [search](#search) the archive and [preview](#messages-the-preview-and-attachments) each message without running code or loading anything from the internet. You can save attachments, download the original bytes, [export](#exports) selected messages as a ZIP file with a manifest, and permanently [delete](#deleting-messages) messages. A trusted [journal report](#journal-reports) shows as the message inside it.

MailArkiv [backs up](#backup-and-restore) the archive to one tar file while it runs, restores that file into a new data directory, and [checks every stored original](#check-integrity) on request.

## What you need

- Linux on amd64 or arm64.
- Docker with Compose, to run the [container image](#run-the-container-image), or systemd, to [install a release without containers](#install-a-release-without-containers). To [build from source](#build-from-source) instead:
  - `git` and [mise](https://mise.jdx.dev). mise installs Go, Rust, bun, and Node for the build.
  - `musl-gcc`, which builds the search program. On Debian or Ubuntu, run `sudo apt-get install musl-tools`.
- A local filesystem for the archive that honors flush requests. See [Storage](#storage).
- HTTPS through a reverse proxy, unless people only use MailArkiv on the server itself. See [HTTPS and the reverse proxy](#https-and-the-reverse-proxy).
- For up to 5,000,000 messages, 4 cores and 8 GiB of memory. See [Supported size](#supported-size).

## Run the container image

Each release publishes an image for Linux on amd64 and arm64:

- `ghcr.io/maltehedderich/mailarkiv:2026.12.0` is one release. Versions are `YEAR.MONTH.N`, where N counts that month's releases from 0, so `2026.12.1` follows `2026.12.0`, and `2027.1.0` starts January.
- `ghcr.io/maltehedderich/mailarkiv:latest` is the newest release.

Name a version in your setup, so that MailArkiv changes only when you change it.

The image holds the server and the search program, and nothing else: no shell and no package manager. It runs as user 65532, not root, and writes only to one volume at `/data` (the catalog, the originals, and the search index). For IMAP collection, mount the [key](#the-key) read-only as a secret file outside `/data`.

Create the first account on the data volume and the key on the host. The first command asks for the password twice and creates `mailarkiv-data`:

```sh
docker run --rm -it -v mailarkiv-data:/data \
  ghcr.io/maltehedderich/mailarkiv:2026.12.1 account create --data-dir /data admin@example.test
sudo install -d -o 65532 -g 65532 -m 0700 /etc/mailarkiv
docker run --rm -v /etc/mailarkiv:/etc/mailarkiv \
  ghcr.io/maltehedderich/mailarkiv:2026.12.1 key create --data-dir /data /etc/mailarkiv/mailarkiv.key
```

To store the key in a secret manager, Docker Swarm, Podman, or Kubernetes instead of a host file, print a new key with no mounts:

```sh
docker run --rm ghcr.io/maltehedderich/mailarkiv:2026.12.1 key create --stdout
```

Then download the release's `compose.yaml` to a directory of its own on the server. Its `image` line names that release. Replace `VERSION` with the version you run, and start the server from that directory:

```sh
curl -fLO https://github.com/maltehedderich/mailarkiv/releases/download/VERSION/compose.yaml
docker compose up -d
docker compose logs mailarkiv
```

Releases up to `2026.12.2` have no `compose.yaml`. For those, copy [`deploy/compose.yaml`](../deploy/compose.yaml) from the repository and replace `latest` in its `image` line with the version.

- **Listening:** inside the container the server listens on every address, because the default, `127.0.0.1`, can't be reached through a published port. The `ports` line publishes it on the host's `127.0.0.1` only, like a server [without a container](#set-up-the-server). Put a reverse proxy in front as in [HTTPS and the reverse proxy](#https-and-the-reverse-proxy). A proxy in a container on the same Compose network reaches `http://mailarkiv:8080` instead, and the `ports` line can go.
- **The key:** `MAILARKIV_KEY_FILE` names the mounted secret path without replacing the image's default `serve` command. Docker Compose bind-mounts `file:` secrets read-only at `/run/secrets/<name>` and ignores `uid` and `mode` attributes on them, so `/etc/mailarkiv/mailarkiv.key` on the host must belong to user 65532 (mode `0600` or `0400`). Compose `environment:` secrets don't work with `read_only: true`. Back up `/etc/mailarkiv/mailarkiv.key` apart from `/data`.
- **The settings:** `read_only`, `cap_drop`, and `no-new-privileges` take away rights the server doesn't use. It writes only to `/data` and needs no capabilities.
- **Restarting:** Docker starts the server again after a crash, and collection carries on. After `docker compose stop` it stays stopped, also when Docker itself restarts. `docker kill` counts as a stop too. While the server can't start, Docker keeps trying, with waits that double up to a minute, and `docker compose logs mailarkiv` shows a `startup failed` line with its [cause](#startup) for each try.
- **Accounts:** while the server runs, `docker compose exec mailarkiv mailarkiv account set-password --data-dir /data EMAIL` sets a password, and the other `account` commands work the same way. See [Accounts and passwords](#accounts-and-passwords).
- **Archive files:** `docker compose exec` also runs [an archive file import](#in-the-container), with the file in a mounted directory.
- **Directories instead of volumes:** a host directory mounted at `/data` must belong to user 65532: `sudo install -d -o 65532 -g 65532 -m 0700 /srv/mailarkiv/data`. With another owner, `serve` exits with `startup failed`, cause `lock`, and `permission denied` in `error`, because it can't create its lock file. `account create` refuses with "Run this as the user that owns the data directory."
- **Stopping:** `docker compose stop` sends SIGTERM, and the server stops [as described below](#run-it-as-a-service) within Docker's 10 seconds.
- **Upgrading:** change the version in `compose.yaml`, then run `docker compose pull` and `docker compose up -d`. A newer version can update the catalog's tables at its first start. An older version then refuses to start on that catalog, with `startup failed` and cause `catalog`, so going back to the old tag doesn't work after such an upgrade. The update can need [free disk space](#space-for-an-upgrade).

## Install a release without containers

Each release after `2026.12.2` has a Linux archive for amd64 and one for arm64 on its [release page](https://github.com/maltehedderich/mailarkiv/releases). It holds three files:

- `mailarkiv`, the server, with the web interface inside it.
- `mailarkiv-search`, the search program, which the server starts and supervises.
- `mailarkiv.service`, the systemd unit.

Both programs are static and are the same files as in that release's container image. Take `amd64` if `uname -m` prints `x86_64`, and `arm64` if it prints `aarch64`. Replace `VERSION` with the release:

```sh
curl -fLO https://github.com/maltehedderich/mailarkiv/releases/download/VERSION/mailarkiv-VERSION-linux-amd64.tar.gz
tar -xzf mailarkiv-VERSION-linux-amd64.tar.gz
cd mailarkiv-VERSION-linux-amd64
sudo install -m 0755 mailarkiv mailarkiv-search /usr/local/bin/
sudo install -m 0644 mailarkiv.service /etc/systemd/system/
```

Keep both programs in the same directory, because the server looks for `mailarkiv-search` only beside its own executable. Without it, the server still runs: capture, the list, previews, and downloads work, and search shows Unavailable with Search process didn't start.

Then [set up the server](#set-up-the-server).

**Upgrading:** run the same commands with the new version, then `sudo systemctl daemon-reload` and `sudo systemctl restart mailarkiv`. As with the container, an older version can refuse to start on a catalog that a newer one has updated, and the update can need [free disk space](#space-for-an-upgrade).

## Build from source

Build from source to run a version that has no Linux archive, or your own changes:

```sh
git clone https://github.com/maltehedderich/mailarkiv.git
cd mailarkiv
mise trust
mise install
mise run setup
mise run build
```

`mise run build` stops with an install hint when `musl-gcc` is missing. It writes the two static programs, `bin/mailarkiv` and `bin/mailarkiv-search`. Install both and the unit:

```sh
sudo install -m 0755 bin/mailarkiv bin/mailarkiv-search /usr/local/bin/
sudo install -m 0644 deploy/mailarkiv.service /etc/systemd/system/
```

## Set up the server

Run MailArkiv as its own user, which owns the data directory and the directory of [the key](#the-key):

```sh
sudo useradd --system --home-dir /var/lib/mailarkiv --shell /usr/sbin/nologin mailarkiv
sudo install -d -o mailarkiv -g mailarkiv -m 0700 /var/lib/mailarkiv /etc/mailarkiv
```

As that user, create the first account and the key. The first command asks for the password twice:

```sh
sudo -u mailarkiv mailarkiv account create --data-dir /var/lib/mailarkiv admin@example.test
sudo -u mailarkiv mailarkiv key create --data-dir /var/lib/mailarkiv /etc/mailarkiv/mailarkiv.key
```

Create the key before the service starts: the service names it, and the server doesn't start when the file is missing. If you don't collect over IMAP, skip the key and [take it out of the service](#changing-the-service).

`--data-dir` is required on every command. There's no default, so a wrong working directory can't start a second, empty archive.

### Run it as a service

The systemd unit, [`mailarkiv.service`](../deploy/mailarkiv.service), was installed with the programs. Start it:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now mailarkiv
journalctl -u mailarkiv
```

The server listens on `127.0.0.1:8080`, so nothing outside the host can reach it. Open `http://localhost:8080` on the server, or put a reverse proxy in front.

- **Restarting:** systemd starts the server again 5 seconds after a crash or any other exit, and collection carries on. After `sudo systemctl stop mailarkiv` it stays stopped until you start it or the host boots. `sudo systemctl disable mailarkiv` keeps it from starting at boot.
- **When it can't start:** systemd tries again every 5 seconds and doesn't give up. `journalctl -u mailarkiv` shows a `startup failed` line with its [cause](#startup) for each try. `status=217/USER` there means the `mailarkiv` user is missing, and `status=226/NAMESPACE` that `/var/lib/mailarkiv` is.
- **What it can write:** the data directory and a private `/tmp`. The rest of the file system is read-only for the server, and home directories are hidden from it.

On SIGTERM or SIGINT, the server gives requests and SMTP deliveries in progress 5 seconds, then exits with code 0. A delivery that is cut off isn't archived, and the mail server sends it again. Within the same 5 seconds it stops processing, indexing, the search process, and the parse workers. A batch that the index hadn't saved is sent again after the next start.

### Changing the service

Put changes in a drop-in, which stays when you install a newer unit. `sudo systemctl edit mailarkiv` opens one. To run without a key:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/mailarkiv serve --data-dir /var/lib/mailarkiv
```

The empty `ExecStart=` clears the shipped line. To listen elsewhere, repeat the shipped line with `--listen ADDR` added, such as `--listen 127.0.0.1:9000`. For another data directory, change `--data-dir` and add a `ReadWritePaths=` line with its path.

`sudo systemctl restart mailarkiv` applies the change.

### Startup

At each start, `serve`:

1. Creates the data directory if it's missing, readable only by its user.
2. Takes the lock on `<data-dir>/lock`, so a second server on the same directory refuses to start.
3. Checks that it can write to `tmp/` and `blobs/`.
4. Opens the catalog and updates its tables.
5. Runs recovery. See [Recovery](#recovery).
6. Creates `index/` if it's missing, and removes any index directory the catalog doesn't name.
7. Starts the parse workers. See [Processing](#processing).
8. Opens the SMTP port when `--smtp-listen` is set, and logs `smtp listening` with the address in `addr`. `certificate` is `files` or `temporary`.
9. Starts listening, and logs `listening` with the address in `addr` and the release in `version`, such as `2026.12.0`. A build from source without a release version logs what Go recorded, as for [`mailarkiv_version`](#manifestjson).
10. Starts processing and the search process in the background, so a slow or failing search process doesn't delay serving.

If a step fails, the server exits with code 1 and logs `startup failed` with a `cause`:

| `cause`            | What failed                                                                                                                                       |
| ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------- |
| `storage`          | The data directory, `tmp/`, or `blobs/` can't be created, written, or read                                                                        |
| `catalog`          | The catalog can't be opened or updated, or a newer version of MailArkiv wrote it                                                                  |
| `lock`             | Another server holds the lock on this data directory, or the lock file can't be created                                                           |
| `port`             | The listen address is taken or not valid                                                                                                          |
| `smtp_port`        | The SMTP listen address is taken or not valid, or the server isn't allowed to use its port. Ports below 1024 need [a capability](#turn-intake-on) |
| `smtp_certificate` | The files of [your own certificate](#the-certificate) are missing, unreadable, or don't belong together                                           |
| `key`              | The key file can't be used. `reason` says why: `missing`, `unreadable`, `invalid`, or `inside_data_dir`                                           |

Code 2 means the arguments were wrong, and the usage text follows.

Steps 6 and 10 never stop startup. If `index/` can't be created, the server runs without search, which shows Unavailable with Index write failed until a restart after the cause is fixed.

## Accounts and passwords

Accounts are managed only on the server. The web interface can't create an account or reset a password, and MailArkiv sends no email.

```sh
sudo -u mailarkiv mailarkiv account create --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account set-password --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account disable --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account enable --data-dir /var/lib/mailarkiv EMAIL
```

- **Which user:** run them as the user that owns the data directory, the same one that runs `serve`. Run as anyone else, including root, they refuse with "Run this as the user that owns the data directory." A root-run command could leave catalog files that the server's user can't open.
- **Passwords:** at least 12 characters, never given as an argument. On a terminal, `create` and `set-password` ask twice with echo off. Without a terminal, they read one line from stdin, so a script can pipe the password in. `disable` and `enable` ask for nothing.
- **Addresses:** stored in lowercase. `Admin@example.test` creates and signs in as `admin@example.test`. An address can't be changed later.
- **While the server runs:** all four commands work without stopping it. `set-password` and `disable` end all of that account's sessions. `set-password` and `enable` lift any sign-in block on the address.
- **Sign-in limit:** 10 failed sign-ins for one address within 15 minutes block that address for 15 minutes, whether or not the account exists.
- **Sessions:** a session ends at sign-out, 12 hours after sign-in, when the account's password is set, or when the account is disabled.
- **Someone leaves:** accounts can't be removed, so disable theirs. Their open pages stop working at the next request, and signing in answers as it does for a wrong password. `account enable` undoes it, and the old password works again. Setting a new password doesn't: the account stays disabled, and the command says so. Their address stays in the import history of the mail they imported.
- **A mistyped address:** create a new account with the right address, then disable the wrong one.
- **Accounts closed off before `disable` existed:** this guide used to recommend setting a password that nobody knows. Disable each of those accounts too. Otherwise the next `set-password` opens it again.

Every account sees the whole archive. There are no roles.

## The key

IMAP collection needs a key file outside the data directory. MailArkiv encrypts the saved IMAP passwords with it. The setup for [the container](#run-the-container-image) and for [a host](#set-up-the-server) creates the key before the server starts, and the shipped Compose file and systemd unit name it. To add a key to a service that runs without one, run the setup's `key create` step, remove the `ExecStart` lines from your drop-in, and restart the service.

The key command refuses to overwrite an existing file and creates new files with mode 0600. To print a new key to standard output instead of writing a file—for example to paste into a secret store or pipe into a container secret—run `mailarkiv key create --stdout`. Keep the key readable only by the service user, and back it up separately from the archive. Anyone who can read both the key and the archive can read the saved IMAP passwords. Paths inside the data directory, including symbolic links into it, are refused; hard links into it are not detected.

You can also pass the key file path in `MAILARKIV_KEY_FILE` instead of `--key-file`; `--key-file` takes precedence when both are set. `serve` accepts a key line ending in `\n`, `\r\n`, or no trailing newline.

Open **Sources → Add a mailbox**, enter the mailbox details, press **Connect**, select folders, and save. The account created with `account create` signs you into MailArkiv; the source holds your IMAP credentials.

Check **Journal mailbox** only for a mailbox that receives nothing but [journal reports](#journal-reports) from your own mail server. See [Collecting from a journal mailbox](#collecting-from-a-journal-mailbox).

Without `--key-file` or `MAILARKIV_KEY_FILE`, as after [taking the key out of the service](#changing-the-service), Sources explains that collection needs the key. No mail is collected and no mailbox can be added, but imports and downloads still work. Startup logs `collection unavailable` with reason `no key file given`.

If the key is lost, every source's IMAP password must be saved again. To replace it, stop the server, create a key at a new path outside the data directory, and start with that path. Each source shows **Needs attention** until you save its password again. Archived messages remain available. There is no command to re-encrypt saved passwords under a new key.

For development, `mise run dev` uses `.data/dev` for the archive and `.data/mailarkiv.key` for its key. It creates the key if missing and reuses it on later starts.

## Receive mail over SMTP

A mail server can send MailArkiv a copy of every message it handles, so no mailbox has to hold those copies. It takes five steps:

1. [Turn intake on](#turn-intake-on), and set up [a certificate](#the-certificate) if the copies cross a network you don't control.
2. [Add the mail server](#add-the-mail-server) as a source. MailArkiv makes up a secret address for it.
3. Have the mail server send its copies there. See [Postfix](#postfix) and [Exchange Server](#exchange-server).
4. Send yourself a message, and look for it in **Messages**. If it doesn't arrive, look at **Problems** and **SMTP intake** on [the status screen](#status-screen-and-log), then at the mail server's queue and log.
5. Read [When copies can't be delivered](#when-copies-cant-be-delivered). With Exchange, you need one more mailbox.

**Collecting over IMAP is simpler** if a mailbox already receives the copies or reports, or if your mail server can't reach MailArkiv. It needs no open port, and mail waits in the mailbox while MailArkiv is down. See [Collecting from a journal mailbox](#collecting-from-a-journal-mailbox).

### Turn intake on

MailArkiv listens for mail only when `serve` has `--smtp-listen` with an address and port. Without it, no SMTP port opens. Mail servers added earlier then stay listed, and none can be added. SMTP needs no [key file](#the-key).

**With the systemd unit,** put this in a [drop-in](#changing-the-service) and restart the service. Port 25 is reserved for programs with the capability in the second line:

```ini
[Service]
AmbientCapabilities=CAP_NET_BIND_SERVICE
ExecStart=
ExecStart=/usr/local/bin/mailarkiv serve --data-dir /var/lib/mailarkiv --key-file /etc/mailarkiv/mailarkiv.key --smtp-listen :25
```

If a mail server already uses port 25 on this host, choose another port, such as `:2525`, and leave out the `AmbientCapabilities` line.

**With the shipped Compose file,** put this in a file `compose.override.yaml` beside `compose.yaml`, and run `docker compose up -d`. Compose reads both files. The command repeats the image's own and adds the last line:

```yaml
services:
  mailarkiv:
    command:
      - serve
      - --data-dir=/data
      - --listen=:8080
      - --smtp-listen=:2525
    ports:
      - "25:2525"
```

The startup log then has a line `smtp listening` with the address in `addr`. MailArkiv turns away every network that no source allows, before it reads anything from it. Open the port in your firewall for your mail servers only, all the same.

### The certificate

Mail servers must connect with `STARTTLS` and TLS 1.2 or 1.3. MailArkiv refuses a delivery without encryption.

By default, MailArkiv makes a temporary certificate at each start. It encrypts the connection, and the settings below for Postfix and Exchange Server accept it. It doesn't prove who answers, so someone who can redirect the connection can take the copies.

If the copies cross a network you don't control, use your own certificate:

1. Get one for the host name that the mail server connects to, such as `mail.archive.example.test`, from an authority that the mail server trusts. Have it renewed automatically, for example by Certbot.
2. Name its two PEM files. `--smtp-cert` is the certificate followed by its chain, and `--smtp-key` its private key:

   ```sh
   --smtp-cert /etc/mailarkiv/smtp/fullchain.pem --smtp-key /etc/mailarkiv/smtp/privkey.pem
   ```

3. Have [Postfix](#postfix) or [Exchange Server](#exchange-server) check it. Unless they do, your own certificate protects no better than the temporary one.

What to know about the files:

- **Permissions:** the server's user must be able to read both: `mailarkiv` with the systemd unit, 65532 in the container. Nobody else should be able to read the key.
- **Renewal:** MailArkiv looks at both files at each connection and picks up new ones without a restart. While they can't be used, for example because only one has been replaced, it keeps the earlier certificate, logs `certificate not loaded`, and shows **Certificate not loaded** on the status screen. At startup there's no earlier one, so the server exits with cause `smtp_certificate`.
- **Expiry:** the status screen shows **Certificate expires soon** when less than a quarter of the certificate's lifetime is left, and never more than 30 days ahead. Certbot renews earlier than that, so look for a renewal or a copy that failed. An expired certificate stays in use, and only mail servers that check it stop delivering.
- **Certbot:** it can't use port 25 to prove that the host name is yours. Use a [DNS plugin](https://eff-certbot.readthedocs.io/en/stable/using.html#dns-plugins), which works without any open port, or port 80. Only root can read its `live` and `archive` directories, so copy each renewed certificate with a [deploy hook](https://eff-certbot.readthedocs.io/en/stable/using.html#renewing-certificates). Save this as `/etc/letsencrypt/renewal-hooks/deploy/mailarkiv` and make it executable:

  ```sh
  #!/bin/sh
  set -e
  [ "$RENEWED_LINEAGE" = /etc/letsencrypt/live/mail.archive.example.test ] || exit 0
  install -d -o mailarkiv -g mailarkiv -m 0700 /etc/mailarkiv/smtp
  install -o mailarkiv -g mailarkiv -m 0400 \
    "$RENEWED_LINEAGE/fullchain.pem" "$RENEWED_LINEAGE/privkey.pem" /etc/mailarkiv/smtp/
  ```

  Run it once by hand for the certificate you have: `sudo RENEWED_LINEAGE=/etc/letsencrypt/live/mail.archive.example.test /etc/letsencrypt/renewal-hooks/deploy/mailarkiv`. For the container, write `65532` instead of `mailarkiv` after `-o` and `-g`.

**In a container, mount the directory that holds the files,** never the files themselves. A file mounted alone, as the shipped Compose file mounts the key, keeps its old content after a renewal replaces it on the host, and MailArkiv can't notice. If the files are symbolic links, as in Certbot's `live` directory, mount the directories they lead to as well. With the copies from the hook, `compose.override.yaml` becomes:

```yaml
services:
  mailarkiv:
    command:
      - serve
      - --data-dir=/data
      - --listen=:8080
      - --smtp-listen=:2525
      - --smtp-cert=/smtp/fullchain.pem
      - --smtp-key=/smtp/privkey.pem
    ports:
      - "25:2525"
    volumes:
      - /etc/mailarkiv/smtp:/smtp:ro
```

### Add the mail server

Open **Sources → Add a mail server** and enter:

- **Name:** what the source list and each message's history call it.
- **Networks:** the IP addresses the mail server connects from, one per line. A line can also be a range, such as `192.0.2.0/24` or `2001:db8::/64`. In a container, first check that MailArkiv [sees the real addresses](#real-addresses-in-a-container).
- **Sends journal reports:** check it for a server that wraps every message in a [journal report](#journal-reports): Exchange Server, Exchange Online, or AWS WorkMail. Leave it off for Postfix or Google Workspace, which send plain copies. MailArkiv trusts what a report from a marked source says, so check it only if nobody else can send through the networks you allow.

The page that opens shows the address MailArkiv made up, without a domain. Add an `@` and a domain that you use for nothing else, such as `archive.example.test`. The domain needs no DNS record, because you tell the mail server where to deliver.

Keep the address secret. Together with the allowed networks, it decides who can put mail into the archive. A journal report can name it in its `To` header, so it can also be in downloads and exports of the reports.

### Postfix

These settings copy every message that Postfix handles, incoming and outgoing. Replace `ADDRESS` with the address from the source's page, and `192.0.2.20` with MailArkiv's IP address or host name. Keep the brackets, which stop Postfix from looking up a mail exchanger. Add this line to `/etc/postfix/transport`:

```text
archive.example.test  smtp:[192.0.2.20]:25
```

Then run:

```sh
sudo postmap hash:/etc/postfix/transport
sudo postconf -e 'transport_maps = hash:/etc/postfix/transport'
sudo postconf -e 'smtp_tls_security_level = may'
sudo postconf -e 'always_bcc = ADDRESS@archive.example.test'
sudo postfix reload
```

- **Earlier settings:** look at `postconf transport_maps smtp_tls_security_level always_bcc` first, because these commands replace them. If you have a transport table, add the line there. If `postconf -m` doesn't list `hash`, use `lmdb` instead.
- **Encryption:** Postfix before 3.11 [doesn't encrypt by default](https://www.postfix.org/postconf.5.html#smtp_tls_security_level), and MailArkiv then refuses every copy with `Encryption is required`. Some packages, such as Ubuntu's, set `may` themselves. `may` encrypts wherever the other side can. To set it for MailArkiv alone, use a [policy table](https://www.postfix.org/postconf.5.html#smtp_tls_policy_maps) instead. Its key is the destination exactly as in the transport table:

  ```text
  [192.0.2.20]:25  encrypt
  ```

  Save that line as `/etc/postfix/tls_policy`, run `sudo postmap hash:/etc/postfix/tls_policy`, and set `smtp_tls_policy_maps = hash:/etc/postfix/tls_policy`.

- **Checking the certificate:** once MailArkiv uses [your own certificate](#the-certificate), put its host name in the transport table instead of the IP address:

  ```text
  archive.example.test  smtp:[mail.archive.example.test]:25
  ```

  In the policy table, use [`secure`](https://www.postfix.org/TLS_README.html#client_tls_secure) for that name:

  ```text
  [mail.archive.example.test]:25  secure
  ```

  Run `postmap` for both tables, and name the authorities that Postfix trusts. On Debian and Ubuntu, that is `sudo postconf -e 'smtp_tls_CAfile = /etc/ssl/certs/ca-certificates.crt'`. For an authority of your own, name the file with its root certificate. Then run `sudo postfix reload`. If the check fails, the copies wait in the queue, and `postqueue -p` shows `Server certificate not verified`. MailArkiv can't tell that Postfix hung up for this reason, so there the source only turns [quiet](#when-copies-cant-be-delivered) after 24 hours.

- **Content filters:** a filter that hands mail back to Postfix makes it copy each message twice, and both copies are archived. Set [`receive_override_options = no_address_mappings`](https://www.postfix.org/postconf.5.html#receive_override_options) on the service that takes mail before the filter.

**What a plain copy holds:** the message with the recipients its own headers name. The history adds the envelope sender. Bcc recipients and the members of a mailing list are only in [journal reports](#journal-reports).

**Large messages:** MailArkiv takes up to 150,000,000 bytes per message, far more than Postfix's default `message_size_limit` of 10,240,000 bytes. If you raise that setting, keep it at 150,000,000 or below. Postfix drops a copy that is too large for MailArkiv, and only its own log shows it, as `status=bounced` with `size limit`.

### Exchange Server

These steps follow Microsoft's documentation on [journaling](https://learn.microsoft.com/en-us/exchange/policy-and-compliance/journaling/journaling) and [send connectors](https://learn.microsoft.com/en-us/powershell/module/exchange/new-sendconnector). Add the source with **Sends journal reports** checked, then run this in the Exchange Management Shell:

```powershell
New-SendConnector -Name "MailArkiv" -Custom -AddressSpaces "archive.example.test" -DNSRoutingEnabled $false -SmartHosts "192.0.2.20" -SmartHostAuthMechanism None -RequireTLS $true -TlsAuthLevel EncryptionOnly -MaxMessageSize 140MB -SourceTransportServers "MAILBOX01"
New-MailContact -Name "MailArkiv journal" -ExternalEmailAddress "ADDRESS@archive.example.test"
Set-MailContact "MailArkiv journal" -HiddenFromAddressListsEnabled $true
Set-TransportConfig -JournalingReportNdrTo "journal-failures@example.test"
New-JournalRule -Name "MailArkiv" -JournalEmailAddress "MailArkiv journal" -Scope Global -Enabled $true
```

- **The connector** sends mail for the made-up domain to MailArkiv, encrypted and without checking the certificate. Name your own Mailbox servers in `-SourceTransportServers`, and allow their addresses in the source. The size limit is 25 MB by default, and a report is larger than the message in it.
- **Checking the certificate:** once MailArkiv uses [your own certificate](#the-certificate), run `Set-SendConnector "MailArkiv" -TlsAuthLevel DomainValidation -TlsDomain "mail.archive.example.test"` with its host name. Exchange then also checks whether the certificate was revoked, so the Mailbox servers must be able to download the authority's revocation list.
- **The rule** journals every message. A rule is premium journaling, which needs Enterprise client access licenses. Without them, journal each mailbox database: `Set-MailboxDatabase "Mailbox Database 01" -JournalRecipient "MailArkiv journal"`.
- **`-JournalingReportNdrTo`** names the alternate journaling mailbox, which you need. See the next section.

### When copies can't be delivered

MailArkiv answers "archived" only once a message is on disk. While it's down, or can't store a message, the mail server keeps the copy and tries again for a limited time:

| Mail server     | Keeps trying for                                                                                           | Then                                                 |
| --------------- | ---------------------------------------------------------------------------------------------------------- | ---------------------------------------------------- |
| Postfix         | [5 days](https://www.postfix.org/postconf.5.html#maximal_queue_lifetime)                                   | Drops the copy. Only its own log shows it            |
| Exchange Server | [2 days](https://learn.microsoft.com/en-us/exchange/policy-and-compliance/journaling/journaling)           | Sends the report to the alternate journaling mailbox |
| Exchange Online | [Up to 24 hours](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) | Sends the report to the alternate journaling mailbox |

**Exchange Server and Microsoft 365 need an alternate journaling mailbox.** Without one, a report that expires is lost. Use a mailbox that nobody reads mail in, on a server that doesn't depend on MailArkiv. For Microsoft 365, it can't be an Exchange Online mailbox. Reports arrive there inside a non-delivery message. To archive them, open that message, save the attached report as an `.eml` file, and [import it](#imports-and-what-a-result-means) in the browser. Don't import the non-delivery message itself: MailArkiv would archive it as an ordinary message, with the report as an attachment.

**After a long outage,** Postfix can wait more than an hour before it tries again. `sudo postqueue -f` makes it try at once, and `postqueue -p` shows what is still queued. If messages stay there, run it again after a minute: a try that was already under way when MailArkiv came back can fail and hold up the rest. A copy that is delivered twice is stored once.

**Quiet:** a source without a delivery for 24 hours, or without any since it was added a day ago, shows **Quiet** and adds 1 to the problem count. That can be normal, such as on a weekend. If mail should have arrived, check the mail server's queue and log before the times in the table run out. Sources also turn quiet while intake is off, until you remove them. After you correct a server clock that was ahead, a source can show **Quiet** until its next delivery.

### Real addresses in a container

MailArkiv allows networks by the address a connection comes from. Some container setups replace it with the address of Docker's gateway, such as `172.18.0.1`: [rootless Docker](https://docs.docker.com/engine/security/rootless/troubleshoot/#docker-run--p-does-not-propagate-source-ip-addresses), and [IPv6 connections](https://docs.docker.com/engine/network/port-publishing/) to a network that has only IPv4.

Check it before you add the source. Connect from the mail server to MailArkiv's port:

```sh
nc 192.0.2.20 25
```

The answer is `421 4.7.1 Not accepted from this network. Try again later.` Then open the status screen. Under **SMTP intake**, **Latest from** must be the mail server's own address.

If it's the gateway's address, don't allow that one. Every connection from anywhere would seem to come from it, so the source would be open to everyone who learns its address. Fix the container's network first, or use the [systemd unit](#install-a-release-without-containers).

### A mail relay in front

If the sender can't reach MailArkiv directly, a relay such as Postfix can take its mail and pass it on. Add the relay as the source. Two duties then move to the relay:

- **Check who sends to it.** MailArkiv sees only the relay's network. If the relay takes mail for the archive's domain from anyone, anyone who learns the address can put mail into the archive.
- **Keep the mail safe.** The relay answers before MailArkiv has the message. Until it passes the message on, its queue holds the only copy.

The relay adds a `Received` header, so the stored bytes are the relay's copy. In a journal report, the header goes on the report, and the message inside doesn't change.

### Changing the address

**Replace address** on the source's page makes up a new address at once and stops accepting the old one. Use it when the old one has leaked. The mail server's copies are refused until you enter the new address there, and copies already queued for the old one are refused until the mail server gives up on them.

To change the address without a gap:

1. Add a second source with the same networks and the same **Sends journal reports** setting.
2. Enter its address in the mail server.
3. Wait until nothing is queued for the old address. In Postfix, `postqueue -p` lists it.
4. Remove the first source. Its messages and their history stay.

## Imports and what a result means

Administrators import one file at a time, up to 150 MB, which here means 150,000,000 bytes. MailArkiv refuses a file that is empty, over the limit, or doesn't start with a mail header line. It doesn't reject or change a file for any other defect. An mbox file passes the check and is stored as one message.

Every import ends in one of six results:

| Result           | What it means                                                                                                                                                                            |
| ---------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Archived         | The message is stored. The original bytes and the catalog entry were flushed to disk before the server answered, so a crash or power loss after this result loses neither                |
| Already archived | The same bytes were archived before. The import was added to the message's history, and no second copy was stored                                                                        |
| Restored         | The same bytes arrived while the stored original was missing or damaged. The stored copy was replaced from this file and flushed to disk like an Archived one                            |
| Refused          | The file is empty, over the limit, or has no mail header line. Nothing was stored                                                                                                        |
| Failed           | The import didn't finish, and the file is not archived. The status screen and the log say why                                                                                            |
| Unconfirmed      | The browser got no answer from MailArkiv, for example after a dropped connection or a proxy timeout. The file may be archived. Importing it again is safe and never stores a second copy |

The guarantee behind Archived and Restored holds only on a filesystem that honors flush requests.

Before a download starts, the server checks the stored original against its content hash. If the file is missing or damaged, the page shows "This message wasn't downloaded" in a notification instead of saving anything, and the failure appears on the status screen and in the log. Importing the same file again restores the original.

To bring in a whole export from another archiver, see [Importing an archive file](#importing-an-archive-file).

## Importing an archive file

To move mail from another archiver, run `mailarkiv import` on the server with the archiver's export. It reads one tar, tar.gz, or ZIP file and stores every `.eml` file in it with the same checks as a browser import. The server keeps running, and the messages show up in the list, get processed, and become searchable without a restart.

```sh
sudo -u mailarkiv mailarkiv import --data-dir /var/lib/mailarkiv --source MailArchiva /srv/import/export.tar.gz
```

- **Which user:** the user that owns the data directory, as for [the account commands](#accounts-and-passwords). Anyone else, including root, gets "Run this as the user that owns the data directory." That user must be able to read the archive file.
- **`--source`:** a label for where the mail came from, such as the old archiver's name. It goes into each message's history. 1 to 100 characters, with no control characters. Spaces at either end are dropped.
- **The data directory:** it must already hold an archive. The command never creates one, so a mistyped path gets "That data directory holds no archive."
- **The same version:** run the same MailArkiv version as the server. Like `serve`, the command updates the catalog's tables when it is newer, and an older server can't use them after its next restart.

### In the container

The archive file must be inside the container. Mount a host directory for it read-only, next to `/data` in `compose.yaml`:

```yaml
volumes:
  - mailarkiv-data:/data
  - /srv/mailarkiv/import:/import:ro
```

Create the directory for user 65532 and copy the file into it. `docker compose up -d` applies the change, which restarts the server once. Then run the import in the running container:

```sh
sudo install -d -o 65532 -g 65532 -m 0700 /srv/mailarkiv/import
sudo install -o 65532 -g 65532 -m 0600 export.tar.gz /srv/mailarkiv/import/
docker compose up -d
docker compose exec mailarkiv mailarkiv import --data-dir /data --source MailArchiva /import/export.tar.gz
```

`docker compose exec` runs the command inside the server's container, so the versions match.

### Formats

The command looks at the file's first bytes, not its name:

- **tar**, as written by GNU tar, bsdtar, or any POSIX tool.
- **tar.gz** or **.tgz**: a tar compressed with gzip.
- **ZIP**, including ZIP64 for files over 4 GiB, with entries stored or compressed with deflate.

Anything else is refused with "That file isn't a tar, tar.gz, or ZIP file." That includes `.tar.xz`, `.tar.bz2`, `.tar.zst`, `.7z`, and `.rar`: decompress them to `.tar` first, such as with `xz -d export.tar.xz`. A ZIP whose end is missing, such as one still being copied, is refused with "That ZIP file can't be read. Its end is missing or damaged."

A tar.gz is read once from start to end before anything is stored, because gzip's checksum covers the whole stream. The command prints `Checking the archive file…` while it does. A damaged or cut-short tar.gz is refused with "The archive ends early or is damaged. Nothing was imported." and exit code 1. For 30,444 messages in 154 MB, the check took under 4 seconds.

### What it imports

| Entry                                                                    | Counted as                       |
| ------------------------------------------------------------------------ | -------------------------------- |
| A folder                                                                 | Not counted                      |
| A symbolic link, hard link, device, FIFO, or anything not a regular file | Ignored, even when named `.eml`  |
| A sparse file, as `tar --sparse` writes one                              | Ignored, even when named `.eml`  |
| A regular file whose name doesn't end in `.eml`, in any capitals         | Ignored                          |
| A regular `.eml` file with new bytes                                     | Imported                         |
| A regular `.eml` file whose bytes are already archived, from any source  | Duplicate. No second copy        |
| A regular `.eml` file that is empty, too large, damaged, or not mail     | Rejected. Nothing stored. Listed |

Only the `.eml` ending matters: `ab/cd/<hash>.eml`, `INBOX/1.eml`, and `x.EML` are treated alike. Each `.eml` file must pass the same check as a browser import: at most 150,000,000 bytes, starting with a mail header line. A file over the limit is rejected after its first 150,000,001 bytes, whatever size the archive claims. Entry names are only recorded, never used as paths on the server, and links are never followed.

### Labels and history

Each imported or duplicate entry adds a history entry with the label, the archive file's name, the entry's path inside it, and the time. A message gets at most one entry per label: running the same import again adds nothing, and the first entry path found under a label stays. Importing the same mail under a second label adds one entry for that label. Labels compare exactly, so `MailArchiva` and `mailarchiva` are two labels.

The history drawer names the entry by its path, and shows the label as Imported from and the archive file's name as Archive. Until processing reads a message, its row shows the label and the entry path. In an [export's manifest](#manifestjson), the entry has `kind` `archive_import`.

A name that isn't valid UTF-8, such as a ZIP name from an old Windows code page, is recorded with a replacement character for each bad run. A name over 1,000 characters keeps its first 499 and last 500 around `…`.

### The report

When the command finishes, it prints four counts on standard output:

```text
Imported:   30441
Duplicates: 1
Rejected:   2
Ignored:    0

Rejected entries:
  0a/1f/0a1f….eml: no header line
  7c/e2/7ce2….eml: larger than 150,000,000 bytes
```

The rejected entries follow in archive order, only when there are some. Only the first 1,000 are listed. When more were rejected, a last line such as `…and 1234 more.` says how many weren't listed, and `Rejected` still counts them all. Each reason:

| Words                                                   | What it means                                                                     |
| ------------------------------------------------------- | --------------------------------------------------------------------------------- |
| `empty`                                                 | The file has no bytes                                                             |
| `no header line`                                        | The file doesn't start with a mail header line. macOS `._` files land here        |
| `larger than 150,000,000 bytes`                         | Over the limit                                                                    |
| `damaged or cut short`                                  | ZIP only. The entry's data fails its checksum, ends early, or can't be unpacked   |
| `compressed or encrypted in a way MailArkiv can't read` | ZIP only. The entry is encrypted, or compressed with something other than deflate |

Every 10 seconds while it runs, a line on standard error shows the counts so far, such as `So far: imported 1200, duplicates 3, rejected 2, ignored 5.`

Printed paths can't change your terminal: `\` prints as `\\`, and control characters, bidirectional characters, and line and paragraph separators print as `\u` and four hex digits, such as `\u001B` for an escape.

### When it stops

The import stops early when it can't go on. The counts so far print as above, then these lines on standard error:

```text
The import stopped: the archive ends early or is damaged.
It stopped at 3f/a9/3fa9….eml.
Run the same command again to continue. Entries already imported count as duplicates.
```

The second line names the entry in progress, which isn't stored. It is missing when the import stopped between entries. Everything stored before stays.

| Words after "The import stopped:"            | What to do                                                                                                               |
| -------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------ |
| `the archive ends early or is damaged`       | A tar is cut short or damaged, or a tar.gz changed after its check. Get a good copy from the old archiver and run again  |
| `the archive file couldn't be read: <cause>` | Fix what the cause names, such as a disk error, then run again                                                           |
| `the data directory's disk is full`          | Free disk space, then run again                                                                                          |
| `a stored original couldn't be written`      | Fix the storage location, such as its permissions, then run again. A server that starts during the import also causes it |
| `the catalog couldn't be written`            | Run again. If it repeats, check the command's other lines                                                                |
| `the catalog couldn't be read`               | Run again. If it repeats, check the command's other lines                                                                |
| `it was interrupted`                         | Ctrl-C or SIGTERM. Run again to continue                                                                                 |

A damaged entry in a ZIP only rejects that entry, because a ZIP's directory says where the next one starts. A tar has no such directory, so damage stops the import.

Storage and catalog failures also print JSON lines on standard error, `"msg":"failure"` with a `category`, as the [log](#status-screen-and-log) describes. They appear only there, not on the server's status screen.

### Exit codes

| Code | Meaning                                                           |
| ---- | ----------------------------------------------------------------- |
| 0    | Every entry was read, and none was rejected                       |
| 3    | Every entry was read, and at least one was rejected               |
| 1    | The import stopped, or the command refused before reading entries |
| 2    | The arguments were wrong. The usage text follows                  |

### Running it again, and stopping it

Run the same command again whenever you like. Entries already stored count as duplicates and change nothing, so a second run after a finished, stopped, or killed one stores only what is missing.

The first Ctrl-C stops the import after the entry in progress, then prints the report. A second Ctrl-C ends it at once. While a tar.gz is being checked, Ctrl-C ends the command at once, and nothing has been stored yet. Ending it at once, or killing it, can leave a file in `tmp/`, which the next server start removes. Two imports can run at the same time, even of the same file.

A server that starts while an import runs clears `tmp/` and so removes the file of the entry in progress. The import then stops with `a stored original couldn't be written`. Run it again.

### Importing a MailArkiv export

An [export](#exports) is a ZIP file, so the command reads it like any other. Each `messages/<hash>.eml` is imported or a duplicate, and `SHA256SUMS` and `manifest.json` count as ignored. The manifest's history isn't brought along: each message gets one history entry for the label you give, named `messages/<hash>.eml`.

### Limits of an archive file import

- **A plain tar isn't checked.** It has no checksum over its data, so changed bytes inside an entry are stored as they are, and a tar cut exactly between two entries reads as complete. Compare the file against a checksum from the old archiver, or ask it for a tar.gz or ZIP.
- **Some tars are refused.** An empty tar, which holds nothing but its end marker, and a tar from before POSIX, without `ustar` in its header, are refused as not tar files.
- **The server's status screen doesn't see the import.** Its failures print in the command's output only. An unreferenced, missing, or damaged original that the import then uses or restores stays listed until the next [integrity check](#check-integrity) or restart.
- **A restored message waits for a restart.** When an import restores a missing or damaged original, the message is processed after the server's next start, not right away.
- **Only `.eml` files.** Folder layout, `manifest.json`, archives inside the archive, and anything else an archiver adds aren't read.

[ADR 0015](adr/0015-bulk-import-runs-as-a-host-command.md) records why the import runs on the host beside the server.

## Processing

After each capture, MailArkiv reads the message in the background: sender, recipients, subject, date, bodies, and attachments. Messages that [the import command](#importing-an-archive-file) stores are found within 5 seconds while processing is idle. After an upgrade, messages archived by an earlier version are read the same way. Until a message is read, its row shows the capture data and Not processed yet. At 5,000,000 messages, reading everything and building the first index took 6 hours on the [sizing host](#supported-size).

After processing, each message has one of three states.

| State                   | What it means                                                                                                                               |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------- |
| Processed               | Every part was read                                                                                                                         |
| Processed with problems | Some parts couldn't be read, or a bound below was reached. The rest shows and is searchable                                                 |
| Couldn't be read        | The header couldn't be read, or reading passed its time limit. The row keeps the capture data, and no search with words or filters finds it |

A message whose stored original is missing or damaged stays Not processed yet. It's tried again at the next start, and after a browser import restores the original. When the import command restores it, it's tried at the next start.

The status screen counts the messages in each state and links to **Processing problems**, the list of messages Processed with problems or Couldn't be read. They don't add to the problem count: malformed mail, mostly spam, is common and permanent, and counting it would hide real failures.

MailArkiv ignores empty MIME parts with no headers. It also accepts a redundant boundary on successfully decoded text and a downloadable attachment with both a name and a filename but no media type. These cases alone no longer put a message on **Processing problems**. Real files keep their original part numbers, including files that are empty.

MailArkiv also recognizes a single sender such as `Anna Schmidt <anna@example.test >` with spaces or tabs before the closing `>`. You can search for the full address or its domain in **From**. A missing mailbox name before `@` still raises a warning.

Processing never changes, moves, or deletes an original or a history entry, and it never delays or refuses a capture.

### Journal reports

Exchange Server, Exchange Online, and AWS WorkMail send a journal report for each message they journal: a text that lists the sender and recipients, the envelope, with the message attached. They share [Microsoft's format](https://learn.microsoft.com/en-us/openspecs/exchange_server_protocols/ms-xjrnl/1972c2c4-edcc-467c-a3ee-199ff0a2342d). MailArkiv recognizes a report by its `X-MS-Journal-Report` or `X-WM-Journal-Report` header, and shows and searches the attached message in its place. The row, the page, the preview, and the attachments are the attached message's. The stored original is still the report.

This happens only for a message MailArkiv trusts, which has at least one of these in its history:

- An import, from the browser or from [the import command](#importing-an-archive-file). You choose what to import, so imports are trusted whole. If someone sent a made-up report to a mailbox and you import an export of that mailbox, MailArkiv shows the message inside the made-up report.
- A collection from a source marked as a [journal mailbox](#collecting-from-a-journal-mailbox).
- A delivery over SMTP from a source marked with [**Sends journal reports**](#add-the-mail-server).

Anyone can send a made-up report to an ordinary mailbox, so a report collected only from there shows as received, with the message inside it as an attachment. The same goes for a delivery from a source that isn't marked, because a mail server that sends plain copies passes on mail from anyone. [ADR 0019](adr/0019-journal-report-trust.md) gives the reasons.

When a processed message becomes trusted, or stops being trusted, MailArkiv reads it again in the background. Reports imported with an earlier version are [read again](#reading-messages-again-after-an-upgrade) after the upgrade.

Two problems put a trusted report on **Processing problems**:

| Problem                              | Cause                                                                                                                                                                                                                                | What shows              |
| ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------- |
| Malformed journal report             | The report has no attached message, more than one, or one that is empty or whose header can't be read. Or it has no envelope text, or one without a `Sender` line or any recipient. Or it passes the limit on parts or nesting depth | The report, as received |
| Unknown line in the journal envelope | The envelope has a line MailArkiv doesn't know, a second `Sender` or `On-Behalf-Of` line, or a recipient line without an address. The rest of the envelope is read                                                                   | The attached message    |

The limits on parts, nesting depth, and body size [below](#parse-workers) apply to the report and to the attached message separately. The time limit covers both together. Only the first 2,000,000 bytes of the envelope are read. A report attached to a report isn't opened. It shows as the message it is.

### Collecting from a journal mailbox

To archive every message as your mail server handles it, have the server send its journal reports to a mailbox of their own. Add that mailbox as a source and check **Journal mailbox**. MailArkiv then shows the message inside each report it collects there.

The setting covers every folder of the source, and MailArkiv can't tell a made-up report from a real one. Anyone who can send to a marked mailbox can put a message in the archive with a sender, date, and recipients they made up. Before you check the box:

- **Use the mailbox for nothing else.** Don't mark a mailbox that people also write to.
- **Restrict who can send to it.** Let the receiving mail server accept mail for the address only from the system that sends the reports, and refuse everyone else. For a journaling mailbox on Exchange Server, [Microsoft recommends](https://learn.microsoft.com/en-us/exchange/policy-and-compliance/journaling/journaling) accepting messages only from the Microsoft Exchange recipient, which you set in the Exchange Management Shell:

  ```powershell
  Set-Mailbox "Journaling Mailbox" -AcceptMessagesOnlyFromSendersOrMembers "Microsoft Exchange" -RequireSenderAuthenticationEnabled $true
  ```

- **Keep the address private.** This doesn't replace the restriction, because an address can leak or be guessed.

For this setting and for **Sends journal reports** alike, you can change your choice later with **Edit** on the source's page. MailArkiv then reads the source's processed messages again from their stored originals, in the background and without a new sync or delivery. With millions of messages, saving the change can take up to 2 minutes, and new mail waits until it's done. Until its turn comes, a message keeps its earlier result. **Waiting to be read again** on the status screen counts the messages left. A message that is trusted for another reason, such as an import, isn't affected. Removing the source keeps its setting, so its messages keep showing as they do.

### Reading messages again after an upgrade

When a new version reads some mail differently, the server reads the affected messages again from their stored originals. You don't need to import or collect them again, or rebuild search.

| Catalog upgrade | Messages read again                                                                                                                                  |
| --------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| To version 7    | Every imported message with an attachment, because it could be a [journal report](#journal-reports)                                                  |
| To version 5    | Messages with a warning about their structure, about a part's header, or about a sender without an address. MailArkiv no longer raises some of these |

This runs in the background, after new captures and newest message first, and continues after a restart. Until its turn comes, a message keeps its earlier result. The new result then replaces all of it at once, and search follows.

On the status screen, **Waiting to be read again** counts the messages left. They don't add to the problem count. The count can stop above 0. When a stored original is missing or damaged, or a worker stops on the message, the earlier result stays and the message keeps waiting. It's tried again at the next start, and after a browser import restores an original. The log names each such message in a `processing skipped` or `reread skipped` line.

A message with a journal report's header but no attachment at all isn't read again. It already shows as received, but it doesn't appear on **Processing problems** as it would if you imported it now.

### Retry processing or permanently delete messages

On **Processing problems**, select individual messages, a page, or **Select all** for up to 10,000 messages. **Retry processing** reads the stored originals again. It leaves capture history intact. Messages that clear leave the list and selection. Review the remaining selection before taking another action. If a worker stops or an original is unavailable, the previous result stays. Restore a missing or damaged original before retrying.

**Delete** permanently removes the selected messages. You can skip retrying. For multiple messages, type the exact count. Confirm with **Permanently delete**. Every selected message must still have processing problems when MailArkiv accepts the deletion. If a retry repaired one, or it was deleted, since you selected it, nothing is deleted. Review the refreshed selection and confirm again. To delete a repaired message, open it and press **Delete** there.

Both kinds of deletion follow the same steps and limits. [Deleting messages](#deleting-messages) describes them.

### Parse workers

Mail is read in worker processes, so a hostile message can't hang or crash the server. A worker is the server's own binary, started as `mailarkiv parse-worker`. It reads only what the server sends it and opens no file or connection. Don't run it yourself.

| Bound                                 | Value                                                                                      |
| ------------------------------------- | ------------------------------------------------------------------------------------------ |
| Time per message                      | 60 seconds. The worker is killed, and the message becomes Couldn't be read                 |
| Parts per message                     | 1,000. Later parts are left out                                                            |
| Nesting depth                         | 20 levels. Deeper parts are left out                                                       |
| Text and HTML bodies                  | The first 2,000,000 bytes of each are searched and shown. The rest is only in the original |
| Workers                               | 2 for background processing and 2 for opening messages and attachments                     |
| Wait for a worker when opening a view | 30 seconds. Then the view says both workers are busy                                       |

A worker that dies on a message is replaced, and the message is tried once more in a new worker. If that one dies too, the message becomes Couldn't be read. Each worker that dies or passes 60 seconds logs `processing_worker_stopped` with `message_id` and `exit`.

Workers have no memory limit. A 150 MB original can make a worker allocate several times that, so leave memory free for it. The kernel's out-of-memory killer normally picks the largest process, which is then the worker.

## Search

Search is on the messages page. **Words** matches the subject, sender, recipients, body text, and attachment names. **Filters** opens the rest: From, To, Subject, Attachment name, First day and Last day, and Has attachments. To covers To, Cc, and Bcc. A message must match every word and every filter.

How words match:

- Capital letters are ignored: `quartals` finds "Quartalsbericht" and "QUARTALS".
- Accents are not: `müller` finds "Müller" and "MÜLLER", but not "Muller".
- A word of two or more characters also matches longer words that start with it. A word of one character matches only itself, so `a` doesn't find "apfel".
- Spaces and punctuation separate words. There are no phrases, operators, or wildcards: `OR` is an ordinary word, and quotes and `-` are punctuation. A search with no letters or digits and no filter shows the full list.
- Words over 100 bytes aren't indexed. In mail, they are almost always encoded data.

In From and To:

- A complete address, such as `anna@example.com`, finds exactly that address.
- A domain, such as `example.com` or `@example.com`, finds every address at that domain. It doesn't find `mail.example.com` or `attacker-example.com`.
- Anything else matches as words in that field.

For a [journal report](#journal-reports) shown as the message inside it, the envelope's addresses count beside the message's own header:

- **To** and **Words** match every envelope recipient, Bcc included, and the list or mailbox an address was expanded or forwarded from.
- **From** and **Words** match the envelope sender and the on-behalf-of address.
- An envelope value that isn't an email address, such as an X.500 name, matches as words.

A report that shows as received has no envelope addresses in From or To. Its envelope is body text, so Words finds it there.

Each message has a list date. It's the date in the Date header, unless that header is missing, can't be read, or is more than 24 hours after MailArkiv first archived the message. Then it's the first archive time, and the row marks it as the archive time. The list and the results are in list date order, newest first. The date range includes its first and last day, in the browser's time zone. Has attachments ignores embedded images such as signature logos.

What search covers:

- **Covered:** subject, sender, recipients, the first 2,000,000 bytes of each text and HTML body, and attachment names.
- **Not covered:** attachment contents and the contents of attached messages. The one exception is the message in a [journal report](#journal-reports) that MailArkiv shows in the report's place. Messages that Couldn't be read match nothing; **Processing problems** lists them.

Limits:

- Results come 50 to a page, up to page 2,000, which is the first 100,000 results. The total still counts every match. Add words or filters to reach later ones.
- A search stops after 10 seconds, and the page says "This search took too long. Add words or filters."
- Results say how many messages they can't include yet: those not processed yet, waiting to be indexed, or not yet reached by a build.
- When nothing else waits, a new message is searchable within 60 seconds.

Search words and filters travel in request bodies, never in a page or request address, so reverse proxy logs and browser history don't record them. The log and the status screen don't contain them either. The browser keeps the last search and its results in the tab's session storage until the tab closes, so Back from a message shows them again.

## Messages, the preview, and attachments

Opening a message shows its sender, recipients, date, state and problems, attachments, and body, with links to download the original and open its history. The HTML body shows in a preview. When the message also has a text body, you can switch to it. Plain text shows as text, and links in it can't be clicked.

The preview is a sandboxed frame with a Content Security Policy that blocks scripts and requests to the internet:

- No script or plugin runs, no form submits, and no window or dialog opens. The preview can't navigate MailArkiv, change the page around it, or read the session or any other MailArkiv data.
- Nothing loads from the internet: no images, style sheets, fonts, frames, or prefetch hints. Opening the preview's own address, `/api/messages/<id>/html`, in a tab gives the same isolation.
- Links don't open, because opening one would load a page from the internet inside the preview. MailArkiv removes their targets. To follow a link, copy its address from the plain text, which shows addresses as text. When the message has no plain text, or its plain text doesn't show the address, download the original and open it in a mail app.
- Embedded images in PNG, JPEG, GIF, and WebP show in place, up to 10,000,000 decoded bytes per message. The preview says when some were left out for the limit. Other formats, such as SVG and TIFF, and damaged images don't show. Every embedded image is listed as an attachment either way.
- Styles written inside the message apply in the light color scheme. The preview always sits on a white surface, so MailArkiv rewrites `prefers-color-scheme` rules and `color-scheme` declarations in the message as light. Mail with its own dark-mode styles keeps its light-theme colors in both themes.

While the HTML shows, **Why don't links open?** beside the HTML and Plain text switch opens that reason and how to follow a link. When the HTML refers to images on the internet, a band above the preview says they aren't loaded, with **Why?** after that, which opens the reason, and **Load images** at its end. The choice to load images covers only that view of that message and isn't remembered. After loading:

- Only images load, always over HTTPS, and without the preview's address in a `Referer` header.
- Loading can tell the sender, or a tracking service, when and from which network address the message was opened. For phishing and spam, it confirms that someone reads the mailbox. Open other people's mail with that in mind.
- The images weren't archived. They show as they are now, not as they arrived, and may have changed or be gone.

The offer comes from scanning `img`, `srcset`, `background`, and CSS `url(` references. A reference the scan misses still can't load, but the message may then show no offer.

Each attachment shows its name, type, size, and whether its encoding is damaged. **Save** always downloads the decoded bytes. The browser never displays an attachment, even when someone opens its address directly. The saved name drops control characters, bidirectional characters, `/`, and `\`. It's `attachment-<position>` when the part has no name, and an attached message gets `.eml`. A damaged attachment saves the bytes that could be decoded. MailArkiv doesn't read attachment contents.

For a [journal report](#journal-reports) shown as the message inside it, the original to download is the report, byte for byte as it was archived. The page says so, and shows the report's envelope below the message's own From, To, Cc, and Bcc:

| Fact                | What it is                                                                                                                                                                                                                                     |
| ------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Envelope sender     | The report's `Sender` line, or "(no sender)" when it's empty, as for a system message                                                                                                                                                          |
| On behalf of        | The report's `On-Behalf-Of` line, when it has an address                                                                                                                                                                                       |
| Envelope recipients | Every address the message was delivered to, each as To, Cc, Bcc, or Type unknown when the mail server couldn't tell. "expanded from" names the distribution list the sender wrote, and "forwarded from" the mailbox that forwarded the message |

The envelope sender isn't necessarily the SMTP sender. The mail server fills it in, and a real AWS WorkMail report gave the address in the From header there, not the one in Return-Path. Values show as the report gives them, without angle brackets.

## Exports

An export saves selected messages as one ZIP file, with each original's exact bytes, a checksum file, and a manifest of where each message came from.

### Exporting

Select rows in Messages, in search results, or on Processing problems, then press **Export**. The browser saves the file into its own download list, and the page stays where it is.

- One export holds 1 to 10,000 messages. The page refuses a selection past 10,000 and says why.
- **Select all** takes every message of Messages or Processing problems, or every result of a search, when there are 10,000 or fewer. It takes the messages that match at that moment. A search with more results says to narrow it. Messages that search results can't include yet aren't selected, and the page says so.
- The selection belongs to one list or search in one tab, so selections on Messages, search results, and Processing problems stay separate. It lasts across pages, opening a message, other screens, and a reload. Clear, a changed search, selecting in another list, and signing out empty it. Exporting doesn't.
- The file goes only to the session that started the export, once, and only if the browser asks for it within 60 seconds. MailArkiv writes the file as it sends it and keeps no copy.

Before the download starts, MailArkiv checks that each selected original exists with its recorded size. If any doesn't, nothing downloads. The page names those messages with Missing original or Damaged original, and offers to export the others. Each failed original also shows on the status screen, as it does for a download.

A notification follows the export on every screen, and after a reload, until you dismiss it:

| State       | What it means                                                                                                                                                                                                                |
| ----------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Sending     | MailArkiv is sending the file. The notification counts the messages sent                                                                                                                                                     |
| Sent        | MailArkiv sent the whole file with every selected message. The browser's download list shows when the file is saved                                                                                                          |
| Incomplete  | MailArkiv sent the whole file, but left out messages whose originals failed their check during the export. The manifest names them, and the status screen lists each failed original                                         |
| Stopped     | The transfer broke off: the connection dropped, the download was cancelled, it made no progress for 60 seconds, the session ended, the server stopped, or an original couldn't be read. The file can't be used. Export again |
| Not started | Nothing was sent: the selection was refused, an original failed the check before the download, or the browser didn't ask for the file within 60 seconds                                                                      |

When the page can't reach MailArkiv, it says it can't show the progress and keeps trying. A notification that shows Stopped because MailArkiv restarted says so.

The browser's download list is the record of what was saved. A download marked failed there is an incomplete file, whatever the notification says. The notification counts what MailArkiv has handed to the network, so it runs ahead of what the browser saved: by what the server's network buffers hold, which reached about 10 MB in tests on Linux, and by whatever a reverse proxy that buffers answers holds. On a slow connection, Sent can show before the download finishes.

### The file

The file is named `mailarkiv-export-<YYYYMMDD>T<HHMMSS>Z.zip`, from the export's start time in UTC, such as `mailarkiv-export-20261206T140322Z.zip`. Its entries come in this order:

```text
messages/<sha256>.eml     one per exported message, in the list's order
SHA256SUMS
manifest.json             always last
```

- The list's order is newest first by list date, then first archive time, then MailArkiv message ID.
- `<sha256>` is the original's SHA-256 in lowercase hex, which is also its content hash in MailArkiv. A message appears at most once. Each `.eml` file holds the stored original's bytes, unchanged. For a [journal report](#journal-reports), that is the report, not the message shown in its place.
- Entries are stored without compression, have ASCII names, and carry no Unix permissions. There are no directory entries. Each entry's modified time is the export's start time in UTC, so some tools show it shifted by your time zone.
- A file over 4 GiB uses ZIP64, which `unzip` and `bsdtar` on Linux open.

`SHA256SUMS` has one line per `.eml` file, in the same order: the hash, two spaces, and the path. A message that was left out has no line.

### `manifest.json`

The manifest is UTF-8 JSON, indented with two spaces. This guide describes format version 1. A later version keeps every field below readable as written here, or raises `format_version`. A reader must ignore fields it doesn't know, and skip history entries whose `kind` it doesn't know.

```json
{
  "format": "mailarkiv-export",
  "format_version": 1,
  "mailarkiv_version": "2026.12.0",
  "export_id": "5Vq0cXJ3m1o4b2s9n8k7aA",
  "started_at": "2026-12-06T14:03:22.418Z",
  "exported_by": "admin@example.test",
  "result": "incomplete",
  "counts": { "selected": 2, "exported": 1, "left_out": 1 },
  "messages": [
    {
      "path": "messages/ea9449bf….eml",
      "sha256": "ea9449bf…",
      "size": 18234,
      "message_id": 17,
      "first_archived_at": "2026-11-02T08:15:01.002Z",
      "status": "exported",
      "history": [
        {
          "kind": "import",
          "recorded_at": "2026-11-02T08:15:01.002Z",
          "account_email": "admin@example.test",
          "file_name": "q3.eml"
        },
        {
          "kind": "collection",
          "recorded_at": "2026-11-03T06:00:12.250Z",
          "source": {
            "name": "Anna's mailbox",
            "server": "imap.example.com",
            "user_name": "anna",
            "removed": false
          },
          "folder": "INBOX",
          "received_at": "2026-11-02T08:14:55.000Z"
        }
      ]
    },
    {
      "path": null,
      "sha256": "0b1c2d3e…",
      "size": 9001,
      "message_id": 12,
      "first_archived_at": "2026-10-28T17:40:09.511Z",
      "status": "left_out_original_damaged",
      "history": [ … ]
    }
  ]
}
```

| Field               | Meaning                                                                                                                                                                                                                      |
| ------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `format`            | Always `mailarkiv-export`                                                                                                                                                                                                    |
| `format_version`    | `1`                                                                                                                                                                                                                          |
| `mailarkiv_version` | The server's release, such as `2026.12.0`. A build from source without a release version gives what Go recorded: a pseudo-version with the commit, which ends in `+dirty` for a build with uncommitted changes, or `(devel)` |
| `export_id`         | The ID the log uses for this export                                                                                                                                                                                          |
| `started_at`        | When the export started. The manifest describes the archive as it was then                                                                                                                                                   |
| `exported_by`       | The exporting administrator's email address                                                                                                                                                                                  |
| `result`            | `complete` when every selected message is in the file, otherwise `incomplete`                                                                                                                                                |
| `counts`            | `selected`, from 1 to 10,000; `exported`, the `.eml` files in the ZIP; and `left_out`, the difference                                                                                                                        |
| `messages`          | One entry per selected message, in the list's order                                                                                                                                                                          |

Each entry in `messages`:

| Field               | Meaning                                                                                                                                                                             |
| ------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `path`              | The file's path in the ZIP, or null when it was left out                                                                                                                            |
| `sha256`            | The original's SHA-256, lowercase hex                                                                                                                                               |
| `size`              | The original's size in bytes                                                                                                                                                        |
| `message_id`        | MailArkiv's internal message ID, as the log and the status screen use it                                                                                                            |
| `first_archived_at` | When MailArkiv first archived these bytes                                                                                                                                           |
| `status`            | `exported`; `left_out_original_missing` when the stored original was gone; `left_out_original_damaged` when it couldn't be read or didn't match its hash                            |
| `history`           | Every import, collection, archive file import, and SMTP delivery of these bytes up to `started_at`, oldest first. The message's history drawer shows the same entries, newest first |

Each entry in `history` has `kind`, `import`, `collection`, `archive_import`, or `smtp_delivery`, and `recorded_at`, when MailArkiv recorded it. An import adds:

| Field           | Meaning                                                   |
| --------------- | --------------------------------------------------------- |
| `account_email` | The importing administrator's address                     |
| `file_name`     | The file name the browser sent, or null when it sent none |

A collection adds:

| Field              | Meaning                                                                       |
| ------------------ | ----------------------------------------------------------------------------- |
| `source.name`      | The source's name when the export started                                     |
| `source.server`    | The mail server's host name                                                   |
| `source.user_name` | The user name MailArkiv signs in with                                         |
| `source.removed`   | True when the source was removed before the export started. Its names stay    |
| `folder`           | The IMAP folder's name                                                        |
| `received_at`      | When the mail server says it received the message, or null when it didn't say |

An [archive file import](#importing-an-archive-file) adds:

| Field          | Meaning                                                               |
| -------------- | --------------------------------------------------------------------- |
| `source_label` | The label given with `--source`, such as the old archiver's name      |
| `archive_name` | The archive file's name, without its folder                           |
| `entry_path`   | The entry's path inside the archive file, as the archive file gave it |

```json
{
  "kind": "archive_import",
  "recorded_at": "2026-12-11T15:20:41.907Z",
  "source_label": "MailArchiva",
  "archive_name": "export.tar.gz",
  "entry_path": "ab/cd/1234.eml"
}
```

An [SMTP delivery](#receive-mail-over-smtp) adds:

| Field             | Meaning                                                                     |
| ----------------- | --------------------------------------------------------------------------- |
| `source.name`     | The source's name when the export started                                   |
| `source.removed`  | True when the source was removed before the export started. Its name stays  |
| `envelope_sender` | The sender the mail server gave for the delivery, or null when it gave none |

```json
{
  "kind": "smtp_delivery",
  "recorded_at": "2026-12-23T15:04:05.000Z",
  "source": { "name": "Office Postfix", "removed": false },
  "envelope_sender": "anna@example.test"
}
```

The manifest never holds a source's secret address or its allowed networks. An exported journal report itself [can name the address](#add-the-mail-server).

Times are UTC with milliseconds and a `Z`, such as `2026-12-06T14:03:22.418Z`. Strings are the recorded values exactly. MailArkiv doesn't shorten, clean, or mark them as its screens do.

### Checking an export

Extract the file, then check every `.eml` file against `SHA256SUMS` in the extracted folder. Each command prints `OK` for each file, or names the ones that fail.

On Linux:

```sh
unzip -q mailarkiv-export-20261206T140322Z.zip -d export
cd export && sha256sum -c SHA256SUMS
```

On macOS, open the file in Finder, which extracts it, then run `shasum -a 256 -c SHA256SUMS` in the extracted folder.

On Windows 11, choose Extract All in File Explorer, then run this in PowerShell in the extracted folder. It prints nothing when every file matches:

```powershell
Get-Content SHA256SUMS | ForEach-Object {
  $hash, $path = $_ -split '  ', 2
  if ((Get-FileHash -Algorithm SHA256 $path).Hash.ToLower() -ne $hash) { "FAILED $path" }
}
```

When every message was left out, `SHA256SUMS` is empty, and `sha256sum` and `shasum` say they found no checksum lines.

### An incomplete export

An export is complete only when all three hold:

1. The ZIP file opens. Test it with `unzip -t`. A file cut short anywhere lacks the ZIP's end records, so `unzip` refuses it. A file cut after `manifest.json`, in the ZIP's closing directory, still holds a complete manifest, and tools that read entry by entry, such as `bsdtar`, extract it without complaint. A file that `unzip -t` refuses is incomplete, whatever another tool extracts.
2. `manifest.json` is there and is valid JSON. A file cut before its last byte has none, or one cut short.
3. `result` is `complete`.

A file that fails 1 or 2 can't be used. Export again. A file that passes both with `result` `incomplete` holds every message whose `status` is `exported`, and names the others.

### What an export guarantees

The `.eml` files are the originals' bytes as archived, and their hashes are the ones MailArkiv checked them against as it wrote the file. The manifest isn't signed, so it can't show that nobody changed the file after it left MailArkiv. Keep your own record of the file's hash if you need to show that later.

An export holds the mail in it. Store, send, and delete it with the same care as the archive.

The manifest's names come from importers, mail servers, and IMAP folders. They can hold any character, including control and bidirectional characters, HTML, and `../`. Treat them as untrusted text, and never use one as a path or run it as code. They never form a path inside the ZIP.

### Importing an exported message again

Import an `.eml` file from an export on the Import screen like any other. Its bytes and content hash are unchanged, so the same MailArkiv answers Already archived and adds the import to the message's history. Another MailArkiv archives it under the same content hash, with a history that starts at that import. The manifest's history doesn't carry over. To import a whole export at once, see [Importing a MailArkiv export](#importing-a-mailarkiv-export).

### In the log

Every export logs two lines, without addresses, names, subjects, file names, or search words:

| `msg`            | Fields                                                                                                               |
| ---------------- | -------------------------------------------------------------------------------------------------------------------- |
| `export started` | `export_id`, `account_id`, `selected`                                                                                |
| `export ended`   | `export_id`, `account_id`, `selected`, `exported`, `left_out`, `bytes_sent`, `outcome`, `reason`, and `left_out_ids` |

`outcome` is `sent`, `incomplete`, `stopped`, or `not_started`. `reason` is set for `stopped`, as `transfer_broke`, `no_progress`, `session_ended`, `server_stopped`, or `read_failed`, and for `not_started`, as `browser_did_not_fetch` or `originals_unavailable`. `left_out_ids` lists the internal IDs of the messages left out. A selection the server refuses, such as one past 10,000 messages or with an unknown message, starts no export and logs nothing. A server that crashes logs no `export ended` line for the exports it was sending.

A broken transfer doesn't count as a failure. An original that fails its check does: it logs `stored_original_missing` or `stored_original_damaged` with its `message_id`, and shows on the status screen.

## Deleting messages

Deletion removes a message for good: its stored original, its attachments, its search entry, and its history across every source. There is no trash or undo. If you need a copy, export the message first and wait for the export to finish.

- **One message, in any state.** Open it from Messages, search results, Processing problems, or a link, and press **Delete**. This works before and after processing, with processing problems, for mail that couldn't be read, and when the stored original is missing or damaged. The confirmation names the message by subject, sender, date, and size. When the message can't be shown, it names it from its history instead: the file name, or the source and folder, with the archive time. **Cancel** has focus first, and Cancel or Escape changes nothing. Press **Permanently delete** to confirm.
- **A selection on Processing problems.** See [Retry processing or permanently delete messages](#retry-processing-or-permanently-delete-messages). Messages and search results have no Delete for a selection.

### When MailArkiv refuses

When MailArkiv refuses a deletion, nothing changes, and the confirmation stays open with **Couldn't delete** and the reason:

| Reason                                                   | Next step                                                                                                                    |
| -------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| An export or processing is using this message            | An export that waits for the browser or is sending holds its messages, and so does an unfinished retry. Wait, then try again |
| Another deletion or retry from this tab is still running | A tab follows one at a time. Wait until its notification shows the outcome                                                   |
| This message is no longer in the archive                 | It was deleted already, for example in another tab. Close the message and review the list                                    |
| MailArkiv couldn't save the deletion                     | The catalog write failed and rolled back. Try again. If this repeats, check the server log                                   |

While another deletion or retry from this tab is running, the confirmation says so as it opens, and **Permanently delete** stays off until it ends. Once MailArkiv says the message is no longer in the archive, the confirmation offers only **Close**, and the sheet behind it shows that the message isn't in the archive.

A selection in another tab can still hold a deleted message. **Export** then downloads nothing and says how many selected messages are no longer in the archive. It removes only those from the selection and keeps the others selected. Press **Export** again to export them. MailArkiv never exports part of a selection without a new press of Export.

### Progress

MailArkiv accepts a deletion in one catalog transaction. From then on, no list, history, preview, attachment, download, selection, or export shows the message, though a download that had already started may finish. Cleanup then runs in order: search removes the message from the index, then MailArkiv removes the stored original, unless a message archived since then has the same bytes.

A notification follows the deletion on every screen:

| State               | What it means                                                                                                                                                                                 |
| ------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Unconfirmed         | No answer arrived, or the answer wasn't MailArkiv's, so the deletion may or may not have started. The page asks MailArkiv by the request key it saved before sending, and sends nothing again |
| Deleting            | MailArkiv accepted the deletion, and the message is gone from the archive. Its search entry or stored original is still being removed                                                         |
| Deleted             | The search entry and the stored original are gone too. A deletion that finished before its answer arrived shows Deleted at once                                                               |
| Deletion not found  | MailArkiv has no record of the deletion, so it may never have arrived. Refresh the page and check whether the message is still there before you delete it again                               |
| Operation not found | The same, after a reload, or for a deletion or retry of a selection on Processing problems                                                                                                    |

A deletion from the message sheet names the message in its notification. The tab keeps that name in memory only, so after a reload the notification counts the message instead.

While MailArkiv can't be reached, the notification keeps its state, says it can't show progress, and keeps asking. After a reload, the tab follows the same deletion again, unless the browser blocks site storage. Closing the tab, signing out, or restarting the server doesn't stop a deletion: the server finishes accepted work and resumes unfinished cleanup at the next start.

Until the index has removed the message, search and **Select all** on search results answer `Search is removing deleted messages.` instead of results, so they never show or count a deleted message. Once the index has removed it, search answers again, even while the original's removal waits.

The status screen's **Processing** section counts pending deletions. If a deletion stays at Deleting, it says why:

- `Check search and indexing if progress stops.`: the index hasn't removed the message. Search may be Unavailable or show Needs rebuild, or the search process may not answer. Fix that as [The search index](#the-search-index) describes, and cleanup continues.
- `MailArkiv couldn't remove 1 stored original. Check storage permissions.`: the original's directory under `blobs/` isn't writable. Fix its permissions. Cleanup tries again every 30 seconds. An original that is already missing counts as removed.

### Audit

Each accepted deletion, pending ones included, leaves a record in the catalog: the internal ID of the administrator who confirmed it, the time MailArkiv accepted it, and the deleted message's ID. The interface doesn't show it. To read it, stop the server. In the data directory, as the user that owns it, open the catalog with writes turned off:

```sh
sqlite3 -cmd 'PRAGMA query_only = ON;' catalog.db
```

SQLite can leave `catalog.db-wal` and `catalog.db-shm` beside the catalog, and the server must be able to open them, so don't run this as another user. `sqlite3 -readonly` doesn't work here: after a clean stop it can't create `catalog.db-shm` and answers `unable to open database file`. Then run:

```sql
SELECT o.account_id, o.started_at, i.message_id
FROM problem_operation AS o
JOIN problem_item AS i ON i.operation_id = o.id
WHERE o.action = 'delete'
ORDER BY o.started_at, i.message_id;
```

- `account_id` is the `id` of a row in the `account` table, whose `email` is the administrator's address.
- `started_at` is the acceptance time in milliseconds since 1970-01-01 UTC. `datetime(o.started_at / 1000, 'unixepoch')` shows it as a UTC date and time.
- `message_id` is the ID the message had, as in a link such as `/?open=17`. MailArkiv never reuses an ID.

The record holds no subject, address, file name, hash, or message text. Select only these columns: the operation's `id` is a key the browser chose, and a pending item's `blob` holds the original's hash until cleanup clears it. Retries share these tables, so keep `action = 'delete'`.

The record is MailArkiv's own history, not tamper-proof storage. Anyone who can write to the data directory can change it, as they can the rest of the archive.

### What deletion doesn't remove

- Backups and copies of the data directory made before the deletion. They keep the message until you rotate them out, and restoring one brings it back.
- Files already downloaded or exported, and a download that had already started.
- The message in its source mailbox. MailArkiv never changes a mailbox. If a source delivers the same bytes again, or you import them again, MailArkiv archives them as a new message with a new ID.
- Words in index files. Search no longer finds the message, but its words can stay in the files until a merge or a [rebuild](#rebuild) rewrites them.
- The disk blocks that held the original. Deletion removes the file without overwriting it. Use disk encryption if that matters.
- Log lines written before the deletion. Like every log line, they hold no message content.

## The search index

The index lives in `<data-dir>/index/`, one directory per index. It holds the words of every message's subject, addresses, bodies, and attachment names, so it needs the same protection as the rest of the data directory. The server creates it readable only by its user.

The archive stays the source of truth. [Backups](#backup-and-restore) leave `index/` out, because the server builds a missing index at start.

### The automatic build

When the server starts without an index, it builds one without anyone acting. The status screen shows Building with messages done out of messages to do. Search answers from what's built so far, and results say how many messages they can't include yet.

### Rebuild

On the status screen, under **Search**, press **Rebuild index** and confirm. Search answers from the current index until the new one is complete. Then the new one replaces it in one step, and the old one's files are removed. Messages captured during the rebuild are searchable once it finishes. A restart continues the rebuild from its last saved batch, and only one runs at a time. At 5,000,000 messages, a rebuild took 2 hours 44 minutes on the [sizing host](#supported-size).

Both indexes exist until the switch, so a rebuild starts only when free space where the index lives is above 2 GiB plus the current index's size. A refused rebuild says how much space it needs and how much is free.

### Deleting the index

Stop the server first. Deleting the index while the server runs isn't supported. Then remove `index/` and start again, which starts the automatic build:

```sh
sudo systemctl stop mailarkiv
sudo -u mailarkiv rm -rf /var/lib/mailarkiv/index
sudo systemctl start mailarkiv
```

This is also the recovery when a damaged index crashes the search process at every start, which keeps a rebuild from running.

### Low disk space

The index shares the disk with the archive. When free space where the index lives falls below 2 GiB, indexing and rebuilding pause, and the status screen shows Paused with the free space. Capture continues, and search keeps answering. Indexing and rebuilding resume once 3 GiB is free. MailArkiv reads free space before each batch and every 30 seconds.

### The search process

`mailarkiv-search` holds the index. The server starts it, without arguments, with the data directory as its working directory. They talk only over pipes. The search process has no network address and no socket, so no other account on the host can connect to it. It ends when the server does.

If it stops, the server starts it again after 1 second, doubling the wait after each further failure up to 60 seconds. The wait drops back to 1 second once it has run for 10 minutes. While it's down, search shows Unavailable with the next start time, and capture, the list, previews, and downloads keep working. After a restart, indexing continues where it stopped, with no message lost or indexed twice.

MailArkiv has the search process merge the index's files after every 50 commits, or after 10 minutes, whichever comes first.

### Needs rebuild

MailArkiv marks the index Needs rebuild and stops indexing after:

- 5 search process crashes within 30 minutes,
- 3 failed merges of index files in a row, or
- an index whose files exist but can't be opened.

Search keeps answering when it can, with a notice that results may be incomplete. The mark survives a restart. A finished rebuild clears it, and so does the build that follows [deleting the index](#deleting-the-index). Until that build finishes, the status screen still shows Needs rebuild with indexing Stopped.

## Supported size

Search supports archives of up to 5,000,000 messages, on a host with 4 cores and 8 GiB of memory. The sizing test on 2026-11-26 ran MailArkiv's own import, processing, indexing, and search on 5,000,000 synthetic messages averaging 7.9 KB, on such a host, with 7.25 GiB of its memory visible to Linux:

| Measure                                      | Result             | Target         |
| -------------------------------------------- | ------------------ | -------------- |
| 95th percentile search, without prefix words | 211 ms             | Under 1 second |
| 95th percentile search, with prefix words    | 461 ms             | Under 1 second |
| Full rebuild                                 | 2 hours 44 minutes | Within 8 hours |
| Peak memory allocated by the search process  | 774 MiB            | Under 1 GiB    |
| Index size                                   | 2.43 GiB           |                |
| Processing and first index build             | 5 hours 59 minutes |                |

Every target held, so 5,000,000 is the supported size. The slowest single search was a 2-character prefix, which matches nearly every message: its 95th percentile was 2.1 seconds. [The sizing results](research/search-sizing/README.md) have the method and every number.

## Storage

The archive lives in the data directory. Keep the password key outside it:

| Path                                             | Holds                                                                                                   |
| ------------------------------------------------ | ------------------------------------------------------------------------------------------------------- |
| `catalog.db`, `catalog.db-wal`, `catalog.db-shm` | The catalog, in SQLite: accounts, sessions, sources, messages, and each message's import history        |
| `blobs/ab/cd/<hash>`                             | Each original's exact bytes, named by the SHA-256 of those bytes. `sha256sum` on a file prints its name |
| `tmp/`                                           | Imports in progress, and a running backup's catalog copy. Recovery removes anything left here           |
| `index/`                                         | The search index. Delete it only with the server stopped. See [The search index](#the-search-index)     |
| `lock`                                           | Held by the running server                                                                              |

Only the owning user can read the directory and its files.

Keep the whole data directory on one local filesystem that honors flush requests. A network filesystem, a disk cache that drops flushes, or a mount option that skips them can lose a confirmed import in a power loss. Don't mount `tmp/` or `blobs/` separately: a finished import moves its file from `tmp/` into `blobs/`, and that move only works within one filesystem.

Back the archive up with [`mailarkiv backup`](#backup-and-restore). It runs beside the server and copies the catalog and the originals so they match.

### Space for an upgrade

The upgrade that adds SMTP sources, to catalog version 8, copies the table of history entries at the first start. Keep free space for it where the data directory is. Measured with 5,000,000 synthetic messages with one entry each:

| Entries from           | Catalog before | Free space needed | Growth that stays |
| ---------------------- | -------------- | ----------------- | ----------------- |
| An archive file import | 2.3 GB         | 1.7 GB            | 0.7 GB            |
| IMAP collection        | 2.3 GB         | 0.7 GB            | 0.3 GB            |

Either took under a minute on a laptop's SSD, and the server answers only afterwards. If the space runs out, the server doesn't start, with cause `catalog`, and the catalog stays at its old version. Free some space and start again.

## Backup and restore

`mailarkiv backup` writes the whole archive to one tar file while the server keeps running: every original the catalog lists, checked against its hash, and a copy of the catalog. `mailarkiv restore` unpacks such a file into a new or empty data directory and checks every byte before the directory can be used. [ADR 0018](adr/0018-backup-archive-format.md) describes the format.

A backup leaves out:

- **The search index.** A restored server builds a new one at its start, and search answers once it's built.
- **Sessions and sign-in lockouts.** Everyone signs in again after a restore.
- **The IMAP password key.** Back up the key file apart from the archive backups, and keep the two apart: anyone who holds both can read the saved IMAP passwords. Without the key, a restored archive collects nothing until each source's password is saved again.

A backup contains the secret address of every [SMTP source](#add-the-mail-server) in readable form. Anyone who can read it and connect from an allowed network can put mail into the archive. If a backup gets into the wrong hands, replace the addresses.

MailArkiv doesn't compress or encrypt backups. Pipe `--stdout` through tools you trust, and encrypt the disks that hold backups if you need that.

### Backing up

Run it as the user that owns the data directory, as for [the account commands](#accounts-and-passwords):

```sh
sudo -u mailarkiv mailarkiv backup --data-dir /var/lib/mailarkiv --output /srv/backup/mailarkiv-2026-12-21.tar
```

- **`--output PATH`:** a new file, created with mode 0600. An existing path, even a dangling symbolic link, is refused, and so is a path inside the data directory.
- **`--stdout`:** writes the backup to standard output, for a pipe. The report goes to standard error.

```sh
sudo -u mailarkiv mailarkiv backup --data-dir /var/lib/mailarkiv --stdout | zstd > /srv/backup/mailarkiv.tar.zst
sudo -u mailarkiv mailarkiv backup --data-dir /var/lib/mailarkiv --stdout | age -r age1... > /srv/backup/mailarkiv.tar.age
sudo -u mailarkiv mailarkiv backup --data-dir /var/lib/mailarkiv --stdout | ssh backup@backuphost 'cat > mailarkiv.tar'
```

In the container, run it in the server's container with `--stdout`. `-T` keeps Compose from adding a terminal, which would change the bytes:

```sh
docker compose exec -T mailarkiv mailarkiv backup --data-dir /data --stdout > /srv/backup/mailarkiv.tar
```

The backup reads a copy of the catalog taken at its start, which it keeps in `tmp/` until it ends. The server keeps importing, collecting, and deleting meanwhile, and what it stores after that start isn't in the backup. Leave room in the data directory for the copy: about the size of `catalog.db`.

### The report

```text
Messages in catalog: 1200
Originals backed up: 1198
Originals omitted:   2
Bytes written:       9842176 (9.8 MB)
Time taken:          1.4s

Omitted originals (showing 2 of 2):
  message 42: deleted during backup
  message 91: damaged
```

An original is omitted when it can't be backed up as it was captured:

- **missing:** its file is gone.
- **damaged:** its bytes no longer match their hash, or it can't be read.
- **deleted during backup:** someone deleted the message after the backup's start.

If `blobs/` itself is gone, as when its disk drops out, the backup stops instead of omitting every original.

The list shows the first 1,000, then `... and <N> more omitted originals.` A restored archive still lists the message of an omitted original, without the original.

Every 10 seconds, standard error gets a progress line: `So far: 600 of 1200 originals backed up, 0 omitted (4.9 MB).`

### Exit codes

| Code | Meaning                                                                                |
| ---- | -------------------------------------------------------------------------------------- |
| 0    | The backup finished, with every original.                                              |
| 3    | The backup finished and restores, but it omitted originals. Review the list.           |
| 1    | Refused before writing, or stopped: there's no usable backup. Standard error says why. |
| 2    | Wrong arguments. Standard error shows the usage.                                       |

A script keeps the file on 0 and 3, and alerts someone on 3. The time in the name gives each run its own file, so a failed run never removes an earlier backup:

```sh
#!/bin/sh
out=/srv/backup/mailarkiv-$(date +%F-%H%M%S).tar
sudo -u mailarkiv mailarkiv backup --data-dir /var/lib/mailarkiv --output "$out"
case $? in
  0) ;;
  3) echo "MailArkiv backup omitted originals; see the report" >&2; exit 3 ;;
  *) rm -f "$out"; exit 1 ;;
esac
```

Run from a systemd timer, exit 3 marks the service failed, which is right if your monitoring watches failed units: someone should read the omitted list. `SuccessExitStatus=3` would hide it.

A backup stopped by a full disk, a closed pipe, Ctrl-C, SIGTERM, or a crash lacks its last entry, and restore refuses it. A finished backup ends with `backup-complete.json`:

```sh
tar -tf mailarkiv.tar | tail -1
```

Each original sits at `blobs/ab/cd/<hash>`, so `tar` extracts one without MailArkiv:

```sh
tar -xf mailarkiv.tar blobs/3a/c4/3ac4574181e9b8c40ad98316a789b9ec793d71ab1dae368f393fa2e325f1c9f8
```

### Restoring

Restore into a directory that doesn't exist yet, or an empty one, as the user that will run the server. It never replaces an archive: a directory that holds anything is refused.

```sh
sudo install -d -o mailarkiv -g mailarkiv -m 0700 /var/lib/mailarkiv-restored
sudo -u mailarkiv mailarkiv restore --data-dir /var/lib/mailarkiv-restored --input /srv/backup/mailarkiv-2026-12-21.tar
zstd -dc /srv/backup/mailarkiv.tar.zst | sudo -u mailarkiv mailarkiv restore --data-dir /var/lib/mailarkiv-restored --stdin
```

Into a new container volume, which starts empty and belongs to user 65532. Replace `VERSION` with the release you run. Releases up to `2026.12.2` have no backup or restore command:

```sh
docker volume create mailarkiv-restored
docker run --rm -i -v mailarkiv-restored:/data \
  ghcr.io/maltehedderich/mailarkiv:VERSION restore --data-dir /data --stdin < /srv/backup/mailarkiv.tar
```

Then start the server on it, with the key. In `compose.yaml`, name the new volume. On a host, move the restored directory to the path the service uses:

```sh
sudo systemctl stop mailarkiv
sudo mv /var/lib/mailarkiv /var/lib/mailarkiv-old
sudo mv /var/lib/mailarkiv-restored /var/lib/mailarkiv
sudo systemctl start mailarkiv
```

On a new host there is no old directory to move. Restore's report:

```text
Messages in catalog: 1200
Originals restored:  1198
Originals omitted:   2
Bytes written:       9812400 (9.8 MB)
Time taken:          1.8s

This backup omitted 2 originals. Start MailArkiv and run Check integrity on the Status screen to review them.
```

Restore exits 0 when it finished, 1 when it refused or stopped, and 2 on wrong arguments. It refuses before it creates or changes the directory when the input isn't a MailArkiv backup (a compressed file needs decompressing first) or comes from a newer MailArkiv. A backup that is cut short or changed stops the restore partway.

Restore into the same MailArkiv version as the backup, or a newer one. A backup from a newer version restores, but an older server then refuses to start on it, with `startup failed` and cause `catalog`.

### After a restore

Run [Check integrity](#check-integrity) once the server is up. It lists each message whose original the backup omitted, by ID.

The restored archive holds what the catalog held at the backup's start:

- Messages captured after the backup aren't there. Collection resumes from the backup's position, so mail still in the mailboxes comes back at the next sync. Re-import uploads and archive files from that time. Mail that a mail server delivered over SMTP doesn't come back, because the server has handed it over.
- SMTP sources have the addresses they had at the backup. If you replaced one since then, the old address works again, so replace it again and enter the new one in the mail server.
- Messages deleted after the backup are back. Delete them again.
- Passwords are the ones the accounts had at the backup. Passwords set since then don't work.
- Accounts disabled since the backup are enabled again, and their passwords work. [Disable](#accounts-and-passwords) each of them again, best before you start the server on the restored archive.
- Older backups keep deleted messages until your rotation removes them.

### An unfinished restore

Restore writes `.restore-in-progress` into the directory before anything else and removes it last. If a restore stops for any reason, including a crash or a power loss, the marker stays, and `serve`, `account`, `import`, and `backup` refuse the directory with "That data directory holds an unfinished restore. Remove it and restore again." `serve` logs `startup failed` with cause `storage`.

Don't remove only the marker: the directory may lack originals or the catalog. Remove the directory, or empty the volume, and run the restore again.

### A restore drill

Test your backups now and then by restoring one into a scratch directory and starting a second server on another port, without the key, so it collects nothing:

```sh
sudo -u mailarkiv mailarkiv restore --data-dir /srv/drill --input /srv/backup/mailarkiv-2026-12-21.tar
sudo -u mailarkiv mailarkiv serve --data-dir /srv/drill --listen 127.0.0.1:8081
```

Sign in with an SSH tunnel to port 8081, check the message count and a search, and run [Check integrity](#check-integrity). Then stop the server and remove `/srv/drill`. In containers, restore into a scratch volume and run it with `-p 127.0.0.1:8081:8080` and no key secret.

## Recovery

At each start, before it accepts imports, the server:

- Removes leftover files in `tmp/` from imports that never finished. An import command running at that moment loses the file of its entry in progress and stops, and running it again stores that entry. A running backup's catalog copy stays; one a killed backup left goes.
- Finds unreferenced originals: stored files with no catalog entry, usually left by a crash between storing the file and writing its catalog entry.

Recovery never deletes a stored original. The status screen lists each unreferenced original by hash and size. It needs no action. Importing the same file again uses the stored copy.

Only a [deletion's](#deleting-messages) cleanup removes an original. While that cleanup is pending, recovery doesn't list the original as unreferenced, and the deleted message is never reported as missing or damaged. Recovery resumes unfinished cleanup at each start.

## Check integrity

On the status screen, under **Integrity**, press **Check integrity**. MailArkiv then:

- Checks that the catalog is consistent in itself.
- Looks for unreferenced originals: files under `blobs/` that no message uses.
- Reads the original of every message and compares its bytes with its hash.

The check changes nothing. It runs in the background, one at a time, so you can leave the page, and capture, search, and downloads go on. The screen shows how many originals it has checked. It reads every original once, so its duration depends on the archive's size and the disk. Mail that arrives or is deleted during the check causes no findings.

Run it after a [restore](#restoring), after a disk or filesystem problem, and now and then while you still have a good backup.

What it finds joins **Problems** on the status screen:

| Finding               | What it means                                                           | Next step                                                                                              |
| --------------------- | ----------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| Missing original      | The message's stored file is gone                                       | Import the original again, or delete the message if it was deleted on purpose, such as during a backup |
| Damaged original      | The stored file can't be read, or its bytes don't match its hash        | The same as for a missing original                                                                     |
| Unreferenced original | A stored file that no message uses, usually left by a crash             | None. Importing the same file again uses it                                                            |
| Catalog damaged       | The catalog can't be read in full, or its entries contradict each other | Stop the server and [restore](#restoring) the latest backup                                            |

A missing or damaged original shows its message's ID, capture date, size, and hash. The ID opens the message, with **Delete** and **History**. To get the original from an older backup, extract the file named by the hash and import it. For the hash `38f912ff…`, the file is under `blobs/38/f9/`:

```sh
tar -xf /srv/backup/mailarkiv-2026-12-21.tar --wildcards 'blobs/38/f9/38f912ff*'
```

The results stay until the next check finishes or the server restarts, and the log keeps them. If a damaged catalog keeps a check from reading some originals, the earlier findings about them stay. Deleting the message, or importing its original again in the browser, takes a finding off at once. The screen lists the first 100 findings and counts all of them. The log lists the first 1,000 of each check.

If the check can't read the catalog, `blobs/`, or a directory in it, it stops and says why. Earlier findings then stay:

- `MailArkiv isn't allowed to read all of the stored originals.` Fix the permissions on the storage location.
- `The folder with the stored originals is missing or isn't a folder.` Check that the storage location is mounted.
- `Reading the catalog or the stored originals failed.` Check the disk and the server log, then check again.

## Status screen and log

The status screen shows the latest start, what recovery and the latest [integrity check](#check-integrity) found, and every capture, recovery, download, search, and index failure since that start. Each signed-in page shows how many problems the status screen lists. A restart clears the failures from the screen, and the log keeps them.

It opens with three counts under **Archive**:

- **Captured:** the messages in the archive. A deleted message leaves this count at once, even while its cleanup is pending.
- **Indexed:** the messages search can find. During a rebuild it counts what the old index holds, because searches still use that one, and during the first build it grows with the index being built. It reads Unknown while search is Unavailable or Needs rebuild.
- **Couldn't be read:** the messages [processing](#processing) couldn't read. Search never finds them.

Once nothing waits to be processed or indexed, Indexed and Couldn't be read add up to Captured.

Its **Search** section shows:

- The search state: Available, Unavailable with the next start time, or Needs rebuild with its cause and since when.
- The indexing state: Up to date, Catching up, Building or Rebuilding with progress, Paused with the free space, or Stopped while search is Unavailable or Needs rebuild.
- How many messages wait to be indexed, and how many times the search process restarted since the server started.
- **Rebuild index**, unless search is Unavailable, a rebuild is running, or the first index is still being built.

Its **Processing** section counts messages Not processed yet, Processed with problems, and [Waiting to be read again](#reading-messages-again-after-an-upgrade). A message that waits also counts by its earlier result. While [deletions](#deleting-messages) are pending, it counts them and any stored originals their cleanup couldn't remove.

Its **SMTP intake** section says whether MailArkiv is Listening for [mail servers](#receive-mail-over-smtp) or Off. While it listens, **Connections turned away** counts connections from networks that no source allows, with the time and address of the latest. Scanners try every open mail port, so these aren't problems. A restart sets the count back to 0.

What goes wrong with SMTP is listed under **Problems**, with what to do about it:

- **Refused deliveries,** one entry for each reason and source, with a count and the last time: Unknown address, Network not allowed, No encryption, Encryption failed, Delivery interrupted, Storage full, Storage write failed, or Catalog write failed. The mail server keeps such a message and [tries again](#when-copies-cant-be-delivered). A restart clears these entries.
- **Quiet:** each source without a delivery [for 24 hours](#when-copies-cant-be-delivered), until its next delivery or its removal.
- **Certificate not loaded:** [your certificate's files](#the-certificate) changed and can't be used. MailArkiv keeps the earlier certificate until they can.
- **Certificate expires soon** or **Certificate expired:** [your certificate](#the-certificate) wasn't renewed in time, or the new files didn't reach MailArkiv.

The problem count adds each failure, each missing, damaged, or unreferenced original, a damaged catalog, each source with a problem, each quiet SMTP source, and each entry of refused deliveries, plus 1 while your certificate's files can't be used, 1 while it expires soon or has expired, 1 while search is Unavailable or Needs rebuild and 1 while indexing is Paused. A message whose original is missing or damaged counts once, however often that was noticed. Above 999, the count beside Status reads `999+`, and the status screen has the exact totals. When a search or index failure repeats with no success in between, the screen shows one entry with a count and the last time, and the count adds every repeat. A search process that fails for days can therefore show a large count.

The log is JSON lines on stderr, one object per event, with `time`, `level`, and `msg`. Failures have `"msg":"failure"` and a `category`:

| `category`                | Next step                                                                                         |
| ------------------------- | ------------------------------------------------------------------------------------------------- |
| `storage_full`            | Free disk space, then import the file again                                                       |
| `storage_write_failed`    | Fix the storage location, such as its permissions, then import the file again                     |
| `catalog_write_failed`    | Import the same file again. If this repeats, check the rest of the log                            |
| `stored_original_missing` | Import the original again, or delete the message. See [Check integrity](#check-integrity)         |
| `stored_original_damaged` | Import the original again, or delete the message. See [Check integrity](#check-integrity)         |
| `temp_file_not_removed`   | Check the permissions on `tmp/`. The file is harmless, and recovery tries again at the next start |

Where they apply, entries carry `message_id` and `content_hash`. Recovery logs `recovery finished` with its counts and `duration_ms`, and one `unreferenced original` line for each.

An integrity check logs:

| `level`       | `msg`                      | Fields                                                                                                                                                    | When                                                                         |
| ------------- | -------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------- |
| INFO          | `integrity check started`  | `total`                                                                                                                                                   | Someone started a check                                                      |
| INFO          | `integrity check finished` | `missing_original`, `damaged_original`, `unreferenced_original`, `catalog_damaged`, `duration_ms`, and `omitted_findings` when there were more than 1,000 | It ended, with exact counts                                                  |
| ERROR or WARN | `integrity finding`        | `category`. For an original also `content_hash` and `size`, and for a message's original `message_id` and `captured_at`                                   | Once for each of the first 1,000 findings. WARN for an unreferenced original |
| ERROR         | `integrity check stopped`  | `cause`: `permission_denied`, `storage_unreadable`, or `storage_error`                                                                                    | It couldn't read the catalog or the stored originals                         |

A check that a shutdown cuts short logs no end and reports nothing.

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

SMTP intake logs:

| `level` | `msg`                          | Fields                                                                                                                                                                                                                                               | When                                                                                 |
| ------- | ------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------ |
| INFO    | `smtp listening`               | `addr`, and `certificate`: `files` or `temporary`                                                                                                                                                                                                    | The SMTP port is open                                                                |
| WARN    | `delivery refused`             | `reason`: `unknown_address`, `network_not_allowed`, `no_encryption`, `tls_failed`, `interrupted`, `too_large`, `empty`, `too_many_connections`, or `unreadable_command`. `source_id` when it's known, and `error` for `tls_failed` and `interrupted` | Each refused delivery. The last four reasons are only in the log                     |
| ERROR   | `delivery not stored`          | `category`: `storage_full`, `storage_write_failed`, or `catalog_write_failed`, and `error`                                                                                                                                                           | A message arrived and couldn't be stored. The mail server tries again                |
| ERROR   | `certificate not loaded`       | `error`                                                                                                                                                                                                                                              | Your certificate's files changed and can't be used. Once for each change             |
| ERROR   | `smtp connection not accepted` | `error`                                                                                                                                                                                                                                              | The system couldn't hand over a new connection, for example with too many files open |

A connection from a network that no source allows has no log line. The status screen counts it.

Other lines about search and processing:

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

Neither the log nor the status screen contains subjects, mail addresses, the secret addresses of SMTP sources, names, message text, attachment or file names, search words or filters, passwords, session tokens, or account addresses. That includes anything the search process reports: it sends only closed codes and source locations. Processing results and problems aren't logged. Sign-in attempts and successful requests aren't logged.

## HTTPS and the reverse proxy

The session cookie is marked `Secure`, so browsers keep it only over HTTPS or on `localhost`. Over plain HTTP at any other address, the sign-in page says HTTPS is required.

MailArkiv doesn't serve HTTPS itself. Choose one:

- **Only on the server:** open `http://localhost:8080` there. From another machine, forward the port over SSH with `ssh -L 8080:127.0.0.1:8080 you@server`, then open `http://localhost:8080` locally.
- **Through a reverse proxy:** the proxy serves HTTPS and passes requests to MailArkiv. Serve MailArkiv at the root of its own host name, such as `https://archive.example.test/`, not under a path like `/mailarkiv/`.

### nginx

```nginx
server {
    listen 443 ssl;
    server_name archive.example.test;

    ssl_certificate     /etc/ssl/archive.example.test/fullchain.pem;
    ssl_certificate_key /etc/ssl/archive.example.test/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;

        client_max_body_size 150m;
        proxy_request_buffering off;
    }
}
```

- `client_max_body_size 150m` lets uploads up to the 150 MB limit through. nginx's default of 1 MiB refuses most messages with attachments. MailArkiv shows such an import as Failed and names the proxy's upload limit as the cause.
- `proxy_request_buffering off` streams each upload to MailArkiv as it arrives, instead of first writing a second copy to nginx's temp directory. The import screen then shows upload progress, then a separate storing state.
- `proxy_http_version 1.1` keeps streaming on for uploads sent in chunks. It's the default from nginx 1.29.7.
- `proxy_set_header Host $host` passes the browser's host name, which the server compares with the `Origin` and `Referer` headers.

Another proxy needs the same things: an upload limit of at least 150,000,000 bytes, uploads streamed rather than buffered, and the original host name passed through.

A proxy that answers with a timeout or a bad-gateway error, for example while MailArkiv is stopped, makes an import end in Unconfirmed.

If the proxy runs on another machine, set `--listen` to an address that only the proxy can reach. Traffic between the proxy and MailArkiv is plain HTTP and carries passwords and mail.

## Browsers

MailArkiv is tested in Chromium, which Chrome and Edge are built on. The [preview](#messages-the-preview-and-attachments) relies on two web standards that the browser enforces, the iframe `sandbox` attribute and the Content Security Policy.

Safari may refuse the session cookie over plain HTTP on `localhost`. If signing in there brings you back to the sign-in page, use HTTPS or another browser.

## Limits

- **Access to the files:** originals are plain files, and the catalog is a plain SQLite database. Anyone who can write to the data directory can change or delete them. A download or an [integrity check](#check-integrity) finds a changed original.
- **Encryption:** MailArkiv encrypts the saved IMAP passwords with [the key](#the-key). For the archived mail, use disk encryption.
- **Retention:** mail stays until an administrator [deletes it](#deleting-messages), and a deletion is permanent. There are no retention rules.
- **Senders:** rows show the From address as the message gives it, and anyone can forge one. MailArkiv doesn't read SPF, DKIM, or DMARC results.
