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
    note = null,
  }: {
    /** The answer for the page asked for, or null while it loads. */
    result: SearchResult | null;
    /** What was submitted, so an empty answer can name its filters. */
    query?: SearchQuery | null;
    /** The form held nothing to search for, so the page sent no search. */
    nothingToSearch?: boolean;
    /** How many results the pages can show, or null before any answered. */
    reach: number | null;
    /** Said last, such as how to make Select all available. */
    note?: string | null;
  } = $props();

  // Worked out when the answer arrives, so "now" is the answer's time.
  const outcome = $derived(
    nothingToSearch
      ? WHOLE_LIST
      : searchOutcome(result, new Date(), { reach, query }),
  );
  const next = $derived(
    [outcome.next, note]
      .filter((part) => part !== "" && part !== null)
      .join(" "),
  );
  const problem = $derived(
    !nothingToSearch && result !== null && result.kind !== "ok",
  );
</script>

<p class="outcome" role="status">
  <span class="what" class:problem>{outcome.what}</span>
  {#if next !== ""}<span class="next">{next}</span>{/if}
</p>

<style>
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
