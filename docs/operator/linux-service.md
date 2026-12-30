# Install on Linux without Docker

MailArkiv runs on Linux without a container, as a systemd service. This page covers installing a release, setting up the user and the data directory, running the service, and creating the first account. Read it to install MailArkiv without Docker, or to change how the service starts.

## Install a release without containers

Each release has a Linux archive for amd64 and one for arm64 on its [release page](https://github.com/maltehedderich/mailarkiv/releases). It holds:

- `mailarkiv`, the server, with the web interface inside it.
- `mailarkiv-search`, the search program, which the server starts and supervises.
- `mailarkiv.service`, the systemd unit.
- `LICENSE`, MailArkiv's license, and `THIRD-PARTY-LICENSES`, the licenses of the software built into the two programs.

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

To move an installed MailArkiv to a newer version, see [Upgrade MailArkiv](upgrade.md).

## Set up the server

Run MailArkiv as its own user, which owns the data directory and the directory of [the key](key.md):

```sh
sudo useradd --system --home-dir /var/lib/mailarkiv --shell /usr/sbin/nologin mailarkiv
sudo install -d -o mailarkiv -g mailarkiv -m 0700 /var/lib/mailarkiv /etc/mailarkiv
```

As that user, create the key:

```sh
sudo -u mailarkiv mailarkiv key create --data-dir /var/lib/mailarkiv /etc/mailarkiv/mailarkiv.key
```

Create the key before the service starts: the service names it, and the server doesn't start when the file is missing. If you don't collect over IMAP, skip the key and [take it out of the service](#changing-the-service).

`--data-dir` is required on every command. There's no default, so a wrong working directory can't start a second, empty archive.

## Run it as a service

The systemd unit, [`mailarkiv.service`](../../deploy/mailarkiv.service), was installed with the programs. Until there's an account, anyone who can open MailArkiv can create it. At first that's only the users of this server. If you don't trust them all, [create the account with a command](accounts.md#use-the-account-commands) before you start the service. Start it:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now mailarkiv
journalctl -u mailarkiv
```

The server listens on `127.0.0.1:8080`, so nothing outside the host can reach it. When the log has a line with `"msg":"listening"`, open `http://localhost:8080` on the server and [create the first account](accounts.md#create-the-first-account). From another machine, first forward the port with `ssh -L 8080:127.0.0.1:8080 you@server`. Then [set up HTTPS](https.md) to reach MailArkiv from other machines, and [choose how to bring mail in](bring-mail-in.md).

- **Restarting:** systemd starts the server again 5 seconds after a crash or any other exit, and collection carries on. After `sudo systemctl stop mailarkiv` it stays stopped until you start it or the host boots. `sudo systemctl disable mailarkiv` keeps it from starting at boot.
- **When it can't start:** systemd tries again every 5 seconds and doesn't give up. `journalctl -u mailarkiv` shows a `startup failed` line with its [cause](startup.md#startup) for each try. `status=217/USER` there means the `mailarkiv` user is missing, and `status=226/NAMESPACE` that `/var/lib/mailarkiv` is.
- **What it can write:** the data directory and a private `/tmp`. The rest of the file system is read-only for the server, and home directories are hidden from it.

On SIGTERM or SIGINT, the server gives requests and SMTP deliveries in progress 5 seconds, then exits with code 0. A delivery that is cut off isn't archived, and the mail server sends it again. Within the same 5 seconds it stops processing, indexing, the search process, and the parse workers. A batch that the index hadn't saved is sent again after the next start.

## Changing the service

Put changes in a drop-in, which stays when you install a newer unit. `sudo systemctl edit mailarkiv` opens one. To run without a key:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/mailarkiv serve --data-dir /var/lib/mailarkiv
```

The empty `ExecStart=` clears the shipped line. [Options of serve](commands.md#options-of-serve) lists what you can set. To listen elsewhere, repeat the shipped line with `--listen ADDR` added, such as `--listen 127.0.0.1:9000`. For another data directory, change `--data-dir` and add a `ReadWritePaths=` line with its path.

`sudo systemctl restart mailarkiv` applies the change.
