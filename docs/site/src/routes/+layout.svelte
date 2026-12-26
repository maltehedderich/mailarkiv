<script lang="ts">
  import { page } from "$app/state";
  import Search from "#lib/Search.svelte";

  let { data, children } = $props();
</script>

<Search />

<nav aria-label="Operator guide">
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
            aria-current={page.url.pathname === entry.href ? "page" : undefined}
          >
            {entry.title}
          </a>
        </li>
      {/each}
    </ul>
  {/each}
</nav>

<!-- Pagefind indexes only this element. -->
<main data-pagefind-body>
  {@render children()}
</main>
