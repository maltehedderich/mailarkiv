# MailArkiv interface design

This guide sets the MailArkiv visual system: how the interface should feel, which token plays which role, and the patterns every screen shares. Read it before you build or change a screen.

It holds no values and no screen layouts. Each fact lives in one place:

| What                                                            | Where                                                                                                |
| --------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| Token values: colour, type, space, size, radius, motion, shadow | [`src/lib/styles/tokens.css`](src/lib/styles/tokens.css)                                             |
| Shared classes: buttons, fields, drawers, focus, icons          | [`src/lib/styles/global.css`](src/lib/styles/global.css)                                             |
| Shared components                                               | [`src/lib/components/`](src/lib/components/)                                                         |
| A screen's layout, measurements, and responsive steps           | The screen's route under [`src/routes/`](src/routes/), with a comment where the reason isn't obvious |
| Feature behavior and exact wording                              | The feature's spec under [`specs/`](../specs/)                                                       |

Change this guide when a screen needs a role, pattern, or rule that other screens will share. If it conflicts with a spec or [the constitution](../.specify/memory/constitution.md), they win.

## Overview

Administrators use MailArkiv to confirm that mail is stored and to get it back. The interface reads like an archival ledger: dense, calm, and exact about what it knows. Everything is tuned for scanning long lists and comparing technical evidence by eye.

| Principle                          | What it means on screen                                                                                                | Why                                                                                    |
| ---------------------------------- | ---------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------- |
| Say only what was checked          | Status views list facts with their times and counts. They never say "healthy" or show a summary tick.                  | [Architecture rule 7](../docs/ARCHITECTURE.md) forbids overclaiming                    |
| Evidence looks like evidence       | Hashes use the monospace font. Sizes, counts, and timestamps use tabular numerals.                                     | Administrators compare these values by eye                                             |
| Colour marks state and little else | A state is a small dot beside a word, and the word carries the meaning. One accent hue marks links and focus.          | Colour stays noticeable when something is wrong, and no state depends on seeing colour |
| Mail content is hostile            | File names and mail metadata render as plain text isolated with `<bdi>`, with control characters shown as codes.       | Untrusted input must never spoof layout or run script                                  |
| Density serves scanning            | Small body text and compact rows, with no dividers between rows and no cards around them.                              | Administrators scan long lists                                                         |
| Feedback never moves controls      | Errors, results, and progress appear where they push nothing aside. A control that can't act stays in place, disabled. | A control that moves under the pointer takes the next click by mistake                 |

## Colors

Two OKLCH hues feed both themes: `--hue-neutral` (cool slate) and `--hue-accent` (blue). Use the semantic role tokens below, never raw colour values.

| Token                                       | Use for                                                           |
| ------------------------------------------- | ----------------------------------------------------------------- |
| `--canvas`                                  | The app shell and sidebar, behind everything                      |
| `--panel`                                   | The main work surface and standalone pages                        |
| `--raised`                                  | Drawers, the message sheet, dialogs, and toasts                   |
| `--scrim`                                   | Backdrop behind a modal drawer or dialog                          |
| `--mail-surface`                            | Behind the HTML preview: white in both themes, as mail expects    |
| `--text-1`                                  | Names, primary values, headings, and the primary button fill      |
| `--text-2`                                  | Button and field labels, secondary values, what happened          |
| `--text-3`                                  | Dates, column heads, fact labels, notes, next steps, short hashes |
| `--text-4`                                  | Form input edges and neutral state dots. Never text               |
| `--line`, `--line-strong`                   | Dividers, and edges of controls and mail boxes that don't need 3:1 contrast |
| `--fill-1`                                  | Text inputs, drop zones, notice boxes, the images band above a preview, and row hover |
| `--fill-2`                                  | Control hover                                                     |
| `--fill-3`                                  | Control press, the current nav item, and the row open in the sheet |
| `--accent`                                  | Links (`global.css` sets it on every `<a>`)                       |
| `--focus`                                   | Focus rings and active drop-target edges                          |
| `--accent-tint`                             | Active drop-target fill and the glow around a focused input       |
| `--state-ok`, `--state-warn`, `--state-bad` | State dots and invalid input edges only                           |
| `--state-bad-text`, `--state-bad-fill`      | Error text and the navigation problem-count pill                  |

### Theme and contrast

The theme follows `prefers-color-scheme`, with no switch in the app. Check every screen in both themes.

Every pairing meets WCAG 2.2 AA after all translucent layers are composited: 4.5:1 for text, and 3:1 for meaningful non-text (`--text-4` input edges and dots, `--focus`, and state dots). The lines and fills are translucent, so a pair that passes on `--panel` can fail inside a hovered or current item. Measure every new foreground-on-surface pair in Chromium with its fills composited, in both themes. When a pair forces a different role, as `--text-3` on the current nav item's `--fill-3` does, say why in a comment beside it.

