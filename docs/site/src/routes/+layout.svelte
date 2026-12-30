<script lang="ts">
  import "@fontsource-variable/archivo/wdth.css";
  import "@fontsource-variable/inter/wght.css";
  import "@fontsource-variable/geist-mono/wght.css";
  import "#lib/styles/tokens.css";
  import "#lib/styles/global.css";

  import archivo from "@fontsource-variable/archivo/files/archivo-latin-wdth-normal.woff2";
  import inter from "@fontsource-variable/inter/files/inter-latin-wght-normal.woff2";
  import { afterNavigate } from "$app/navigation";
  import { page } from "$app/state";
  import FooterBand from "#lib/FooterBand.svelte";
  import HeaderBand from "#lib/HeaderBand.svelte";
  import Search from "#lib/Search.svelte";
  import favicon from "../../../brand/favicon/favicon.svg";
  import faviconIco from "../../../brand/favicon/favicon.ico";

  let { data, children } = $props();

  let menu: HTMLElement;

  afterNavigate(() => {
    menu.hidePopover();
    showCurrent();
  });

  /** Scrolls the menu, but never the page, to the entry of the current page. */
  function showCurrent() {
    const current = menu.querySelector<HTMLElement>('[aria-current="page"]');
    if (!current) return;
    const above = current.offsetTop < menu.scrollTop;
    const below =
      current.offsetTop + current.offsetHeight >
      menu.scrollTop + menu.clientHeight;
    if (above || below) {
      menu.scrollTop = current.offsetTop - menu.clientHeight / 2;
    }
  }
</script>

<svelte:head>
  <link rel="icon" href={faviconIco} sizes="32x32" />
  <link rel="icon" href={favicon} type="image/svg+xml" />
  <!-- Every page uses both in its first screen. -->
  <link
    rel="preload"
    href={archivo}
    as="font"
    type="font/woff2"
    crossorigin="anonymous"
  />
  <link
    rel="preload"
    href={inter}
    as="font"
    type="font/woff2"
    crossorigin="anonymous"
  />
</svelte:head>

<!-- The site's own ids have a capital letter, which a heading's never has. -->
<a class="skip-link band" href="#siteText">Skip to content</a>

<HeaderBand />

