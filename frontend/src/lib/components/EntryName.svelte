<script lang="ts">
  import type { Observation } from "#lib/api.js";
  import { NO_SENDER_GIVEN, REMOVED } from "#lib/format/row.js";

  import FileName from "./FileName.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Names a message by one of its entries on one line: an import by its file
  // name, a collection by its source name and folder, an archive import by its
  // label and entry path, and a delivery by its source name and envelope
  // sender. Each name is cut in its own middle.

  let { entry }: { entry: Observation } = $props();
</script>

{#snippet pair(first: string, second: string | null, removed = false)}<span
    class="pair"
  >
    <span class="part">
      <UntrustedText value={first} />{#if removed}<span class="own">
          {REMOVED}
        </span>{/if}
    </span><span class="part second">
      {#if second === null}<span class="own">
          {NO_SENDER_GIVEN}
        </span>{:else}<UntrustedText value={second} />{/if}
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
  )}{:else if entry.sourceType === "smtp_delivery"}{@render pair(
    entry.source.name,
    entry.envelopeSender,
    entry.source.removed,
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
    gap: var(--space-4);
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

  /* MailArkiv's own words, never cut, so they stay readable beside a name. */
  .own {
    flex: none;
    color: var(--text-3);
    font-weight: var(--weight-regular);
    white-space: nowrap;
  }
</style>
