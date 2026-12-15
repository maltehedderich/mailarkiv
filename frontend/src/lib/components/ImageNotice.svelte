<script lang="ts">
  import { tick } from "svelte";
  import ImageIcon from "~icons/lucide/image";
  import ImageOffIcon from "~icons/lucide/image-off";

  import { REMOTE_IMAGES } from "#lib/message/view.js";

  // Says the HTML refers to images on the internet that aren't loaded: the
  // fact, Why?, which opens the reason inside the band, then Load images.
  // Once they're loaded, the fact changes in place and the band keeps its
  // height, so the preview below never moves.

  let { loaded, onload }: { loaded: boolean; onload: () => void } = $props();

  const id = $props.id();
  let open = $state(false);
  let line = $state<HTMLParagraphElement>();

  // Load images goes as the images load, so focus moves to the line that
  // takes its place, and a screen reader hears that the images are loaded.
  async function load(event: MouseEvent & { currentTarget: HTMLElement }) {
    const focused = document.activeElement === event.currentTarget;
    onload();
    await tick();
    if (focused) line?.focus();
  }
</script>

{#snippet why()}
  <button
    class="button ghost why"
    type="button"
    aria-expanded={open}
    aria-controls={id}
    onclick={() => (open = !open)}
  >
    {REMOTE_IMAGES.ask}
  </button>
{/snippet}

<div class="notice">
  <!-- Both states share one cell, so the band keeps its height when the
       images load. The one not in use is hidden and inert. -->
  <div class="states">
    <div class="state" inert={loaded}>
      <p class="fact"><ImageOffIcon />{REMOTE_IMAGES.what}</p>
      {@render why()}
      <button class="button action" type="button" onclick={load}>
        {REMOTE_IMAGES.action}
      </button>
    </div>
    <div class="state" inert={!loaded}>
      <p bind:this={line} class="fact loaded" tabindex="-1">
        <ImageIcon />{REMOTE_IMAGES.loaded}
      </p>
      {@render why()}
    </div>
  </div>
  <div class="reason" {id} hidden={!open}>
    <p>{REMOTE_IMAGES.why}</p>
  </div>
</div>

<style>
  /* The button at the end sits as far from the band's top, right, and
     bottom edges. */
  .notice {
    --band-top: var(--space-8);
    --band-end: var(--space-8);
    padding: var(--band-top) var(--band-end) var(--space-8) var(--space-12);
    border: 1px solid transparent;
    border-radius: var(--radius-medium);
    background: var(--fill-1);
    color: var(--text-3);
    text-wrap: pretty;
  }

  .states {
    display: grid;
  }

  .states > * {
    grid-area: 1 / 1;
  }

  .states > [inert] {
    visibility: hidden;
  }

  /* What happened, why, then what can be done. Why? needs no gap: its own
     padding sets it off from the fact. */
  .state {
    display: grid;
    grid-template-columns: auto auto 1fr auto;
    grid-template-areas: "fact why . action";
    align-items: center;
  }

  .fact {
    display: flex;
    grid-area: fact;
    align-items: flex-start;
    gap: var(--space-8);
    color: var(--text-2);
  }

  .fact.loaded {
    color: var(--text-3);
  }

  /* On the fact's first line. */
  .fact :global(.icon) {
    flex: none;
    width: var(--icon-size-small);
    height: var(--icon-size-small);
    margin-block-start: calc(
      (var(--leading-body) - var(--icon-size-small)) / 2
    );
    color: var(--text-3);
  }

  /* Focused only to be read out, not to be acted on, so it shows no ring. */
  .loaded:focus {
    outline: none;
  }

  /* As quiet as the links question, so the fact leads. */
  .why {
    grid-area: why;
    color: var(--text-3);
  }

  .why:hover {
    color: var(--text-1);
  }

  .action {
    grid-area: action;
  }

  /* The rule runs across the band, and the reason starts where the fact's
     text starts, so the icon hangs. */
  .reason {
    margin: var(--space-8) calc(-1 * var(--band-end)) 0
      calc(-1 * var(--space-12));
    padding: var(--space-12) var(--band-end) var(--space-4)
      calc(var(--space-12) + var(--icon-size-small) + var(--space-8));
    border-top: 1px solid var(--line);
  }

  .reason p {
    max-width: 70ch;
  }

  /* The fact takes the width beside Load images, and Why? goes under it at
     the fact's text edge. Both states then take the same two rows, so the
     band keeps its height when the images load. Why? reaches into the
     bottom padding, so its text sits as far from the band's bottom edge as
     the fact sits from the top. */
  @media (max-width: 720px) {
    .notice {
      --band-top: var(--space-12);
      --band-end: var(--space-12);
    }

    .state {
      grid-template-columns: 1fr auto;
      grid-template-rows: minmax(var(--control-height-touch), auto) auto;
      grid-template-areas:
        "fact action"
        "why .";
      column-gap: var(--space-8);
    }

    .why {
      justify-self: start;
      margin-inline-start: calc(
        var(--icon-size-small) + var(--space-8) - var(--space-10)
      );
      margin-block-end: calc(-1 * var(--space-4));
    }
  }
</style>
