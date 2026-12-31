<script lang="ts">
  import { onDestroy, type Snippet } from "svelte";

  import { answerEscape } from "#lib/ui/escape.js";

  // Shared confirmation dialog shell. Cancel comes first and takes focus on
  // open so Enter alone changes nothing. Nobody can close it while busy, and
  // closing restores focus to what opened the dialog unless the caller clears
  // it (for example when navigating away or moving focus to a heading).

  let {
    busy = false,
    top = false,
    label,
    describedBy,
    cancelLabel = "Cancel",
    problem,
    problemWaiting = false,
    problemId,
    title,
    children,
    action,
  }: {
    busy?: boolean;
    /** Sit a fifth of the way down so a failure line grows downward. */
    top?: boolean;
    /** Explicit accessible name when the heading holds formatted untrusted text. */
    label?: string;
    /** Custom aria-describedby IDs. Defaults to the dialog's body container. */
    describedBy?: string;
    cancelLabel?: string;
    /** When defined (even empty), renders a live status line below the buttons. */
    problem?: string;
    problemWaiting?: boolean;
    problemId?: string;
    title: Snippet;
    children: Snippet;
    action: Snippet;
  } = $props();

  const dom = $props.id();
  let dialog: HTMLDialogElement;
  let cancelButton: HTMLButtonElement;
  let opener: HTMLElement | null = null;
  let stopEscape: (() => void) | undefined;
  /** What had focus as the browser asked to close the dialog. */
  let focused: Element | null = null;
  /** The caller closes it, which it may do while busy. */
  let closing = false;

  export function open() {
    if (dialog.open) return;
    opener =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    closing = false;
    dialog.showModal();
    stopEscape?.();
    stopEscape = answerEscape(dialog, cancel);
    cancelButton.focus();
  }

  function cancel() {
    if (!busy) dialog.close();
  }

  export function close(options?: { restoreFocus?: boolean }) {
    if (options?.restoreFocus === false) opener = null;
    closing = true;
    if (dialog.open) dialog.close();
  }

  /** Drops the saved opener without closing (for example before navigation). */
  export function clearOpener() {
    opener = null;
  }

  function closed() {
    if (dialog.open) return;
    // The browser may close it without asking, for a close request that isn't
    // Escape.
    if (busy && !closing) {
      dialog.showModal();
      if (focused instanceof HTMLElement) focused.focus();
      return;
    }
    stopEscape?.();
    if (opener?.isConnected && !opener.closest("[inert]")) opener.focus();
    opener = null;
  }

  function cancelled(event: Event) {
    focused = document.activeElement;
    if (busy) event.preventDefault();
  }

  onDestroy(() => stopEscape?.());
</script>

<dialog
  bind:this={dialog}
  class={["confirm", { top }]}
  aria-label={label}
  aria-labelledby={label === undefined ? `${dom}-title` : undefined}
  aria-describedby={describedBy ?? `${dom}-text`}
  onclose={closed}
  oncancel={cancelled}
>
  <h2 id={label === undefined ? `${dom}-title` : undefined}>
    {@render title()}
  </h2>
  {#if describedBy !== undefined}
    {@render children()}
  {:else}
    <div id="{dom}-text" class="confirm-body">
      {@render children()}
    </div>
  {/if}
  <div class="buttons">
    <button
      bind:this={cancelButton}
      class="button large"
      type="button"
      aria-disabled={busy ? "true" : undefined}
      onclick={cancel}
    >
      {cancelLabel}
    </button>
    {@render action()}
  </div>
  {#if problem !== undefined}
    <p
      id={problemId}
      class={["problem", { waiting: problemWaiting }]}
      role="status"
    >
      {problem}
    </p>
  {/if}
</dialog>
