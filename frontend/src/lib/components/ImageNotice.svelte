<script lang="ts">
  import { tick } from "svelte";

  import { REMOTE_IMAGES } from "#lib/message/view.js";

  // Says the HTML refers to images on the internet that aren't loaded, what
  // loading them can tell the sender, and offers to load them for this view.
  // Once loaded, one quiet line says so in the notice's place.

  let { loaded, onload }: { loaded: boolean; onload: () => void } = $props();

  let line = $state<HTMLParagraphElement>();

  // Load images goes with the notice, so focus moves to the line that
  // replaces it, and a screen reader hears that the images are loaded.
  async function load(event: MouseEvent & { currentTarget: HTMLElement }) {
    const focused = document.activeElement === event.currentTarget;
    onload();
    await tick();
    if (focused) line?.focus();
  }
</script>

{#if loaded}
  <p bind:this={line} class="loaded" tabindex="-1">{REMOTE_IMAGES.loaded}</p>
{:else}
  <div class="notice">
    <p class="what">{REMOTE_IMAGES.what}</p>
    <p class="why">{REMOTE_IMAGES.why}</p>
    <button class="button" type="button" onclick={load}
      >{REMOTE_IMAGES.action}</button
    >
  </div>
{/if}

<style>
  .notice {
    display: grid;
    justify-items: start;
    gap: var(--space-4);
    padding: var(--space-12);
    border: 1px solid transparent;
    border-radius: var(--radius-medium);
    background: var(--fill-1);
  }

  .what {
    color: var(--text-2);
  }

  .why,
  .loaded {
    color: var(--text-3);
  }

  /* Focused only to be read out, not to be acted on, so it shows no ring. */
  .loaded:focus {
    outline: none;
  }

  .button {
    margin-top: var(--space-8);
  }
</style>