<div class="page columns">
  <div class="side">
    <button class="button open" type="button" popovertarget="siteMenu">
      Menu
    </button>
    <Search />
    <!-- On a narrow screen the menu is a popover, which works without scripts.
         On a wide one it's always there. -->
    <nav id="siteMenu" aria-label="Documentation" popover bind:this={menu}>
      <button
        class="button close"
        type="button"
        popovertarget="siteMenu"
        popovertargetaction="hide"
      >
        Close
      </button>
      <a href="/" aria-current={page.url.pathname === "/" ? "page" : undefined}>
        Overview
      </a>
      {#each data.menu as group (group.title)}
        <h2>{group.title}</h2>
        <ul>
          {#each group.entries as entry (entry.href)}
            <li>
              <a
                href={entry.href}
                aria-current={page.url.pathname === entry.href
                  ? "page"
                  : undefined}
              >
                {entry.title}
                {#if entry.enterprise}
                  <span
                    class="edition"
                    title="Enterprise edition"
                    aria-hidden="true"
                  >
                    E
                  </span>
                  <span class="visually-hidden">Enterprise edition</span>
                {/if}
              </a>
            </li>
          {/each}
        </ul>
      {/each}
      <!-- Says what the letter means where no pointer can hover over it. -->
      <p class="legend">
        <span class="edition" aria-hidden="true">E</span>
        Enterprise edition only
      </p>
    </nav>
  </div>

  <!-- Pagefind indexes only this element. -->
  <main id="siteText" tabindex="-1" data-pagefind-body>
    {@render children()}
  </main>
</div>

<FooterBand />

<style>
  /* Hidden until focused, then inside the header, where it covers the logo. */
  .skip-link {
    position: absolute;
    top: var(--space-12);
    left: max(var(--gutter), (100% - var(--page-width)) / 2);
    z-index: 3;
    display: flex;
    align-items: center;
    min-height: 40px;
    padding-inline: var(--space-12);
    border-radius: var(--radius-medium);
    background: var(--paper);
    color: var(--ink);
    font-weight: var(--weight-medium);
    text-decoration: none;
    translate: 0 -200%;
  }

  .skip-link:focus-visible {
    translate: 0;
  }

  @media (width < 600px), (pointer: coarse) {
    .skip-link {
      min-height: 44px;
    }
  }

  /* Menu, text, and the page's sections */

  .columns {
    display: grid;
    grid-template-columns: var(--menu-width) minmax(0, 1fr);
    column-gap: var(--space-48);
  }

  main {
    min-width: 0;
    padding-block: var(--space-40) var(--space-64);
  }

  main:focus {
    outline: none;
  }

  /* Above the text, for the search results that open over it. */
  .side {
    position: sticky;
    top: 0;
    z-index: 1;
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
    align-self: start;
    max-height: 100dvh;
    padding-top: var(--space-32);
  }

  .open,
  .close {
    display: none;
  }

  #siteMenu {
    position: relative;
    inset: auto;
    display: block;
    width: auto;
    height: auto;
    margin: var(--space-16) 0 0;
    padding: 0 0 var(--space-32);
    border: 0;
    background: none;
    color: inherit;
    overflow-y: auto;
    overscroll-behavior: contain;
    scrollbar-color: var(--line-strong) transparent;
    scrollbar-width: thin;
    font-size: var(--size-small);
    line-height: var(--leading-small);
  }

  #siteMenu h2 {
    margin: var(--space-20) 0 var(--space-4);
    padding-inline: var(--space-8);
    color: var(--text-3);
    font-size: var(--size-label);
    font-weight: var(--weight-medium);
  }

  #siteMenu ul {
    padding: 0;
    list-style: none;
  }

  #siteMenu a {
    display: block;
    padding: var(--space-6) var(--space-8);
    border-radius: var(--radius-medium);
    color: var(--text-2);
    text-decoration: none;
  }

  /* The letters line up at the right edge, beside the first line of a title. */
  #siteMenu li a {
    display: flex;
    justify-content: space-between;
    align-items: start;
    gap: var(--space-8);
  }

  #siteMenu .edition {
    flex: none;
    min-width: 20px;
    padding: 0 var(--space-4);
    text-align: center;
  }

  .legend {
    display: flex;
    gap: var(--space-8);
    margin-top: var(--space-20);
    padding-inline: var(--space-8);
    color: var(--text-3);
    font-size: var(--size-caption);
  }

  #siteMenu a:hover {
    background: var(--fill-2);
    color: var(--text-1);
  }

  #siteMenu a[aria-current="page"] {
    background: var(--fill-3);
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  /* The menu clips a ring that sticks out. */
  #siteMenu a:focus-visible {
    outline-offset: -2px;
  }

  @media (width < 800px) {
    .columns {
      display: block;
      padding-inline: 0;
    }

    .side {
      grid-template-rows: none;
      grid-template-columns: auto minmax(0, 1fr);
      gap: var(--space-8);
      padding: var(--space-8) var(--gutter);
      border-bottom: 1px solid var(--line-strong);
      background: var(--ground);
    }

    main {
      padding-block: var(--space-24) var(--space-48);
      padding-inline: var(--gutter);
    }

    .open,
    .close {
      display: inline-flex;
    }

    .close {
      float: right;
    }

    #siteMenu:not(:popover-open) {
      display: none;
    }

    #siteMenu:popover-open {
      position: fixed;
      inset: 0 auto 0 0;
      width: min(320px, 100vw - var(--space-48));
      height: 100dvh;
      margin: 0;
      padding: var(--space-16) var(--gutter) var(--space-32);
      border-right: 1px solid var(--line-strong);
      background: var(--ground);
    }

    #siteMenu::backdrop {
      background: var(--scrim);
    }

    #siteMenu a {
      padding-block: var(--space-8);
    }
  }
</style>