## Typography

Inter Variable (`--font-sans`) sets all interface copy. Geist Mono Variable (`--font-mono`) sets hashes and technical codes. Both are bundled at build time ([ADR 0004](../docs/adr/0004-interface-fonts-and-icons.md)), so the app makes no external network requests.

| Role     | Tokens                                                   | Weight                                         | Use for                                         |
| -------- | -------------------------------------------------------- | ---------------------------------------------- | ----------------------------------------------- |
| Label    | `--size-label`, `--leading-label`                        | regular or medium                              | Dates, sizes, column heads, field labels, notes |
| Evidence | `--size-evidence`, `--leading-body`, `--font-mono`       | regular                                        | Full SHA-256 hashes                             |
| Mail     | `--size-body`, `--leading-body`, `--font-mono`           | regular                                        | Plain-text mail bodies                          |
| Body     | `--size-body`, `--leading-body`                          | regular, or medium for names and button labels | List rows, prose, and controls                  |
| Section  | `--size-section`, `--leading-body`, `--tracking-section` | strong                                         | View titles, drawer headers, section headings   |
| Title    | `--size-title`, `--leading-title`, `--tracking-title`    | strong                                         | Standalone page headings and message subjects   |

The sizes sit close together, so hierarchy comes from weight and the four text colours. A screen rarely needs more than Label, Body, and Section.

- Sizes, counts, and timestamps use `font-variant-numeric: tabular-nums`, and numeric columns align right. Names don't, because tabular numerals widen Inter's hyphen. A list row's date doesn't either: it starts its column under a head, and Inter's tabular 1 is wide with its stem in the middle, so a day such as 13 would start inside the head's edge.
- Hashes and codes use `--font-mono` with `font-variant-ligatures: none`. A short hash is the first 8 characters at label size in `--text-3`.
- Plain-text mail uses `--font-mono` with `font-variant-ligatures: none` too, so the mail's words never read as MailArkiv's own and a fixed-width table in it keeps its columns.
- A full hash is never shortened. It shows in groups of four so two hashes can be compared by eye, and copying it gives the 64 characters without spaces. Use [`FullHash.svelte`](src/lib/components/FullHash.svelte).

## Layout

Signed-in pages pair a sticky sidebar on `--canvas` with one `--panel` surface inset by `--space-8`. The sidebar's logo row and every view's header are `--header-height` tall, so the logo lines up with the view title. Standalone pages (sign-in and full-page errors) sit directly on `--panel` with no sidebar. A standalone form sits in `--form-width`, a fifth of the way down the viewport rather than centred, so a line added below it never moves its fields.

Every signed-in view centres its body in `--content-width`, and everything in the view starts and ends on that column's edges: the title, row text, section labels, and the header's last control. The message lists, Messages and Processing problems, are the one exception: they set `--content-width` to `--list-width` on their `main`, because a sender's name and address, a subject, a date, and a size share each row, and at 880 px the sender had 240 px. `--header-inset` puts the header's contents on the edges of whichever width the view's `main` sets. A row's padding and hover fill extend into the gutter through a negative margin, so the text doesn't step in from the title. A reader should see one edge, not two. Inside a scrolling body, such as the message sheet's, a negative margin adds to what the body can scroll sideways, so there the fill reaches the gutter as flat shadows instead.

Facts sit in a fixed label column beside their values, on Status, on a source's page, and in drawers, so values start on one edge and can be compared down the page. A message's own facts in the sheet are the exception: nothing else lines up with them, so their label column is only as wide as the longest label, and their values read at body size.

Sticky and fixed parts never hide the focused control. A sticky header sets `scroll-padding-top` to its height, and the bottom tab bar and toasts pad the bottom (WCAG 2.4.11).

### Responsive

Every flow works by keyboard and down to 360 px wide, with no horizontal scroll. The one exception is a mail's HTML frame, which may scroll sideways inside itself where the mail is wider; the page around it never does. MailArkiv doesn't scale mail to fit, because scaling breaks mail that is already responsive and the sandboxed frame can't report how wide its content is.

| Width             | What changes                                                                                                                                                                                                                                                                                                                                                                                 |
| ----------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1040 px and below | Rows with several columns fold onto two lines and drop the column header row. Two-column rows take one column.                                                                                                                                                                                                                                                                               |
| 720 px and below  | The sidebar becomes a bottom bar of `--tab-bar-height` tabs. Gutters narrow to `--space-16`. Controls grow to `--control-height-touch`, and inputs use `--size-input-touch` so iOS Safari doesn't zoom on focus. Rows stack into blocks separated by `--line`. Labels move above their values. Drawers, the message sheet, and toasts take the full width, and toasts sit above the tab bar. A mail's HTML frame leaves part of the screen to swipe the sheet on. |

