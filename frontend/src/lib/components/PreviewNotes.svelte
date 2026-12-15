<script lang="ts">
  import { tick } from "svelte";
  import ImageIcon from "~icons/lucide/image";
  import ImageOffIcon from "~icons/lucide/image-off";
  import LinkOffIcon from "~icons/lucide/link-2-off";

  import {
    LINKS_DONT_OPEN,
    NOTES_WHY,
    REMOTE_IMAGES,
    type LinkSource,
  } from "#lib/message/view.js";

  // One band of short facts about what the HTML preview holds back, each
  // with its icon and its action. Why? opens the reasons inside the band.
  // Load images changes its fact in place, so the preview never moves.

  let {
    images,
    links,
    onload,
  }: {
    /** Null when the HTML refers to no images on the internet. */
    images: "held" | "loaded" | null;
    links: LinkSource;
    onload: () => void;
  } = $props();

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

<div class="notes">
  <div class="row">
    {#if images !== null}
      <!-- Both states share one cell, so the row keeps its height when the
           images load. The one not in use is hidden and inert. -->
      <div class="images">
        <p class="note" inert={images !== "held"}>
          <span class="lead">
            <ImageOffIcon />
            <span class="what">{REMOTE_IMAGES.what}</span>
          </span>
          <button class="button" type="button" onclick={load}>
            {REMOTE_IMAGES.action}
          </button>
        </p>
        <p
          bind:this={line}
          class="lead loaded"
          tabindex="-1"
          inert={images !== "loaded"}
        >
          <ImageIcon />{REMOTE_IMAGES.loaded}
        </p>
      </div>
    {/if}
    <!-- Why? stays beside the last note, so at narrow widths it never takes
         a line of its own. -->
    <div class="note last">
      <p class="lead">
        <LinkOffIcon />
        <span>
          <span class="what">{LINKS_DONT_OPEN.what}</span>
          {LINKS_DONT_OPEN.how[links]}
        </span>
      </p>
      <button
        class="button ghost why"
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onclick={() => (open = !open)}
      >
        {NOTES_WHY}
      </button>
    </div>
  </div>
  <div class="reasons" {id} hidden={!open}>
    {#if images !== null}
      <p>
        <span class="topic">{REMOTE_IMAGES.topic}</span>
        {REMOTE_IMAGES.why}
      </p>
    {/if}
    <p>
      <span class="topic">{LINKS_DONT_OPEN.topic}</span>
      {LINKS_DONT_OPEN.why}
      {LINKS_DONT_OPEN.follow[links]}
    </p>
  </div>
</div>

<style>
  .notes {
    padding: var(--space-4) var(--space-12);
    border: 1px solid transparent;
    border-radius: var(--radius-medium);
    background: var(--fill-1);
    color: var(--text-3);
    text-wrap: pretty;
  }

  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-8) var(--space-12);
  }

  .images {
    display: grid;
    align-items: center;
    min-width: 0;
  }

  .images > * {
    grid-area: 1 / 1;
  }

  .images > [inert] {
    visibility: hidden;
  }

  /* A fact is centred on its button, so a fact that wraps where the band is
     narrow stays beside it. */
  .note {
    display: flex;
    align-items: center;
    gap: var(--space-8);
    min-width: 0;
  }

  .last {
    flex: 1 1 auto;
    gap: var(--space-12);
  }

  /* The icon sits on the text's first line. */
  .lead {
    display: flex;
    align-items: flex-start;
    gap: var(--space-6);
    min-width: 0;
  }

  .lead :global(.icon) {
    flex: none;
    width: var(--icon-size-small);
    height: var(--icon-size-small);
    margin-block-start: calc(
      (var(--leading-body) - var(--icon-size-small)) / 2
    );
  }

  .what {
    color: var(--text-2);
  }

  .button {
    flex: none;
  }

  /* Focused only to be read out, not to be acted on, so it shows no ring. */
  .loaded:focus {
    outline: none;
  }

  /* Its label ends near the band's text edge, and its hover fill sits as
     far from the band's edge on the right as on the top and bottom. */
  .why {
    margin-inline: auto calc(-1 * var(--space-8));
  }

  /* The paragraphs start where the facts' text starts, so the icons hang.
     With the band's own padding, the space below them matches the space
     above. */
  .reasons {
    margin-block-start: var(--space-4);
    padding-block: var(--space-8) var(--space-4);
    padding-inline-start: calc(var(--icon-size-small) + var(--space-6));
    border-top: 1px solid var(--line);
  }

  .reasons p {
    max-width: 72ch;
  }

  .reasons p + p {
    margin-block-start: var(--space-8);
  }

  .topic {
    color: var(--text-2);
    font-weight: var(--weight-medium);
  }
</style>
