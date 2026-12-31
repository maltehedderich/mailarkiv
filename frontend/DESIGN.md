# MailArkiv interface design

This guide says how the interface should feel, which token plays which role, and which patterns screens share. It covers only what more than one screen uses. Everything else has its own place:

| What | Where |
| ---- | ----- |
| Token values | [`src/lib/styles/tokens.css`](src/lib/styles/tokens.css) |
| Shared classes, such as buttons, fields, notices, and drawers | [`src/lib/styles/global.css`](src/lib/styles/global.css) |
| Shared components and how they behave | [`src/lib/components/`](src/lib/components/) |
| One screen's layout, measurements, and copy | Its route under [`src/routes/`](src/routes/), with a comment where the reason isn't obvious |
| What a feature does | [The operator guide](../docs/operator/index.md), or the active spec under `specs/` |

If this guide conflicts with a spec or [the constitution](../.specify/memory/constitution.md), they win.

Before you build a screen, read the closest existing one and reuse its components.

## Overview

Administrators use MailArkiv to confirm that mail is stored and to get it back. The interface reads like an archival ledger: dense, calm, and exact about what it knows.

| Principle | On screen | Why |
| --------- | --------- | --- |
| Say only what was checked | Status views list facts with their times and counts. They never say "healthy" or show a summary tick. | [Reliability rule 7](../docs/ARCHITECTURE.md#reliability-rules) forbids overclaiming |
| Evidence looks like evidence | Hashes are monospaced. Sizes, counts, and timestamps use tabular numerals. | Administrators compare these values by eye |
| Colour marks state and little else | A state is a small dot beside a word, and the word carries the meaning. One accent hue marks links and focus. | Colour stays noticeable when something is wrong, and no state depends on seeing it |
| Mail content is hostile | Names and text from mail render as isolated plain text, with control characters shown as codes. | Untrusted input must never spoof the layout or run script |
| Density serves scanning | Small body text and compact rows, with no cards around them. | Administrators scan long lists |
| Feedback never moves controls | Errors, results, and progress appear where they push nothing aside. A control that can't act stays in place, off. | A control that moves under the pointer takes the next click by mistake |

## Colors

Use these role tokens, never raw colour values.

| Token | Use for |
| ----- | ------- |
| `--canvas` | The app shell and sidebar, behind everything |
| `--panel` | The main work surface and standalone pages |
| `--raised` | Drawers, the message sheet, dialogs, popovers, and toasts |
| `--scrim` | Backdrop behind a modal drawer or dialog |
| `--mail-surface` | Behind the HTML preview: white in both themes, as mail expects |
| `--text-1` | Names, primary values, headings, and the primary button's fill |
| `--text-2` | Button and field labels, secondary values, what happened |
| `--text-3` | Dates, column heads, fact labels, hints, next steps, short hashes |
| `--text-4` | Input edges and neutral state dots. Never text |
| `--line`, `--line-strong` | Dividers, and edges that don't need 3:1 contrast |
| `--fill-1` | Inputs, notice boxes, drop zones, and row hover |
| `--fill-2` | Control hover, a pressed row, and a chip that holds a value |
| `--fill-3` | Control press, the current nav item, and the row open in the sheet |
| `--accent` | Links |
| `--focus` | Focus rings and active drop-target edges |
| `--accent-tint` | Active drop-target fill and the glow around a focused input |
| `--state-ok`, `--state-warn`, `--state-bad` | State dots and invalid input edges only |
| `--state-bad-text`, `--state-bad-fill` | Error text, and the navigation's problem count |

### Theme and contrast

The theme follows `prefers-color-scheme`, with no switch in the app. Check every screen in both themes.

Text needs 4.5:1 contrast. Input edges, focus rings, and state dots need 3:1 (WCAG 2.2 AA). Lines and fills are translucent, so a pair that passes on `--panel` can fail inside a hovered or current item. Measure each new pair in Chromium with its fills composited, in both themes, and measure again when a token value changes. Where a pair forces a different role, say why in a comment beside it.

## Typography

Inter (`--font-sans`) sets the interface. Geist Mono (`--font-mono`) sets hashes, codes, plain-text mail bodies, and a mail server's replies, so their words never read as MailArkiv's own.

| Role | Tokens | Weight | Use for |
| ---- | ------ | ------ | ------- |
| Label | `--size-label`, `--leading-label` | regular or medium | Dates, sizes, column heads, field labels, notes |
| Evidence | `--size-evidence`, `--leading-body`, `--font-mono` | regular | Full SHA-256 hashes |
| Mail | `--size-body`, `--leading-body`, `--font-mono` | regular | Plain-text mail bodies |
| Body | `--size-body`, `--leading-body` | regular, or medium for names and button labels | List rows, prose, and controls |
| Section | `--size-section`, `--leading-body`, `--tracking-section` | strong | View titles, drawer headers, section headings |
| Title | `--size-title`, `--leading-title`, `--tracking-title` | strong | Standalone page headings and message subjects |

The sizes sit close together, so hierarchy comes from weight and the four text colours. A screen rarely needs more than Label, Body, and Section.

- Sizes, counts, and timestamps use `font-variant-numeric: tabular-nums`, and numeric columns align right. Names and a list row's date don't, because tabular numerals widen Inter's hyphen and its 1.
- Monospaced text uses `font-variant-ligatures: none`.
- A short hash is the first 8 characters. Show a full hash with [`FullHash.svelte`](src/lib/components/FullHash.svelte), never cut.

## Layout

Signed-in pages pair a sticky sidebar on `--canvas` with one `--panel` surface. Standalone pages, such as sign-in and full-page errors, sit on `--panel` with no sidebar. The ones that need no session share [`PublicPage.svelte`](src/lib/components/PublicPage.svelte).

- A view centres its body in `--content-width`, and the title, row text, section labels, and header controls start and end on that column's edges. A reader should see one edge, not two, so a row's padding and hover fill reach into the gutter.
- Message lists need more columns, so they set `--content-width` to `--list-width` on their `main`. The header follows through `--header-inset`.
- Facts sit in a fixed label column beside their values, so values start on one edge and can be compared down the page. Use [`Facts.svelte`](src/lib/components/Facts.svelte).
- A form or dialog that can gain a line, such as an error, sits a fifth of the way down the screen. Centred vertically, it would move its fields.

### Responsive

Every flow works by keyboard and down to 360 px wide, with no horizontal scroll. Only a mail's HTML frame may scroll sideways, inside itself.

| Width | What changes |
| ----- | ------------ |
| 1040 px and below | Rows with several columns fold onto two lines and drop their column heads. Two-column rows take one column. |
| 720 px and below | The sidebar becomes a bottom tab bar. Gutters narrow to `--space-16`. Controls grow to `--control-height-touch`, and inputs use `--size-input-touch`. Rows stack into blocks separated by `--line`, and labels move above their values. Drawers, the message sheet, and toasts take the full width. |

## Elevation & Depth

Depth comes from three surfaces, `--canvas` behind `--panel` behind `--raised`, and 1 px lines. `--shadow-panel` frames the main panel, and `--shadow-pop` lifts everything on `--raised`. Nothing else gets a shadow.

Windows High Contrast removes `box-shadow`. Draw every edge that matters with a `border`, transparent if need be, and pair a shadow focus ring with a transparent `outline`.

## Shapes

- `--radius-small`: character-code badges and small marks.
- `--radius-medium`: buttons, chips, inputs, navigation items, list rows, and notices.
- `--radius-large`: the main panel, drop zones, drawers, dialogs, popovers, and toasts.
- A pill (`9999px`): only the navigation's problem count.

### Icons and logo

Icons come from Lucide (`~icons/lucide/...`) at `--icon-size`, or `--icon-size-small` in tight places. They are hidden from screen readers, so every icon-only button needs an `aria-label`. A new icon set or typeface needs an ADR ([ADR 0004](../docs/adr/0004-interface-fonts-and-icons.md)).

Use [`Logo.svelte`](src/lib/components/Logo.svelte) for the mark, on whole pixels so it stays sharp. [The brand guide](../docs/brand/README.md) has the other rules.

## Motion

Motion confirms a state change and never decorates it. Nothing loops, and nothing animates while waiting: skeleton rows are still, and buttons never spin.

- Hover fills appear at once and fade out over `--motion-fade`.
- Drawers slide in over `--motion-slide` with `--ease-enter`, and leave faster over `--motion-exit` with `--ease-exit`. They keep their content until they have gone.
- Popovers and toasts fade in over `--motion-enter`, moving a few pixels into place.
- Under `prefers-reduced-motion: reduce`, nothing animates or fades.

## Voice

UI copy follows the Writing rules in [AGENTS.md](../AGENTS.md), in sentence case, with buttons that start with a verb. State words and failure categories live in one module per feature, such as [`src/lib/sources/words.ts`](src/lib/sources/words.ts).

- **State, not verdict.** Name the state and its evidence (`Last successful sync`, `18,342 messages`), never a judgement such as "all good".
- **Numbers.** Counts carry thousands separators and their noun (`1,284 messages`). Sizes use decimal units (`1.2 MB`), except one compared with a limit set in binary units (`1.5 GiB`). Use [`count.ts`](src/lib/format/count.ts) and [`size.ts`](src/lib/format/size.ts).
- **Times.** Show a time with [`Time.svelte`](src/lib/components/Time.svelte), in the viewer's time zone. A fact reads `2 Nov 2026, 09:14:55`. A list row reads to the minute, `2 Nov 2026, 09:14`, and can leave out today's date. The UTC offset shows only on hover, in `2 Nov 2026, 09:14:55 +01:00`. Touch and the keyboard don't get it, so no task may need it. Text that leaves the app, such as a file or a log line, keeps its offset or is in UTC.
- **Missing values.** Use a placeholder in parentheses, such as `(no file name)`, in `--text-3`, so it can't pass for a real value.
- **Work in progress.** A busy control says what it's doing: `Saving…`, `Connecting…`.
- **Failures.** Say what happened, then the next step, then where to look if it repeats: `Connect didn't finish within 150 seconds. Nothing was saved. Try again. If this repeats, check the server log.`

## Components

### Focus

- Keep the global `:focus-visible` ring. Where a container's edge would clip it, set its offset to `-2px`.
- When a list refreshes, a control goes away, or something closes, keep focus where it is or move it on purpose, usually to the view's heading. It must never fall to `<body>`.
- Sticky headers, the tab bar, and toasts never hide the focused control. Keep room for them with `scroll-padding` (WCAG 2.4.11).

### Buttons

| Variant | Class | Use |
| ------- | ----- | --- |
| Default | `button` | Most actions |
| Primary | `button primary` | The view's main action. At most one per view |
| Ghost | `button ghost` | Quiet actions, such as Clear, Close, Copy, and Dismiss, and disclosures that explain |
| Icon | add `icon-only` | A square ghost or default button |
| Large | add `large` | Forms, standalone pages, drawers, and dialogs |

- A button that can't act is `disabled`. A link, a busy button that must keep focus, or a button whose description says why it's off uses `aria-disabled="true"`, so the keyboard still reaches it.
- A link that leaves the app uses [`DocsLink.svelte`](src/lib/components/DocsLink.svelte), which opens a new tab and says so.
- Where a busy label would move the controls beside it, add `swap`, which keeps the width of the longer label.
- An action that toggles, such as Pause and Resume, is one button whose label follows the state.
- An on/off choice uses `aria-pressed` and shows a check before its label, so it doesn't rest on its fill alone.
- A button that shows and hides something sets `aria-expanded`.
- A destructive or discarding action asks first in a confirmation.

### Form fields and notices

Use [`FormField.svelte`](src/lib/components/FormField.svelte): the label above the input, then the hint and the problem line below it. After a refused submit, focus moves to the first invalid field. An action's result goes below its submit button, so the fields never move.

A choice from more than a few options is a native `select` in a `field` label, which every platform shows and searches its own way. A few options are radio buttons.

Only a view's main search field has a placeholder. Elsewhere the hint does that job, because a placeholder is gone once someone types.

A `notice` box says what happened in `--text-2`, then the next step in `--text-3`, then offers its action, if it has one. A rule that always holds for a view, such as links not opening in a preview, isn't a notice: put it behind a ghost disclosure that asks the question.

### Filter chips and popovers

A list's filters show all the time as a row of chips, so a narrowed list says so without anything being opened. Use [`FilterChip.svelte`](src/lib/components/FilterChip.svelte). An empty chip has a dashed edge, and one that holds a value has a fill and reads `From: anna`. Chips keep their order and wrap. They never scroll sideways, which would hide a set filter.

Days go through [`DateFilter.svelte`](src/lib/components/DateFilter.svelte), in the viewer's time zone and both included. A filter goes into the address unless it holds something private, as a search's words can.

A popover edits one thing in place, with no scrim. Its button or `Enter` commits. `Escape`, a press outside, or `Tab` out of it drops what was typed. A refused value keeps it open, with the problem under the field.

A button that stands for a choice opens a menu, [`MenuButton.svelte`](src/lib/components/MenuButton.svelte), where one short line under each item helps to choose. It needs two items at least: a single choice is a button of its own. A menu and a chip's editor open in the same [`Popover.svelte`](src/lib/components/Popover.svelte).

### Lists and rows

A row's fill says what is happening to it:

| Fill | Meaning |
| ---- | ------- |
| `--fill-1` | Hover, where the pointer can hover, or keyboard focus |
| `--fill-2` | Pressed, until what it opens has arrived, or the row a drawer is about |
| `--fill-3` | Open in the message sheet |

- Mark a row with a fill, never with a bar down its side. A selected row has only its checked box, because the fills already mean something else.
- Message rows have no dividers until they stack at 720 px. Taller rows, such as a source's, have a `--line` between them.
- Rows share column tracks through CSS `subgrid`. Size a fixed column for its widest real value.
- A row that opens something is one keyboard stop: its name is the link, and the link's hit area covers the row. A secondary action, such as download, is a second stop.
- A list without table markup hides its column heads from screen readers and gives unlabelled values a visually hidden label.
- A mark whose meaning needs words gets a note under the list. A `title` alone shows only to a pointer that waits.
- Skeleton rows keep the real columns and row heights, so the list doesn't jump when data arrives.
- A search or filter sits right above its list, with only the outcome line between them.
- An empty list says so in `--text-3`. Where the list is how something gets added, a `--fill-1` box takes its place, with what the thing is and the view's primary button.

Lists whose messages can be exported share [`SelectionBar.svelte`](src/lib/components/SelectionBar.svelte) and [`SelectAll.svelte`](src/lib/components/SelectAll.svelte). The bar shows even while nothing is selected, with its buttons off, so the rows never move.

### States and toasts

A state is a dot of `--dot-size` beside a state word. Where states stack in a column, the dot hangs in the gutter so the words start on one edge. At narrow widths it sits inline.

Status groups and toasts share one order: the dot and state word, the subject, what happened in `--text-2`, and the next step in `--text-3`.

[`Toasts.svelte`](src/lib/components/Toasts.svelte) shows outcomes in a polite live region. A toast stays until it's dismissed or replaced, never on a timer. A long operation keeps one toast, updated in place until its outcome is dismissed.

### Failed loads and live data

When a view or drawer can't load its data, [`FailedLoad.svelte`](src/lib/components/FailedLoad.svelte) takes the content's place, never an empty list.

A view that refreshes itself starts each reload after the last one finishes, keeps focus where it was, and announces a new state through a visually hidden status. A failed reload shows the failed-load block, because old numbers could claim work that has ended. Nobody pressed anything before it, so on Sources and on a source's page the block has `recovers`: it tries again by itself every 30 seconds while the page is visible, and at once when the page is shown again or the network is back. Only a try that someone asked for is announced.

### Drawers and dialogs

A drawer is a `<dialog class="drawer">` on the right edge, run by [`ModalDrawer`](src/lib/ui/modal-drawer.svelte.ts). The [message sheet](src/lib/components/MessageSheet.svelte) is the same drawer at reading width, and a drawer opened from it stacks above it.

- The address says which drawer is open, so Back closes it and a reload opens it again.
- `Escape`, Close, Back, and a click on the scrim close it and return focus to what opened it.
- A drawer with unsaved edits asks before discarding them. One with a save in flight stays open until the save is answered.
- A form's buttons stay in view while its fields scroll, and what a wait or a warning says stands above them. On a screen up to 480 px high, the whole drawer scrolls instead. Use [`FormDrawer.svelte`](src/lib/components/FormDrawer.svelte), unless the form has steps.
- An action that can't work for what the drawer shows stays in place, off.

A confirmation uses [`ConfirmDialog.svelte`](src/lib/components/ConfirmDialog.svelte). Its title names exactly what it acts on, and `Cancel` takes focus first, so `Enter` alone changes nothing. It can't be closed while its action waits for an answer, and a failure keeps it open with a line below the buttons.

### Untrusted text

Every name or string that came from mail, an upload, or a mail server goes through [`UntrustedText.svelte`](src/lib/components/UntrustedText.svelte). Never use `{@html}`, and never show a page's address on an error screen.

- Cut a long value where it hides the least: a file name in its middle, so its extension shows, and a domain at its front, so its owner shows.
- When two untrusted strings share a line, isolate each one, and set the first in medium `--text-1` and the second in regular `--text-2`. Either can hold any character, so weight and colour are the only boundary.
- A mail's HTML shows only in [`PreviewFrame.svelte`](src/lib/components/PreviewFrame.svelte), which is fully sandboxed. Its plain text is escaped and makes no links.
