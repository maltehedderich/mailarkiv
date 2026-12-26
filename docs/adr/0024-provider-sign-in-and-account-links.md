# ADR 0024: Link accounts to an identity provider

**Status:** Adopted, 2026-12-26. Changes the hook from [ADR 0021](0021-sign-in-routes-from-another-program.md).

## Context

The enterprise edition signs people in through an OpenID Connect provider. The hook from ADR 0021 let it add routes and open an account by its address, with `identity.SignInVerified`. That wasn't enough:

- **An address can change hands.** A provider can give a former colleague's address to someone new, who would then get the old account.
- **The hook couldn't fail.** A server with a wrong provider setting started anyway, and people found out at the sign-in page.
- **A password was a way around the provider,** and the sign-in page didn't know that there was one.
- **A license that is about to expire had no place** on the status screen.

## Decision

**The hook returns `cli.Additions` or an error.** `Additions` holds the provider sign-in, a function that reports the license, and a task that runs beside the server. An error stops the start with cause `sign_in`. `cmd/mailarkiv` still passes nil, and nothing changes in the public program.

**The other program proves who someone is. This repository decides what that opens.** The other program talks to the provider, checks its answer, and says whether an address is confirmed. The accounts, the links, the pages, and the refusal of passwords are here, as ADR 0021 requires.

**An account is linked to the provider's issuer and user ID,** in the table `account_link`. `LinkAndSignIn` makes the link at the first sign-in, when the person is matched by address. After that, `SignInLinked` goes by the link alone. They replace `SignInVerified`.

- An account has one link, and an identity opens one account. The database enforces both.
- Another user ID from the same issuer is refused. A link from another issuer no longer counts, because the operator has changed the provider, and the next sign-in replaces it.
- `account enable` clears the link. That is the way back in for someone the provider removed and added again under a new ID.
- No provider sign-in creates an account, because every account sees the whole archive.

**Both ways to sign in store the session through one function,** `storeSession` in `internal/identity`. It adds the session only if the account isn't disabled, inside the caller's transaction, so `account disable` also stops a sign-in that is under way. The constitution allows a second way to do something only with a plan to converge. Here only the proof differs, a password or a provider's answer, and every later rule about sessions belongs in that function.

**While a provider is connected, the server refuses every password,** unless the operator turns passwords on. It answers before it reads the request, so the answer is the same for every address and counts no failed sign-in. An account can do without a password. Its hash is then `NULL`, and a password sign-in to it costs and answers the same as a wrong password.

**The way back from the provider goes through `/sign-in`.** The session cookie is `SameSite=Strict`, so a browser that comes from another site leaves it out, also after a redirect. The sign-in page is a static file that needs no cookie. It reads the session with `fetch`, which does send it, and then opens the page the person wanted.

We rejected:

- **Matching by address at every sign-in.** It needs no table, but an address that changes hands opens the old account.
- **Passwords that turn on by themselves while the provider is down.** Whoever can cut that connection could then turn them on.
- **A random password in place of `NULL`.** Nothing could then tell that the account has none.
- **A second hook for the license and the task.** The two would have to be kept in step.

## Checks

- **On 2026-12-23,** in Chromium and WebKit with two HTTPS sites: the page that a redirect from another site leads to didn't get the `Strict` cookie. That page's own `fetch` did.
- **On 2026-12-26,** the browser tests ran against `internal/testkit/providertest`, a program built on the hook whose provider is a page on another site. They cover the button, the automatic redirect, sign-out in several tabs, refusals, and a provider that can't be reached.

## Consequences

- A change to `cli.Extend`, `cli.Additions`, `web.ProviderSignIn`, `web.LicenseStatus`, `web.SignInPage`, or the sign-in functions of `internal/identity` can break the private build, and this repository's CI won't notice.
- The exception to principle I in ADR 0021 now covers these types too. They have one caller, in another repository.
- With passwords off and the provider down, nobody new gets in until the operator turns passwords on and restarts the server. [Fix sign-in through an identity provider](../operator/identity-provider-problems.md#let-people-in-when-the-provider-or-the-license-fails) has the steps.
