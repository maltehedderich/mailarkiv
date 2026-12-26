# ADR 0021: Let another program add sign-in routes

**Status:** Adopted, 2026-12-23. Amended 2026-12-26: the hook returns `cli.Additions` or an error instead of routes, and `SignInLinked` and `LinkAndSignIn` replace `SignInVerified` ([ADR 0024](0024-provider-sign-in-and-account-links.md)).

## Context

MailArkiv will also be sold in an enterprise edition with closed-source features, single sign-on first. It's built from this code in a private repository. The [Functional Source License](../../LICENSE) (FSL) binds everyone except the copyright holder, so the maintainer can ship the same code under commercial terms.

Until now the commands were in `package main`, so no other program could run them. The route table was fixed, and only a password could start a session.

## Decision

**This repository offers one hook.** `cli.Main` takes a function that runs before the server listens and returns public `GET` routes. `web.SetSessionCookie` and `identity.SignInVerified` let such a route sign someone in. `cmd/mailarkiv` passes nil, so in the public program nothing calls `SignInVerified` and a password stays the only way in.

**These stay here, whichever edition uses them:**

- **Migrations.** The catalog refuses a binary older than itself, so a private migration would stop an operator from going back to the public edition.
- **The interface,** including a sign-in button that only the enterprise edition shows.
- **Access rules on mail,** such as per-source permissions. They touch every query, so they can't be added from outside.

**Closed code never reaches this repository, not even on a branch.** A pushed commit counts as published, and the FSL grant can't be withdrawn. Outside code comes in only under the [terms for contributions](../../CONTRIBUTING.md#terms-for-contributions), which let the maintainer sell it too.

**Exception to principle I of the constitution:** the hook has one caller, and that caller is in another repository. Without it, the enterprise edition can't be built. The simpler alternative, patching these files during the private build, would break whenever nearby lines change.

We rejected **single sign-on as a separate process,** like the search program. It would add a process and a protocol for two routes.

## Checks on 2026-12-23

A test route added through the hook signed an account in without a password, and that session opened the message list. The public program answered 401 on the same path.

## Consequences

- Anyone can write their own single sign-on against the hook. The FSL allows that for any use that doesn't compete with MailArkiv.
- A change to `cli.Main`, `web.PublicRoute`, `web.SetSessionCookie`, or `identity.SignInVerified` can break the private build, and this repository's CI won't notice.
