<script lang="ts">
  let { data } = $props();
</script>

<svelte:head>
  <title>{data.title} · MailArkiv</title>
</svelte:head>

<!-- The HTML comes from this repository's own Markdown, never from a user. -->
{@html data.html}
