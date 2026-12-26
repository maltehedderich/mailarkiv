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
  import Search from "#lib/Search.svelte";
  import favicon from "../../../brand/favicon/favicon.svg";
  import faviconIco from "../../../brand/favicon/favicon.ico";
  import logo from "../../../brand/logo/lockup-horizontal-on-dark.svg";

  let { data, children } = $props();

  const repository = "https://github.com/maltehedderich/mailarkiv";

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
<a class="skip-link" href="#siteText">Skip to the text</a>

<header class="band">
  <div class="page bar">
    <a class="home" href="/">
      <img src={logo} alt="MailArkiv" width="114" height="24" />
      <span>Operator guide</span>
    </a>
    <nav aria-label="MailArkiv">
      <ul>
        <li><a href="https://mailarkiv.com">mailarkiv.com</a></li>
        <li><a href={repository}>GitHub</a></li>
      </ul>
    </nav>
  </div>
</header>

<div class="page columns">
  <div class="side">
    <button class="button open" type="button" popovertarget="siteMenu">
      Menu
    </button>
    <Search />
    <!-- On a narrow screen the menu is a popover, which works without scripts.
         On a wide one it's always there. -->
    <nav id="siteMenu" aria-label="Operator guide" popover bind:this={menu}>
      <button
        class="button close"
        type="button"
        popovertarget="siteMenu"
        popovertargetaction="hide"
      >
        Close
      </button>
      <a href="/" aria-current={page.url.pathname === "/" ? "page" : undefined}>
        Operator guide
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
              </a>
            </li>
          {/each}
        </ul>
      {/each}
    </nav>
  </div>

  <!-- Pagefind indexes only this element. -->
  <main id="siteText" tabindex="-1" data-pagefind-body>
    {@render children()}
  </main>
</div>

<footer class="band">
  <div class="page bar">
    <img src={logo} alt="MailArkiv" width="114" height="24" />
    <ul>
      <li><a href={repository}>Source on GitHub</a></li>
      <li><a href="{repository}/blob/main/LICENSE">License</a></li>
      <li><a href="https://mailarkiv.com/impressum">Impressum</a></li>
      <li><a href="https://mailarkiv.com/privacy">Privacy</a></li>
    </ul>
  </div>
</footer>

<style>
  .skip-link {
    position: absolute;
    top: var(--space-8);
    left: var(--space-8);
    z-index: 3;
    padding: var(--space-8) var(--space-12);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-medium);
    background: var(--ground);
    color: var(--text-1);
    font-weight: var(--weight-medium);
    translate: 0 -200%;
  }

  .skip-link:focus-visible {
    translate: 0;
  }

  /* Header and footer */

  .band {
    background: var(--ground);
    color: var(--text-2);
    font-size: var(--size-small);
  }

  .bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-4) var(--space-32);
    min-height: 64px;
    padding-block: var(--space-12);
  }

  .band ul {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-4) var(--space-24);
    padding: 0;
    list-style: none;
  }

  .band a {
    display: inline-block;
    padding-block: var(--space-6);
    color: inherit;
    text-decoration: none;
  }

  .band a:hover {
    color: var(--text-1);
    text-decoration: underline;
    text-decoration-thickness: 1px;
  }

  .band img {
    display: block;
    width: auto;
    height: 24px;
  }

  header a {
    font-weight: var(--weight-medium);
  }

  .band .home {
    display: flex;
    align-items: center;
    gap: var(--space-16);
    color: var(--text-1);
  }

  .home span {
    padding-left: var(--space-16);
    border-left: 1px solid var(--line-strong);
  }

  footer {
    margin-top: auto;
    border-top: 1px solid var(--line-strong);
  }

  footer .bar {
    padding-block: var(--space-32) var(--space-40);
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
