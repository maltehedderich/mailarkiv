<script lang="ts">
  // The text body as text: Svelte escapes it, and nothing turns an address
  // in it into a link.

  let { text }: { text: string } = $props();
</script>

<div class="plain" dir="auto">{text}</div>

<style>
  /* In a box like the HTML frame's, in the monospace font, so the mail's
     words never read as MailArkiv's own and fixed-width tables keep their
     columns. At most 72 characters fit a line inside the box. */
  .plain {
    max-width: calc(72ch + 2 * var(--space-16) + 2px);
    padding: var(--space-16);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-medium);
    color: var(--text-1);
    font-family: var(--font-mono);
    font-size: var(--size-body);
    line-height: var(--leading-body);
    font-variant-ligatures: none;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
