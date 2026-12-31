<script lang="ts">
  import { INTAKE_GUIDE_URL } from "#lib/sources/describe.js";

  import DocsLink from "./DocsLink.svelte";

  // Why no mail server can deliver, what that means where it's shown, and how
  // to change it. The caller puts it in a notice or below a form.

  let { consequence }: { consequence: string } = $props();
</script>

<p class="what">
  SMTP intake is off, because the server started without an SMTP listen address.
  {consequence}
</p>
<p class="next">
  To turn it on, follow the documentation's
  <DocsLink href={INTAKE_GUIDE_URL}>section on SMTP</DocsLink>.
</p>

<style>
  p {
    text-wrap: pretty;
  }

  .what {
    color: var(--text-2);
  }

  .next {
    color: var(--text-3);
  }
</style>
