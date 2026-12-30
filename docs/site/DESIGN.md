# Docs site design

This guide says how the look of the docs site differs from the app's. Read it before you change the site's layout or styles. Everything it doesn't mention follows [the app's design guide](../../frontend/DESIGN.md): colour roles, contrast, focus, motion, and voice.

| What                                         | Where                                                                                      |
| -------------------------------------------- | ------------------------------------------------------------------------------------------ |
| Colours, fonts, weights, spaces, and corners | [The app's `tokens.css`](../../frontend/src/lib/styles/tokens.css), which the site imports |
| The site's own sizes                         | [`src/lib/styles/tokens.css`](src/lib/styles/tokens.css)                                   |
| What Markdown looks like                     | [`src/lib/styles/content.css`](src/lib/styles/content.css)                                 |
| Buttons, links, and page rules               | [`src/lib/styles/global.css`](src/lib/styles/global.css)                                   |
| Header                                       | [`src/lib/HeaderBand.svelte`](src/lib/HeaderBand.svelte)                                   |
| Footer                                       | [`src/lib/FooterBand.svelte`](src/lib/FooterBand.svelte)                                   |
| Menu                                         | [`src/routes/+layout.svelte`](src/routes/+layout.svelte)                                   |

## Overview

An operator arrives from a search engine or the app and needs one answer. The site is for reading, where the app is for scanning, so its text is larger and set in one column.

It should read as part of mailarkiv.com, which looks like a printed data sheet: wide headings, heavy rules, and ink on paper. Two things differ from mailarkiv.com:

- The site has a side menu with search.
- Sections and tables have no numbers, because GitHub shows the same Markdown.

The site never asks a page in `docs/operator/` to change for its sake. If something looks wrong, change the site.

## Colors

- `--ground` is the one surface behind everything: the app's `--panel` in light and its `--canvas` in dark. The menu has no surface of its own.
- `--raised` is only for the search results, which open over the page.
- Blue is for links in the text and for focus. Links in the menu, the section list, the results, the header, and the footer use the text colours, because their place already says they are links.
- The header and footer are dark in both themes. The `.band` class sets the brand's Ink and the dark theme's text colours, and smooths the text as mailarkiv.com does.
- `--selection` colours selected text.

A change to a colour in the app's `tokens.css` changes the docs site too, so check both.

## Typography

| Role       | Face                  | Use for                                      |
| ---------- | --------------------- | -------------------------------------------- |
| Title      | Archivo at 125% width | The page's title                             |
| Section    | Archivo at 125% width | `##` headings                                |
| Subsection | Archivo at 112% width | `###` headings                               |
| Body       | Inter, 16 px          | Text and lists                               |
| Small      | Inter, 14 px          | Tables, the menu, the header, and the footer |
| Caption    | Inter, 13 px          | The section list and search excerpts         |
| Code       | Geist Mono            | Anything to type or compare                  |

- Archivo is for headings in the text. Labels, buttons, and the menu stay in Inter.
- Text is at most 68 characters wide (`--measure`), also where the screen has room for more.
- Code in a sentence stays on one line up to 30 characters, because a break after a hyphen reads as a space. Longer code wraps.

## Layout

| Width          | Layout                                                                                                   |
| -------------- | -------------------------------------------------------------------------------------------------------- |
| 1160 px and up | Menu, text, and section list side by side. The menu and the section list stay in view.                   |
| 800 to 1159 px | Menu and text. The section list moves between the title and the text.                                    |
| Below 800 px   | One column. A bar with **Menu** and the search field stays at the top, and the menu opens over the page. |

- A page lists its sections when it has three or more. Without a list, the column stays empty and the text doesn't move.
- The line under the title says which release the page describes and links to its file on GitHub.
- No page scrolls sideways at 360 px. A wide table or code block scrolls inside its own box.

## Shapes and depth

- Corners are at most `--radius-medium`, 6 px. The app's `--radius-large` isn't used.
- Nothing has a shadow or a gradient, and nothing sits in a card. An edge is a 1 px line.
- A `##` heading has a 2 px rule above it in `--text-1`. It's the only heavy line.

## Components

### Header and footer

Both follow mailarkiv.com in sizes, spaces, link styles, and phone layout, so the logo stays in place when a reader moves between the sites. When one site changes, change the other. These things differ here:

- "Docs" stands beside the logo, and both lead to the first page of the docs.
- The header links only to mailarkiv.com and GitHub. The menu has its own "Get started".
- The footer says "mailarkiv.com" where the website says "Overview", because the menu has that name for the first page of the docs.
- The line under the footer's logo names only the license. Each page of the docs has its release under the title.

A link that leaves the site ends in an arrow, also when it leads to mailarkiv.com. GitHub has its mark in front. Links in the text have neither.

Below 600 px, and wherever the pointer is a finger, every link in the header and footer is at least 44 by 44 px.

### Edition badge

The words `**Enterprise edition.**` in a page become a badge, `.edition`. It stands under the page's title, beside the title in the search results, and in the text at the start of a section, a list entry, or a table cell. The menu is too narrow for the words, so an entry there has only the letter E at its right edge, and a line at the end of the menu says what it means. It has a 1 px edge in `--text-4`, `--radius-small`, and no fill or colour, because colour marks links and focus. A page for both editions has no badge.

### Tables

A table has a 1 px rule in `--text-1` above and below, a filled head, and hairlines between rows. It has no lines between columns and no striped rows.

### Code blocks

A code block is a quiet box with a **Copy** button and no syntax colours. **Copy** takes the text as written, without a line break at the end, which would run a pasted command. If the browser refuses, the button selects the text instead.

### Boxes that scroll

Tables and code blocks take keyboard focus only while they have something to scroll. The nearest heading names them for screen readers.

### Search results

Results open over the page and move nothing. They close when focus leaves them, and `Escape` also clears the field. Each result names the page, then the section, then shows the words around the match.

## Without scripts

Every page and the menu work without JavaScript. The menu on a narrow screen is a `popover`, which the browser opens by itself. What needs a script, the search field and **Copy**, is hidden with `@media (scripting: none)`.

## Policy and files

- The content security policy allows only the site's own files. Styles go in stylesheets, never in a `style` attribute, and images and fonts are files, never `data:` addresses.
- Import the logo and icons from [`docs/brand/`](../brand/README.md) instead of copying them.
- An `id` in a Svelte file has a capital letter, such as `siteMenu`. Heading anchors are always lowercase, so the two can't collide.
