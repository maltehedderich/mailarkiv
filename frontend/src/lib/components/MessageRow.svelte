<script lang="ts">
  import ArchiveTimeIcon from "~icons/lucide/calendar-off";
  import DownloadIcon from "~icons/lucide/download";
  import PaperclipIcon from "~icons/lucide/paperclip";
  import ProblemsIcon from "~icons/lucide/triangle-alert";

  import { navigating, page } from "$app/state";

  import type { Message } from "#lib/api.js";
  import EntryName from "#lib/components/EntryName.svelte";
  import Sender from "#lib/components/Sender.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { startDownload } from "#lib/download/start.js";
  import { entryName } from "#lib/format/entry.js";
  import { rowDisplay, selectionName } from "#lib/format/row.js";
  import { senderSpoken, senderTitle } from "#lib/format/sender.js";
  import { formatSize } from "#lib/format/size.js";
  import { formatListDate, formatTime } from "#lib/format/time.js";
  import { sheetHref } from "#lib/list/pages.js";
  import { selection } from "#lib/selection/selection.svelte.js";

  let {
    message,
    selectable = false,
  }: {
    message: Message;
    /** Starts the row with a control that selects it for export. */
    selectable?: boolean;
  } = $props();

  // The list's own address with the message open in the sheet over it, so a
  // new tab opens both.
  const viewHref = $derived(sheetHref(page.url, String(message.id)));

  // A message processing has read shows its sender and subject. Any other
  // names itself by its latest entry, beside its state. The label has its
  // codes in place, so it can't be reordered either.
  const shown = $derived(rowDisplay(message));
  const fromTitle = $derived(
    shown.kind === "summary" ? senderTitle(shown.sender) : null,
  );
  const listDate = $derived(formatListDate(message.listDate));

  // The row the sheet or a history over the list is about stays marked
  // while it shows. The mark follows where a navigation within the list is
  // going, so it shows from the click and moves at once with a step.
  const going = $derived.by(() => {
    const to = navigating.to?.url;
    return to !== undefined && to.pathname === page.url.pathname ? to : null;
  });
  const open = $derived(
    (going ?? page.url).searchParams.get("open") === String(message.id),
  );
  const marked = $derived(
    [page.url, going].some(
      (url) => url?.searchParams.get("message") === String(message.id),
    ),
  );
</script>

