<script lang="ts">
  import ConfirmDialog from "./ConfirmDialog.svelte";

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
  {#snippet title()}Discard this source?{/snippet}
  <p>The details you entered will be lost. Nothing has been saved.</p>
  {#snippet action()}
    <button class="button large primary" type="button" onclick={discard}>
      Discard source
    </button>
  {/snippet}
</ConfirmDialog>
