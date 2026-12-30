# Install with Docker

MailArkiv runs as a single container. This page takes you from the volume and the key to a running server with Docker Compose and the first account, and explains the settings in the Compose file. Read it to install MailArkiv on a server that has Docker.

Each release publishes an image for Linux on amd64 and arm64:

- `ghcr.io/maltehedderich/mailarkiv:2026.12.9` is one release. Versions are `YEAR.MONTH.N`, where N counts that month's releases from 0, so `2027.1.0` is the first one of January 2027.
- `ghcr.io/maltehedderich/mailarkiv:latest` is the newest release.

Name a version in your setup, so that MailArkiv changes only when you change it.

The image holds the server and the search program, and nothing else: no shell and no package manager. It runs as user 65532, not root, and writes only to one volume at `/data` (the catalog, the originals, and the search index). For IMAP collection, mount the [key](key.md) read-only as a secret file outside `/data`.

Create the data volume, and the key on the host. In every command on this page, replace `VERSION` with the newest version on the [releases page](https://github.com/maltehedderich/mailarkiv/releases). If you did the [Quick start](quick-start.md) on this computer, the volume exists, and the first command leaves it as it is:

```sh
docker volume create mailarkiv-data
sudo install -d -o 65532 -g 65532 -m 0700 /etc/mailarkiv
docker run --rm -v /etc/mailarkiv:/etc/mailarkiv \
  ghcr.io/maltehedderich/mailarkiv:VERSION key create --data-dir /data /etc/mailarkiv/mailarkiv.key
```

To store the key in a secret manager, Docker Swarm, Podman, or Kubernetes instead of a host file, print a new key with no mounts:

```sh
docker run --rm ghcr.io/maltehedderich/mailarkiv:VERSION key create --stdout
```

Then download the release's `compose.yaml` to a directory of its own on the server. Its `image` line names that release. Until there's an account, anyone who can open MailArkiv can create it. At first that's only the users of this server. If you don't trust them all, or you change the `ports` line, [set a setup code](accounts.md#set-a-setup-code) before you start the server. Start it from that directory:

```sh
curl -fLO https://github.com/maltehedderich/mailarkiv/releases/download/VERSION/compose.yaml
docker compose up -d
docker compose logs mailarkiv
```

When the log has a line with `"msg":"listening"`, open `http://localhost:8080` on the server and [create the first account](accounts.md#create-the-first-account). From another machine, first forward the port with `ssh -L 8080:127.0.0.1:8080 you@server`. Then [set up HTTPS](https.md) to reach MailArkiv from other machines, and [choose how to bring mail in](bring-mail-in.md).

- **Listening:** inside the container the server listens on every address, because the default, `127.0.0.1`, can't be reached through a published port. The `ports` line publishes it on the host's `127.0.0.1` only, like a server [without a container](linux-service.md#set-up-the-server). Put a reverse proxy in front as in [Set up HTTPS](https.md). A proxy in a container on the same Compose network reaches `http://mailarkiv:8080` instead, and the `ports` line can go.
- **The volume:** `external: true` keeps `docker compose down -v` from deleting the archive. Compose also doesn't create an external volume, which is why you do.
- **The key:** `MAILARKIV_KEY_FILE` names the mounted secret path without replacing the image's default `serve` command. Docker Compose bind-mounts `file:` secrets read-only at `/run/secrets/<name>` and ignores `uid` and `mode` attributes on them, so `/etc/mailarkiv/mailarkiv.key` on the host must belong to user 65532 (mode `0600` or `0400`). Compose `environment:` secrets don't work with `read_only: true`. Back up `/etc/mailarkiv/mailarkiv.key` apart from `/data`.
- **The settings:** `read_only`, `cap_drop`, and `no-new-privileges` take away rights the server doesn't use. It writes only to `/data` and needs no capabilities.
- **Restarting:** Docker starts the server again after a crash, and collection carries on. After `docker compose stop` it stays stopped, also when Docker itself restarts. `docker kill` counts as a stop too. While the server can't start, Docker keeps trying, with waits that double up to a minute, and `docker compose logs mailarkiv` shows a `startup failed` line with its [cause](startup.md#startup) for each try.
- **Accounts:** while the server runs, `docker compose exec mailarkiv mailarkiv account set-password --data-dir /data EMAIL` sets a password, and the other `account` commands work the same way. See [Accounts and passwords](accounts.md).
- **Archive files:** `docker compose exec` also runs [an archive file import](import-archive.md#in-the-container), with the file in a mounted directory.
- **Directories instead of volumes:** a host directory mounted at `/data` must belong to user 65532: `sudo install -d -o 65532 -g 65532 -m 0700 /srv/mailarkiv/data`. With another owner, `serve` exits with `startup failed` and `permission denied` in `error`. The cause is `lock`, because it can't create its lock file, or `storage` if it can't even look into the directory. To give an existing directory to that user, stop the container and run `sudo chown -R 65532:65532 /srv/mailarkiv/data`. `account create` refuses with "Run this as the user that owns the data directory."
- **Stopping:** `docker compose stop` sends SIGTERM, and the server stops as described in [Run it as a service](linux-service.md#run-it-as-a-service), within Docker's 10 seconds.
- **Licenses:** `docker compose cp mailarkiv:/usr/share/doc/mailarkiv ./licenses` copies two files to a new directory, `licenses`: `LICENSE`, MailArkiv's license, and `THIRD-PARTY-LICENSES`, the licenses of the software built into the server and the search program.
- **Upgrading:** see [Upgrade MailArkiv](upgrade.md).
