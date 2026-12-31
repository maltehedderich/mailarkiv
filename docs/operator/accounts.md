# Accounts and passwords

People sign in to MailArkiv with accounts that you manage on the server. Read this page to create the first one or another, to set a password, to let in someone who is locked out, or to disable the account of someone who leaves.

The web interface creates the first account. It can't add another or reset a password, and MailArkiv sends no email.

## Create the first account

Open MailArkiv. A new archive shows a setup page instead of the sign-in page. Enter an email address and a password of at least 12 characters, and press **Create the account**. **Messages** opens, and you're signed in.

**Whoever opens a new archive first can do this,** and that account sees everything you archive later. Create it before others can reach MailArkiv, or [set a setup code](#set-a-setup-code) before you start the server.

If the sign-in page opens instead, go through these reasons in order:

1. **The release is 2026.12.9 or older.** Those have no setup page. The log line with `"msg":"listening"` names the release. Use [`account create`](#use-the-account-commands).
2. **An identity provider is connected, and passwords are off.** Use [`account create --no-password`](#use-the-account-commands).
3. **The archive holds mail,** because someone ran `mailarkiv import` before there was an account. Use [`account create`](#use-the-account-commands).
4. **The archive has an account,** even a disabled one. This is the reason if none of the others is. If nobody you know created it, someone else got there first, so [start over](#start-over-with-an-empty-archive).

`account create` can make the first account at any time, also [before the server's first start](#use-the-account-commands).

## Set a setup code

With a code in the environment variable `MAILARKIV_SETUP_CODE`, the setup page also asks for that code. Set one when others can reach MailArkiv before you've created the first account.

1. Make a random code with `openssl rand -hex 16`.
2. Give it to the server, in place of `CODE`. Keep the quotes, because Compose can read a code without them as a number.
   - **With Docker Compose,** put this in a file `compose.override.yaml` beside `compose.yaml`, and run `docker compose up -d`:

     ```yaml
     services:
       mailarkiv:
         environment:
           MAILARKIV_SETUP_CODE: "CODE"
     ```

   - **As a Linux service,** run `sudo systemctl edit mailarkiv`, enter this, and run `sudo systemctl restart mailarkiv`:

     ```ini
     [Service]
     Environment="MAILARKIV_SETUP_CODE=CODE"
     ```

3. Open MailArkiv. The setup page now has a **Setup code** field.
4. Once you've created the account, the code has no effect any more. Delete the lines you added in step 2, and run that step's last command again.

- **Who can read it:** anyone who may use Docker or can read `compose.override.yaml`, and with systemd, every user of the server. If you don't trust them all, use [`account create`](#use-the-account-commands) before the server's first start instead.
- **Wrong codes:** 10 within 15 minutes block setup for 15 minutes, for everyone. Wait, or use `account create`, which needs no code.
- **An empty code:** if the variable is set and has no value, the server doesn't start, and logs `startup failed` with the cause `setup_code`. That's so even when the archive has an account. Give the variable a value, or remove it.

## Start over with an empty archive

Do this if someone else created the first account of your new archive. **It deletes the whole archive for good,** so make sure that you haven't brought in any mail.

With Docker Compose, stop the server and replace the volume:

```sh
docker compose down
docker volume rm mailarkiv-data
docker volume create mailarkiv-data
```

As a Linux service, stop the server and replace the data directory:

```sh
sudo systemctl stop mailarkiv
sudo rm -r /var/lib/mailarkiv
sudo install -d -o mailarkiv -g mailarkiv -m 0700 /var/lib/mailarkiv
```

Then [set a setup code](#set-a-setup-code), which also starts the server again.

## Use the account commands

As a Linux service:

```sh
sudo -u mailarkiv mailarkiv account create --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account create --no-password --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account set-password --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account disable --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account enable --data-dir /var/lib/mailarkiv EMAIL
```

With Docker Compose, while the server runs. The other commands work the same way:

```sh
docker compose exec mailarkiv mailarkiv account create --data-dir /data EMAIL
```

With Docker, before the server's first start. Replace `VERSION` with your release:

```sh
docker run --rm -it -v mailarkiv-data:/data \
  ghcr.io/maltehedderich/mailarkiv:VERSION account create --data-dir /data EMAIL
```

- **Which user:** run them as the user that owns the data directory, the same one that runs `serve`. Run as anyone else, including root, they refuse with "Run this as the user that owns the data directory." A root-run command could leave catalog files that the server's user can't open.
- **Passwords:** at least 12 characters, never given as an argument. On a terminal, `create` and `set-password` ask twice with echo off. Without a terminal, they read one line from stdin, so a script can pipe the password in. `disable` and `enable` ask for nothing. Nobody can change a password in the web interface, so you choose each one and pass it on. If you mistyped one, set it again.
- **Without a password:** `create --no-password` asks for nothing either. Until you set a password, that account can sign in only through [an identity provider](identity-provider.md), which needs the enterprise edition.
- **Addresses:** stored in lowercase. `Admin@example.test` creates and signs in as `admin@example.test`. An address can't be changed later.
- **While the server runs:** all four commands work without stopping it. `set-password` and `disable` end all of that account's sessions. `set-password` and `enable` lift any sign-in block on the address.
- **Sign-in limit:** 10 failed sign-ins for one address within 15 minutes block that address for 15 minutes, whether or not the account exists.
- **Sessions:** a session ends at sign-out, 12 hours after sign-in, when the account's password is set, or when the account is disabled.
- **Someone leaves:** accounts can't be removed, so disable theirs. Their open pages stop working at the next request, and signing in answers as it does for a wrong password. `account enable` undoes it, and the old password works again. Setting a new password doesn't: the account stays disabled, and the command says so. Their address stays in the import history of the mail they imported, and in [the access log](access-log.md).
- **A mistyped address:** create a new account with the right address, then disable the wrong one.
- **Accounts closed off before `disable` existed:** this guide used to recommend setting a password that nobody knows. Disable each of those accounts too. Otherwise the next `set-password` opens it again, and so does connecting [an identity provider](identity-provider.md).

Every account sees the whole archive. There are no roles.

**Enterprise edition.** [The access log](access-log.md) shows what each person did, and when an account command changed an account.