## Elevation & Depth

Hierarchy comes from three tonal surface layers (`--canvas` behind `--panel` behind `--raised`) and 1 px hairline borders (`--line`, `--line-strong`).

A shadow means an element sits above the page:

- `--shadow-panel` frames the main `--panel` surface. In dark mode, surfaces lighten as they rise, so it is only the 1 px `--line` edge.
- `--shadow-pop` lifts modal drawers, dialogs, popovers, and toasts on `--raised`, with `--scrim` behind modal ones.
- Nothing else gets a shadow.

Windows High Contrast strips `box-shadow`. Draw every boundary that matters (inputs, notices, toasts) with a `border`, transparent if need be, and pair shadow focus rings with a transparent `outline` so forced-colour modes still paint the edge.

## Shapes

Corner radii stay tight and mechanical, to match the logo's cabinet geometry:

- `--radius-small`: character-code badges and small marks.
- `--radius-medium`: buttons, filter chips, inputs, navigation items, list rows, and inline notices.
- `--radius-large`: the main `--panel`, drop zones, drawers, dialogs, popovers, and toasts.
- Pills (`9999px`): only the navigation problem-count badge.

### Icons and brand marks

Interface icons come from Lucide (`~icons/lucide/...`) through `unplugin-icons`, with `autoInstall` off, so an icon from a set that isn't installed fails the build instead of pulling in a package. They render at `--icon-size`, or `--icon-size-small` in tight places, with a thinner stroke to match the text, and are hidden from screen readers. Give every icon-only button an `aria-label`. No other icon set or font comes in without an ADR ([ADR 0004](../docs/adr/0004-interface-fonts-and-icons.md)).

[`Logo.svelte`](src/lib/components/Logo.svelte) renders the MailArkiv mark: an 18 px horizontal lockup in headers and the sidebar, or a stacked lockup on standalone pages. Place it on whole pixels, because its small tile and grip are drawn to the pixel grid. Never type "MailArkiv" in Inter beside the mark. Full rules are in [the brand guide](../docs/brand/README.md). Custom drawings such as [`CatalogDrawer.svelte`](src/lib/components/CatalogDrawer.svelte) reuse the mark's tile geometry and the semantic surface and text tokens.

## Motion & Micro-interaction

Motion confirms a state change and never decorates it. Nothing loops, and nothing animates while waiting.

- Hover fills appear at once and fade out over `--motion-fade`.
- Drawers and the message sheet slide in decelerating (`--motion-slide`, `--ease-enter`) and leave faster, accelerating (`--motion-exit`, `--ease-exit`). The scrim fades with them, and each keeps its content until it has gone.
- Toasts fade in over `--motion-enter`, and the stack rises a few pixels as it appears.
- Popovers fade in over `--motion-enter`, settling a few pixels down onto their place, and fade out over `--motion-exit`.
- Skeleton rows are still. A slow archive must not look busy.
- A slow step in the message sheet dims the message being left in one step, after a short pause, with no fade.
- Under `prefers-reduced-motion: reduce`, nothing animates or fades.

## Voice & Content Strategy

UI copy follows the Writing rules in [AGENTS.md](../AGENTS.md): sentence case, buttons that start with a verb, and failures that say what happened before what to do next. The feature spec sets the exact words. State words and failure categories live in one module per feature, copied from the spec's tables, such as [`src/lib/sources/words.ts`](src/lib/sources/words.ts).

- **State, not verdict.** Name the state and its evidence (`Last successful sync`, `18,342 messages`), never a judgement such as "healthy" or "all good".
- **Numbers.** Counts carry thousands separators and their noun (`1,284 messages`, `12 new`). Sizes use decimal units (`1.2 MB`), except a value compared with a limit set in binary units, such as free disk space against its threshold, which reads `1.5 GiB`. Format through [`src/lib/format/size.ts`](src/lib/format/size.ts).
- **Times.** Use `2 Nov 2026, 09:14:55 +01:00`, in the viewer's time zone with an explicit UTC offset, wherever a person compares times. A list row's date reads `2 Nov 2026, 09:14`, because an offset on every row is noise, and shows the full time on hover. Format through [`src/lib/format/time.ts`](src/lib/format/time.ts).
- **Missing values.** An absent untrusted value reads as a placeholder in parentheses, such as `(no file name)`, in `--text-3` at regular weight, so it can't pass for a real value.
- **Work in progress.** A busy control says what it's doing (`Saving…`, `Connecting…`). Buttons never spin.
- **Failed attempts.** Say what happened, then the next step, then where to look if it repeats: `Connect didn't finish within 150 seconds. Nothing was saved. Try again. If this repeats, check the server log.`

