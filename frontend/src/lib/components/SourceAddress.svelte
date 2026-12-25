<script lang="ts">
  import CheckIcon from "~icons/lucide/check";
  import CopyIcon from "~icons/lucide/copy";

  import { CopyState } from "#lib/ui/copy.svelte.js";

  // The part of a mail server's delivery address that MailArkiv made up, with
  // a copy button. Only that part, because any domain may follow it.

  let { address }: { address: string } = $props();

  let code: HTMLElement | undefined = $state();
  const copying = new CopyState(() => code);
</script>

<div class="address">
  <code bind:this={code}>{address}</code>
  <button
    class="button ghost icon-only"
    type="button"
    aria-label="Copy the address"
    onclick={() => copying.copy(address)}
  >
    {#if copying.result === "copied"}
      <CheckIcon />
    {:else}
      <CopyIcon />
    {/if}
  </button>
  <p class="result" class:problem={copying.result === "failed"} role="status">
    {#if copying.result === "copied"}
      Address copied.
    {:else if copying.result === "failed"}
      The address wasn't copied. {copying.byHand}
    {/if}
  </p>
</div>

<style>
  /* The result sits beside the button where there's room, and takes the line
     below at narrow widths. */
  .address {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    column-gap: var(--space-12);
  }

  /* A click selects the whole address, as it's only useful whole. */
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
</style>
