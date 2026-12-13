<script lang="ts">
  import type { Observation } from "#lib/api.js";

  import FileName from "./FileName.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Names a message by one of its entries on one line: an import by its file
  // name, a collection by its source name and folder, and an archive import
  // by its label and entry path. Each name is cut in its own middle.

  let { entry }: { entry: Observation } = $props();
</script>

{#snippet pair(first: string, second: string)}<span class="pair">
    <span class="part"><UntrustedText value={first} /></span><span
      class="part second"
    >
      <UntrustedText value={second} />
    </span>
  </span>{/snippet}

{#if entry.sourceType === "manual_import"}<FileName
    name={entry.fileName}
  />{:else if entry.sourceType === "imap_collection"}{@render pair(
    entry.source.name,
    entry.folder,
  )}{:else if entry.sourceType === "archive_import"}{@render pair(
    entry.sourceLabel,
    entry.entryPath,
  )}{/if}

<style>
  /* Any character could appear in either name, so weight and colour, which
     the names can't fake, mark where the first name ends. */
  .pair {
    display: flex;
    flex: auto;
    gap: var(--space-6);
    min-width: 0;
  }

  .part {
    display: flex;
    min-width: 0;
  }

  /* The folder or entry path gives way first. Sharing the shrink cut "Anna"
     to "A…" beside a long folder. Half the room keeps a long source name
     from taking all, and the pair fills its column so half is of the column.
     Half of the pair cut "Büro" beside a short folder. */
  .part:first-child {
    flex: none;
    max-width: 50%;
  }

  .second {
    color: var(--text-2);
    font-weight: var(--weight-regular);
  }
</style>
