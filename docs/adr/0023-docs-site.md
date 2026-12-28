# ADR 0023: Build the docs site with SvelteKit

**Status:** Adopted, 2026-12-26 (amended 2026-12-27, 2026-12-28)

## Context

Operators read the guide in `docs/operator/` on GitHub. GitHub has no menu for the pages, its search covers the whole repository, and nothing checks the links between them. A website built from the same files gives operators all three, and gives agents the Markdown of every page. The files have to keep working on GitHub, so no page can contain anything that only the site understands.

## Decision

A SvelteKit project in `docs/site/` turns the pages into static files. The repository already uses SvelteKit with bun and Vite for the app, and so does mailarkiv.com. The project is separate from `frontend/`, whose build goes into the server binary.

- **`index.md` is the menu.** Each `##` heading is a group, and each entry below it is a page. The build stops when a page is missing from it or listed twice.
- **The build checks every link.** Our code stops at a link to a page or another file that the repository doesn't have. Kit's defaults for prerendering stop at a heading that doesn't exist, so they stay as they are.
- **The pages stay plain Markdown.** Raw HTML and front matter stop the build.
- **Links that leave `docs/operator/`** go to the file on GitHub, at the commit the site is built from.
- **Agents** get `/llms.txt`, made from `index.md`, and each page's Markdown at its address with `.md` added.
- **Search** runs in the browser, on an index that Pagefind writes after the build.
- **Nothing loads from another site,** and the content security policy enforces that. Its one addition is `'wasm-unsafe-eval'`, because Pagefind's search is WebAssembly.

