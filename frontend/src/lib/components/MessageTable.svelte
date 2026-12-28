<script lang="ts">
  import ArchiveTimeIcon from "~icons/lucide/calendar-off";
  import ProblemsIcon from "~icons/lucide/triangle-alert";

  import type { Message } from "#lib/api.js";
  import MessageRow from "#lib/components/MessageRow.svelte";
  import { PROBLEMS_NOTE } from "#lib/format/row.js";
  import {
    selection,
    type PageState,
  } from "#lib/selection/selection.svelte.js";

  // A list's rows under its column heads, or still skeleton rows while they
  // load. Each row opens its message.

  let {
    items,
    label,
    selectable = false,
  }: {
    /** Null while loading, or while moving back from past the end. */
    items: Message[] | null;
    label: string;
    /** Starts each row with a control that selects it for export. */
    selectable?: boolean;
  } = $props();

  const problemsMarked = $derived(
    items?.some((message) => message.processing === "processed_with_problems"),
  );
  const archiveTimeMarked = $derived(
    items?.some((message) => message.listDateIsArchiveTime),
  );

  const pageIds = $derived(items?.map((message) => message.id) ?? []);
  const pageState = $derived(selection.pageState(pageIds));

  // A box shows mixed only through its property, which no attribute sets.
  let pageBox = $state<HTMLInputElement>();
  $effect(() => {
    if (pageBox !== undefined) paint(pageBox, pageState);
  });

  function paint(box: HTMLInputElement, state: PageState) {
    box.checked = state === "all";
    box.indeterminate = state === "some";
  }

  // A refused addition changes nothing, so the box goes back to the page's
  // state, which the press has already changed on screen.
  function selectPage(event: Event & { currentTarget: HTMLInputElement }) {
    if (items === null) return;
    selection.selectPage(items.map(({ id, size }) => ({ id, size })));
    paint(event.currentTarget, selection.pageState(pageIds));
  }
</script>

