# Quick start

Try MailArkiv on one computer: start it with Docker, archive a message, and find it again. Read this page if MailArkiv is new to you. You need Docker on Linux or a Mac, and a browser. If you then [set MailArkiv up for good](#set-it-up-for-good) with Docker on the same computer, the account and the mail stay.

## Start MailArkiv

1. Download the newest release, and start it:

   ```sh
   docker pull ghcr.io/maltehedderich/mailarkiv:latest
   docker run -d --name mailarkiv -p 127.0.0.1:8080:8080 \
     -v mailarkiv-data:/data ghcr.io/maltehedderich/mailarkiv:latest
   ```

2. Open `http://localhost:8080`. MailArkiv asks you to create the first account. Enter your email address, which you sign in with, and a password of at least 12 characters. MailArkiv sends no mail to the address.
3. Press **Create the account**. **Messages** opens and says "No mail yet."

   - **Docker runs on another machine:** forward the port first with `ssh -L 8080:127.0.0.1:8080 you@server`, and keep that connection open. Browsers stay signed in only on `localhost` or [over HTTPS](https.md).
   - **The page doesn't open:** run `docker logs mailarkiv`. A line with `"msg":"listening"` means that the server runs. For a line with `startup failed`, look up its [`cause`](startup.md#startup).
   - **The sign-in page opens instead:** the volume `mailarkiv-data` already has an account, such as from an earlier try. Sign in with it. Release 2026.12.9 and older have no setup page, so [create the account with a command](accounts.md#use-the-account-commands).
   - **Safari opens the sign-in page after you create the account:** use another browser, and sign in. [Browsers](requirements.md#browsers) says why.

## Archive your first message

1. Get a message as an `.eml` file. Many mail programs can save one, or make one on the computer that has the browser:

   ```sh
   cat > hello.eml <<'END'
   From: Anna Schmidt <anna@example.test>
   To: ben@example.test
   Subject: Hello from the archive
   Date: Mon, 21 Dec 2026 09:00:00 +0100
   Message-ID: <hello@example.test>

   This is my first archived message.
   END
   ```

2. Open **Import**, press **Choose a file** and pick it, then press **Import**. A notification says **Archived**. If it says something else, look that up in [Import single .eml files](import-files.md).
3. Open **Messages** and search for a word from the message, such as `hello`. A new message can take up to 60 seconds to show in the results.
4. Open the message to read it. **History** shows how it got into the archive, and **Download original** saves the exact bytes that arrived.

## Set it up for good

The server from this page doesn't start again after a reboot, and only this computer can reach it. To keep MailArkiv running on this computer with Docker, follow the steps below.

On another server, or [on Linux without Docker](linux-service.md), you start with an empty archive. To take the trial's account and mail along, write a backup before you remove the container, and [restore it](restore.md) there:

```sh
docker exec mailarkiv mailarkiv backup --data-dir /data --stdout > mailarkiv.tar
```

The steps:

1. Note the version that the trial ran, which the log line with `"msg":"listening"` names. Then remove the container. The account and the mail stay in the volume `mailarkiv-data`:

   ```sh
   docker logs mailarkiv
   docker stop mailarkiv
   docker rm mailarkiv
   ```

2. [Install with Docker](container.md), with that version or a newer one. An older one may refuse to start on this archive. The Compose file uses the same volume, so your account and mail are there.
3. [Set up HTTPS](https.md), so that you can sign in from other machines.
4. [Choose how to bring mail in](bring-mail-in.md): from mailboxes, from a mail server, or from another archiver.
5. [Back up the archive](backup.md) before you rely on it.

If you don't want to keep anything, remove the container as in step 1. Then `docker volume rm mailarkiv-data` deletes the account and every archived message for good.
