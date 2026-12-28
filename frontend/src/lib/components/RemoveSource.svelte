<script lang="ts">
  import type { Snippet } from "svelte";

  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import type { ApiResult } from "#lib/api.js";
  import { displayText } from "#lib/format/untrusted.js";
  import { signInPath } from "#lib/session.js";

  import ConfirmDialog from "./ConfirmDialog.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Asks before removing a source of either kind, naming it. Cancel comes
  // first and takes focus, so Enter alone removes nothing.

  let {
    name,
    remove,
    children,
  }: {
    /** Untrusted. */
    name: string;
    remove: () => Promise<ApiResult<null>>;
    /** What stops, and what stays. */
    children: Snippet;
  } = $props();

  let dialog: ConfirmDialog;
  let busy = $state(false);
  let failed = $state(false);

  export function open() {
    failed = false;
    dialog.open();
  }

  async function confirm() {
    if (busy) return;
    busy = true;
    failed = false;
    const result = await remove();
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
  {@render children()}
  {#snippet action()}
    <button
      class="button large primary swap"
      type="button"
      aria-disabled={busy ? "true" : undefined}
      onclick={confirm}
    >
      <span class={{ unused: busy }}>Remove source</span><span
        class={{ unused: !busy }}
      >
        Removing…
      </span>
    </button>
  {/snippet}
</ConfirmDialog>