<div class={["table", { selectable }]}>
  <!-- Screen readers get no column names, since the rows name their
       values. The page control is the one thing here they reach. -->
  <div class="heads">
    {#if selectable}
      <label class="select-page">
        <input
          bind:this={pageBox}
          type="checkbox"
          disabled={pageIds.length === 0}
          onchange={selectPage}
        />
        <span class="select-name">Select this page</span>
      </label>
    {/if}
    <span class="name" aria-hidden="true">From</span>
    <span class="name" aria-hidden="true">Address</span>
    <span class="name" aria-hidden="true">Subject</span>
    <span class="name date" aria-hidden="true">Date</span>
    <span class="name right" aria-hidden="true">Size</span>
  </div>
  {#if items !== null}
    <ul aria-label={label}>
      {#each items as message (message.id)}
        <MessageRow {message} {selectable} />
      {/each}
    </ul>
  {:else}
    <!-- Loading, or moving back from past the end. Still, so a slow
         archive doesn't look busy. -->
    <ul class="skeleton" aria-hidden="true">
      {#each { length: 6 }, index (index)}
        <li>
          <span class="bone sender"></span>
          <span class="bone address"></span>
          <span class="bone subject"></span>
          <span class="bone date"></span>
          <span class="bone size"></span>
        </li>
      {/each}
    </ul>
  {/if}
</div>
{#if problemsMarked || archiveTimeMarked}
  <!-- A mark's title shows only on hover, so each mark on the page also says
       what it means here, in the order the row shows them. -->
  <div class="notes">
    {#if problemsMarked}
      <p><ProblemsIcon />{PROBLEMS_NOTE}</p>
    {/if}
    {#if archiveTimeMarked}
      <p>
        <ArchiveTimeIcon />Marked dates show when MailArkiv first archived the
        message, because its own date is missing, unreadable, more than 24 hours
        later, or not read yet.
      </p>
    {/if}
  </div>
{/if}

<style>
  /* From, address, subject, date, size, and download. From and address split
     2:3 while keeping subject the widest track at 4fr, so a 1041 px window
     still leaves room for names and domains without folding earlier.
     120px fits the widest date, such as "30 May 2026, 00:00" at 116 px in
     Inter at 12 px, and the archive time mark comes before it. A subgrid's
     padding doesn't shrink a fixed column, so an edge column includes the
     rows' padding: 4 px after the download. */
  .table {
    --date-width: calc(120px + var(--icon-size-small) + var(--space-4));
    /* The selection box, with the rows' 10 px of padding before it. */
    --select-width: calc(var(--check-size) + var(--space-10));

    display: grid;
    grid-template-columns:
      minmax(0, 2fr) minmax(0, 3fr) minmax(0, 4fr) var(--date-width) 62px
      calc(var(--control-height) + var(--space-4));
    column-gap: var(--space-12);
    /* The rows' side padding reaches into the gutter, so names start on the
       header's edge and only the hover fill extends past it. */
    margin-inline: calc(-1 * var(--space-10)) calc(-1 * var(--space-4));
  }

  /* The selection box first, on the header's edge. */
  .table.selectable {
    grid-template-columns:
      var(--select-width) minmax(0, 2fr) minmax(0, 3fr) minmax(0, 4fr)
      var(--date-width) 62px calc(var(--control-height) + var(--space-4));
  }

  .heads,
  ul {
    display: grid;
    grid-template-columns: subgrid;
    grid-column: 1 / -1;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .heads {
    align-items: center;
    height: var(--space-32);
    padding: 0 var(--space-4) 0 var(--space-10);
    color: var(--text-3);
    font-size: var(--size-label);
    font-weight: var(--weight-medium);
    line-height: var(--leading-label);
  }

  /* The page control's box sits where the rows' boxes do, and its label is
     a control's height square around it. Its name shows only where the
     column names fold away. */
  .select-page {
    grid-column: 1;
    position: relative;
    display: flex;
    align-items: center;
    /* The name, where it shows, starts where the senders do. */
    gap: var(--space-12);
    height: var(--control-height);
    margin-inline-start: calc((var(--check-size) - var(--control-height)) / 2);
    padding-inline: calc((var(--control-height) - var(--check-size)) / 2);
    font-weight: var(--weight-regular);
    cursor: pointer;
  }

  .select-page input {
    flex: none;
    width: var(--check-size);
    height: var(--check-size);
    margin: 0;
    accent-color: var(--text-1);
    cursor: pointer;
  }

  .select-page:has(input:disabled),
  .select-page input:disabled {
    cursor: default;
  }

  .select-name {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }

  /* Every row keeps a slot for the archive time mark before its date. */
  .heads .date {
    padding-inline-start: calc(var(--icon-size-small) + var(--space-4));
  }

  .right {
    text-align: right;
  }

  .notes {
    display: grid;
    gap: var(--space-4);
  }

  .notes p {
    display: flex;
    align-items: flex-start;
    gap: var(--space-4);
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    text-wrap: pretty;
  }

  /* Centred on the first line, however many lines the note takes. */
  .notes :global(.icon) {
    flex: none;
    width: var(--icon-size-small);
    height: var(--icon-size-small);
    margin-block: calc((var(--leading-label) - var(--icon-size-small)) / 2);
  }

  .skeleton li {
    display: grid;
    grid-template-columns: subgrid;
    grid-column: 1 / -1;
    align-items: center;
    height: var(--row-height);
    padding: 0 var(--space-4) 0 var(--space-10);
  }

  .bone {
    height: 8px;
    border-radius: var(--radius-small);
    background: var(--fill-2);
  }

  .bone.sender,
  .bone.address,
  .bone.subject {
    width: 60%;
  }

  /* Counted from the end, as MessageRow places its cells. */
  .bone.sender {
    grid-column: -7 / -6;
  }

  .bone.address {
    grid-column: -6 / -5;
  }

  .bone.subject {
    grid-column: -5 / -4;
  }

  .bone.date {
    grid-column: -4 / -3;
  }

  .bone.size {
    grid-column: -3 / -2;
  }

  /* Where the column names fold away, the page control shows its name, and
     the skeleton drops the separate address bone to match one sender line. */
  @media (max-width: 1040px) {
    .heads .name,
    .bone.address {
      display: none;
    }

    .select-name {
      position: static;
      width: auto;
      height: auto;
      clip-path: none;
    }
  }

  /* Beside the sidebar, one line would leave the sender and subject no room:
     at 721 px the table is 441 px wide and the fixed columns take 330. So
     rows take two lines: the sender and date, then the subject and size.
     MessageRow places its cells, and the skeleton matches its height. */
  @media (720px < width <= 1040px) {
    .table {
      grid-template-columns:
        minmax(0, 1fr) var(--date-width)
        calc(var(--control-height) + var(--space-4));
    }

    .table.selectable {
      grid-template-columns:
        var(--select-width) minmax(0, 1fr) var(--date-width)
        calc(var(--control-height) + var(--space-4));
    }

    /* Only the page control stays. */
    .heads {
      display: none;
    }

    .selectable .heads {
      display: grid;
    }

    .select-page {
      grid-column: 1 / -1;
      padding-inline-end: 0;
    }

    .skeleton li {
      grid-template-rows: var(--leading-body) var(--leading-body);
      row-gap: var(--space-2);
      height: auto;
      padding-block: var(--space-8);
    }

    .bone.sender,
    .bone.date {
      grid-row: 1;
    }

    .bone.subject,
    .bone.size {
      grid-row: 2;
    }

    .bone.sender,
    .bone.subject {
      grid-column: -4 / -3;
    }

    .bone.date,
    .bone.size {
      grid-column: -3 / -2;
      justify-self: end;
    }

    .bone.date {
      width: 90px;
    }

    .bone.size {
      width: 40px;
    }
  }

  /* The header row goes, and rows stack. The skeleton keeps the
     stacked row's three lines, with the last two as tall as the download
     beside them, so the list doesn't jump when it arrives. */
  @media (max-width: 720px) {
    .table {
      display: block;
      margin-inline: calc(-1 * var(--space-8)) calc(-1 * var(--space-4));
    }

    .heads {
      display: none;
    }

    /* The page control, with its name, above the rows' boxes, with a touch
       control's hit area. */
    .selectable .heads {
      display: flex;
      height: auto;
      padding: 0 var(--space-4) 0 var(--space-8);
    }

    .select-page {
      height: var(--control-height-touch);
      margin-inline-start: calc(
        (var(--check-size) - var(--control-height-touch)) / 2
      );
      padding-inline: calc(
          (var(--control-height-touch) - var(--check-size)) / 2
        )
        0;
    }

    ul {
      grid-template-columns: minmax(0, 1fr);
    }

    .skeleton li {
      grid-template-columns: minmax(0, 1fr) auto var(--control-height-touch);
      grid-template-rows:
        var(--leading-body)
        repeat(2, calc((var(--control-height-touch) - var(--space-2)) / 2));
      grid-template-areas:
        "sender sender sender"
        "subject . ."
        "date size .";
      gap: var(--space-2) var(--space-12);
      height: auto;
      padding: var(--space-8) var(--space-4) var(--space-8) var(--space-8);
    }

    .selectable .skeleton li {
      grid-template-columns:
        var(--check-size) minmax(0, 1fr) auto
        var(--control-height-touch);
      grid-template-areas:
        "select sender sender sender"
        "select subject . ."
        "select date size .";
    }

    .skeleton li:not(:last-child) {
      border-bottom: 1px solid var(--line);
    }

    .bone.sender {
      grid-area: sender;
    }

    .bone.subject {
      grid-area: subject;
    }

    .bone.date {
      grid-area: date;
      width: 50%;
    }

    .bone.size {
      grid-area: size;
      width: 40px;
    }
  }
</style>
