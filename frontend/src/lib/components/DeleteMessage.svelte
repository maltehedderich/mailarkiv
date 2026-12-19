<script lang="ts">
  import { deletionText } from "#lib/deletion/words.js";
  import { entryName } from "#lib/format/entry.js";
  import { formatSize } from "#lib/format/size.js";
  import { formatTime } from "#lib/format/time.js";
  import type { Identity } from "#lib/message/load.js";
  import {
    DELETION_REFUSED,
    DELETION_WAITING,
    problems,
    startDeletion,
  } from "#lib/problems.svelte.js";

  import Facts from "./Facts.svelte";
  import FileName from "./FileName.svelte";
  import FullAddress from "./FullAddress.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Asks before deleting the message the sheet shows, naming it with what
  // could be read, as the sheet's own facts do. Cancel comes first and takes
  // focus, so Enter alone deletes nothing. The message ID is fixed when it
  // opens, so a step or a late load can't change what it deletes.

  let {
    ongone,
  }: {
    /**
     * MailArkiv answered that the message is no longer in the archive.
     * Called once, while the dialog still shows why.
     */
    ongone?: () => void;
  } = $props();

  const dom = $props.id();
  const [deletes, remains] = deletionText(1, "download");
  let dialog: HTMLDialogElement;
  let cancelButton: HTMLButtonElement;
  let opener: HTMLElement | null = null;
  let target = $state.raw<{ id: number; identity: Identity } | null>(null);
  let busy = $state(false);
  let refusal = $state("");
  /** The message is no longer in the archive, so there's nothing to delete. */
  let gone = $state(false);

  // The tab runs one deletion or retry at a time. This dialog's own deletion
  // holds it too while it waits, which `busy` covers.
  const occupied = $derived(problems.busy && !busy);
  // Off but focusable, so focus stays on the button while it can't act.
  const off = $derived(busy || occupied || gone);
  // Says why Permanently delete is off from the start, and goes when the
  // other operation ends. Nothing was tried, so it isn't a refusal.
  const waiting = $derived(occupied && refusal === "");

  export function open(id: number, identity: Identity) {
    opener =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    target = { id, identity };
    busy = false;
    refusal = "";
    gone = false;
    dialog.showModal();
    cancelButton.focus();
  }

  /** The message it names is no longer the one shown. Nothing is sent. */
  export function dismiss() {
    if (dialog.open) dialog.close();
  }

  function closed() {
    if (opener?.isConnected && !opener.closest("[inert]")) opener.focus();
    opener = null;
  }

  // Escape would leave a deletion running with nothing on screen to show it.
  function cancelled(event: Event) {
    if (busy) event.preventDefault();
  }

  /** What the deletion's notification names the message by. */
  function nameOf(identity: Identity): string | null {
    if (identity.parsed) return identity.subject;
    return identity.entry === null ? null : entryName(identity.entry);
  }

  async function confirm() {
    if (off || target === null) return;
    busy = true;
    refusal = "";
    const outcome = await startDeletion(target.id, nameOf(target.identity));
    busy = false;
    if (outcome.kind === "refused") {
      // Only a confirmed refusal shows here, as Couldn't delete with its
      // reason.
      refusal = outcome.reason;
      if (outcome.reason === DELETION_REFUSED.stale) {
        gone = true;
        ongone?.();
      }
      return;
    }
    // Accepted closes the sheet too. An unknown outcome is followed in a
    // toast, so nothing here can claim it.
    dismiss();
  }

  const shown = $derived(target?.identity ?? null);
</script>

