<script lang="ts">
  import { tick } from "svelte";
  import ChevronIcon from "~icons/lucide/chevron-down";
  import SearchIcon from "~icons/lucide/search";

  import { filterCount, type SearchForm } from "#lib/search/form.js";

  import FormField from "./FormField.svelte";

  // The search form. The inputs have no name, so a submit before the page
  // has loaded its script sends nothing, and autocomplete is off, so the
  // browser keeps no list of what was typed.

  let {
    form = $bindable(),
    open = $bindable(false),
    searching,
    dayProblem,
    canClear,
    onsearch,
    onclear,
  }: {
    form: SearchForm;
    /** Whether the filters show. */
    open?: boolean;
    /** A search is running, so Search says so and ignores a second press. */
    searching: boolean;
    /** Why the days can't be searched, shown under Last day. */
    dayProblem: string | null;
    canClear: boolean;
    onsearch: () => void;
    onclear: () => void;
  } = $props();

  const id = $props.id();
  const count = $derived(filterCount(form));
  let words = $state<HTMLInputElement>();

  /** Opens the filters if a field is among them, then focuses the first. */
  export async function showFields(names: (keyof SearchForm)[]) {
    if (names.length === 0) return;
    if (names.some((name) => name !== "words")) open = true;
    await tick();
    document.getElementById(`${id}-${names[0]}`)?.focus();
  }

  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (searching) return;
    onsearch();
  }

  // Escape would empty the words and leave their results, as the browser's
  // × did. Clear empties both.
  function keepWords(event: KeyboardEvent) {
    if (event.key === "Escape" && !event.isComposing) event.preventDefault();
  }

  // Clear turns itself off, which would drop focus to the page.
  function clear() {
    onclear();
    words?.focus();
  }
</script>

<form
  class="search"
  role="search"
  autocomplete="off"
  novalidate
  onsubmit={submit}
