<script lang="ts">
  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import { replaceSmtpAddress } from "#lib/api.js";
  import { displayText } from "#lib/format/untrusted.js";
  import { signInPath } from "#lib/session.js";

  import ConfirmDialog from "./ConfirmDialog.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Asks before giving a mail server a new address, because copies on their
  // way to the old one are refused. Cancel comes first and takes focus.

  let {
    id,
    name,
    onreplaced,
  }: {
    id: number;
    /** Untrusted. */
    name: string;
    /** Shows the new address. The dialog stays until then. */
    onreplaced: () => Promise<void>;
  } = $props();

  let dialog: ConfirmDialog;
  let busy = $state(false);
  let failed = $state(false);

  export function open() {
    failed = false;
    dialog.open();
  }

  async function replace() {
    if (busy) return;
    busy = true;
    failed = false;
    const result = await replaceSmtpAddress(String(id));
    switch (result.kind) {
      case "ok":
        await onreplaced();
        busy = false;
        dialog.close();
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
  label="Replace the address of {displayText(name).text}?"
  problem={failed
    ? "Replace didn't finish, so the address may or may not have changed. Reload this page to see the current one. If this repeats, check the server log."
    : ""}
>
  {#snippet title()}
    Replace the address of <UntrustedText value={name} full />?
  {/snippet}
  <p>
    The old address stops working at once. MailArkiv refuses new mail to it and
    copies already queued for it. Copies that the mail server gives up on never
    reach the archive.
  </p>
  <p>
    To change the address without a gap, add a second source and switch the mail
    server to it. Remove this one once nothing is queued for it.
  </p>
  {#snippet action()}
    <button
      class="button large primary swap"
      type="button"
      aria-disabled={busy ? "true" : undefined}
      onclick={replace}
    >
      <span class={{ unused: busy }}>Replace address</span><span
        class={{ unused: !busy }}
      >
        Replacing…
      </span>
    </button>
  {/snippet}
</ConfirmDialog>