<!-- One row of the message list. The parent <ul> sets the columns. -->
<li class:open class:marked class:selectable>
  {#if selectable}
    <!-- The label is the hit area, above the row's link, so a click here
         selects the row and doesn't open it. -->
    <label class="select">
      <input
        type="checkbox"
        aria-label={selectionName(shown)}
        checked={selection.has(message.id)}
        onchange={(event) => {
          selection.toggle(message.id, message.size);
          // A refused addition changes nothing, so the box goes back.
          event.currentTarget.checked = selection.has(message.id);
        }}
      />
    </label>
  {/if}
  {#if shown.kind === "summary"}
    {#if fromTitle !== null}
      <!-- A second link to the message, above the row's, so a pointer resting
           on the sender shows its full name and address. A click still opens
           the message, and the hidden text below gives screen readers the
           sender once. -->
      <a
        class="sender"
        href={viewHref}
        data-sveltekit-reset="false"
        title={fromTitle}
        tabindex="-1"
        aria-hidden="true"
      >
        <Sender shown={shown.sender} columns spoken={false} />
      </a>
      <span class="visually-hidden">{senderSpoken(shown.sender)}</span>
    {:else}
      <span class="sender"><Sender shown={shown.sender} columns /></span>
    {/if}
  {/if}
  <!-- The title is the subject, or the entry's name when processing hasn't
       read the message. It is one element in both, so focus stays on the link
       when processing finishes and the list refreshes. The link's label
       replaces its content, so the marks sit beside it. -->
  <span class="title" class:entry={shown.kind === "capture"}>
    <!-- Its ::after stretches over the row, so the whole row opens the
         message. The ID lets the sheet or a history closed over the list give
         focus back here. The list keeps its scroll and focus, so the sheet
         opens over it where it was. --><a
      id="history-{message.id}"
      class="link"
      href={viewHref}
      data-sveltekit-reset="false"
      aria-label="Open {shown.label}"
    >
      {#if shown.kind === "capture"}<EntryName
          entry={shown.entry}
        />{:else if shown.subject.kind === "missing"}<span class="missing">
          {shown.subject.text}
        </span>{:else}<UntrustedText split={shown.subject.subject} />{/if}
    </a>{#if shown.kind === "summary" && shown.problems !== null}<span
        class="problems"
        title={shown.problems}
      >
        <ProblemsIcon /><span class="visually-hidden">{shown.problems}</span>
      </span>{/if}{#if shown.kind === "summary" && message.hasAttachments}<span
        class="attachments"
      >
        <PaperclipIcon /><span class="visually-hidden">Has attachments</span>
      </span>{/if}
  </span>
  {#if shown.kind === "capture"}
    <span class="state">
      <span class="dot {shown.tone}"></span><span>{shown.state}</span>
    </span>
  {/if}
  <!-- A second link to the message, above the row's, so a pointer resting on
       the date shows the full time with its offset. A click still opens the
       message. The keyboard and screen readers have the row's link already,
       so this one is out of both. The mark keeps its space in every row, so
       the dates line up, and the Date head starts after it. The list explains
       the mark below its last row. -->
  <a
    class="date"
    href={viewHref}
    data-sveltekit-reset="false"
    title={formatTime(message.listDate)}
    tabindex="-1"
    aria-hidden="true"
  >
    <span
      class="mark"
      title={message.listDateIsArchiveTime ? "Archive time" : undefined}
    >
      {#if message.listDateIsArchiveTime}<ArchiveTimeIcon />{/if}
    </span><time datetime={message.listDate}>{listDate}</time>
  </a>
  <!-- The column heads are hidden from screen readers, so values that don't
       name themselves carry their head. -->
  <span class="visually-hidden">
    {message.listDateIsArchiveTime ? "Archive time" : "Date"}
    {listDate}
  </span>
  <span class="size">{formatSize(message.size)}</span>
  <!-- The page fetches the file, so a failure shows as a toast here. -->
  <button
    class="button ghost icon-only download"
    type="button"
    aria-label="Download {shown.label}"
    title="Download original"
    onclick={() =>
      startDownload({
        id: message.id,
        contentHash: message.contentHash,
        fileName: entryName(message.latest),
      })}
  >
    <DownloadIcon />
  </button>
</li>

<style>
  li {
    position: relative;
    display: grid;
    grid-template-columns: subgrid;
    grid-column: 1 / -1;
    align-items: center;
    min-height: var(--row-height);
    padding: 0 var(--space-4) 0 var(--space-10);
    border-radius: var(--radius-medium);
    transition: background-color var(--motion-fade);
  }

  /* A fill appears at once and fades out. Only a pointer that can
     hover lights the row, so a tap doesn't leave it lit on a touch screen.
     Keyboard focus on the row or its download lights it the same way. */
  @media (hover: hover) {
    li:hover {
      background: var(--fill-1);
      transition: none;
    }
  }

  li:has(:focus-visible) {
    background: var(--fill-1);
    transition: none;
  }

  /* Pressed, or the one a history over the list is about. */
  li:has(.link:active, .sender:active, .date:active),
  li.marked {
    background: var(--fill-2);
    transition: none;
  }

  /* Open in the sheet: the current item's fill, which still reads under the
     scrim. On --panel, --text-3 keeps 4.9:1 on it in both themes. */
  li.open {
    background: var(--fill-3);
    transition: none;
  }

  .title {
    display: flex;
    align-items: center;
    gap: var(--space-4);
    min-width: 0;
  }

  /* Placed by column, because a row processing hasn't read has no sender
     cell. Columns count from the end, so they hold whether or not the list
     starts with the selection column. Above 1040 px the sender spans From and
     Address as a subgrid, so names and addresses share the table's tracks. */
  .sender {
    grid-column: -7 / -5;
    display: grid;
    grid-template-columns: subgrid;
    align-items: center;
    align-self: stretch;
    min-width: 0;
    color: inherit;
    text-decoration: none;
  }

  /* Above the link's ::after, so a hover shows the full sender. */
  a.sender {
    position: relative;
    z-index: 1;
  }

  .title,
  .state {
    grid-column: -5 / -4;
  }

  .date {
    grid-column: -4 / -3;
  }

  .size {
    grid-column: -3 / -2;
  }

  .download {
    grid-column: -2 / -1;
  }

  /* The entry's name spans the sender columns, and the state takes the
     subject's. */
  .title.entry {
    grid-column: -7 / -5;
  }

  /* The box sits on the column's start, and its hit area, a control's
     height, reaches into the row's padding and the gap after it. Above the
     link's ::after, so a hover or click here stays with the box. */
  .select {
    grid-column: 1;
    position: relative;
    z-index: 1;
    display: grid;
    place-items: center;
    width: var(--control-height);
    height: var(--control-height);
    margin-inline: calc((var(--check-size) - var(--control-height)) / 2);
    cursor: pointer;
  }

  .select input {
    width: var(--check-size);
    height: var(--check-size);
    margin: 0;
    accent-color: var(--text-1);
    cursor: pointer;
  }

  .sender,
  .entry {
    font-weight: var(--weight-medium);
  }

  .link {
    display: flex;
    min-width: 0;
    overflow: hidden;
    color: inherit;
    text-decoration: none;
  }

  .entry .link {
    flex: auto;
  }

  .link::after {
    content: "";
    position: absolute;
    inset: 0;
    border-radius: var(--radius-medium);
  }

  .link:focus-visible {
    outline: none;
  }

  .link:focus-visible::after {
    outline: 2px solid var(--focus);
    outline-offset: -2px;
  }

  .missing {
    color: var(--text-3);
  }

  /* On one line, the state word starts on the subjects' edge and its dot
     hangs in the column gap before it. The entry's name gives that room
     back, so a cut name never runs into the dot. Folded rows have no gap
     before the state, so there the dot sits inline. */
  .state {
    display: flex;
    align-items: center;
    gap: var(--space-6);
    min-width: 0;
    margin-inline-start: calc(-1 * (var(--dot-size) + var(--space-6)));
    color: var(--text-3);
    white-space: nowrap;
  }

  .title.entry {
    margin-inline-end: calc(var(--dot-size) + var(--space-6));
  }

  @media (max-width: 1040px) {
    .sender {
      display: flex;
      align-items: center;
      align-self: auto;
    }

    .state,
    .title.entry {
      margin-inline: 0;
    }
  }

  .dot {
    flex: none;
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
    background: var(--text-4);
  }

  .dot.warn {
    background: var(--state-warn);
  }

  .attachments,
  .problems,
  .mark {
    display: flex;
    flex: none;
    color: var(--text-3);
  }

  /* On the subject cell's far edge, so the marks down the list form one
     column. After the subject, they were ragged. */
  .link + :is(.attachments, .problems) {
    margin-inline-start: auto;
  }

  /* Each kind of mark keeps its own column: the paperclip on the far edge,
     the problem mark one slot in. Without a paperclip, its slot stays
     empty. */
  .problems:last-child {
    margin-inline-end: calc(var(--icon-size-small) + var(--space-4));
  }

  .attachments :global(.icon),
  .problems :global(.icon),
  .mark :global(.icon) {
    width: var(--icon-size-small);
    height: var(--icon-size-small);
  }

  /* Above the link's ::after, so a hover shows its title. */
  .problems {
    position: relative;
    z-index: 1;
  }

  .mark {
    width: var(--icon-size-small);
  }

  /* Above the link's ::after, so a hover shows its title. */
  .date {
    position: relative;
    z-index: 1;
    display: flex;
    align-items: center;
    gap: var(--space-4);
    text-decoration: none;
  }

  /* Above the link's ::after, so a click here doesn't open the message.
     Quiet at rest, so a column of icons doesn't compete with the names, and
     raised with its row. Its own hover raises it again, as on any button. */
  .download {
    position: relative;
    z-index: 1;
    color: var(--text-3);
  }

  li:is(
      :has(:focus-visible),
      :has(.link:active, .sender:active, .date:active),
      .open,
      .marked
    )
    .download {
    color: var(--text-2);
  }

  @media (hover: hover) {
    li:hover .download {
      color: var(--text-2);
    }

    li .download:hover {
      color: var(--text-1);
    }
  }

  .date,
  .size {
    color: var(--text-3);
    font-size: var(--size-label);
    white-space: nowrap;
  }

  /* The date keeps Inter's proportional figures. A tabular 1 is wide, with
     its stem in the middle, so a day such as 13 started 2.5 px inside the
     Date head. */
  .size {
    font-variant-numeric: tabular-nums;
    text-align: right;
  }

  /* Beside the sidebar, one line leaves the sender too little room. The
     sender and date take the first line, the subject and size the second,
     and the download sits across both. Date and size end on one edge. The
     parent sets the columns. */
  @media (720px < width <= 1040px) {
    li {
      row-gap: var(--space-2);
      padding-block: var(--space-8);
    }

    .sender,
    .title.entry {
      grid-row: 1;
      grid-column: -4 / -3;
    }

    .title,
    .state {
      grid-row: 2;
      grid-column: -4 / -3;
    }

    .date {
      grid-row: 1;
      grid-column: -3 / -2;
      justify-content: flex-end;
    }

    .size {
      grid-row: 2;
      grid-column: -3 / -2;
      line-height: var(--leading-label);
    }

    .select,
    .download {
      grid-row: 1 / 3;
    }

    .download {
      grid-column: -2 / -1;
    }
  }

  /* Each row stacks as the sender, the subject, then date and size, with a
     line between rows. The download sits beside the two lines below the
     sender. Its fixed column puts every size on one right edge. */
  @media (max-width: 720px) {
    li {
      grid-template-columns: minmax(0, 1fr) auto var(--control-height-touch);
      grid-template-areas:
        "sender sender sender"
        "subject subject download"
        "date size download";
      gap: var(--space-2) var(--space-12);
      padding: var(--space-8) var(--space-4) var(--space-8) var(--space-8);
      border-radius: 0;
    }

    /* The box starts the row, beside all three lines. */
    li.selectable {
      grid-template-columns:
        var(--check-size) minmax(0, 1fr) auto
        var(--control-height-touch);
      grid-template-areas:
        "select sender sender sender"
        "select subject subject download"
        "select date size download";
    }

    li:not(:last-child) {
      border-bottom: 1px solid var(--line);
    }

    /* Level with the sender's line, with a touch control's hit area. */
    .select {
      grid-area: select;
      align-self: start;
      width: var(--control-height-touch);
      height: var(--control-height-touch);
      margin: calc((var(--leading-body) - var(--control-height-touch)) / 2)
        calc((var(--check-size) - var(--control-height-touch)) / 2) 0;
    }

    .sender,
    .title.entry {
      grid-area: sender;
    }

    .title,
    .state {
      grid-area: subject;
    }

    .date {
      grid-area: date;
    }

    .size {
      grid-area: size;
    }

    .date,
    .size {
      line-height: var(--leading-label);
    }

    /* A stacked date has no column to line up with, so only a mark takes
       room. */
    .mark:empty {
      display: none;
    }

    .download {
      grid-area: download;
    }

    .link:focus-visible::after {
      border-radius: var(--radius-medium);
    }
  }
</style>