**Cloudflare Workers** serves the built files at `docs.mailarkiv.com`, without a Worker script. Cloudflare [recommends Workers over Pages](https://developers.cloudflare.com/workers/best-practices/#use-workers-static-assets-for-new-projects) for new projects, mailarkiv.com runs on it, and the domain's DNS zone is already there. [The site's README](../site/README.md) has the steps to publish, go back, and set it up.

- **An unknown address** gets `404.html` with status 404, through `not_found_handling`. Kit writes that file from an ordinary page, `src/routes/404/`. The static adapter could write one too, but in Kit 3.5.3 it's an empty shell that needs JavaScript, and its menu stays empty.
- **Every path starts at the root** (`paths.relative: false`), because the one 404 page answers at any depth. With Kit's default, it looks for its styles under `/a/_app/` when the address is `/a/b`.
- **`_redirects`** sends `/backup/` to `/backup` for good, with status 301. Cloudflare's own redirect is temporary.
- **`_headers`** gives every response the same five security headers as mailarkiv.com. It also keeps `/llms.txt` and the Markdown files out of search engines, which should list the pages and not their source.
- **The domain isn't in `wrangler.jsonc`.** The first deploy connects it with `--domain`. If `routes` listed it, Wrangler would write it again on every deploy, and that [needs write access to the zone's routes](https://developers.cloudflare.com/workers/authorization/workers/#routes-and-custom-domains). The same page says that once a domain is connected, the Editor role is enough for a deploy that doesn't change the connection.
- **The token** for Cloudflare is this public repository's first deploy secret, so we start with the narrowest one: the Editor role for this one Worker. That role can't create a Worker, so the maintainer runs the first deploy from a laptop.
- **The build never gets the token.** GitHub [hands a job its environment's secrets when the job starts](https://docs.github.com/en/actions/reference/security/secrets#when-github-actions-reads-secrets), so a program anywhere in that job could read them from the runner's memory. `docs.yml` therefore builds the site in one job and publishes it in another, which gets the built files as an artifact. The second job installs the packages without their install scripts and starts only Wrangler.
- **Only the deploy step has the token in its environment.** It's in the GitHub environment `docs`, which only the `deploy` job of `docs.yml` names and only `main` may use. `release.yml` passes the secret by name, because the called workflow would otherwise [get an empty string without an error](https://docs.github.com/en/actions/how-tos/reuse-automations/reuse-workflows).

The shared toolchain has the versions in `frontend/package.json`. These packages are new to the repository, and `docs/site/package.json` pins them exactly:

| Package | Version adopted | Why |
| ------- | --------------- | --- |
| `marked` | 18.4.4 | Markdown to HTML. MIT, no dependencies. Published 2026-12-22 |
| `github-slugger` | 2.0.0 | The same heading anchors as GitHub. ISC, no dependencies. Published 2022-10-27 |
| `pagefind` | 1.6.0 | The search index and the script that reads it. MIT. It installs one program for the build machine's system. Published 2026-11-01 |
| `@fontsource-variable/archivo` | 5.3.1 | Headings, as on mailarkiv.com. OFL-1.1. Published 2026-12-06 |
| `wrangler` | 4.177.0 | Publishes the site. MIT OR Apache-2.0. It brings `workerd`, `miniflare`, and `esbuild`. Published 2026-12-22 |

All of them run or are copied when we build or publish the site, so they sit in `devDependencies`.

We rejected:

- **Zensical 0.1.8:** it reads the pages as they are, checks anchors, and has a theme. But it's in beta and brings Python into the repository.
- **VitePress 1.6.4:** `bun audit` reports 10 vulnerabilities through Vite 5, one of them critical. Version 2.0 is still an alpha, and either version adds Vue.
- **Starlight 0.43.4:** it needs its own folder layout and a title block on every page.
- **`mdsvex`,** the usual way to use Markdown in SvelteKit: it reads `{` and `&lt;` as Svelte code, so the pages would have to be written for the site.

## Checks on 2026-12-26

- **Trial before the decision:** about 15 lines of rendering code built the whole guide on Kit 3.5.3. A link to a missing page and one to a missing heading each stopped the build, and the anchors matched GitHub's.
- **Broken pages:** the build stops for a link to a missing page, a missing heading, a link to a missing repository file, a page that isn't in `index.md`, and raw HTML.
- **In Chromium,** at 360 and 1280 px in both themes, none of the 35 pages scrolled sideways, made a request to another host, set a cookie, or wrote to local storage. axe-core 4.14.1 found no violations, and the console showed no errors or warnings. At 360 px, the menu, search, **Copy**, and all 26 tables wider than the screen worked with the keyboard. The menu and every page also work without JavaScript.
- **Packages:** `bun audit` found no vulnerabilities in 96 packages. The npm packages come from the `markedjs/marked`, `Flet/github-slugger`, `Pagefind/pagefind`, and `fontsource/font-files` repositories. All but `github-slugger` have an npm provenance attestation.
- **Size:** the site is 193 files and 2.9 MB. The search files are 0.8 MB of that, and a visitor loads only the parts a search needs.

## Checks on 2026-12-27

Nothing has run on Cloudflare yet. The answers below come from `wrangler dev` 4.177.0 on the built site.

- **Addresses:**

  | Address | Answer |
  | ------- | ------ |
  | `/backup` | 200 |
  | `/backup/` | 301 to `/backup`, with the query if there is one |
  | `/backup.html` | 307 to `/backup`, which is Cloudflare's own redirect |
  | `/llms.txt`, `/backup.md` | 200 with `X-Robots-Tag: noindex`, which the pages don't have |
  | `/nope`, `/a/b` | 404 |
  | `/nope/` | 301 to `/nope`, then 404 |
  | `/a/b/` | 404, because the redirect covers one path segment |
  | `/404` | 200, and the page itself says `noindex` |

- **Headers:** all of these answers have the five headers, the redirects and 404s too. In `_headers`, `/*.md` matches `/backup.md` and not `/backup`. A rule can have only one wildcard.
- **In Chromium,** `/`, `/backup`, `/nope`, and `/a/b` showed the full menu at 360 and 1280 px, in both themes, with and without JavaScript. They made no request to another host and set no cookie. The console showed only the browser's own message for the 404 status.
- **Search** never returns the 404 page. Pagefind indexes 37 of the 38 HTML files, and all 38 without `data-pagefind-ignore="all"`.
- **Size:** the build has 207 files and 3.0 MB. Wrangler uploads all but `_headers` and `_redirects`.
- **Packages:** `bun audit` found no vulnerabilities in 189 packages. `wrangler` comes from `cloudflare/workers-sdk` and has an npm provenance attestation.
- **Workflows:** `wrangler deploy --dry-run` passes, and `actionlint` and GitHub's workflow schema accept `docs.yml` and `release.yml`. The step that works out the version ran locally with a version, without one, and with a failing `gh`. No pull request can start the deploy: `docs.yml` starts only by hand or from `release.yml`, which starts only by hand, and no workflow uses `pull_request_target` or `workflow_run`.
- **Wrangler's code:** without `routes`, a deploy sends no request about domains.

## Checks on 2026-12-28

- **Two jobs:** `wrangler deploy --dry-run` reads the built site in a copy whose packages were installed with `--ignore-scripts`. The build has no hidden files, which `actions/upload-artifact` would leave out. `actionlint` accepts `docs.yml` and `release.yml`.

Not tried until the first publish: a real deploy, passing the build from one job to the other, the narrow token, whether the domain stays connected, the redirect from `http` to `https`, the absence of a `workers.dev` address, whether the called job gets the token, whether the environment refuses another branch, and whether two runs wait for each other.

## Consequences

We maintain the layout, the menu, and the search field ourselves. [The site's design guide](../site/DESIGN.md) holds the rules for them.

`marked` 18.4.4 was four days old when we adopted it, and `wrangler` 4.177.0 five. Both were inside the 7-day cooldown that [ADR 0016](0016-dependency-updates-with-dependabot.md) sets for updates.

For a missing heading, Kit names the page by its address, such as `/backup`, and not by its file. The other checks name the file.

The canonical addresses, the sitemap, and `/llms.txt` say `https://docs.mailarkiv.com`, also in a local preview.

A malicious build package can't read the token, but it can still change the pages that get published. Wrangler, its packages, and the actions in the `deploy` job could read the token, because they run beside it, and the workflow names its actions by major tag, as ADR 0016 describes. With the narrow token, the damage stays within the docs site.

Search doesn't work in `mise run docs:dev`, because Pagefind reads the finished build.
