<script lang="ts">
  import type { Snippet } from "svelte";

  // Facts in the 136 px label column Status uses, at label size. Labels move
  // above their values at 720 px and below. A form's 440 px column sets
  // --facts-label to 96 px, as the history drawer's facts use, so values
  // keep their width.

  let {
    fit = false,
    children,
  }: {
    /**
     * Make the label column as wide as the longest label, so values sit
     * close to their labels where no other facts need to line up with them.
     */
    fit?: boolean;
    /** Rows, each a `<div>` holding a `<dt>` and a `<dd>`. */
    children: Snippet;
  } = $props();
</script>

<dl class={["facts", { fit }]}>{@render children()}</dl>

<style>
  .facts {
    display: grid;
    gap: var(--space-4);
    margin: 0;
    font-size: var(--size-label);
    line-height: var(--leading-label);
    font-variant-numeric: tabular-nums;
  }

  .facts > :global(div) {
    display: grid;
    grid-template-columns: var(--facts-label, 136px) minmax(0, 1fr);
    column-gap: var(--space-16);
  }

  /* The rows share the list's two columns, so the longest label sets the
     width for all. */
  .facts.fit {
    grid-template-columns: max-content minmax(0, 1fr);
    column-gap: var(--space-16);
  }

  .facts.fit > :global(div) {
    grid-column: 1 / -1;
    grid-template-columns: subgrid;
  }

  .facts :global(dt) {
    color: var(--text-3);
  }

  .facts :global(dd) {
    min-width: 0;
    margin: 0;
    color: var(--text-2);
  }

  /* Tabular figures widen Inter's hyphen, which spaced out host names such
     as "mail-1.example.org". Only times and counts need them. */
  .facts :global(bdi) {
    font-variant-numeric: normal;
  }

  /* Stacked, a label belongs to the value below it, so facts sit further
     apart than a label and its value. */
  @media (max-width: 720px) {
    .facts {
      gap: var(--space-8);
    }

    .facts.fit {
      grid-template-columns: minmax(0, 1fr);
    }

    .facts > :global(div) {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
