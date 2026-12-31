<script lang="ts">
  import type { Snippet } from "svelte";

  // A link that leaves the app. It opens a new tab, so a form that is half
  // filled in stays as it is.

  let {
    href,
    children,
  }: {
    href: string;
    children: Snippet;
  } = $props();
</script>

<!-- The space is inside the hidden text, so none shows before a period that
     follows the link. -->
<a {href} target="_blank" rel="noreferrer">
  {@render children()}<span class="visually-hidden">
    {" (opens in a new tab)"}
  </span>
</a>

<style>
  /* Holds the hidden text, which is positioned. Without this, it would lie
     outside a drawer's scrolling body and make the drawer itself scroll. */
  a {
    position: relative;
  }
</style>
