# Fix sign-in through an identity provider

**Enterprise edition.** Read this page when people can't sign in to MailArkiv through your identity provider. It says how to let them in with a password while the provider is down or the license isn't valid, lists each reason that the log gives for a refused sign-in, and says where to look when it gives none.

## Let people in when the provider or the license fails

With passwords off, nobody new can sign in while the provider is down or the license isn't valid. People who are signed in stay so, and mail still arrives. These steps let people in with a password. They need no license and end no open session. Replace `EMAIL` with the person's address, and `archive.example.test` with MailArkiv's.

1. Find the reason in the last line of:

   ```sh
   docker compose logs mailarkiv | grep "provider sign-in" | grep -v started
   ```

   `provider_unreachable` or `provider_unusable` means the provider. Such a line appears only once someone has tried to sign in. `license_none`, `license_expired`, or `license_rejected` means the license. If you have a new license file, [put it in place](enterprise-license.md#put-the-new-license-in-place) and stop here.

2. Every password set earlier will work again. [Disable the account](accounts.md) of anyone who was removed only at the provider.
3. In `compose.override.yaml`, set `MAILARKIV_OIDC_ALLOW_PASSWORDS: "true"` under `environment`, then run `docker compose up -d`.
4. If the account has no password, or nobody knows it, set one:

   ```sh
   docker compose exec mailarkiv mailarkiv account set-password --data-dir /data EMAIL
   ```

5. Open `https://archive.example.test/sign-in?show=password` and sign in with it.
6. Once the provider or the license works again, take the setting out and run `docker compose up -d`. Passwords are refused again. Sessions started with one last until their 12 hours end.

If Cloudflare Access also protects MailArkiv's address and is down itself, nobody reaches the sign-in page. Open MailArkiv through [an SSH tunnel](https.md) instead.

## Why a provider sign-in failed

Each sign-in that MailArkiv refused or that didn't finish logs a line `provider sign-in failed` with a `reason`. The first five reasons show the person the same message, so nobody can find out which addresses have an account. If there's no such line, see [When the provider stops someone](#when-the-provider-stops-someone).

| `reason`                     | What happened                                                                                     | Next step                                                                                                                                                          |
| ---------------------------- | ------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `no_account`                 | No account has the address the provider sent                                                      | If the person should get in, create an [account](accounts.md) with that address                                                                                    |
| `address_unconfirmed`        | The provider didn't mark the address as verified                                                  | Have it verified there, or see [Addresses the provider doesn't mark as verified](identity-provider.md#addresses-the-provider-doesnt-mark-as-verified)              |
| `address_missing`            | The provider sent no address                                                                      | Allow the scope `email` for MailArkiv there                                                                                                                        |
| `linked_to_another_identity` | The account is linked to another user ID at this provider                                         | See [When people or the provider change](identity-provider.md#when-people-or-the-provider-change)                                                                  |
| `account_disabled`           | You disabled the account                                                                          | None, or `account enable`                                                                                                                                          |
| `not_this_browser`           | The browser that came back didn't start this sign-in, or it blocks cookies                        | Sign in again, with cookies allowed for MailArkiv                                                                                                                  |
| `used_or_expired`            | The sign-in was already used, took more than 10 minutes, or the server restarted meanwhile        | Sign in again                                                                                                                                                      |
| `token_rejected`             | The provider's answer failed a check, such as its signature or its expiry                         | Sign in again. If it repeats, check the server's clock                                                                                                             |
| `canceled`                   | The person stopped at the provider, or its policy refused them                                    | Check there who may sign in                                                                                                                                        |
| `provider_error`             | The provider answered with an error                                                               | With `provider_code` `invalid_client`, correct the client ID or the secret, then run `docker compose up -d --force-recreate`. Otherwise look at the provider's log |
| `provider_unreachable`       | The provider didn't answer within 5 seconds                                                       | Check that the server can reach it. Meanwhile, [let people in with a password](#let-people-in-when-the-provider-or-the-license-fails)                              |
| `provider_unusable`          | The provider answers, but its OpenID Connect document is missing, broken, or names another issuer | Compare `MAILARKIV_OIDC_ISSUER` with the `issuer` the provider gives                                                                                               |
| `internal`                   | MailArkiv itself failed. `error` says how                                                         | Fix the cause, such as a full disk                                                                                                                                 |

## When the provider stops someone

MailArkiv logs `provider sign-in started` each time it sends someone to the provider. If a person couldn't get in, and no `provider sign-in failed` line follows the `started` line from that time, the provider stopped them on a page of its own, or they gave up there. They never came back to MailArkiv, so only the provider's log can say why.

With Cloudflare Access, open **Zero Trust → Insights → Logs** in the Cloudflare dashboard and select **Access authentication logs**. Find the attempt by its time and the person's address. If Access refused it, check who the policy from [step 4](identity-provider.md#connect-cloudflare-access) allows.

A `started` line alone is no sign of a problem, because a sign-in that works logs nothing more. The line doesn't say who it was, so go by the time.
