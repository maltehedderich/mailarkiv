<script lang="ts">
  import { page } from "$app/state";
  import HomeLink from "#lib/HomeLink.svelte";
  import Icon from "#lib/Icon.svelte";
  import { links } from "#lib/links.js";
</script>

{#snippet external(href: string, label: string, mark = false)}
  <li>
    <a {href}>
      {#if mark}<Icon name="github" />{/if}{label}<Icon name="external" />
    </a>
  </li>
{/snippet}

<footer class="band">
  <div class="page bar">
    <HomeLink />
    <nav aria-label="Site">
      <div>
        <p class="label" id="footerProduct">Product</p>
        <ul aria-labelledby="footerProduct">
          <!-- "Overview" on mailarkiv.com. Here the menu has that name for the
               first page of the docs. -->
          {@render external(links.website, "mailarkiv.com")}
          {@render external(links.getStarted, "Get started")}
          {@render external(links.scope, "Scope and FAQ")}
        </ul>
      </div>
      <div>
        <p class="label" id="footerProject">Project</p>
        <ul aria-labelledby="footerProject">
          <li>
            <a
              href="/"
              aria-current={page.url.pathname === "/" ? "page" : undefined}
            >
              Docs
            </a>
          </li>
          {@render external(links.repository, "GitHub", true)}
          {@render external(links.license, "License")}
        </ul>
      </div>
      <div>
        <p class="label" id="footerLegal">Legal</p>
        <ul aria-labelledby="footerLegal">
          {@render external(links.impressum, "Impressum")}
          {@render external(links.privacy, "Privacy")}
        </ul>
      </div>
    </nav>
    <p class="colophon">
      Free to self-host under Functional Source License 1.1
    </p>
  </div>
</footer>

<style>
  footer {
    margin-top: auto;
    border-top: 1px solid var(--line-strong);
  }

  /* The logo and the colophon share the left column, beside the links. */
  .bar {
    --link-padding: var(--space-4);
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    grid-template-rows: auto 1fr;
    gap: var(--space-32) var(--space-48);
    padding-block: var(--space-40);
  }

  nav {
    display: flex;
    grid-row: 1 / span 2;
    grid-column: 2;
    gap: var(--space-48);
  }

  /* The line is as tall as the logo, so the two centre on each other. */
  .label {
    margin-bottom: var(--space-8);
    color: var(--text-3);
    font-size: var(--size-label);
    font-weight: var(--weight-medium);
    line-height: 2;
  }

  ul {
    padding: 0;
    list-style: none;
  }

  nav a {
    display: inline-block;
    padding-block: var(--link-padding);
    color: var(--text-2);
    font-size: var(--size-small);
    text-decoration: none;
    white-space: nowrap;
  }

  nav a:hover {
    color: var(--text-1);
    text-decoration: underline;
    text-decoration-thickness: 1px;
  }

  nav a[aria-current="page"] {
    color: var(--text-1);
    text-decoration: underline;
    text-decoration-thickness: 2px;
  }

  /* The links' bottom padding, so its line sits level with their last row. */
  .colophon {
    align-self: end;
    padding-bottom: var(--link-padding);
    color: var(--text-3);
    font-size: var(--size-caption);
  }

  /* The colophon no longer fits beside the links on one line. */
  @media (width < 960px) {
    .bar {
      grid-template-rows: none;
    }

    nav {
      grid-row: 1;
    }

    .colophon {
      grid-column: 1 / -1;
      padding-bottom: 0;
    }
  }

  /* The links move below the logo and share the width. With large text a group
     wraps whole instead of overflowing. */
  @media (width < 600px) {
    .bar {
      grid-template-columns: minmax(0, 1fr);
    }

    nav {
      flex-wrap: wrap;
      grid-row: auto;
      grid-column: auto;
      justify-content: space-between;
      gap: var(--space-24) var(--space-12);
    }
  }

  /* 44 px for fingers. The links' padding also takes the place of the gap below
     the labels, which keeps each label close to its links. */
  @media (width < 600px), (pointer: coarse) {
    .bar {
      --link-padding: calc((44px - 1lh) / 2);
    }

    nav a {
      min-width: 44px;
      min-height: 44px;
    }

    .label {
      margin-bottom: 0;
    }
  }
</style>
