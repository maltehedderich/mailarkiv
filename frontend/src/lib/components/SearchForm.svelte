<script lang="ts">
  import CheckIcon from "~icons/lucide/check";
  import SearchIcon from "~icons/lucide/search";

  import {
    dayChip,
    REFUSED_PROBLEM,
    TEXT_FILTERS,
    textChip,
    type TextFilter,
  } from "#lib/search/filters.js";
  import { DAY_ORDER_PROBLEM, type SearchForm } from "#lib/search/form.js";

  import FilterChip from "./FilterChip.svelte";
  import FormField from "./FormField.svelte";

  // The search: words, then a chip for each filter. Every filter shows all
  // the time, so a list narrowed by one says so without opening anything.
  // Words alone wait for Search. A filter searches as soon as it is applied,
  // removed, or turned on or off, with the words as they are typed, so the
  // results match what the field shows. No input has a name, so a submit
  // before the page has loaded its script sends nothing, and autocomplete is
  // off, so the browser keeps no list of what was typed.

  let {
    form = $bindable(),
    searching,
    dayProblem,
    refused,
    canClear,
    onsearch,
    onclear,
  }: {
    form: SearchForm;
    /** A search is running, so Search says so and ignores a second press. */
    searching: boolean;
    /** Why the days can't be searched, from the last search. */
    dayProblem: string | null;
    /** The fields the last search refused, each marked in its editor. */
    refused: (keyof SearchForm)[];
    canClear: boolean;
    onsearch: () => void;
    onclear: () => void;
  } = $props();

  const id = $props.id();
  let words = $state<HTMLInputElement>();
  let attachments = $state<HTMLButtonElement>();
  const chips: Partial<Record<TextFilter | "days", FilterChip>> = $state({});

  // What each editor holds until Apply. Any other way of closing it drops
  // them, and the next opening starts from the form again.
  const drafts = $state({
    from: "",
    to: "",
    subject: "",
    attachment: "",
    firstDay: "",
    lastDay: "",
  });
  let draftDayProblem = $state<string | null>(null);

  /** Shows the first of these fields, opening its filter, and focuses it. */
  export function showFields(names: (keyof SearchForm)[]) {
    const [name] = names;
    if (name === undefined) return;
    if (name === "words") words?.focus();
    else if (name === "hasAttachments") attachments?.focus();
    else if (name === "firstDay" || name === "lastDay") {
      chips.days?.show(`${id}-${name}`);
    } else chips[name]?.show(`${id}-${name}`);
  }

  function problemFor(field: keyof SearchForm): string | null {
    return refused.includes(field) ? REFUSED_PROBLEM : null;
  }

  /** Changes filters and searches, with the words as they are typed. */
  function apply(changes: Partial<SearchForm>) {
    Object.assign(form, changes);
    onsearch();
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

  function applyText(event: SubmitEvent, key: TextFilter) {
    event.preventDefault();
    chips[key]?.hide();
    apply({ [key]: drafts[key] });
  }

  function openDays() {
    drafts.firstDay = form.firstDay;
    drafts.lastDay = form.lastDay;
    draftDayProblem = null;
  }

  // Days compare as text in their fixed `yyyy-mm-dd` form. A refused range
  // keeps the editor open at the day to change.
  function applyDays(event: SubmitEvent) {
    event.preventDefault();
    const { firstDay, lastDay } = drafts;
    if (firstDay !== "" && lastDay !== "" && lastDay < firstDay) {
      draftDayProblem = DAY_ORDER_PROBLEM;
      document.getElementById(`${id}-lastDay`)?.focus();
      return;
    }
    chips.days?.hide();
    apply({ firstDay, lastDay });
  }
</script>

<div class="search" role="search">
  <form class="words-row" autocomplete="off" novalidate onsubmit={submit}>
    <!-- The icon and the Search button say what the field is for, so its
         name is only heard. -->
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
    <p id="{id}-hint" class="hint">
      Searches subject, sender, recipients, text, and attachment names. Capital
      letters don't matter; accents do.
    </p>
    <!-- Off, not disabled, while busy, so a focused button keeps its focus. -->
    <button
      class="button large submit"
      type="submit"
      aria-disabled={searching ? "true" : undefined}
    >
      <span class:unused={searching}>Search</span><span
        class:unused={!searching}
      >
        Searching…
      </span>
    </button>
    <!-- Always there, and off until there is something to clear, so Search
         never moves between two clicks. -->
    <button
      class="button large ghost clear"
      type="button"
      disabled={!canClear}
      onclick={clear}
    >
      Clear
    </button>
  </form>

  <!-- In the order the outcome line names them. -->
  <div class="filters" role="group" aria-label="Filters">
    {#each TEXT_FILTERS as filter (filter.key)}
      <FilterChip
        bind:this={chips[filter.key]}
        label={filter.label}
        value={textChip(form[filter.key])}
        onopen={() => (drafts[filter.key] = form[filter.key])}
        onremove={() => apply({ [filter.key]: "" })}
      >
        <form
          class="edit"
          autocomplete="off"
          novalidate
          onsubmit={(event) => applyText(event, filter.key)}
        >
          <FormField
            label={filter.label}
            id="{id}-{filter.key}"
            bind:value={drafts[filter.key]}
            maxlength={1000}
            hint={filter.hint}
            problem={problemFor(filter.key)}
          />
          <div class="actions">
            <button class="button large" type="submit">Apply</button>
          </div>
        </form>
      </FilterChip>
    {/each}

    <FilterChip
      bind:this={chips.days}
      label="Date"
      value={dayChip(form)}
      onopen={openDays}
      onremove={() => apply({ firstDay: "", lastDay: "" })}
    >
      <form class="edit" autocomplete="off" novalidate onsubmit={applyDays}>
        <!-- Top-aligned, so a problem under Last day doesn't move First
             day. -->
        <div class="days">
          <FormField
            label="First day"
            id="{id}-firstDay"
            type="date"
            bind:value={drafts.firstDay}
            max={drafts.lastDay || undefined}
            problem={problemFor("firstDay")}
          />
          <FormField
            label="Last day"
            id="{id}-lastDay"
            type="date"
            bind:value={drafts.lastDay}
            min={drafts.firstDay || undefined}
            problem={draftDayProblem ?? problemFor("lastDay") ?? dayProblem}
          />
        </div>
        <div class="actions">
          <button class="button large" type="submit">Apply</button>
        </div>
      </form>
    </FilterChip>

    <button
      bind:this={attachments}
      type="button"
      class="button chip"
      class:set={form.hasAttachments}
      aria-pressed={form.hasAttachments}
      onclick={() => apply({ hasAttachments: !form.hasAttachments })}
    >
      {#if form.hasAttachments}<CheckIcon />{/if}Has attachments
    </button>
  </div>
</div>

<style>
  .search {
    display: grid;
    gap: var(--space-12);
  }

  /* Search and Clear come after the hint in the markup, but here they sit
     level with the input. The hint takes the whole row below them, rather
     than wrapping under the input alone. */
  .words-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto auto;
    align-items: end;
    gap: var(--space-4) var(--space-8);
  }

  .submit {
    grid-area: 1 / 2;
  }

  .clear {
    grid-area: 1 / 3;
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

  /* An input keeps its default width unless told otherwise, which can push
     Search and Clear out of the field's row. */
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

  /* One line where the view is wide enough, and as many as it takes where it
     isn't. A chip that gains a value grows in place. */
  .filters {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-8);
  }

  .filters > .chip > :global(.icon) {
    width: var(--icon-size-small);
    height: var(--icon-size-small);
  }

  .filters > .chip.set {
    color: var(--text-1);
  }

  .edit {
    display: grid;
    gap: var(--space-16);
  }

  .days {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    align-items: start;
    gap: var(--space-8);
  }

  .days :global(input) {
    min-width: 0;
  }

  .actions {
    display: flex;
    justify-content: flex-end;
  }

  /* The field takes its whole row, with its hint below it, and Search and
     Clear below that, ahead of the filters. */
  @media (max-width: 720px) {
    .words-row {
      grid-template-columns: auto auto minmax(0, 1fr);
    }

    .words {
      grid-column: 1 / -1;
    }

    .submit,
    .clear {
      grid-area: auto;
      margin-top: var(--space-8);
    }

    /* At touch size a day ran into its calendar icon in half the editor,
       and a longer date format would be cut. */
    .days {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