## Components

Reuse these before writing new markup. Each entry says what the pattern is for and the rules a screen must keep; the component or class holds the details.

### Buttons

| Variant | Class            | Use                                                   |
| ------- | ---------------- | ----------------------------------------------------- |
| Default | `button`         | Most actions                                          |
| Primary | `button primary` | The view's main action. At most one per view          |
| Ghost   | `button ghost`   | Clear, Close, Copy, Dismiss, Why? and other disclosures that explain, and row icon links |
| Icon    | add `icon-only`  | A square ghost or default button with an `aria-label` |
| Large   | add `large`      | Forms, standalone pages, drawers, and dialogs         |

- A button that is the view's main action only in some states, such as Rebuild index while search needs a rebuild, is primary only then.
- A button that can't act is `disabled`. A link, or a submit button that is busy and must keep keyboard focus, uses `aria-disabled="true"` instead.
- A button that can act only sometimes, such as Import or a search's Clear, stays in place and is off until it can act, so the buttons beside it never move.
- A busy button's label says what it is doing, such as Saving…. When a control beside it must stay put, as Clear does beside Search, or a row's columns must, as on an attachment's Save, the button keeps the width of its longer label.
- A pair of buttons that picks one of two views, such as HTML and Plain text, is a group of `aria-pressed` buttons. The chosen one takes `--fill-3` and a check before its label, as an on/off filter chip does, so the choice doesn't rest on fill alone.
- An action that toggles, such as Pause and Resume, is one button whose label follows the state, so focus stays on it.
- A button that shows and hides something, such as a filter chip's editor, sets `aria-expanded`.
- A destructive or discarding action asks first in a confirmation dialog.

### Form fields and notices

A `field` label wraps a label line above its input. A view's main search field is the exception: a search icon at the input's start and the Search button beside it say what it is for, so its label is visually hidden and its placeholder repeats it in `--text-3`. No other field has a placeholder, because it is gone once someone types. A hint goes below the field in `--text-3` at label size, tied to the input with `aria-describedby`. When buttons share the field's row, they stay level with the input and the hint takes the whole row below them. A search field has no browser ×: its Clear button empties the words and the results together. An invalid field gets `aria-invalid="true"` and one line in `--state-bad-text` below it, linked with `aria-describedby`; after a refused submit, focus moves to the first such field. Focus styling overrides the invalid edge, so the active field still changes visibly.

A notice above a form is a `--fill-1` box with `--radius-medium`: what happened in `--text-2`, then the next step in `--text-3`, then its action, if it has one. An action's result goes below its submit button, or at the end of a drawer's body in a `role="status"`, so the fields never move.

A notice that offers an action about what a preview keeps from the internet, such as images from the internet, is one compact `--fill-1` band with `--radius-medium` above the preview. Other notices about the preview stay boxes.

- The fact comes first, at body size in `--text-2`, after its Lucide icon in `--text-3`, with `--space-8` between them. The icon stays on the fact's first line.
- A ghost Why? follows the fact, with its own padding for a gap, and opens the reason inside the band, below a `--line` rule that crosses it, with `aria-expanded` and `aria-controls`. The reason starts where the fact's text starts, so the icon hangs, and stays near 70 characters wide.
- The action sits at the band's end, as far from the band's top, right, and bottom edges. Where the band is narrow, the fact takes the width beside the action and Why? moves under the fact, at its text's edge.
- A finished action changes the fact in place to one quiet line in `--text-3`, and that line takes its focus. Both states keep the same room, so the preview never moves.

A rule that always holds for a view, such as links not opening in a preview, is no notice. A ghost disclosure beside the view's switch asks the question, with a small Lucide icon, in `--text-3`, and opens its answer below the switch row: a paragraph at body size in `--text-3`, at most 72 characters wide, with no box. Where it starts a row, the disclosure is pulled in by its padding, so its icon lines up with the content's edge.

### Filter chips

A list's filters show all the time, as a row of chips between its search field and its outcome line, so a narrowed list says so without anything being opened. Use [`FilterChip.svelte`](src/lib/components/FilterChip.svelte) and the `.chip` class.

- A chip that holds nothing has a dashed `--line-strong` edge, its name, and a chevron, so it reads as a place for a value.
- A chip that holds a value sits on `--fill-2` with a solid edge and reads `From: anna`: the name in `--text-2`, the value in medium `--text-1`, cut at its end. A remove button follows it, named `Remove From`, and focus stays on the chip when it goes.
- An on/off filter, such as Has attachments, is one chip with `aria-pressed`. On, it takes the same fill and a check before its name.
- Chips keep one order, the order the outcome line names filters in, so a chip that gains a value grows in place and nothing else changes order. They wrap where the view is narrow and never scroll sideways, so no set filter hides off screen.
- Applying, removing, or switching a filter searches at once, with the words as they are typed, so the results always match what the field shows. Words alone wait for the Search button.

