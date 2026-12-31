# Renew the enterprise license

**Enterprise edition.** Signing in through [an identity provider](identity-provider.md) and [the access log](access-log.md) need a license file with a last day. This page says where to see that day, what stops after it, and how to put a new file in place.

## Check the last day

The [status screen](status.md) shows the license's last day under **License**. From 30 days before it, every signed-in page counts the license as a problem, and [the log](logs.md#sign-in-through-an-identity-provider) warns once a day.

## What stops after the last day

The last day ends at midnight UTC. After that, nobody can sign in through the provider. With passwords off, nobody new gets in until you renew the license or [turn passwords on](identity-provider-problems.md#let-people-in-when-the-provider-or-the-license-fails).

The access log closes too, so nobody can read or download it. MailArkiv still records who does what as long as the old file stays in place, and you can read all of it once you've renewed the license.

Nothing else stops: open sessions continue, mail still arrives, and the server starts as usual.

## Put the new license in place

Put the new file, here `new.license`, in place of the old one and restart the server. It reads the file only when it starts, and a restart ends no session:

```sh
sudo install -o 65532 -g 65532 -m 0400 new.license /etc/mailarkiv/mailarkiv.license
docker compose restart mailarkiv
docker compose logs mailarkiv
```

The last `license` line must have `"state":"valid"` and the new day in `expires`. If you keep [an access log](access-log.md), the last `access log` line must have `"state":"on"`.

If the `license` line has `"state":"rejected"`, MailArkiv can't use the file, and the access log records nothing until it can. The line's `reason` says why:

| `reason`        | What it means                                                                                                                            |
| --------------- | ---------------------------------------------------------------------------------------------------------------------------------------- |
| `missing`       | No file is at the path in `MAILARKIV_LICENSE_FILE`                                                                                       |
| `unreadable`    | The server may not read the file. It must belong to user 65532, as after the command above                                               |
| `invalid`       | The file isn't a license that this version accepts, for example because it was cut short on the way. Copy it again exactly as you got it |
| `no_public_key` | This build accepts no license. Use a published release                                                                                   |
