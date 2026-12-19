<script lang="ts">
  import UntrustedText from "./UntrustedText.svelte";

  // One address shown whole and wrapping, as a row shows a sender but
  // uncut: the name in medium --text-1, then the address in --text-2, each
  // its own bdi. A name that only repeats the address shows once.

  let {
    name,
    address,
  }: {
    name: string | null;
    address: string | null;
  } = $props();

  const repeated = $derived(
    name !== null &&
      address !== null &&
      name.toLowerCase() === address.toLowerCase(),
  );
</script>

<span class="address">
  {#if address === null || repeated}<span class="name">
      <UntrustedText value={address ?? name ?? ""} full />
    </span>{:else}{#if name !== null}<span class="name">
        <UntrustedText value={name} full />
      </span>{/if}<span class="mailbox">
      <UntrustedText value={address} full />
    </span>{/if}
</span>

<style>
  .address {
    display: flex;
    flex-wrap: wrap;
    column-gap: var(--space-6);
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .name {
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  .mailbox {
    color: var(--text-2);
  }
</style>
