# Upgrade MailArkiv

This page takes you to a newer version, in the container or as a Linux service, and back again if you have to. Read it before every upgrade: once a newer version has updated the catalog, only a backup from before the upgrade brings the old version back.

## Steps

1. **Read the release notes** of every version after yours on the [releases page](https://github.com/maltehedderich/mailarkiv/releases).
2. **[Back up the archive](backup.md)** with the version that runs now, and keep that backup until you're sure you'll stay on the new one. Versions up to `2026.12.2` have no backup command. For those, stop the server and copy the whole data directory.
3. **Check the free space** on the disk that holds the data directory. See [Space for an upgrade](#space-for-an-upgrade).
4. **Install the new version:**

   - **In the container,** change the version in `compose.yaml`, then run:

     ```sh
     docker compose pull
     docker compose up -d
     ```

   - **As a Linux service,** run the [install commands](linux-service.md#install-a-release-without-containers) with the new version, or [build it from source](build-from-source.md). Then run:

     ```sh
     sudo systemctl daemon-reload
     sudo systemctl restart mailarkiv
     ```

5. **Check the start** with `docker compose logs mailarkiv` or `journalctl -u mailarkiv`. The line with `"msg":"listening"` must name the new release in `version`. The server updates the catalog before it writes that line, so with a large archive it can take a while. If you see `startup failed` instead, look up its [`cause`](startup.md#startup).

Afterwards, the server can [read some messages again](processing.md#reading-messages-again-after-an-upgrade) in the background, because a new version reads some mail differently. You don't have to do anything, and the archive works meanwhile.

`mailarkiv import` must always have the server's version. [Import from another archiver](import-archive.md) says why.

## Space for an upgrade

The upgrade that adds SMTP sources, to catalog version 8 in release `2026.12.4`, copies the table of history entries at the first start. Keep free space for it where the data directory is. Measured with 5,000,000 synthetic messages with one entry each:

| Entries from           | Catalog before | Free space needed | Growth that stays |
| ---------------------- | -------------- | ----------------- | ----------------- |
| An archive file import | 2.3 GB         | 1.7 GB            | 0.7 GB            |
| IMAP collection        | 2.3 GB         | 0.7 GB            | 0.3 GB            |

Either took under a minute on a laptop's SSD, and the server answers only afterwards. If the space runs out, the server doesn't start, with cause `catalog`, and the catalog stays at its old version. Free some space and start again.

## Go back to the previous version

An older version refuses to start once a newer one has updated the catalog. The log then shows `startup failed` with cause `catalog` and `the catalog is newer than this binary`. The way back is the backup you made before the upgrade:

1. Stop the server, and install the old version the way you installed the new one. If the upgrade didn't update the catalog, the old version starts, and you're done.
2. If it refuses to start, [restore the backup](restore.md) into a new data directory with the old version, and start the server on that one.
3. Do what [After a restore](restore.md#after-a-restore) lists. The backup lacks everything that happened since: new mail, deletions, and changed passwords.

If you copied the data directory instead, put the copy back in its place while the server is stopped.
