<script lang="ts">
  import CheckIcon from "~icons/lucide/check";
  import CopyIcon from "~icons/lucide/copy";

  import { CopyState } from "#lib/ui/copy.svelte.js";

  // A value to enter somewhere else, such as an address or a command, with a
  // copy button.

  let {
    value,
    name,
    block = false,
  }: {
    value: string;
    /** What the value is, such as "address". Names the button and the result. */
    name: string;
    /** Set the value apart in a box as wide as the text, for a command. */
    block?: boolean;
  } = $props();

  let code: HTMLElement | undefined = $state();
  const copying = new CopyState(() => code);
</script>

<div class={["copy", { block }]}>
  <code bind:this={code}>{value}</code>
  <button
    class="button ghost icon-only"
    type="button"
    aria-label="Copy the {name}"
    onclick={() => copying.copy(value)}
  >
    {#if copying.result === "copied"}
      <CheckIcon />
    {:else}
      <CopyIcon />
    {/if}
  </button>
  <p class={["result", { problem: copying.result === "failed" }]} role="status">
    {#if copying.result === "copied"}
      {name[0].toUpperCase()}{name.slice(1)} copied.
    {:else if copying.result === "failed"}
      Couldn't copy the {name}. {copying.byHand}
    {/if}
  </p>
</div>

<style>
  /* The result sits beside the button, so it moves nothing. */
  .copy {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    column-gap: var(--space-12);
  }

  /* A click selects the whole value, as it's only useful whole. */
  code {
    min-width: 0;
    font-family: var(--font-mono);
    font-size: var(--size-evidence);
    font-variant-ligatures: none;
    line-height: var(--leading-body);
    overflow-wrap: anywhere;
    user-select: all;
  }

  .result {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  .result.problem {
    color: var(--state-bad-text);
  }

  .block {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: start;
    column-gap: var(--space-4);
  }

  /* As tall as the button for one line. */
  .block code {
    padding: var(--space-4) var(--space-10);
    border-radius: var(--radius-medium);
    background: var(--fill-1);
    white-space: pre-wrap;
  }

  /* There's no room beside the button, so the result has a line that is always
     there. One that came and went would move what's below under a finger. */
  .block .result {
    grid-column: 1 / -1;
    min-height: var(--leading-label);
  }

  @media (max-width: 720px) {
    .result {
      flex-basis: 100%;
      min-height: var(--leading-label);
    }
  }
</style>
