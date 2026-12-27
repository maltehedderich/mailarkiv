<script lang="ts">
  import Content from "#lib/Content.svelte";

  let { data } = $props();

  // Some titles, such as "Upgrade MailArkiv", already name the product.
  const windowTitle = $derived(
    data.title.includes("MailArkiv") ? data.title : `${data.title} · MailArkiv`,
  );
</script>

<svelte:head>
  <title>{windowTitle}</title>
  <meta name="description" content={data.description} />
  <link rel="canonical" href={data.canonical} />
</svelte:head>

<div class="layout">
  <header>
    <h1 id={data.id}>{data.title}</h1>
    <p class="origin" data-pagefind-ignore>
      {#if data.release}
        Describes MailArkiv {data.release}
      {:else}
        Describes unreleased changes
      {/if}
      <span aria-hidden="true">·</span>
      <a href={data.source}>This page on GitHub</a>
    </p>
  </header>

  {#if data.sections.length >= 3}
    <nav aria-labelledby="siteSections" data-pagefind-ignore>
      <h2 id="siteSections">On this page</h2>
      <ul>
        {#each data.sections as section (section.id)}
          <li><a href="#{section.id}">{section.title}</a></li>
        {/each}
      </ul>
    </nav>
  {/if}

  <div class="text"><Content html={data.html} /></div>
</div>

<style>
  .layout {
    display: grid;
    grid-template-columns: minmax(0, 1fr) var(--contents-width);
    grid-template-rows: auto 1fr;
    column-gap: var(--space-48);
  }

  header,
  .text {
    grid-column: 1;
    min-width: 0;
  }

  header {
    max-width: var(--measure);
    margin-bottom: var(--space-24);
  }

  h1 {
    font-family: var(--font-display);
    font-size: var(--size-title);
    font-stretch: var(--stretch-wide);
    font-weight: var(--weight-display);
    letter-spacing: var(--tracking-title);
    line-height: var(--leading-title);
  }

  .origin {
    margin-top: var(--space-12);
    color: var(--text-3);
    font-size: var(--size-small);
    line-height: var(--leading-small);
  }

  nav {
    position: sticky;
    top: var(--space-32);
    grid-row: 1 / span 2;
    grid-column: 2;
    align-self: start;
    max-height: calc(100dvh - 2 * var(--space-32));
    padding-left: var(--space-24);
    border-left: 1px solid var(--line-strong);
    overflow-y: auto;
    font-size: var(--size-caption);
    line-height: 1.4;
  }

  h2 {
    margin-bottom: var(--space-8);
    color: var(--text-3);
    font-size: var(--size-label);
    font-weight: var(--weight-medium);
  }

  ul {
    padding: 0;
    list-style: none;
  }

  nav a {
    display: block;
    padding-block: var(--space-4);
    color: var(--text-1);
    text-decoration: none;
  }

  nav a:hover {
    text-decoration: underline;
  }

  nav a:focus-visible {
    outline-offset: -2px;
  }

  @media (width < 1160px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: none;
    }

    nav {
      position: static;
      grid-row: auto;
      grid-column: 1;
      max-height: none;
      margin-bottom: var(--space-24);
      padding: var(--space-16) 0 0;
      border-top: 1px solid var(--line-strong);
      border-left: 0;
    }

    ul {
      columns: 2;
      column-gap: var(--space-24);
    }

    li {
      break-inside: avoid;
    }
  }

  @media (width < 480px) {
    ul {
      columns: 1;
    }
  }
</style>