{#snippet pair(first: string, second: string)}<span class="pair">
    <span class="first"><UntrustedText value={first} full /></span><span
      class="second"
    >
      <UntrustedText value={second} full />
    </span>
  </span>{/snippet}

<!-- The description names the message, so a screen reader hears which one
     before the consequences. -->
<dialog
  bind:this={dialog}
  aria-labelledby="{dom}-title"
  aria-describedby="{dom}-facts {dom}-text {dom}-problem"
  onclose={closed}
  oncancel={cancelled}
>
  <h2 id="{dom}-title">Permanently delete this message?</h2>
  {#if shown !== null}
    <div id="{dom}-facts">
      <Facts fit>
        {#if shown.parsed}
          <div>
            <dt>Subject</dt>
            <dd>
              {#if shown.subject === null}<span class="missing">
                  (no subject)
                </span>{:else}<span class="value">
                  <UntrustedText value={shown.subject} full />
                </span>{/if}
            </dd>
          </div>
        {:else if shown.entry !== null}
          {@const entry = shown.entry}
          <!-- Labelled as the message's history labels where it came from. -->
          <div>
            <dt>
              {entry.sourceType === "imap_collection"
                ? "Collected from"
                : "Imported from"}
            </dt>
            <dd>
              {#if entry.sourceType === "manual_import"}<span class="value">
                  <FileName name={entry.fileName} full />
                </span>{:else if entry.sourceType === "imap_collection"}{@render pair(
                  entry.source.name,
                  entry.folder,
                )}{:else}{@render pair(entry.sourceLabel, entry.entryPath)}{/if}
            </dd>
          </div>
        {/if}
        {#if shown.parsed || shown.sender !== null}
          {@const sender = shown.sender}
          <!-- Whole, as the sheet shows it. The label already says From, so
               the address isn't spoken with a second one. -->
          <div>
            <dt>From</dt>
            <dd>
              {#if sender === null || (sender.name === null && sender.address === null)}<span
                  class="missing"
                >
                  (no sender)
                </span>{:else}<span class="sender">
                  <FullAddress
                    name={sender.name}
                    address={sender.address}
                  />{#if sender.more > 0}<span class="more">
                      and {sender.more.toLocaleString("en")} more
                    </span>{/if}
                </span>{/if}
            </dd>
          </div>
        {/if}
        {#if shown.date !== null}
          <div>
            <dt>{shown.dateIsArchiveTime ? "Archived" : "Date"}</dt>
            <dd>
              <time class="value" datetime={shown.date}>
                {formatTime(shown.date)}
              </time>
            </dd>
          </div>
        {/if}
        {#if shown.size !== null}
          <div>
            <dt>Size</dt>
            <dd>{formatSize(shown.size)}</dd>
          </div>
        {/if}
      </Facts>
    </div>
  {/if}
  <div id="{dom}-text" class="text">
    <p>{deletes}</p>
    <p>{remains}</p>
  </div>
  <div class="buttons">
    <!-- Once the message is gone, closing is the only step left. -->
    <button
      bind:this={cancelButton}
      class="button large"
      type="button"
      aria-disabled={busy ? "true" : undefined}
      onclick={() => busy || dialog.close()}
    >
      {gone ? "Close" : "Cancel"}
    </button>
    <button
      class="button large primary delete"
      type="button"
      aria-disabled={off ? "true" : undefined}
      onclick={confirm}
    >
      <span class:unused={busy}>Permanently delete</span>
      <span class:unused={!busy} aria-hidden={!busy}>Deleting…</span>
    </button>
  </div>
  <p id="{dom}-problem" class="problem" class:waiting role="status">
    {waiting ? DELETION_WAITING : refusal}
  </p>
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

  /* The message's facts make this dialog taller than other confirmations.
     On a short screen a fifth of the way down left a long subject's Cancel,
     which has focus, below the fold at 360 by 640. */
  @media (max-height: 720px) {
    dialog {
      --top: var(--space-32);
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

  /* As the sheet's facts: values at body size beside labels at label size,
     each label on its value's first line. */
  div:has(> dt) {
    align-items: baseline;
  }

  dd {
    font-size: var(--size-body);
    line-height: var(--leading-body);
    overflow-wrap: anywhere;
  }

  .value {
    color: var(--text-1);
  }

  .pair,
  .sender {
    display: flex;
    flex-wrap: wrap;
    column-gap: var(--space-6);
    min-width: 0;
  }

  /* As a row's entry name: weight and colour, which the names can't fake,
     mark where the source name or label ends. */
  .first {
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  .second {
    color: var(--text-2);
  }

  .missing,
  .more {
    color: var(--text-3);
    font-weight: var(--weight-regular);
  }

  .text {
    display: grid;
    gap: var(--space-12);
  }

  p {
    color: var(--text-2);
    text-wrap: pretty;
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

  .problem.waiting {
    color: var(--text-2);
  }

  /* The status stays in the page so a refusal is announced. Empty, it still
     takes a gap, which the padding gives back so the dialog's edges are even. */
  dialog:has(.problem:empty) {
    padding-bottom: calc(var(--space-20) - var(--space-12));
  }
</style>
