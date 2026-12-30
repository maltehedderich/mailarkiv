<script lang="ts">
  import { dev } from "$app/env";
  import { afterNavigate } from "$app/navigation";
  import { loadSearch, searchGuide, type Matches } from "#lib/search.js";

  type Outcome =
    | { kind: "none" }
    | { kind: "searching" }
    | { kind: "failed" }
    | { kind: "found"; term: string; matches: Matches };

  let query = $state("");
  let outcome = $state<Outcome>({ kind: "none" });
  /** Whether focus is in the field or the results, which close without it. */
  let active = $state(false);
  let box: HTMLElement;
  let field: HTMLInputElement;

  const shown = $derived(active && outcome.kind !== "none");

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

  function clearOnEscape(event: KeyboardEvent) {
    if (event.key !== "Escape" || !shown) return;
    clear();
    field.focus();
  }

  function leave(event: FocusEvent) {
    active = box.contains(event.relatedTarget as Node | null);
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

<svelte:document onkeydown={clearOnEscape} />

<search bind:this={box} onfocusin={() => (active = true)} onfocusout={leave}>
  <label class="visually-hidden" for="siteSearch">Search the docs</label>
  <!-- A failed load is reported when someone types, not on focus. -->
  <input
    id="siteSearch"
    type="search"
    placeholder="Search the docs"
    autocomplete="off"
    spellcheck="false"
    disabled={dev}
    bind:this={field}
    bind:value={query}
    onfocus={() => loadSearch().catch(() => {})}
    oninput={update}
  />
  {#if dev}
    <p class="note">
      Search works only in the built site. Run
      <code>mise run docs:preview</code>.
    </p>
  {/if}
  <!-- It takes focus so that a click between two results doesn't close it. -->
  <div class={["results", { shown }]} tabindex="-1">
    <p role="status">
      {#if !shown}
        <!-- Nothing to say. -->
      {:else if outcome.kind === "searching"}
        Searching…
      {:else if outcome.kind === "failed"}
        Search didn't load. Reload the page to try again.
      {:else if outcome.kind === "found"}
        {summary(outcome.matches, outcome.term)}
      {/if}
    </p>
    {#if shown && outcome.kind === "found" && outcome.matches.best.length > 0}
      <ol>
        {#each outcome.matches.best as match (match.href)}
          <li>
            <a href={match.href} onclick={clearOnFollow}>
              <span class="page-title">{match.page}</span>
              {#if match.section}
                <span class="section">{match.section}</span>
              {/if}
              {#if match.enterprise}
                <span class="edition">Enterprise edition</span>
              {/if}
              <!-- Pagefind escapes the text, which is this repository's own. -->
              <span class="excerpt">{@html match.excerptHtml}</span>
            </a>
          </li>
        {/each}
      </ol>
    {/if}
  </div>
</search>

<style>
  search {
    position: relative;
    display: block;
    min-width: 0;
  }

  /* The search is a script, so without scripts there's nothing to offer. */
  @media (scripting: none) {
    search {
      display: none;
    }
  }

  input {
    width: 100%;
    height: var(--control-height);
    padding: 0 var(--space-12);
    border: 1px solid var(--text-4);
    border-radius: var(--radius-medium);
    background: var(--fill-1);
    font-size: var(--size-small);
  }

  input::placeholder {
    color: var(--text-3);
    opacity: 1;
  }

  input:focus {
    outline: 2px solid var(--focus);
    outline-offset: -1px;
  }

  /* Chrome draws it blue, which here means a link or focus. */
  input::-webkit-search-cancel-button {
    filter: grayscale(1);
  }

  input:disabled {
    border-color: var(--line-strong);
  }

  .note {
    margin-top: var(--space-8);
    color: var(--text-3);
    font-size: var(--size-caption);
    line-height: var(--leading-small);
  }

  /* Over the menu, which comes later in the page. */
  .results {
    position: absolute;
    top: calc(100% + var(--space-6));
    left: 0;
    z-index: 1;
    width: 36rem;
    outline: none;
  }

  .results.shown {
    /* Ends on the screen even below the header, which scrolls away. */
    max-height: calc(100dvh - 168px);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-medium);
    background: var(--raised);
    overflow-y: auto;
    overscroll-behavior: contain;
  }

  [role="status"] {
    color: var(--text-3);
    font-size: var(--size-caption);
    line-height: var(--leading-small);
  }

  .shown [role="status"] {
    padding: var(--space-10) var(--space-16);
  }

  ol {
    padding: 0;
    list-style: none;
  }

  li {
    border-top: 1px solid var(--line);
  }

  a {
    display: block;
    padding: var(--space-10) var(--space-16) var(--space-12);
    color: var(--text-2);
    font-size: var(--size-small);
    line-height: var(--leading-small);
    text-decoration: none;
  }

  a:hover {
    background: var(--fill-1);
  }

  a:focus-visible {
    outline-offset: -2px;
  }

  .page-title {
    color: var(--text-1);
    font-weight: var(--weight-strong);
  }

  .section::before {
    content: "· ";
    color: var(--text-3);
  }

  .excerpt {
    display: block;
    margin-top: var(--space-2);
    font-size: var(--size-caption);
    overflow-wrap: anywhere;
  }

  .excerpt :global(mark) {
    border-radius: 2px;
    background: var(--fill-3);
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  @media (width < 800px) {
    /* iOS Safari zooms into a field with smaller text. */
    input {
      font-size: var(--size-input-touch);
    }

    /* As wide as the screen, although the field starts beside the button. */
    .results {
      position: fixed;
      top: auto;
      right: 0;
      width: auto;
      margin-top: var(--space-8);
    }

    .results.shown {
      border-inline: 0;
      border-radius: 0;
    }
  }
</style>
