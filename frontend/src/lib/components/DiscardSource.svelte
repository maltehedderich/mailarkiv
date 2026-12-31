<script lang="ts">
  import ConfirmDialog from "./ConfirmDialog.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Asks before a form for a source drops what was typed.

  let {
    editing = false,
    added = null,
  }: {
    /** The source is saved already, and only the changes to it go. */
    editing?: boolean;
    /** The source that the same form saved just before, which stays. */
    added?: string | null;
  } = $props();

  let dialog: ConfirmDialog;
  let proceed: (() => void) | undefined;

  export function open(discard: () => void) {
    proceed = discard;
    dialog.open();
  }

  function discard() {
    const next = proceed;
    proceed = undefined;
    dialog.close({ restoreFocus: false });
    next?.();
  }
</script>

<ConfirmDialog bind:this={dialog} cancelLabel="Keep editing">
  {#snippet title()}
    {editing ? "Discard your changes?" : "Discard this source?"}
  {/snippet}
  <p>
    {editing ? "The changes" : "The details"} you entered will be lost.
    {#if added === null}
      Nothing has been saved.
    {:else}
      <UntrustedText value={added} full /> is already saved and stays.
    {/if}
  </p>
  {#snippet action()}
    <button class="button large primary" type="button" onclick={discard}>
      {editing ? "Discard changes" : "Discard source"}
    </button>
  {/snippet}
</ConfirmDialog>
