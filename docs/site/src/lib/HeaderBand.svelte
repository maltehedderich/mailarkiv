<script lang="ts">
  import HomeLink from "#lib/HomeLink.svelte";
  import Icon from "#lib/Icon.svelte";
  import { links } from "#lib/links.js";
</script>

<header class="band">
  <div class="page bar">
    <HomeLink />
    <nav aria-label="MailArkiv">
      <ul>
        <li>
          <a href={links.website}>mailarkiv.com<Icon name="external" /></a>
        </li>
        <li>
          <a href={links.repository}>
            <Icon name="github" />GitHub<Icon name="external" />
          </a>
        </li>
      </ul>
    </nav>
  </div>
</header>

<style>
  .bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-32);
    min-height: 64px;
  }

  ul {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-4) var(--space-24);
    padding: 0;
    list-style: none;
  }

  nav a {
    display: inline-block;
    padding-block: var(--space-6);
    color: var(--text-2);
    font-size: var(--size-small);
    font-weight: var(--weight-medium);
    text-decoration: none;
    white-space: nowrap;
  }

  nav a:hover {
    color: var(--text-1);
    text-decoration: underline;
    text-decoration-thickness: 1px;
  }

  /* The links take a row of their own. Both rows are as tall as on
     mailarkiv.com, so the logo keeps its place from one site to the other. */
  @media (width < 600px) {
    .bar {
      display: grid;
      grid-template-rows: 44px auto;
      gap: var(--space-4);
      padding-block: var(--space-8);
    }

    ul {
      column-gap: var(--space-16);
    }
  }

  @media (width < 600px), (pointer: coarse) {
    nav a {
      min-height: 44px;
      padding-block: calc((44px - 1lh) / 2);
    }
  }
</style>
