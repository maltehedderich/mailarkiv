<script lang="ts">
  import type { SearchResult } from "#lib/api.js";
  import { searchOutcome, WHOLE_LIST } from "#lib/search/outcome.js";

  // The line under the search form that says how the search went. One status
  // region, so a new answer is read out whole. It says "Searching…" from the
  // first frame, so it holds its height and the rows below don't jump when
  // the answer arrives.

  let {
    result,
    nothingToSearch = false,
    reach,
  }: {
    /** The answer for the page asked for, or null while it loads. */
    result: SearchResult | null;
    /** The form held nothing to search for, so the page sent no search. */
    nothingToSearch?: boolean;
    /** How many results the pages can show, or null before any answered. */
    reach: number | null;
  } = $props();

  // Worked out when the answer arrives, so "now" is the answer's time.
  const outcome = $derived(
    nothingToSearch ? WHOLE_LIST : searchOutcome(result, new Date(), reach),
  );
  const problem = $derived(
    !nothingToSearch && result !== null && result.kind !== "ok",
  );
</script>

<p class="outcome" class:problem role="status">{outcome}</p>

<style>
  .outcome {
    color: var(--text-3);
  }

  .outcome.problem {
    color: var(--state-bad-text);
  }
</style>
