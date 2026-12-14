<script lang="ts">
  import { senderSpoken, type SenderDisplay } from "#lib/format/sender.js";

  import UntrustedText from "./UntrustedText.svelte";

  // A sender's name, cut at its end, and address, cut before its @, plus any
  // count of further From addresses. Each part sits in its own <bdi>, so a
  // right-to-left name can't reorder the address.
  //
  // With columns set, name and address take two subgrid columns above 1040 px
  // and fall back to one shared line at 1040 px and below. Without columns
  // (such as in the export toast), they always share one line.
  //
  // A screen reader hears one hidden line, "From name, address", not the
  // visual boxes. Callers that wrap Sender inside an aria-hidden hover link
  // render that hidden line beside the link and pass spoken={false}.

  let {
    shown,
    columns = false,
    spoken = true,
  }: {
    shown: SenderDisplay;
    /** Place name and address in two subgrid columns above 1040 px. */
    columns?: boolean;
    /** Render the visually hidden screen-reader line inside this component. */
    spoken?: boolean;
  } = $props();

  const hiddenLabel = $derived(
    shown.kind === "sender" && spoken ? senderSpoken(shown) : null,
  );
  const nameAlone = $derived(
    shown.kind === "sender" && shown.address === null && shown.more === null,
  );
  const addressAlone = $derived(shown.kind === "sender" && shown.name === null);
</script>

{#if shown.kind === "missing"}<span class="missing" class:columns>
    {shown.text}
  </span>{:else}<span class="sender" class:columns>
    {#if hiddenLabel !== null}<span class="visually-hidden">
        {hiddenLabel}
      </span>{/if}{#if shown.name !== null}<span
        class="part name"
        class:alone={nameAlone}
        aria-hidden="true"
      >
        <UntrustedText split={shown.name} />
      </span>{/if}{#if shown.address !== null || shown.more !== null}<span
        class="tail"
        class:alone={addressAlone}
        aria-hidden="true"
      >
        {#if shown.address !== null}<span
            class="part address"
            class:alone={addressAlone}
          >
            <UntrustedText split={shown.address} />
          </span>{/if}{#if shown.more !== null}<span class="more">
            {shown.more}
          </span>{/if}
      </span>{/if}
  </span>{/if}

<style>
  /* On one line, both parts show in full when they fit. Otherwise flex: 1 1 0
     with max-width: max-content lets the shorter part keep its natural width
     and gives the rest to the other, while two long parts split the line in
     half. */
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

  .name {
    flex: 1 1 0;
    max-width: max-content;
  }

  /* The address and the count of more addresses share the address's half.
     The address gives way inside it, and the count never does. */
  .tail {
    display: flex;
    flex: 1 1 0;
    column-gap: var(--space-6);
    max-width: max-content;
    min-width: 0;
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

  /* Above 1040 px in message lists, name and address take the From and
     Address subgrid tracks, inheriting the table's column gap. A lone address,
     lone name, or placeholder spans both tracks so every row starts on the
     left edge. */
  @media (min-width: 1041px) {
    .sender.columns {
      display: grid;
      grid-template-columns: subgrid;
      grid-column: 1 / -1;
      align-items: center;
      column-gap: inherit;
    }

    .sender.columns > .name,
    .sender.columns > .tail {
      flex: none;
      max-width: 100%;
    }

    .sender.columns > .tail {
      width: 100%;
    }

    .sender.columns > .alone,
    .missing.columns {
      grid-column: 1 / -1;
    }
  }
</style>
