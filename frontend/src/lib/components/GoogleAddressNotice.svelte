<script lang="ts">
  // Why no sign-in at Google can start from the address in use. The button that
  // would start one is off and has this as its description.

  let { id }: { id: string } = $props();
</script>

<div {id} class="notice">
  <p class="what">
    Google won't accept this address. It takes only HTTPS with a public domain
    name, or localhost.
  </p>
  <p class="next">
    Open MailArkiv at such an address, then start the sign-in there.
  </p>
</div>
