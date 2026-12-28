<script lang="ts">
  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import { startRebuild, type RebuildResult } from "#lib/api.js";
  import { formatBinarySize } from "#lib/format/size.js";
  import { signInPath } from "#lib/session.js";

  import ConfirmDialog from "./ConfirmDialog.svelte";

  // Asks before starting a rebuild. Cancel comes first and takes focus, so
  // Enter alone starts nothing.

  let { onstarted }: { onstarted: () => Promise<void> } = $props();

  let dialog: ConfirmDialog;
  let busy = $state(false);
  let problem = $state("");

  export function open() {
    problem = "";
    dialog.open();
  }

  function refusal(result: RebuildResult): string {
    switch (result.kind) {
      case "not_enough_space":
        return `A rebuild needs ${formatBinarySize(result.neededBytes)} free where the index lives, and ${formatBinarySize(result.freeBytes)} is free. Free disk space, then try again.`;
      case "rebuild_running":
        return "A rebuild is already running.";
      case "no_index":
        return "The first index is still being built. Start a rebuild once it's done.";
      case "search_unavailable":
        return "Search is unavailable, so a rebuild can't start. Try again once it's running.";
      default:
        return "The rebuild didn't start. Try again. If this repeats, check the server log.";
    }
  }

  async function start() {
    if (busy) return;
    busy = true;
    problem = "";
    const result = await startRebuild();
    switch (result.kind) {
      case "ok":
        // The button that opened this goes away once the rebuild shows, so
        // the caller moves focus instead.
        dialog.close({ restoreFocus: false });
        busy = false;
        await onstarted();
        return;
      case "session_ended":
        dialog.clearOpener();
        await goto(signInPath(page.url));
        return;
      default:
        busy = false;
        problem = refusal(result);
    }
  }
</script>

<ConfirmDialog bind:this={dialog} {busy} top {problem}>
  {#snippet title()}Rebuild the search index?{/snippet}
  <p>
    MailArkiv builds a new index from every message in the archive. Search
    answers from the current index until the new one is complete, then switches
    to it. Both need room on disk until then.
  </p>
  {#snippet action()}
    <button
      class="button large primary swap"
      type="button"
      aria-disabled={busy ? "true" : undefined}
      onclick={start}
    >
      <span class={{ unused: busy }}>Rebuild index</span><span
        class={{ unused: !busy }}
      >
        Starting…
      </span>
    </button>
  {/snippet}
</ConfirmDialog>
