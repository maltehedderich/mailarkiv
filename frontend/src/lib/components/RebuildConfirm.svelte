<script lang="ts">
  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import { startRebuild, type RebuildResult } from "#lib/api.js";
  import { formatBinarySize } from "#lib/format/size.js";
  import { signInPath } from "#lib/session.js";

  // Asks before starting a rebuild. Cancel comes first and takes focus, so
  // Enter alone starts nothing.

  let { onstarted }: { onstarted: () => Promise<void> } = $props();

  const dom = $props.id();
  let dialog: HTMLDialogElement;
  let opener: HTMLElement | null = null;
  let busy = $state(false);
  let problem = $state("");

  export function open() {
    opener =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    problem = "";
    dialog.showModal();
  }

  function closed() {
    if (opener?.isConnected) opener.focus();
    opener = null;
  }

  // Escape would hide a start still waiting for its answer.
  function cancelled(event: Event) {
    if (busy) event.preventDefault();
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
        opener = null;
        dialog.close();
        busy = false;
        await onstarted();
        return;
      case "session_ended":
        opener = null;
        await goto(signInPath(page.url));
        return;
      default:
        busy = false;
        problem = refusal(result);
    }
  }
</script>

<dialog
  bind:this={dialog}
  aria-labelledby="{dom}-title"
  aria-describedby="{dom}-text"
  onclose={closed}
  oncancel={cancelled}
>
  <h2 id="{dom}-title">Rebuild the search index?</h2>
  <p id="{dom}-text">
    MailArkiv builds a new index from every message in the archive. Search
    answers from the current index until the new one is complete, then switches
    to it. Both need room on disk until then.
  </p>
  <div class="buttons">
    <button
      class="button large"
      type="button"
      aria-disabled={busy ? "true" : undefined}
      onclick={() => busy || dialog.close()}
    >
      Cancel
    </button>
    <button
      class="button large primary start"
      type="button"
      aria-disabled={busy ? "true" : undefined}
      onclick={start}
    >
      <span class:unused={busy}>Rebuild index</span><span class:unused={!busy}>
        Starting…
      </span>
    </button>
  </div>
  <p class="problem" role="status">{problem}</p>
</dialog>

<style>
  /* A transparent edge, so forced colours still draw the box. Centred
     across and set a fifth of the way down, not centred vertically, so a
     refusal added below the buttons grows the dialog downward and never
     moves them. */
  dialog {
    width: min(var(--dialog-width), calc(100% - 2 * var(--space-16)));
    max-width: none;
    --top: max(var(--space-32), 20vh);
    max-height: calc(100dvh - var(--top) - var(--space-16));
    margin-block: var(--top) auto;
    padding: var(--space-20);
    border: 1px solid transparent;
    border-radius: var(--radius-large);
    background: var(--raised);
    box-shadow: var(--shadow-pop);
    color: var(--text-1);
  }

  /* On whole pixels, so its edge stays sharp at 1x. */
  @supports (width: round(1.5px, 1px)) {
    dialog {
      --top: max(var(--space-32), round(20vh, 1px));
    }
  }

  dialog[open] {
    display: grid;
    gap: var(--space-12);
  }

  dialog::backdrop {
    background: var(--scrim);
  }

  h2 {
    font-size: var(--size-section);
    font-weight: var(--weight-strong);
    letter-spacing: var(--tracking-section);
  }

  p {
    color: var(--text-2);
  }

  .buttons {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: var(--space-8);
    margin-top: var(--space-4);
  }

  /* Both labels share one cell and the unused one is hidden, so the button
     is always as wide as "Rebuild index" and Cancel doesn't move while a
     start waits. */
  .start {
    display: inline-grid;
    place-items: center;
  }

  .start > span {
    grid-area: 1 / 1;
  }

  .start > .unused {
    visibility: hidden;
  }

  .problem {
    color: var(--state-bad-text);
  }

  /* The status stays in the page so a refusal is announced. Empty, it still
     takes a gap, which the padding gives back so the dialog's edges are even. */
  dialog:has(.problem:empty) {
    padding-bottom: calc(var(--space-20) - var(--space-12));
  }
</style>