### Popovers

A popover edits one thing in place, such as a filter chip's value. It is a `popover="auto"` element with `role="dialog"`, on `--raised` with `--shadow-pop` and `--radius-large`, with no scrim. It sits in the top layer, under what opened it, and stays inside the window.

- It opens with focus in its first field. Its button, or `Enter`, commits and closes it, and focus returns to what opened it.
- `Escape`, a press outside, or `Tab` out of it closes it without committing. What was typed is dropped, and the next opening starts from the saved value.
- A refused value keeps it open, or opens it, with the problem line under the field and focus on it. An open popover can cover the outcome line, so the line under the field says what happened on its own.
- Name it apart from the field inside, such as "From filter" around the field "From", so the field's label stays unique.

### Navigation

The sidebar lists Messages, Sources, Import, and Status, in that order, each with a Lucide icon. An item stays current on every page below it. At 720 px and below the same items become the bottom tabs, icon over label. A status item with active problems carries a pill in `--state-bad-fill` with `--state-bad-text`.

### Lists and rows

- Rows have no dividers and no cards. A row takes `--fill-1` on hover or keyboard focus, and only where the pointer can hover, so a tap leaves nothing lit. A row takes `--fill-2` from a click until what it opens has arrived, so a slow load shows the click. The row the message sheet is open on takes `--fill-3`, the current item's fill, so it still reads under the scrim, and a row a drawer over the list is about stays in `--fill-2`; each keeps its mark until what's over it closes. A mark is always a fill, never a bar down the row's side. When the sheet steps, the mark moves at once and its row scrolls into view behind the sheet.
- Rows share column tracks through CSS `subgrid`, so metadata columns line up down the list. Size a fixed column for its widest real value.
- A row that opens something is one keyboard stop: its name is the link or button and its hit area covers the row. A secondary action, such as download, is a second stop, an icon in `--text-3` that brightens with its row and runs without opening the row.
- A value that says more on hover, such as a list date's full time or a sender's full name and address, needs to sit above the row's hit area to show its `title`. It does so as a second link to the same place, out of the tab order and hidden from screen readers, so a click on it still opens the row.
- A list built without table markup hides its visual column header from screen readers and gives unlabelled values a visually hidden label.
- Skeleton rows keep the real columns and row heights, so the list doesn't jump when data arrives.
- A mark that only some rows carry after their text, such as the attachment paperclip, ends on its cell's far edge, so the marks form one column.
- A row mark whose meaning needs words, such as the archive time mark before a date, gets one quiet note under the list while a marked row is on the page. A `title` alone shows only to a pointer that waits. A column head starts where its values start, after any slot kept for a mark.
- A control that filters or searches a list sits right above it, with its outcome line between them. Other boxes go above the control.
- An empty list says so in `--text-3`. Where the list is how something gets added, its place holds a `--fill-1` box with a heading, what the thing is, and the view's one primary button, as the empty Sources list does.

#### Selection

Messages, search results, and Processing problems can be selected for export. See [`MessageRow.svelte`](src/lib/components/MessageRow.svelte) and [`SelectionBar.svelte`](src/lib/components/SelectionBar.svelte).