>
  <!-- The icon and the Search button say what the field is for, so its name
       is only heard. -->
  <label class="field words">
    <span class="visually-hidden">Search messages</span>
    <SearchIcon />
    <input
      bind:this={words}
      id="{id}-words"
      type="search"
      bind:value={form.words}
      maxlength="1000"
      placeholder="Search messages"
      aria-describedby="{id}-hint"
      onkeydown={keepWords}
    />
  </label>
  <!-- Off, not disabled, while busy, so a focused button keeps its focus. -->
  <button
    class="button large submit"
    type="submit"
    aria-disabled={searching ? "true" : undefined}
    ><span class:unused={searching}>Search</span><span class:unused={!searching}
      >Searching…</span
    ></button
  >
  <!-- Always there, and off until there is something to clear, so Search
       never moves between two clicks. -->
  <button
    class="button large ghost"
    type="button"
    disabled={!canClear}
    onclick={clear}>Clear</button
  >
  <p id="{id}-hint" class="hint">
    Searches subject, sender, recipients, text, and attachment names. Capital
    letters don't matter; accents do.
  </p>
  <!-- Below the hint, so Search and Clear keep their row beside the field at
       360 px, and a count that appears here moves neither of them. -->
  <button
    class="button ghost toggle"
    type="button"
    aria-expanded={open}
    aria-controls="{id}-filters"
    onclick={() => (open = !open)}
    >Filters{#if count > 0}<span class="count" aria-hidden="true">{count}</span
      ><span class="visually-hidden">, {count} in use</span>{/if}<ChevronIcon
      class="chevron"
      aria-hidden="true"
    /></button
  >

  <div id="{id}-filters" class="filters" hidden={!open}>
    <FormField
      label="From"
      id="{id}-from"
      bind:value={form.from}
      maxlength={1000}
      hint="A name, an address, or a domain such as example.com"
    />
    <FormField
      label="To"
      id="{id}-to"
      bind:value={form.to}
      maxlength={1000}
      hint="Also matches Cc and Bcc"
    />
    <FormField
      label="Subject"
      id="{id}-subject"
      bind:value={form.subject}
      maxlength={1000}
    />
    <FormField
      label="Attachment name"
      id="{id}-attachment"
      bind:value={form.attachment}
      maxlength={1000}
    />
    <div class="days">
      <FormField
        label="First day"
        id="{id}-firstDay"
        type="date"
        bind:value={form.firstDay}
        max={form.lastDay || undefined}
      />
      <FormField
        label="Last day"
        id="{id}-lastDay"
        type="date"
        bind:value={form.lastDay}
        min={form.firstDay || undefined}
        problem={dayProblem}
      />
    </div>
    <label class="check">
      <input
        id="{id}-hasAttachments"
        type="checkbox"
        bind:checked={form.hasAttachments}
      />
      <span>Has attachments</span>
    </label>
  </div>
</form>

<style>
  /* The buttons sit level with the input, and the hint takes the whole row
     below them. Under the input alone it wrapped to six lines at 360 px. */
  .search {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto auto;
    align-items: end;
    gap: var(--space-4) var(--space-8);
  }

  .hint {
    grid-column: 1 / -1;
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    text-wrap: pretty;
  }

  /* Both labels share one cell and the unused one is hidden, so the button
     is always as wide as "Searching…" and Clear, which stops a search,
     doesn't move while one runs. */
  .submit {
    display: inline-grid;
    place-items: center;
  }

  .submit > span {
    grid-area: 1 / 1;
  }

  .submit > .unused {
    visibility: hidden;
  }

  /* The icon sits inside the input's start, over padding kept for it. */
  .words {
    position: relative;
  }

  .words > :global(.icon) {
    position: absolute;
    top: 50%;
    left: var(--space-10);
    color: var(--text-3);
    pointer-events: none;
    translate: 0 -50%;
  }

  /* An input keeps its default width unless told otherwise, which pushed
     Clear off a 360 px screen. */
  .words > input {
    min-width: 0;
    padding-inline-start: calc(
      var(--space-10) + var(--icon-size) + var(--space-8)
    );
  }

  .words > input::placeholder {
    color: var(--text-3);
    opacity: 1;
  }

  /* Pulled out by its edge and padding, so its name starts on the column's
     edge, as the hint's does. The ghost button's edge is invisible. */
  .toggle {
    grid-column: 1 / -1;
    justify-self: start;
    margin-top: var(--space-4);
    margin-inline-start: calc(-1px - var(--space-10));
  }

  .count {
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }

  /* Points down while the filters are hidden, up while they show. */
  .search :global(.chevron) {
    width: var(--icon-size-small);
    height: var(--icon-size-small);
    color: var(--text-3);
    transition: transform var(--motion-fade);
  }

  [aria-expanded="true"] > :global(.chevron) {
    transform: rotate(180deg);
  }

  /* Rows of two, so a field and its partner share a line, and the hints
     under From and To start level. */
  .filters {
    display: grid;
    grid-column: 1 / -1;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    align-items: start;
    gap: var(--space-16);
    margin-top: var(--space-8);
  }

  .filters[hidden] {
    display: none;
  }

  /* Top-aligned, so a problem under Last day doesn't move First day. */
  .days {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    align-items: start;
    gap: var(--space-8);
  }

  .days :global(input) {
    min-width: 0;
  }

  /* As tall as an input, and level with the days' inputs beside it. Its
     name is a field label, so it looks like the other filters' labels. */
  .check {
    display: flex;
    align-items: center;
    gap: var(--space-8);
    align-self: start;
    height: var(--control-height-large);
    margin-top: calc(var(--leading-label) + var(--space-6));
    color: var(--text-2);
    font-size: var(--size-label);
    font-weight: var(--weight-medium);
    line-height: var(--leading-label);
  }

  .check > input {
    flex: none;
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--text-1);
  }

  /* Half a column left each day about 110 px at 721 px, and the calendar
     icon covered its year. The days take a row on the tracks of the fields
     above, and Has attachments the row below. */
  @media (720px < width <= 1040px) {
    .days {
      grid-column: 1 / -1;
      column-gap: var(--space-16);
    }

    .check {
      margin-top: 0;
    }
  }

  @media (max-width: 720px) {
    .filters {
      grid-template-columns: minmax(0, 1fr);
    }

    .check {
      height: var(--control-height-touch);
      margin-top: 0;
    }
  }
</style>
