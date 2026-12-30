# Identity provider settings

**Enterprise edition.** This page lists the environment variables that connect MailArkiv to an identity provider, and says what the automatic redirect and passwords beside the provider do. To connect a provider for the first time, follow [Sign in through an identity provider](identity-provider.md).

## Environment variables

The server reads these variables once, when it starts. An empty one counts as unset. If any of them is set, the first five are needed, and without one of those the server doesn't start. The public edition ignores them all.

| Variable                            | Value                                                                                                                                                                  |
| ----------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `MAILARKIV_PUBLIC_URL`              | The address people open MailArkiv at, without a path. HTTPS, or HTTP on `localhost`                                                                                    |
| `MAILARKIV_OIDC_NAME`               | The provider's name on the sign-in page, up to 100 characters                                                                                                          |
| `MAILARKIV_OIDC_ISSUER`             | The provider's issuer, exactly as it writes it itself. HTTPS, or HTTP on `localhost`                                                                                   |
| `MAILARKIV_OIDC_CLIENT_ID`          | The client ID from the provider                                                                                                                                        |
| `MAILARKIV_OIDC_CLIENT_SECRET_FILE` | The path of a file with the client secret, at most 4 KiB                                                                                                               |
| `MAILARKIV_OIDC_TRUST_ADDRESSES`    | `true` accepts addresses the provider doesn't mark as verified or not verified. [Read this first](identity-provider.md#addresses-the-provider-doesnt-mark-as-verified) |
| `MAILARKIV_OIDC_AUTO_REDIRECT`      | `true` sends people to the provider [without a click](#automatic-redirect)                                                                                             |
| `MAILARKIV_OIDC_ALLOW_PASSWORDS`    | `true` keeps [passwords](#passwords-beside-the-provider) on beside the provider                                                                                        |

The last three are `false` unless you set them. In a Compose file, write `"true"` with quotes.

`MAILARKIV_LICENSE_FILE` is the path of [the license file](enterprise-license.md). It isn't one of the five, but signing in through the provider doesn't work without it.

After a change, run `docker compose up -d`, and check that the log has a `provider sign-in` line with `"state":"on"`.

The provider always sends people back to `MAILARKIV_PUBLIC_URL`. Someone who starts at another address, such as an SSH tunnel, ends up at the public one.

`mailarkiv backup` doesn't save these settings. Keep copies of `compose.yaml`, `compose.override.yaml`, the client secret, and the license file.

## Automatic redirect

With `MAILARKIV_OIDC_AUTO_REDIRECT: "true"`, anyone without a session goes straight to the provider. Behind Cloudflare Access, a browser that has already passed Access then opens MailArkiv with no second sign-in.

- **`/sign-in?show=password` never redirects.** It shows the password form if passwords are on.
- **Signing out** ends the MailArkiv session and shows a page that stays put. Other tabs that had MailArkiv open show it too. The person may still be signed in at the provider, and the next time they open MailArkiv, that signs them in again. To sign out of Access as well, open `https://TEAM.cloudflareaccess.com/cdn-cgi/access/logout`, with your team name in place of `TEAM`.
- **A sign-in that fails** ends on the sign-in page, which says so and doesn't redirect.

## Passwords beside the provider

While a provider is connected, the server refuses every password, the right one included, and says that password sign-in is off. It stays that way while the provider is down and after the license has expired. Only you turn passwords on, with `MAILARKIV_OIDC_ALLOW_PASSWORDS: "true"` and `docker compose up -d`. The sign-in page then offers both.

**Every password set earlier works again then,** also that of someone you removed only at the provider. [Disable](accounts.md) those accounts first.

An account created with `--no-password` can't sign in with one until you run `account set-password` for it.
