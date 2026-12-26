# Accounts and passwords

People sign in to MailArkiv with accounts that you manage on the server. Read this page to create one, to set a password, to let in someone who is locked out, or to disable the account of someone who leaves.

The web interface can't create an account or reset a password, and MailArkiv sends no email.

```sh
sudo -u mailarkiv mailarkiv account create --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account create --no-password --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account set-password --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account disable --data-dir /var/lib/mailarkiv EMAIL
sudo -u mailarkiv mailarkiv account enable --data-dir /var/lib/mailarkiv EMAIL
```

- **Versions:** `disable` and `enable` come with the first release after `2026.12.4`, and `--no-password` with the first one after `2026.12.7`.
- **Which user:** run them as the user that owns the data directory, the same one that runs `serve`. Run as anyone else, including root, they refuse with "Run this as the user that owns the data directory." A root-run command could leave catalog files that the server's user can't open.
- **Passwords:** at least 12 characters, never given as an argument. On a terminal, `create` and `set-password` ask twice with echo off. Without a terminal, they read one line from stdin, so a script can pipe the password in. `disable` and `enable` ask for nothing.
- **Without a password:** `create --no-password` asks for nothing either. Until you set a password, that account can sign in only through [an identity provider](identity-provider.md), which needs the enterprise edition.
- **Addresses:** stored in lowercase. `Admin@example.test` creates and signs in as `admin@example.test`. An address can't be changed later.
- **While the server runs:** all four commands work without stopping it. `set-password` and `disable` end all of that account's sessions. `set-password` and `enable` lift any sign-in block on the address.
- **Sign-in limit:** 10 failed sign-ins for one address within 15 minutes block that address for 15 minutes, whether or not the account exists.
- **Sessions:** a session ends at sign-out, 12 hours after sign-in, when the account's password is set, or when the account is disabled.
- **Someone leaves:** accounts can't be removed, so disable theirs. Their open pages stop working at the next request, and signing in answers as it does for a wrong password. `account enable` undoes it, and the old password works again. Setting a new password doesn't: the account stays disabled, and the command says so. Their address stays in the import history of the mail they imported.
- **A mistyped address:** create a new account with the right address, then disable the wrong one.
- **Accounts closed off before `disable` existed:** this guide used to recommend setting a password that nobody knows. Disable each of those accounts too. Otherwise the next `set-password` opens it again, and so does connecting [an identity provider](identity-provider.md).

Every account sees the whole archive. There are no roles.
