<script lang="ts">
  import type { Snippet } from "svelte";
  import ChevronLeftIcon from "~icons/lucide/chevron-left";
  import ChevronRightIcon from "~icons/lucide/chevron-right";

  import { afterNavigate } from "$app/navigation";
  import { page } from "$app/state";

  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { focusHeadingOnRecovery } from "#lib/ui/focus.svelte.js";

  // The frame of one source's page, for both kinds: the way back to Sources,
  // the source's name, what was just saved, its actions, and its sections.

  let {
    name,
    loaded,
    actions,
    children,
  }: {
    /** The source's name, which is untrusted, or null when it isn't known. */
    name: string | null;
    /** Whether the sections can show. Otherwise the failed load does. */
    loaded: boolean;
    /** Acts on the whole source, so it sits with its name. */
    actions?: Snippet;
    /** Sections, each with a heading and its content. */
    children: Snippet;
  } = $props();

  // First strong isolate and pop directional isolate around the name, so a
  // right-to-left name or a bidi control in it can't reorder the rest of the
  // title.
  const ISOLATE = String.fromCodePoint(0x2068);
  const END_ISOLATE = String.fromCodePoint(0x2069);
  const title = $derived(
    name === null
      ? "Source · MailArkiv"
      : `${ISOLATE}${name}${END_ISOLATE} · Sources · MailArkiv`,
  );

  // Try again went away with the failed-load block, so focus moves on purpose
  // instead of falling to the page.
  let heading: HTMLHeadingElement;
  focusHeadingOnRecovery(
    () => loaded,
    () => heading,
  );

  // The form that saved the source is gone, and focus with it, so focus moves
  // to the heading and this says what happened. Only goto passes it on. Back
  // leads to the same entry of the history, when it's no longer new.
  let news = $state("");
  afterNavigate(({ type }) => {
    news = (type === "goto" ? page.state.news : undefined) ?? "";
    if (news !== "") heading.focus();
  });
</script>

<svelte:head>
  <title>{title}</title>
</svelte:head>

<main>
  <header class="view-header">
    <div class="trail">
      <a class="up" href="/sources">
        <ChevronLeftIcon class="icon back" /><span class="up-label">
          Sources
        </span>
      </a>
      <ChevronRightIcon class="icon separator" />
      <h1 bind:this={heading} tabindex="-1">
        {#if name !== null}
          <UntrustedText value={name} />
        {:else}
          Source
        {/if}
      </h1>
    </div>
    <!-- Always there, so the words are announced when they come. -->
    <p class="news" role="status">{news}</p>
    {#if loaded && actions !== undefined}
      <div class="actions">{@render actions()}</div>
    {/if}
  </header>

  <div class="view-body body">
    {#if loaded}
      {@render children()}
    {:else}
      <FailedLoad recovers />
    {/if}
  </div>
</main>

<style>
  .trail {
    display: flex;
    gap: var(--space-4);
    align-items: center;
    min-width: 0;
  }

  /* The chevron already marks it as the way up, so it needs no underline
     until it's pointed at. */
  .up {
    flex: none;
    color: var(--text-2);
    text-decoration: none;
  }

  .up:hover {
    color: var(--text-1);
    text-decoration: underline;
  }

  .up :global(.back) {
    display: none;
  }

  header :global(.separator) {
    flex: none;
    color: var(--text-3);
  }

  /* Beside the name, where it moves neither the buttons nor the sections. */
  .news {
    flex: 1 0 auto;
    color: var(--text-2);
  }

  .actions {
    display: flex;
    flex: none;
    gap: var(--space-8);
  }

  h1 {
    display: inline-flex;
    min-width: 0;
  }

  /* A 136 px label column, then the content, with a line between sections,
     as on Status. The message lists are sections too. */
  /* Each heading shares a baseline with its first line, which may be a
     smaller fact label. */
  .body > :global(section) {
    display: grid;
    grid-template-columns: 136px minmax(0, 1fr);
    align-items: baseline;
    gap: var(--space-8) var(--space-16);
    padding: var(--space-16) 0;
  }

  /* The view header's line already sits above the first section. */
  .body > :global(section:first-child) {
    padding-top: 0;
  }

  .body > :global(section + section) {
    border-top: 1px solid var(--line);
  }

  .body > :global(section > h2) {
    color: var(--text-2);
    font-weight: var(--weight-medium);
  }

  .body > :global(section > .content) {
    display: grid;
    align-content: start;
    gap: var(--space-8);
    min-width: 0;
  }

  /* 16 px gutters, and each label moves above its content. */
  @media (max-width: 720px) {
    /* The Sources tab already says where this page is, so the trail becomes
       a back arrow and leaves the width to the name and the buttons. The
       icon sits on the gutter's edge inside a touch-sized target. */
    .trail {
      gap: 0;
    }

    .up {
      display: grid;
      place-items: center;
      width: var(--control-height-touch);
      height: var(--control-height-touch);
      margin-left: calc(
        -1 * (var(--control-height-touch) - var(--icon-size)) / 2
      );
      border-radius: var(--radius-medium);
      color: var(--text-2);
    }

    .up:hover {
      background: var(--fill-2);
    }

    .up :global(.back) {
      display: block;
    }

    .up-label {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
      white-space: nowrap;
    }

    header :global(.separator) {
      display: none;
    }

    /* The header is full, so it stands above the first section, which makes
       room for it. */
    header {
      position: relative;
    }

    .news {
      position: absolute;
      top: calc(100% + var(--space-12));
      left: var(--space-16);
      line-height: var(--space-20);
    }

    header:has(.news:not(:empty)) + .body {
      padding-top: calc(2 * var(--space-12) + var(--space-20));
    }

    .body > :global(section) {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
