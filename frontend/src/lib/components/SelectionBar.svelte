<script lang="ts">
  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import type { ExportRecord } from "#lib/api.js";
  import { pollExport } from "#lib/export/poll.js";
  import { startExport } from "#lib/export/start.js";
  import { formatSize } from "#lib/format/size.js";
  import { selection } from "#lib/selection/selection.svelte.js";
  import { signInPath } from "#lib/session.js";
  import {
    dismissToast,
    EXPORT_NOT_STARTED_KEY,
    showToast,
  } from "#lib/toasts/store.svelte.js";

  // The selection's count and size, with Clear and Export. It stays above the
  // list while nothing is selected, with both buttons off, so the rows never
  // move when the first one is selected.

  let {
    oncleared,
  }: {
    /** Clear goes off as it empties the selection, so focus moves on. */
    oncleared: () => void;
  } = $props();

  const numbers = new Intl.NumberFormat("en-US");
  let starting = $state(false);

  function clear() {
    selection.clear();
    oncleared();
  }

  // Off while the start is asked, not disabled, so a focused Export keeps
  // its focus. The selection stays, so the same messages can be exported
  // again.
  async function exportSelection() {
    if (starting || selection.count === 0) return;
    starting = true;
    dismissToast(EXPORT_NOT_STARTED_KEY);
    const result = await startExport(selection.ids);
    starting = false;
    switch (result.kind) {
      case "started":
        follow(result.export);
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "refused":
        showToast({ kind: "export_not_started", reason: result.code });
        return;
      case "unavailable":
        showToast({ kind: "export_not_started", reason: "unavailable" });
    }
  }

  // The toast follows the export on every screen, because it lives outside
  // this page. An answer it can't use leaves the last state shown.
  function follow(record: ExportRecord) {
    showToast({ kind: "export", export: record });
    pollExport(record, (result) => {
      if (result.kind === "ok") {
        showToast({ kind: "export", export: result.value });
      } else if (result.kind === "session_ended") {
        void goto(signInPath(page.url));
      }
    });
  }
</script>

<div class="selection-bar" class:active={selection.count > 0}>
  <div class="line">
    <p class="summary" role="status">
      {#if selection.count === 0}
        No messages selected
      {:else}
        <strong>{numbers.format(selection.count)} selected</strong>
        <span class="size">{formatSize(selection.totalSize)}</span>
      {/if}
    </p>
    <!-- The search has a Clear too. The longer name tells them apart to a
       screen reader and still starts with the word on the button. -->
    <button
      class="button ghost"
      type="button"
      aria-label="Clear selection"
      disabled={selection.count === 0}
      onclick={clear}>Clear</button
    >
    <button
      class="button export"
      class:primary={selection.count > 0}
      type="button"
      disabled={selection.count === 0}
      aria-disabled={starting ? "true" : undefined}
      onclick={exportSelection}
      ><span class:unused={starting}>Export</span><span class:unused={!starting}
        >Starting…</span
      ></button
    >
  </div>
  <!-- Always in the page, so the line is heard when it appears. Each refusal
       writes it anew, so a second try is heard too. -->
  <p class="limit" role="status">
    {#if selection.refusal !== null}{#key selection.refusal}<span
          >{selection.refusal.reason}</span
        >{/key}{/if}
  </p>
</div>

<style>
  /* Its own row above the list. Once something is selected it sticks under
     the list's header, so Export stays in reach down a long page. Its fill
     covers the gutters, where the rows' hover fill would show beside it. */
  .selection-bar {
    margin: calc(-1 * var(--space-8)) calc(-1 * var(--space-24));
    padding: 0 var(--space-24);
    background: var(--panel);
  }

  .line {
    display: flex;
    align-items: center;
    gap: var(--space-8);
    height: calc(var(--control-height) + 2 * var(--space-8));
  }

  /* Under the line, only while it says something. */
  .limit:not(:empty) {
    padding-block-end: var(--space-8);
    color: var(--text-2);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  .selection-bar.active {
    position: sticky;
    top: var(--header-height);
    z-index: 2;
  }

  /* WCAG 2.4.11: focus scrolls a row clear of the header and this bar. */
  :global(html:has(.selection-bar.active)) {
    scroll-padding-top: calc(
      var(--header-height) + var(--control-height) + 2 * var(--space-8)
    );
  }

  :global(html:has(.selection-bar.active .limit:not(:empty))) {
    scroll-padding-top: calc(
      var(--header-height) + var(--control-height) + 3 * var(--space-8) +
        var(--leading-label)
    );
  }

  .summary {
    display: flex;
    flex: auto;
    align-items: baseline;
    gap: var(--space-8);
    min-width: 0;
    color: var(--text-3);
    white-space: nowrap;
  }

  .summary strong {
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  .size {
    color: var(--text-3);
    font-size: var(--size-label);
    font-variant-numeric: tabular-nums;
  }

  /* Both labels share one cell and the unused one is hidden, so Export is as
     wide as "Starting…" and Clear never moves. */
  .export {
    display: inline-grid;
    place-items: center;
  }

  .export > span {
    grid-area: 1 / 1;
  }

  .export > .unused {
    visibility: hidden;
  }

  @media (max-width: 720px) {
    .selection-bar {
      margin-inline: calc(-1 * var(--space-16));
      padding-inline: var(--space-16);
    }

    .line {
      height: calc(var(--control-height-touch) + 2 * var(--space-8));
    }

    :global(html:has(.selection-bar.active)) {
      scroll-padding-top: calc(
        var(--header-height) + var(--control-height-touch) + 2 * var(--space-8)
      );
    }

    :global(html:has(.selection-bar.active .limit:not(:empty))) {
      scroll-padding-top: calc(
        var(--header-height) + var(--control-height-touch) + 3 *
          var(--space-8) + var(--leading-label)
      );
    }
  }
</style>
