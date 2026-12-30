<script lang="ts">
  import type { Snippet } from "svelte";

  import Logo from "./Logo.svelte";

  // The frame of a page that needs no session: the logo, what the person should
  // know first, and one column for the form.

  let {
    title,
    heading = $bindable(),
    notices,
    children,
  }: {
    title: string;
    /** The heading, for a page that moves focus to it. */
    heading?: HTMLElement | undefined;
    /** Paragraphs of class `notice`. Undefined when there are none to show. */
    notices?: Snippet | undefined;
    children: Snippet;
  } = $props();

  // The session cookie is Secure, so a browser on plain HTTP drops it without
  // saying so. localhost counts as secure.
  const secure = window.isSecureContext;
</script>

<svelte:head>
  <title>{title} · MailArkiv</title>
</svelte:head>

<main>
  <div class="column">
    <div class="head">
      <Logo stacked />
      <!-- The logo heads the page. Shown under it, the title read as a
           tagline, so it's for screen readers. -->
      <h1 bind:this={heading} class="visually-hidden" tabindex="-1">{title}</h1>
    </div>

    {#if notices || !secure}
      <div class="notices">
        {@render notices?.()}
        {#if !secure}
          <p class="notice problem">
            This address uses plain HTTP, so the browser won't keep the sign-in.
            Open MailArkiv over HTTPS, or on this machine at localhost.
          </p>
        {/if}
      </div>
    {/if}

    {@render children()}
  </div>
</main>

<style>
  /* Centred across and set a fifth of the way down, not centred vertically,
     so a line added below, such as an error, doesn't move the fields. */
  main {
    display: grid;
    justify-items: center;
    align-content: start;
    min-height: 100dvh;
    padding: max(var(--space-32), 20vh) var(--space-16) var(--space-32);
    background: var(--panel);
  }

  /* The same, on whole pixels, so the logo's tile and grip stay sharp at 1x.
     Centring by justify-items put the column at x.5 in a window of odd
     width, and 20vh put it at y.59 in one 803 px tall. */
  @supports (width: round(1.5px, 1px)) {
    main {
      justify-items: stretch;
      padding-top: max(var(--space-32), round(20vh, 1px));
      padding-inline: max(
        var(--space-16),
        round(down, (100% - var(--form-width)) / 2, 1px)
      );
    }
  }

  .column {
    display: grid;
    gap: var(--space-20);
    width: 100%;
    max-width: var(--form-width);
  }

  /* The logo sits centred over the column, 32 px above the content. The
     content keeps its left edge, so labels and fields line up. */
  .head {
    display: grid;
    justify-items: center;
    margin-bottom: var(--space-12);
  }

  .notices {
    display: grid;
    gap: var(--space-8);
  }

  /* The operator picks the provider's name, so a long one breaks here instead
     of widening the page. */
  .notices > :global(.notice) {
    padding: var(--space-8) var(--space-12);
    overflow-wrap: anywhere;
    text-wrap: pretty;
  }

  .column > :global(form) {
    display: grid;
    gap: var(--space-12);
  }

  .column > :global(form > .button) {
    width: 100%;
    margin-top: var(--space-4);
  }

  /* As close to the button above it as the form's own rows are. */
  .column > :global(.result) {
    margin-top: calc(var(--space-12) - var(--space-20));
  }
</style>
