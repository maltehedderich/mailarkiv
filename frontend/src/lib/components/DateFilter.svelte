<script lang="ts">
  import { dayChip } from "#lib/search/filters.js";
  import { DAY_ORDER_PROBLEM } from "#lib/search/form.js";

  import FilterChip from "./FilterChip.svelte";
  import FormField from "./FormField.svelte";

  // A list's filter by day, from a first day to a last one, both included and
  // either one left out.

  interface Days {
    firstDay: string;
    lastDay: string;
  }

  let {
    firstDay,
    lastDay,
    firstProblem = null,
    lastProblem = null,
    onapply,
  }: Days & {
    /** What the list's last request refused in each day. */
    firstProblem?: string | null;
    lastProblem?: string | null;
    onapply: (days: Days) => void;
  } = $props();

  const id = $props.id();
  let chip = $state<FilterChip>();

  // What the editor holds until Apply. Any other way of closing it drops
  // them, and the next opening starts from the filter again.
  const drafts = $state<Days>({ firstDay: "", lastDay: "" });
  let orderProblem = $state<string | null>(null);

  /** Shows the editor with focus in this day. */
  export function show(day: keyof Days) {
    chip?.show(`${id}-${day}`);
  }

  function open() {
    drafts.firstDay = firstDay;
    drafts.lastDay = lastDay;
    orderProblem = null;
  }

  // Days compare as text in their fixed `yyyy-mm-dd` form. A refused range
  // keeps the editor open at the day to change.
  function submit(event: SubmitEvent) {
    event.preventDefault();
    const days = $state.snapshot(drafts);
    if (
      days.firstDay !== "" &&
      days.lastDay !== "" &&
      days.lastDay < days.firstDay
    ) {
      orderProblem = DAY_ORDER_PROBLEM;
      document.getElementById(`${id}-lastDay`)?.focus();
      return;
    }
    chip?.hide();
    onapply(days);
  }
</script>

<FilterChip
  bind:this={chip}
  label="Date"
  value={dayChip({ firstDay, lastDay })}
  onopen={open}
  onremove={() => onapply({ firstDay: "", lastDay: "" })}
>
  <form autocomplete="off" novalidate onsubmit={submit}>
    <!-- Top-aligned, so a problem under Last day doesn't move First day. -->
    <div class="days">
      <FormField
        label="First day"
        id="{id}-firstDay"
        type="date"
        bind:value={drafts.firstDay}
        max={drafts.lastDay || undefined}
        problem={firstProblem}
      />
      <FormField
        label="Last day"
        id="{id}-lastDay"
        type="date"
        bind:value={drafts.lastDay}
        min={drafts.firstDay || undefined}
        problem={orderProblem ?? lastProblem}
      />
    </div>
    <div class="actions">
      <button class="button large" type="submit">Apply</button>
    </div>
  </form>
</FilterChip>

<style>
  form {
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

  /* At touch size a day ran into its calendar icon in half the editor, and a
     longer date format would be cut. */
  @media (max-width: 720px) {
    .days {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
