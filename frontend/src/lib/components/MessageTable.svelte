<script lang="ts">
  import ArchiveTimeIcon from "~icons/lucide/calendar-off";
  import ProblemsIcon from "~icons/lucide/triangle-alert";

  import type { Message } from "#lib/api.js";
  import MessageRow from "#lib/components/MessageRow.svelte";
  import { PROBLEMS_NOTE } from "#lib/format/row.js";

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
</script>

<div class="table" class:selectable>
  <p class="heads" aria-hidden="true">
    {#if selectable}<span></span>{/if}
    <span>From</span>
    <span>Subject</span>
    <span class="date">Date</span>
    <span class="right">Size</span>
  </p>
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
  /* Sender, subject, date, size, and download. 120px fits the widest date,
     such as "30 May 2026, 00:00" at 116 px in Inter at 12 px, and the
     archive time mark comes before it. A subgrid's padding
     doesn't shrink a fixed column, so an edge column includes the rows'
     padding: 4 px after the download. */
  .table {
    --date-width: calc(120px + var(--icon-size-small) + var(--space-4));
    /* The selection box, with the rows' 10 px of padding before it. */
    --select-width: calc(var(--check-size) + var(--space-10));

    display: grid;
    grid-template-columns:
      minmax(0, 1fr) minmax(0, 1fr) var(--date-width) 62px
      calc(var(--control-height) + var(--space-4));
    column-gap: var(--space-12);
    /* The rows' side padding reaches into the gutter, so names start on the
       header's edge and only the hover fill extends past it. */
    margin-inline: calc(-1 * var(--space-10)) calc(-1 * var(--space-4));
  }

  /* The selection box first, on the header's edge. */
  .table.selectable {
    grid-template-columns:
      var(--select-width) minmax(0, 1fr) minmax(0, 1fr) var(--date-width)
      62px calc(var(--control-height) + var(--space-4));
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
  .bone.subject {
    width: 60%;
  }

  /* Counted from the end, as MessageRow places its cells. */
  .bone.sender {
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

    .heads {
      display: none;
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
