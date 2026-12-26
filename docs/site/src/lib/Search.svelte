<script lang="ts">
  import { dev } from "$app/env";
  import { afterNavigate } from "$app/navigation";
  import { onMount } from "svelte";
  import { loadSearch, searchGuide, type Matches } from "#lib/search.js";

  type Outcome =
    | { kind: "none" }
    | { kind: "searching" }
    | { kind: "failed" }
    | { kind: "found"; term: string; matches: Matches };

  let query = $state("");
  let outcome = $state<Outcome>({ kind: "none" });
  // The field does nothing without JavaScript, so it isn't in the built HTML.
  let mounted = $state(false);

  onMount(() => {
    mounted = true;
  });
  afterNavigate(clear);

  function clear() {
    query = "";
    outcome = { kind: "none" };
  }

  // Kit doesn't report a link to a heading on the current page as a navigation.
  // A click that opens a new tab keeps the list for the next one.
  function clearOnFollow(event: MouseEvent) {
    if (!event.metaKey && !event.ctrlKey && !event.shiftKey) clear();
  }

  async function update() {
    const term = query.trim();
    if (term === "") {
      outcome = { kind: "none" };
      return;
    }
    // Earlier matches stay until the new ones are here, so the list doesn't flash.
    if (outcome.kind !== "found") outcome = { kind: "searching" };
    try {
      const matches = await searchGuide(term);
      if (matches && term === query.trim()) {
        outcome = { kind: "found", term, matches };
      }
    } catch (error) {
      console.error(error);
      if (term === query.trim()) outcome = { kind: "failed" };
    }
  }

  function summary({ pages, best }: Matches, term: string): string {
    if (pages === 0) return `No page matches “${term}”.`;
    if (pages > best.length) return `The best ${best.length} of ${pages} pages`;
    return pages === 1 ? "1 page" : `${pages} pages`;
  }
</script>

{#if mounted}
  <search>
    <label for="search">Search the guide</label>
    <!-- A failed load is reported when someone types, not on focus. -->
    <input
      id="search"
      type="search"
      autocomplete="off"
      spellcheck="false"
      disabled={dev}
      bind:value={query}
      onfocus={() => loadSearch().catch(() => {})}
      oninput={update}
    />
    <p role="status">
      {#if dev}
        Search works only in the built site. Run
        <code>mise run docs:preview</code>.
      {:else if outcome.kind === "searching"}
        Searching…
      {:else if outcome.kind === "failed"}
        Search didn't load. Reload the page to try again.
      {:else if outcome.kind === "found"}
        {summary(outcome.matches, outcome.term)}
      {/if}
    </p>
    {#if outcome.kind === "found" && outcome.matches.best.length > 0}
      <ol>
        {#each outcome.matches.best as match (match.href)}
          <li>
            <a href={match.href} onclick={clearOnFollow}>
              {match.page}{#if match.section}: {match.section}{/if}
            </a>
            <!-- Pagefind escapes the text, which is this repository's own. -->
            <p>{@html match.excerptHtml}</p>
          </li>
        {/each}
      </ol>
    {/if}
  </search>
{/if}
