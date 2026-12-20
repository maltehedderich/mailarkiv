<script lang="ts">
  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import { removeSource } from "#lib/api.js";
  import { displayText } from "#lib/format/untrusted.js";
  import { signInPath } from "#lib/session.js";

  import ConfirmDialog from "./ConfirmDialog.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Asks before removing a source, naming it. Cancel comes first and takes
  // focus, so Enter alone removes nothing.

  let { id, name }: { id: number; name: string } = $props();

  let dialog: ConfirmDialog;
  let busy = $state(false);
  let failed = $state(false);

  export function open() {
    failed = false;
    dialog.open();
  }

  async function remove() {
    if (busy) return;
    busy = true;
    failed = false;
    const result = await removeSource(String(id));
    switch (result.kind) {
      case "ok":
        dialog.clearOpener();
        await goto("/sources");
        return;
      case "session_ended":
        dialog.clearOpener();
        await goto(signInPath(page.url));
        return;
      case "unavailable":
        busy = false;
        failed = true;
    }
  }
</script>

<ConfirmDialog
  bind:this={dialog}
  {busy}
  top
  label="Remove {displayText(name).text}?"
  problem={failed
    ? "Remove didn't finish, so the source is still here. Try again. If this repeats, check the server log."
    : ""}
>
  <!-- In full, so the question names exactly what it removes. -->
  {#snippet title()}Remove <UntrustedText value={name} full />?{/snippet}
  <p>
    Collection from this mailbox stops, and its stored password is deleted. The
    messages it collected stay in the archive, and their history still names
    this source.
  </p>
  {#snippet action()}
    <button
      class="button large primary"
      type="button"
      aria-disabled={busy ? "true" : undefined}
      onclick={remove}
    >
      {busy ? "Removing…" : "Remove source"}
    </button>
  {/snippet}
</ConfirmDialog>
