<script lang="ts">
  import type { SearchStatus } from "#lib/api.js";
  import { formatTime } from "#lib/format/time.js";
  import { NEEDS_REBUILD_WORDS } from "#lib/status/detail.js";
  import {
    canRebuild,
    INDEXING_WORDS,
    pausedNote,
    progressNote,
    SEARCH_WORDS,
  } from "#lib/status/search.js";

  // The search and indexing states, with what each shows with, the backlog,
  // and the restarts. It holds no search words and no mail.

  let { search, onrebuild }: { search: SearchStatus; onrebuild: () => void } =
    $props();

  const numbers = new Intl.NumberFormat("en-US");

  const searchWords = $derived(SEARCH_WORDS[search.state]);
  const indexingWords = $derived(INDEXING_WORDS[search.indexing.state]);
  const progress = $derived(progressNote(search));
</script>

<!-- The search state opens the section beside its heading, which is its
     label, as Indexing labels the indexing state below it. The page puts
     these parts in its label and value columns. -->
<div class="lead">
  <p class="state">
    <span class="dot {searchWords.tone}"></span><span class="word"
      >{searchWords.word}</span
    >
  </p>
  {#if search.needsRebuild !== null}
    <p class="note">
      {NEEDS_REBUILD_WORDS[search.needsRebuild.cause]}, since
      <time datetime={search.needsRebuild.since}
        >{formatTime(search.needsRebuild.since)}</time
      >
    </p>
    <p class="what">
      Search answers when it can, with a notice that results may be incomplete.
      Indexing stays stopped until a rebuild finishes.
    </p>
  {:else if search.state === "unavailable"}
    <p class="note">
      {#if search.nextStartAt !== null}
        Next start
        <time datetime={search.nextStartAt}
          >{formatTime(search.nextStartAt)}</time
        >
      {:else}
        A start is under way
      {/if}
    </p>
  {/if}
</div>

<dl class="facts">
  <div class="stacked">
    <dt>Indexing</dt>
    <dd>
      <p class="state">
        <span class="dot {indexingWords.tone}"></span><span class="word"
          >{indexingWords.word}</span
        >
      </p>
      {#if progress !== null}
        <p class="note">{progress}</p>
      {/if}
      {#if search.indexing.state === "paused"}
        <p class="note">{pausedNote(search)}</p>
      {/if}
      {#if search.rebuild !== null}
        <p class="note">
          Started by {search.rebuild.startedBy} at
          <time datetime={search.rebuild.startedAt}
            >{formatTime(search.rebuild.startedAt)}</time
          >
        </p>
      {/if}
    </dd>
  </div>
  <div class="count">
    <dt>Waiting to be indexed</dt>
    <dd>{numbers.format(search.indexing.waiting)}</dd>
  </div>
  <div class="count">
    <dt>Search process restarts</dt>
    <dd>{numbers.format(search.restarts)}</dd>
  </div>
</dl>

{#if canRebuild(search)}
  <!-- Primary only while search needs it: then it's the screen's main
       action. -->
  <p class="actions">
    <button
      class="button"
      class:primary={search.state === "needs_rebuild"}
      type="button"
      onclick={onrebuild}
    >
      Rebuild index
    </button>
  </p>
{/if}

<style>
  .lead {
    display: grid;
    gap: var(--space-2);
  }

  /* The state word is the line's one emphasis, as on a source's page. Its
     dot hangs in the gutter, so both states start on the counts' edge and
     their dots form one column. */
  .state {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-8);
  }

  .word {
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  /* Centred on the state word's line. */
  .dot {
    position: absolute;
    top: calc((var(--leading-body) - var(--dot-size)) / 2);
    left: calc(-1 * (var(--dot-size) + var(--space-8)));
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
  }

  .dot.ok {
    background: var(--state-ok);
  }

  .dot.neutral {
    background: var(--text-4);
  }

  .dot.warn {
    background: var(--state-warn);
  }

  .dot.bad {
    background: var(--state-bad);
  }

  .note {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  .what {
    max-width: 68ch;
    margin-top: var(--space-2);
    color: var(--text-2);
  }

  /* Only numbers take tabular figures: they widen the hyphen in an
     account name such as it-admin. */
  time,
  .count dd {
    font-variant-numeric: tabular-nums;
  }

  /* A line breaks before a time, never inside it. */
  time {
    white-space: nowrap;
  }

  /* The page spans this list across its label and value columns, and each
     row takes those columns, so Indexing sits under the Search heading. */
  dl {
    display: grid;
    grid-template-columns: subgrid;
    row-gap: var(--space-4);
    margin: 0;
  }

  .facts > div {
    grid-column: 1 / -1;
    display: grid;
    grid-template-columns: subgrid;
  }

  dt {
    color: var(--text-3);
  }

  dd {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
    margin: 0;
    color: var(--text-1);
  }

  .actions {
    margin-top: var(--space-8);
  }

  /* A state's label moves above it, as labels do at this width, and its dot
     comes back into the line. A count stays beside its label,
     right-aligned, so the counts line up. */
  @media (max-width: 720px) {
    dl,
    .facts > div {
      grid-template-columns: minmax(0, 1fr);
    }

    /* A label and its value read as one pair, apart from the next. */
    .facts > div.stacked {
      padding-bottom: var(--space-4);
    }

    .facts > div.count {
      grid-template-columns: minmax(0, 1fr) auto;
    }

    .count dd {
      text-align: right;
    }

    .dot {
      position: static;
      flex: none;
    }
  }
</style>