- Each row starts with a native checkbox of `--check-size` in `accent-color: --text-1`, in a column of its own, with its box on the header's edge. Its label is the hit area, `--control-height` square, or `--control-height-touch` at 720 px and below, and it sits above the row's link, so a click there selects the row and never opens it. It is the row's first keyboard stop, named by the sender and subject, or by the entry's name where the row shows one. Focus takes the global ring and lights the row in `--fill-1`, as the row's other stops do.
- A checked row keeps its fills. The checked box alone marks it, because the row's fills already mean hover, pressed, and open.
- Folded rows keep the box beside both lines. Stacked rows at 720 px and below keep it beside all three, level with the sender's line.
- The list's heads start with the page control, a box like the rows' in the same column, named `Select this page`. It is checked when every row on the page is selected, mixed when some are, and empty when none are. A press while it is empty or mixed selects every row on the page, and a press while it is checked clears them. While rows load it stays in place and is off. Where the heads fold away, at 1040 px and below, the heads row keeps the box with `Select this page` beside it in `--text-3` at label size, so the control never depends on the column names.
- The selection belongs to one list or one search, so Messages, search results, and Processing problems stay separate. It lasts across pages, the message sheet, other screens, and reloads, and empties when the words or filters change, the view switches between the list and a search, or a row is selected on another list.
- The selection bar sits above the list whenever rows show (below the outcome line on Messages, or below the intro on Processing problems). It reads `3 selected` in `--text-1` with the total size after it in `--text-3`, then Clear and Export at the end. With nothing selected it reads `No messages selected`, and both buttons are off, so the rows never move when the first is selected. Export is primary only while something is selected, and reads `Starting…` while MailArkiv checks the selection.
- Once something is selected, the bar sticks under the list's header on a `--panel` fill that covers the gutters, and the page's top scroll padding grows by its height, so a focused row never hides behind it. At 360 px the count, size, Clear, and Export share one line.
- Processing problems adds Retry processing and Delete after Export. Wrap the controls below the count on narrow screens. Delete opens a confirmation with Cancel focused. Multiple messages require the exact count. A stale selection closes the dialog and requires a fresh review. Progress and the outcome stay in a toast. Return focus to the heading when the selection empties.
- Clear is named `Clear selection` for screen readers, apart from the search's Clear. It moves focus to the view's heading, because it goes off as the selection empties.
- Select all sits in the list's header, before the pager whose total it takes. It is a ghost button that reads `Select all`, named `Select all 312 results` or `Select all 60 messages` for screen readers, and reads `Selecting…` at the width of its longer label while MailArkiv answers. It shows only while a list or a search's results hold 1 to 10,000 messages, and replaces the selection with every one of them, pages not opened included. Mail archived afterward doesn't join it.
- A search past 10,000 results has no Select all, and its outcome line ends with `To select all, narrow the search to 10,000 results or fewer.` Messages and Processing problems past 10,000 have none either, and say nothing.
- What Select all couldn't take goes on the bar's second line: messages the results don't include yet, a search that grew past 10,000 before the answer, or an answer that didn't come.
- A selection holds at most 10,000 messages. An addition that would pass that changes nothing: the box stays as it was, and the bar grows a second line, `One export holds at most 10,000 messages.` in `--text-2` at label size, in its own polite status, so it is heard again at each refused try. The line goes with the next change to the selection, and the page's top scroll padding grows by its height while it shows.

### State marks

A state is a dot of `--dot-size` beside a state word: `--state-ok`, `--state-warn`, `--state-bad`, or neutral `--text-4`. The word carries the meaning. Where states stack in a column, the dot hangs in the gutter so the words start on one edge; at narrow widths it sits inline.

Status groups and outcome toasts share one order: the dot and state word, the subject, what happened in `--text-2`, and the next step in `--text-3`. See [`SourceState.svelte`](src/lib/components/SourceState.svelte) and [`Toasts.svelte`](src/lib/components/Toasts.svelte).

### Toasts

Toasts sit in a polite live region on `--raised` with `--shadow-pop` and stay until dismissed or replaced, never on a timer. While a modal drawer or the message sheet is open they render inside the topmost one, because everything behind it is `inert`, and move down a layer when it closes. Dismissing one moves focus to the next toast or the region, never to `<body>`.

An export has one toast from Export until its outcome is dismissed, updated in place as the page reads the export's state, on every screen. Its words live in [`src/lib/export/words.ts`](src/lib/export/words.ts).

