# ADR 0023: Build the docs site with SvelteKit

**Status:** Adopted, 2026-12-26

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

The shared toolchain has the versions in `frontend/package.json`. These packages are new to the repository, and `docs/site/package.json` pins them exactly:

| Package | Version adopted | Why |
| ------- | --------------- | --- |
| `marked` | 18.4.4 | Markdown to HTML. MIT, no dependencies. Published 2026-12-22 |
| `github-slugger` | 2.0.0 | The same heading anchors as GitHub. ISC, no dependencies. Published 2022-10-27 |
| `pagefind` | 1.6.0 | The search index and the script that reads it. MIT. It installs one program for the build machine's system. Published 2026-11-01 |
| `@fontsource-variable/archivo` | 5.3.1 | Headings, as on mailarkiv.com. OFL-1.1. Published 2026-12-06 |

All of them run or are copied at build time, so they sit in `devDependencies`.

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

## Consequences

We maintain the layout, the menu, and the search field ourselves. [The site's design guide](../site/DESIGN.md) holds the rules for them.

`marked` 18.4.4 was four days old when we adopted it, inside the 7-day cooldown that [ADR 0016](0016-dependency-updates-with-dependabot.md) sets for updates.

For a missing heading, Kit names the page by its address, such as `/backup`, and not by its file. The other checks name the file.

The canonical addresses, the sitemap, and `/llms.txt` say `https://docs.mailarkiv.com`, wherever the site is served.

Search doesn't work in `mise run docs:dev`, because Pagefind reads the finished build.
