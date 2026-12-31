# Sign in through an identity provider

**Enterprise edition.** People sign in to MailArkiv at your identity provider, such as Cloudflare Access, instead of with a password. This page connects one provider over OpenID Connect, up to the first sign-in. It also says what to do when people leave, when you change the provider, and how to go back to the public edition.

The enterprise edition is a container image of its own, `ghcr.io/maltehedderich/mailarkiv-enterprise`, and has no Linux archive. Each release is built on the public release with the same version. It works on the same data and has the same commands, so the rest of this documentation applies to it too. Signing in through a provider needs a [license file](enterprise-license.md).

What changes once a provider is connected:

- **Passwords are off.** The server refuses every password until you [turn them on](identity-provider-settings.md#passwords-beside-the-provider).
- **Only people with an account get in.** You still create each [account](accounts.md) on the server, with the address the person has at the provider. MailArkiv never creates one by itself.
- **The first sign-in links the account to the person's user ID at the provider.** From then on, that ID opens the account, even if the person's address changes there.

A session lasts 12 hours, as after a sign-in with a password.

## Connect Cloudflare Access

You need MailArkiv running [in a container](container.md) at an [HTTPS address](https.md), a license file, and access to Zero Trust in the Cloudflare dashboard. The container must be able to reach `https://TEAM.cloudflareaccess.com`.

In these steps, replace `TEAM` with your team name at Cloudflare, `archive.example.test` with MailArkiv's address, and `EMAIL` with a person's address.

1. **Check the accounts.** Everyone who should get in needs one with their address at Access. An account for this needs no password:

   ```sh
   docker compose exec mailarkiv mailarkiv account create --no-password --data-dir /data EMAIL
   ```

   [Disable](accounts.md) every account that nobody should use any more. That includes accounts you closed off earlier by setting a password that nobody knows, because Access lets their owners in without it.

2. **Create the application.** In the Cloudflare dashboard, open **Zero Trust → Access controls → Applications**. Select **Create new application**, then **SaaS application**. Type a name such as `MailArkiv` in **Application** and select the box that appears. Select **OIDC**, then **Add application**, and fill in:

   | Field                                  | Value                                            |
   | -------------------------------------- | ------------------------------------------------ |
   | **Scopes**                             | `openid` and `email`                             |
   | **Redirect URLs**                      | `https://archive.example.test/api/oidc/callback` |
   | **Proof Key for Code Exchange (PKCE)** | On                                               |

3. **Copy three values:** **Client secret**, **Client ID**, and **Issuer**. Cloudflare shows the secret only while you create the application.
4. **Say who may sign in.** Under **Access policies**, add a policy that allows these people. If you use a single login method, turn on **Apply instant authentication**, which skips Cloudflare's page for choosing one. Then select **Create**.

   If Access also protects MailArkiv's address, that is a second application, of the type **Self-hosted and private**. Give both the same policy. Otherwise Access lets someone through to MailArkiv and then refuses to sign them in.

5. **Save the secret and the license on the server,** readable only by the container's user. The first command waits for the secret: paste it, press Enter, then Ctrl+D. The second copies your license file, here `mailarkiv.license`:

   ```sh
   sudo install -o 65532 -g 65532 -m 0400 /dev/stdin /etc/mailarkiv/oidc-client-secret
   sudo install -o 65532 -g 65532 -m 0400 mailarkiv.license /etc/mailarkiv/mailarkiv.license
   ```

6. **Add the settings.** Put this in a file `compose.override.yaml` beside `compose.yaml`, with your client ID in place of `CLIENT_ID`. If you already have such a file, add these lines to it. Compose reads both files, and the key in `compose.yaml` stays:

   ```yaml
   services:
     mailarkiv:
       environment:
         MAILARKIV_LICENSE_FILE: /run/secrets/mailarkiv_license
         MAILARKIV_PUBLIC_URL: https://archive.example.test
         MAILARKIV_OIDC_NAME: Cloudflare Access
         MAILARKIV_OIDC_ISSUER: https://TEAM.cloudflareaccess.com/cdn-cgi/access/sso/oidc/CLIENT_ID
         MAILARKIV_OIDC_CLIENT_ID: CLIENT_ID
         MAILARKIV_OIDC_CLIENT_SECRET_FILE: /run/secrets/mailarkiv_oidc_secret
         MAILARKIV_OIDC_TRUST_ADDRESSES: "true"
       secrets:
         - mailarkiv_license
         - mailarkiv_oidc_secret

   secrets:
     mailarkiv_license:
       file: /etc/mailarkiv/mailarkiv.license
     mailarkiv_oidc_secret:
       file: /etc/mailarkiv/oidc-client-secret
   ```

   [Identity provider settings](identity-provider-settings.md) explains each one.

7. **Change the image.** In `compose.yaml`, replace the `image` line. `VERSION` is the version you run now, or a newer one, which is [an upgrade](upgrade.md):

   ```yaml
   image: ghcr.io/maltehedderich/mailarkiv-enterprise:VERSION
   ```

8. **Start it and read the log:**

   ```sh
   docker compose up -d
   docker compose logs mailarkiv
   ```

   Look for a `license` line with `"state":"valid"` and a `provider sign-in` line with `"state":"on"`. If you find `startup failed` with cause `sign_in` instead, its `error` names the setting to correct.

9. **Sign in.** Open `https://archive.example.test` and choose **Sign in with Cloudflare Access**. If MailArkiv doesn't let you in, the log has a line `provider sign-in failed` with a [reason](identity-provider-problems.md#why-a-provider-sign-in-failed).

To let people in [without a click](identity-provider-settings.md#automatic-redirect) after that, turn on the automatic redirect.

## Addresses the provider doesn't mark as verified

A provider can mark a person's address as verified, and MailArkiv accepts only verified ones. Access sends the address without any mark, so it needs `MAILARKIV_OIDC_TRUST_ADDRESSES: "true"`. MailArkiv then accepts an address that has no mark. It still refuses one that is marked as not verified.

**Never turn it on for a provider where people can change their own address.** Someone there could enter a colleague's address and open that account. With Access, the address comes from the login methods you allow, so check the same for each of them.

## Connect another provider

Check the accounts as in step 1 [above](#connect-cloudflare-access). Register MailArkiv at the provider as a web application with a client secret and the return address `https://archive.example.test/api/oidc/callback`. Then go on from step 5 with that provider's values, and leave out `MAILARKIV_OIDC_TRUST_ADDRESSES`. The provider must support:

- **Discovery.** `ISSUER/.well-known/openid-configuration` answers over HTTPS. Copy the `issuer` in that document to `MAILARKIV_OIDC_ISSUER` exactly, with or without a slash at the end.
- **The authorization code flow,** with the scopes `openid` and `email`. The client signs in with HTTP Basic, which providers call `client_secret_basic`.
- **Signed ID tokens,** with a key the provider publishes, such as `RS256`. `HS256` doesn't work.
- **Verified addresses.** It sends `email_verified` with the address. If it doesn't, see [the section above](#addresses-the-provider-doesnt-mark-as-verified).

## When people or the provider change

- **Someone leaves:** [disable](accounts.md) their MailArkiv account too. Removing them at the provider stops the next sign-in there, but an open session goes on for up to 12 hours, and their password works whenever passwords are on.
- **Someone was removed at the provider and added again:** Access gives them a new user ID, so MailArkiv refuses them with the reason `linked_to_another_identity`. Make sure it's the same person, then run `account disable` and `account enable`. That clears the link, and their next sign-in goes by address again.
- **Someone's address changes at the provider:** there's nothing to do. Their account keeps its old address in MailArkiv.
- **You change the provider:** links to the old one no longer count, so each person's next sign-in goes by address again. A new application in Access counts as a new provider, because its issuer is new. Before you connect it, check that every address belongs to the same person there, and disable the accounts of people who have left, including those closed off with a password that nobody knows.
- **You restore a backup:** the links are the ones from the backup, and accounts disabled since then are enabled again. See [After a restore](restore.md#after-a-restore).

## Go back to the public edition

1. Anyone whose account has no password needs one. Set it with `account set-password`.
2. In `compose.yaml`, change the `image` line back to `ghcr.io/maltehedderich/mailarkiv` with the same version.
3. Take the lines from step 6 [above](#connect-cloudflare-access) out of `compose.override.yaml`, and the one for [the access log](access-log.md#turn-it-off) if there is one, or delete the file if it holds nothing else. Then run `docker compose up -d`.

Passwords work again, and disabled accounts stay disabled.
