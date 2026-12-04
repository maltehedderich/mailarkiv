<script lang="ts">
  import type { SearchQuery, SearchResult } from "#lib/api.js";
  import { searchOutcome, WHOLE_LIST } from "#lib/search/outcome.js";

  // The line under the search form that says how the search went. One status
  // region, so a new answer is read out whole. It says "Searching…" from the
  // first frame, so it holds its height and the rows below don't jump when
  // the answer arrives.

  let {
    result,
    query = null,
    nothingToSearch = false,
    reach,
    line = $bindable(),
  }: {
    /** The answer for the page asked for, or null while it loads. */
    result: SearchResult | null;
    /** What was submitted, so an empty answer can name its filters. */
    query?: SearchQuery | null;
    /** The form held nothing to search for, so the page sent no search. */
    nothingToSearch?: boolean;
    /** How many results the pages can show, or null before any answered. */
    reach: number | null;
    /** The line itself, so the page can scroll it into view. */
    line?: HTMLParagraphElement;
  } = $props();

  // Worked out when the answer arrives, so "now" is the answer's time.
  const outcome = $derived(
    nothingToSearch
      ? WHOLE_LIST
      : searchOutcome(result, new Date(), { reach, query }),
  );
  const problem = $derived(
    !nothingToSearch && result !== null && result.kind !== "ok",
  );
</script>

<p bind:this={line} class="outcome" role="status">
  <span class="what" class:problem>{outcome.what}</span>
  {#if outcome.next !== ""}<span class="next">{outcome.next}</span>{/if}
</p>

<style>
  /* Scrolled up under the sticky header, it keeps the room the page leaves
     above its first line at 720 px and below, so it doesn't touch the
     header's edge. */
  .outcome {
    scroll-margin-top: var(--space-16);
  }

  .what {
    color: var(--text-2);
  }

  .what.problem {
    color: var(--state-bad-text);
  }

  .next {
    color: var(--text-3);
  }
</style>
