<script lang="ts">
  import { senderDisplay } from "#lib/format/sender.js";
  import { formatSize } from "#lib/format/size.js";
  import { formatTime } from "#lib/format/time.js";
  import type { Identity } from "#lib/message/load.js";
  import { startDeletion } from "#lib/problems.svelte.js";

  import Sender from "./Sender.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Asks before deleting the message the sheet shows, naming it with what
  // could be read. Cancel comes first and takes focus, so Enter alone deletes
  // nothing. The message ID is fixed when it opens, so a step or a late load
  // can't change what it deletes.

  const dom = $props.id();
  let dialog: HTMLDialogElement;
  let cancelButton: HTMLButtonElement;
  let opener: HTMLElement | null = null;
  let target = $state.raw<{ id: number; identity: Identity } | null>(null);
  let busy = $state(false);
  let refusal = $state("");

  export function open(id: number, identity: Identity) {
    opener =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    target = { id, identity };
    busy = false;
    refusal = "";
    dialog.showModal();
    cancelButton.focus();
  }

  /** The message it names is no longer the one shown. Nothing is sent. */
  export function dismiss() {
    if (dialog.open) dialog.close();
  }

  /** Whether `id` is the message it is open for. */
  export function asks(id: number | null): boolean {
    return dialog?.open === true && target?.id === id;
  }

  function closed() {
    if (opener?.isConnected && !opener.closest("[inert]")) opener.focus();
    opener = null;
  }

  // Escape would leave a deletion running with nothing on screen to show it.
  function cancelled(event: Event) {
    if (busy) event.preventDefault();
  }

  async function confirm() {
    if (busy || target === null) return;
    busy = true;
    refusal = "";
    const outcome = await startDeletion(target.id);
    busy = false;
    if (outcome.kind === "refused") {
      // Only a confirmed refusal shows here, as Couldn't delete with its
      // reason, and the dialog stays open for another try.
      refusal = outcome.reason;
      return;
    }
    // Accepted closes the sheet too. An unknown outcome is followed in a
    // toast, so nothing here can claim it.
    dismiss();
  }

  const shown = $derived(target?.identity ?? null);
</script>

<dialog
  bind:this={dialog}
  aria-labelledby="{dom}-title"
  aria-describedby="{dom}-text"
  onclose={closed}
  oncancel={cancelled}
>
  <h2 id="{dom}-title">Permanently delete this message?</h2>
  {#if shown !== null}
    <dl class="facts">
      {#if shown.subject !== null}
        <dt>Subject</dt>
        <dd><UntrustedText value={shown.subject} full /></dd>
      {:else if shown.entry !== null}
        <dt>Entry</dt>
        <dd><UntrustedText value={shown.entry} full /></dd>
      {/if}
      {#if shown.sender !== null}
        <dt>From</dt>
        <dd><Sender shown={senderDisplay(shown.sender)} /></dd>
      {/if}
      {#if shown.date !== null}
        <dt>{shown.dateIsArchiveTime ? "Archived" : "Date"}</dt>
        <dd>{formatTime(shown.date)}</dd>
      {/if}
      {#if shown.size !== null}
        <dt>Size</dt>
        <dd>{formatSize(shown.size)}</dd>
      {/if}
    </dl>
  {/if}
  <div id="{dom}-text" class="text">
    <p>
      MailArkiv deletes the original, its attachments, and its entire archive
      history. The message in its source mailbox is unaffected.
    </p>
    <p>
      This cannot be undone. Earlier backups keep a copy until they rotate out,
      and importing or collecting the same message again archives it again.
    </p>
  </div>
  <div class="buttons">
    <button
      bind:this={cancelButton}
      class="button large"
      type="button"
      aria-disabled={busy ? "true" : undefined}
      onclick={() => busy || dialog.close()}
    >
      Cancel
    </button>
    <button
      class="button large primary delete"
      type="button"
      aria-disabled={busy ? "true" : undefined}
      onclick={confirm}
    >
      <span class:unused={busy}>Permanently delete</span>
      <span class:unused={!busy} aria-hidden={!busy}>Deleting…</span>
    </button>
  </div>
  <p class="problem" role="status">{refusal}</p>
</dialog>

<style>
  /* A transparent edge, so forced colours still draw the box. Centred
     across and set a fifth of the way down, as RebuildConfirm is, so a
     refusal below the buttons never moves them. */
  dialog {
    width: min(var(--dialog-width), calc(100% - 2 * var(--space-16)));
    max-width: none;
    --top: max(var(--space-32), 20vh);
    max-height: calc(100dvh - var(--top) - var(--space-16));
    margin-block: var(--top) auto;
    padding: var(--space-20);
    overflow-y: auto;
    border: 1px solid transparent;
    border-radius: var(--radius-large);
    background: var(--raised);
    box-shadow: var(--shadow-pop);
    color: var(--text-1);
  }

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

  /* Label and value on one line, as the sheet's facts are. */
  .facts {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: var(--space-4) var(--space-16);
  }

  dt {
    color: var(--text-3);
  }

  dd {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .text {
    display: grid;
    gap: var(--space-12);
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

  /* Both labels share one cell, so the button keeps the longer label's
     width and Cancel doesn't move while the deletion waits. */
  .delete {
    display: inline-grid;
    place-items: center;
  }

  .delete > span {
    grid-area: 1 / 1;
  }

  .delete > .unused {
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
