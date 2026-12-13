<script lang="ts">
  import type { SenderDisplay } from "#lib/format/sender.js";

  import UntrustedText from "./UntrustedText.svelte";

  // A sender on one line: the name cut at its end, then the address cut
  // before its @, then how many more addresses From holds. Each part is its
  // own <bdi>, so a right-to-left name can't reorder the address.
  //
  // A screen reader hears the line as one run of hidden text, "From name,
  // address", and not the boxes on screen: it read the two halves of a cut
  // address as two words, and put a space before a comma after the name.

  let { shown }: { shown: SenderDisplay } = $props();

  const spoken = $derived(
    shown.kind === "missing"
      ? ""
      : `From ${[shown.name?.text, shown.address?.text].filter(Boolean).join(", ")}${shown.more === null ? "" : ` ${shown.more}`}`,
  );
</script>

{#if shown.kind === "missing"}<span class="missing">
    {shown.text}
  </span>{:else}<span class="sender">
    <span class="visually-hidden">{spoken}</span>{#if shown.name !== null}<span
        class="part name"
        aria-hidden="true"
      >
        <UntrustedText split={shown.name} />
      </span>{/if}{#if shown.address !== null || shown.more !== null}<span
        class="tail"
        class:alone={shown.name === null}
        aria-hidden="true"
      >
        {#if shown.address !== null}<span
            class="part address"
            class:alone={shown.name === null}
          >
            <UntrustedText split={shown.address} />
          </span>{/if}{#if shown.more !== null}<span class="more">
            {shown.more}
          </span>{/if}
      </span>{/if}
  </span>{/if}

<style>
  /* The name gives way first. The address keeps its width, up to all but 4em
     of the line, so a long name can't push the domain out of view, and the
     name always shows enough to read as one. The line fills its cell, so the
     address's limit is measured against the cell and not against the text. */
  .sender {
    display: flex;
    column-gap: var(--space-6);
    width: 100%;
    min-width: 0;
  }

  .part {
    display: flex;
    min-width: 0;
  }

  /* The address and the count of more addresses share the address's limit.
     The address gives way inside it, and the count never does. */
  .tail {
    display: flex;
    flex: none;
    column-gap: var(--space-6);
    max-width: calc(100% - 4em - var(--space-6));
    min-width: 0;
  }

  .tail.alone {
    max-width: 100%;
  }

  /* A name can hold "@" and "<", so weight and colour, which it can't fake,
     mark where it ends. */
  .address {
    color: var(--text-2);
    font-weight: var(--weight-regular);
  }

  .address.alone {
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  /* Ours, not the sender's, so it is never cut. */
  .more {
    flex: none;
    color: var(--text-3);
    font-weight: var(--weight-regular);
    white-space: nowrap;
  }

  .missing {
    color: var(--text-3);
    font-weight: var(--weight-regular);
  }
</style>
