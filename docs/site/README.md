# Docs site

This folder turns the pages in `docs/operator/` into https://docs.mailarkiv.com. This page tells the maintainer how to publish the site, how to go back, and how to set it up. [ADR 0023](../adr/0023-docs-site.md) has the reasons, and [the development guide](../DEVELOPMENT.md#preview-the-operator-guide) says how to preview a change.

Run `mise run setup` before the commands on this page. Without it, the build stops, and `bunx` fetches the newest Wrangler instead of the pinned one.

## Publish a correction

Each release publishes the site with its own version. To publish a correction in between:

1. Look at what has changed since the latest release. A run by hand shows that release's version but publishes `main` as it is, including text about changes that aren't released yet. Replace `VERSION` with the release:

   ```sh
   git fetch --tags origin
   git log VERSION..origin/main -- docs/operator
   ```

2. On GitHub, open **Actions**, then **Docs**, and choose **Run workflow** on `main`. It doesn't publish any other branch.
3. When the run is done, open the page you corrected on the site.

Wait if a release is running. It publishes the commit it started from, so it would overwrite your correction.

If the `docs` job of a release fails, the release stands. Start **Docs** by hand instead of re-running the job of an old release, which would publish that old version again.

## Go back to an earlier version

Sign in to Cloudflare with `bunx wrangler login`, and run this in `docs/site`. Replace `VERSION_ID` with the version you want from the first command:

```sh
bunx wrangler deployments list
bunx wrangler rollback VERSION_ID
```

The first command shows the 10 newest deployments with their dates. Without an ID, `rollback` takes the deployment before the current one, so running it twice brings back the one you left.

A Worker version [includes its static files](https://developers.cloudflare.com/workers/versions-and-deployments/#versions), so a rollback changes the whole site at once. The domain stays as it is. A page that was already open may need a reload, because it can ask for files that the earlier version doesn't have.

The next release or run by hand publishes over the rollback, so correct `main` before then.

## Set up the site once

Keep this order. Don't start **Docs** on `main` or a release before step 5.

1. **Legal pages:** `mailarkiv.com/privacy` and `mailarkiv.com/impressum` must name `docs.mailarkiv.com` before the site is public.
2. **First deploy:** this creates the Worker, the DNS record, and the certificate. It needs a Cloudflare login with Admin access to Workers. Use a checkout of `main` without changes of your own, because the pages link to the commit they're built from, and [look at the unreleased text](#publish-a-correction) first. Replace `VERSION` with the latest release:

   ```sh
   MAILARKIV_VERSION=VERSION mise run docs:build
   cd docs/site
   bunx wrangler deploy --domain docs.mailarkiv.com
   ```

   Then https://docs.mailarkiv.com/backup should open, and `curl -I http://docs.mailarkiv.com/backup` should answer 301 with a `Location` that starts with `https://`. If it doesn't, turn on **Always Use HTTPS** for the zone `mailarkiv.com` in Cloudflare.

3. **Environment:** in the repository's settings on GitHub, create the environment `docs`. Under **Deployment branches**, choose **Selected branches and tags** and add the branch `main`. If a workflow runs first, GitHub creates the environment itself, [without any protection](https://docs.github.com/en/actions/how-tos/deploy/configure-and-manage-deployments/manage-environments).

   Then start **Docs** from another branch. The `build` job runs there, but GitHub must refuse the `deploy` job before its first step. If the step "Require main" is what stops it, the rule is missing, and a changed workflow on that branch could read the token.

4. **Token:** in Cloudflare, create an API token with the Editor role for the Worker `mailarkiv-docs` only. Add it to the environment `docs` as the secret `CLOUDFLARE_API_TOKEN`, and add the account's ID as the variable `CLOUDFLARE_ACCOUNT_ID`. Never add the token as a repository secret, because workflows on every branch could read it there.
5. **Trial:** [publish by hand](#publish-a-correction) and open https://docs.mailarkiv.com/backup again. Write the result into [ADR 0023](../adr/0023-docs-site.md), because nobody has tried this token yet.

If Cloudflare refuses the deploy in step 5, or the domain no longer answers, replace the token with one that has the Editor role for all Workers in the account and `Workers Routes Write` for the zone `mailarkiv.com`. If it was the domain, a wider token alone won't bring it back, because this configuration never touches the domain. Add this to `wrangler.jsonc` as well:

```jsonc
"routes": [{ "pattern": "docs.mailarkiv.com", "custom_domain": true }],
```