- Sending: a neutral dot, `Sending`, the file's name, and `2 of 5 messages sent.` It has no button, because the browser's download list cancels the transfer and the outcome must stay until it is read.
- Sent: an ok dot, `Sent`, the file's name and size, `The file holds 5 messages.`, and in `--text-3` that the browser's download list shows when the file is saved. Dismiss appears with the outcome.
- Incomplete: a warn dot, `Incomplete`, the file's name and size, how many messages were left out and why, such as `2 messages left out, because their stored originals are damaged.`, and `The manifest lists them.`
- Stopped: a bad dot, `Stopped`, the file's name, why, then `The file is incomplete and can't be used.`, and `Export again.` A failed read adds that the server log says more.
- Not started after 60 seconds: a bad dot, `Not started`, the file's name, `The browser didn't start the download within 60 seconds. Nothing was sent.`, and `Export again.`
- MailArkiv restarted: when a read finds no such export, MailArkiv lost it in a restart, so the toast shows Stopped with `MailArkiv restarted.` and gets Dismiss.
- Can't reach MailArkiv: the last state stays, with `MailArkiv can't be reached, so the export's progress can't be shown. Trying again.` in `--text-3`. Reads back off to 1, 2, 5, then every 10 seconds, and the toast never shows Sent or Incomplete until MailArkiv says so.
- A press that starts nothing shows `Not started` with what happened and the next step, and no file name, because there is no file. The next press replaces it.
- Failed originals: the same `Not started` toast says how many selected messages' stored originals are missing or damaged, then names each message as its row does: the sender in medium weight and the subject, or the entry's name, with `Stored original missing` or `Stored original damaged` under it in `--state-bad-text` at label size. The restore step follows in `--text-3`, then a default button, `Export the other 5 messages`, which drops the named messages from the selection and starts a new export. When no selected message passed, there is no button. Two messages show before the list scrolls in its own box, which then takes focus so a keyboard can scroll it. That keeps the whole toast, with its button, inside the stack's half of a 360 by 640 screen.

The tab keeps its exports in `sessionStorage`, so a reload shows their toasts again and goes on reading the running ones. Dismiss drops one, and sign-out drops them all. A tab whose session ended elsewhere keeps them, and shows how they ended after the next sign-in.

### Failed loads and live data

When a view or drawer can't load its data, [`FailedLoad.svelte`](src/lib/components/FailedLoad.svelte) takes the content's place: what happened, the next step, `Try again`, and `Last tried` with the time, which gives the server log a place to look. Each failed try fades the block in again, so even a quick failure is seen and heard. When a retry succeeds and the button goes, focus moves to the view's heading, or to Close in a drawer.

A view that refreshes itself, such as Sources while a source syncs, starts each reload after the last one finishes and keeps focus where it was. A new state is announced through a visually hidden status, without moving focus. A failed reload shows the failed-load block, because stale numbers could claim work that has ended.

### Drawers and dialogs

A modal drawer is a native `<dialog class="drawer">` opened with `showModal()` on the right edge. Its header names the kind of thing in `--text-3` over which one in `--text-1`, the body scrolls, and a pinned footer keeps the main action in view. `Escape`, Close, Back, and a click on the scrim close it and return focus to what opened it. A press that starts inside the drawer, such as one selecting text, never closes it. A drawer holding edits asks before discarding them. One with a save in flight doesn't close until the save is answered, so a save never ends unseen.

The message sheet is the same drawer at reading width, `--sheet-width`: a native `<dialog class="sheet">` over a message list, with the drawer's surface, motion, and close rules. A pinned toolbar starts with Previous and Next and the message's place in the whole list, and ends with the message's own actions and then Close, so Close lines up with the Close of a drawer stacked above. The body below it scrolls. See [`MessageSheet.svelte`](src/lib/components/MessageSheet.svelte).

- The open message is the list's `open` query parameter and nothing more, so a row is a real link, a reload or a pasted address reopens the sheet over the list, and search words stay out of the address. The list's load doesn't read `open`, so a step never fetches the list again.
- Opening pushes one history entry, a step replaces it, and closing goes back when the sheet added it, or else replaces the address. Back always closes the sheet and leaves the list where it was.
- Once the subject has scrolled out of the body, the toolbar shows it in medium `--text-1`, cut at its end. It is hidden from screen readers, because the subject already names the dialog.
- Previous and Next follow the list's rows, and so do `k` and `j`, only while focus is in the sheet and with no modifier key. A step past a page's edge turns the list's page under the sheet, which stays open. At either end of the list the button is `aria-disabled`, so focus stays on it. Where a list stops before its end, as search results do, Next's title says why in the list's own words.
- Keys don't reach the sheet while focus is in the mail's frame, because the frame's document takes them. The frame's focus ring shows when that is so. Focus isn't moved out of the frame when the pointer leaves it, because that would break copying a selection from the mail.
- The message on screen stays until the next one arrives, with the body `aria-busy`, and a polite status then names its place and subject. Meanwhile it ignores the pointer, and a slow load dims it. Each message starts at its top, with its own body choices and without images from the internet, even when a step goes back to it before the next one arrives.
- The body holds the subject and facts, then files and attached messages under Attachments, then the mail, then its embedded images in a list of their own, because they belong to the mail. A list with nothing in it is left out. Together the two lists hold every part.
- A message's actions that can't work for it, such as History for a message that isn't in the archive, stay in place, off. A failure another try can't change has no Try again.
- Opening focuses the subject, which names the dialog, or Close until the subject arrives. Closing focuses the row of the message shown last, which after a step isn't the one that opened it. When a page turn leaves that row off the page shown, the list's heading takes focus.
- Deleting the message closes the sheet, and focus goes to the row that takes its place once the list refreshes, or to the row before it when it was the last. The heading takes focus when no such row is on the page shown, and in search results, which load afresh.
- A drawer opened from the sheet, such as a message's history, stacks above it, and Back closes the drawer first.

A confirmation is a centred native `<dialog>` in `--dialog-width`. One that can show a failure sits a fifth of the way down instead of centred vertically, so the failure line grows it downward and never moves its buttons. Its title names exactly what it acts on, `Cancel` takes focus first so `Enter` alone changes nothing, and a failure keeps it open with a line below the buttons. While its action waits for an answer, the action's label says what it is doing and neither `Escape` nor `Cancel` closes it, so the answer is never missed. When success removes the control that opened it, focus moves to the heading of the section that shows the result, unless a list row takes the removed one's place, as after a deletion from the message sheet. See [`RemoveSource.svelte`](src/lib/components/RemoveSource.svelte) and [`RebuildConfirm.svelte`](src/lib/components/RebuildConfirm.svelte).

### Drop zone

[`ImportBox.svelte`](src/lib/components/ImportBox.svelte) is a `--fill-1` box with a `--line` edge. Dragging a file over it switches to a `--focus` edge and `--accent-tint` fill. It always keeps an explicit `Choose a file` button, because dropping is an extra way in, not the only one. Each step (ready, chosen, uploading, storing, refused) updates inside the box.

### Untrusted text

Render every name or string that came from mail, an upload, or a mail server through [`UntrustedText.svelte`](src/lib/components/UntrustedText.svelte): plain text in its own `<bdi>`, with control and bidi characters shown as `--radius-small` code badges such as `U+202E`. Never use `{@html}`.

- A long name is cut where the cut hides the least: a file name in the middle, so its start and extension show, and a domain at its front, so the part that names its owner shows.
- A cut never shows part of a character or part of a "…", drops any space right before "…", and leaves no gap between "…" and the ending. An uncut value keeps its spaces as typed. A start with no room for a character and a whole "…" goes entirely, and an ending cut at its front, such as a long domain, starts with "…".
- In message lists above 1040 px, a sender's name and address take separate columns (`From` and `Address`). A sender with no name, or whose name equals its address, spans both in medium `--text-1`, as does an entry name for a row processing hasn't read. When two untrusted strings share one line (a sender at 1040 px and below, a sender in a toast, or a source and folder), the first is medium `--text-1` and the second regular `--text-2`, each isolated on its own. Either can hold any character, so weight and colour are the only boundary. For a sender on one line, both show in full when they fit; otherwise the shorter keeps its width and gives the rest to the other, and two long parts split the line in half. For a source and folder, the folder gives way first and the source caps at half. When From holds more addresses, a count such as `and 2 more` follows the address in `--text-3`, within the address's column or share, and is never cut.
- Screen readers hear a cut value from one visually hidden run of its whole text, with its codes in place, and the cut boxes are `aria-hidden`. Read from the boxes, an address cut before its @ sounded like two words. A sender reads as "From name, address".
- A mail server's reply keeps `--font-mono`, so its words don't read as MailArkiv's.
- A mail's HTML body shows only in [`PreviewFrame.svelte`](src/lib/components/PreviewFrame.svelte): an `<iframe sandbox referrerpolicy="no-referrer">` with no `allow-` token, on `--mail-surface` with `color-scheme: light` and a `--line-strong` edge. The server's rewrite evaluates `prefers-color-scheme` queries as light and rewrites `color-scheme` declarations to `light`, so mail with dark-mode styles keeps its light-theme colours on the white surface in both themes. While the frame holds focus it takes the focus ring. Chromium matches neither `:focus` nor `:focus-visible` on a frame whose document holds focus, so the page checks which element has focus when the window loses it.
- Its plain-text body renders in [`MessageView.svelte`](src/lib/components/MessageView.svelte) as escaped text with `dir="auto"`, keeping line breaks and making no links. It sits in a box like the frame's, with a `--line-strong` edge, in `--font-mono` at reading width.
- In the message sheet, attachment names and types show whole and wrap, because there is room to. When the cleaned name an attachment saves under differs from the name shown, its notes say `Saves as` and the cleaned name in `--font-mono`.

## Do's and Don'ts

- Do edit token values only in [`tokens.css`](src/lib/styles/tokens.css), and re-measure contrast in both themes whenever a value changes.
- Do use `:focus-visible` with `outline: 2px solid var(--focus)` and a `2px` offset, or `-2px` where a container edge would clip the ring.
- Do keep or deliberately move keyboard focus whenever a list refreshes, a step changes, or something closes.
- Do read the closest existing screen and reuse its components before building a new one.
- Do put a screen's measurements in its own CSS, with a comment when the reason isn't obvious.
- Don't claim the archive is "healthy" or use summary ticks. Report what was checked and when.
- Don't rely on colour alone. Every state dot has a state word.
- Don't time out outcome or error toasts, or spin a button during background work.
- Don't render untrusted content with `{@html}`, or echo raw URL paths on error screens.
- Don't add a typeface or icon set without an ADR.
- Don't add screen-specific measurements, copy, or step-by-step behavior to this guide.
