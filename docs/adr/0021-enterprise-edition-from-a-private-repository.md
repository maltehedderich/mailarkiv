# ADR 0021: Build the enterprise edition from a private repository

**Status:** Adopted, 2026-12-23

## Context

Some features, single sign-on first, will be sold and stay closed source. This repository is under the [Functional Source License](../../LICENSE) (FSL), which binds everyone except the copyright holder. The maintainer can therefore ship the same code under commercial terms, with closed code added.

Until now the commands were in `package main`, so no other program could run them. The route table was fixed, and only a password could start a session.

## Decision

**The enterprise edition is a second image, built from the private repository `mailarkiv-enterprise`.** That repository pins a release of this one as a submodule, compiles its own server from both, and puts it in place of the server in this release's image. `/data`, the search program, and every command stay the same, so an operator changes editions by changing the image name.

**This repository offers one hook.** `cli.Main` takes a function that runs before the server listens and returns public `GET` routes. `web.SetSessionCookie` and `identity.SignInVerified` let such a route sign someone in. `cmd/mailarkiv` passes nil.

**These stay here, whatever they serve:**

- **Migrations.** The catalog refuses a binary older than itself, so a private migration would lock an operator into the enterprise edition.
- **The interface,** including a sign-in button that only the enterprise edition shows.
- **Access rules on mail,** such as per-source permissions. They touch every query, so they can't be added from outside.

**Closed code never reaches this repository, not even on a branch.** A pushed commit counts as published, and the FSL grant can't be withdrawn.

**Outside code comes in only under the [terms for contributions](../../CONTRIBUTING.md#terms-for-contributions).** They let the maintainer sell it as part of the enterprise edition.

**Exception to principle I of the constitution:** the hook has one caller, and that caller is in another repository. The present need is to build the edition at all. The simpler alternative, patching these files during the private build, would break whenever nearby lines change.

We rejected:

- **An `ee/` folder here under a commercial license.** It needs one repository and one CI run instead of two, but the code would be public.
- **One image that a license key unlocks.** The public image would then contain closed code, and its FSL label would be wrong.
- **Single sign-on as a separate process,** like the search program. It would add a process and a protocol for two routes.
- **A private module with its own path,** such as `github.com/maltehedderich/mailarkiv-enterprise`. Go refuses it this repository's `internal/` packages. The private module's path is `github.com/maltehedderich/mailarkiv/enterprise`, which Go accepts because it checks the import path and not the repository.

## Checks on 2026-12-23

- A module named `github.com/maltehedderich/mailarkiv/enterprise` in another directory compiled against `internal/web` and `internal/identity`. The same code in a module named `github.com/maltehedderich/mailarkiv-enterprise` failed with "use of internal package … not allowed".
- The private repository built its server from this code and its image from this repository's image. `scripts/smoke-test-image.sh` passed on that image on arm64, with search, backup, and restore. The amd64 image hasn't been built yet.
- A test route added through the hook signed an account in without a password, and that session opened the message list. The public program answered 401 on the same path.
- The enterprise image is 86 MB and the public one 49.8 MB, because the replaced server stays in the lower layer.

## Consequences

- Anyone can write their own single sign-on against the hook. The FSL allows that for any use that doesn't compete with MailArkiv.
- A change to `cli.Main`, `web.PublicRoute`, `web.SetSessionCookie`, or `identity.SignInVerified` can break the private build. It shows up there when the submodule moves, not in this repository's CI.
- Each enterprise release needs a public release first, and has its version.
