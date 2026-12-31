<script lang="ts">
  import CloseIcon from "~icons/lucide/x";
  import { tick, type Snippet } from "svelte";

  import type { SignInKind } from "#lib/api.js";
  import type { FormOutcome as Outcome } from "#lib/sources/form.js";
  import { ModalDrawer } from "#lib/ui/modal-drawer.svelte.js";
  import { guardForm } from "#lib/ui/unsaved.js";

  import DiscardSource from "./DiscardSource.svelte";
  import FormOutcome from "./FormOutcome.svelte";
  import Toasts from "./Toasts.svelte";

  // The frame of a form that adds a mailbox in steps, over the Sources list:
  // its title, the outcome of the last attempt, and the buttons under it. A
  // drawer, not a page, keeps the list in view, and a long folder list scrolls
  // under a pinned Save.

  let {
    id,
    open,
    kind,
    step = null,
    title,
    dirty,
    saving,
    outcome,
    action,
    signIn = "password",
    editing = false,
    added = null,
    onopen,
    onclose,
    children,
    note,
    submit,
  }: {
    /** Starts the element IDs. The title's is `{id}-title`. */
    id: string;
    open: boolean;
    /** What the drawer does, small, over the step's title. */
    kind: string;
    /** Such as "Step 1 of 2", or null for a step outside the count. */
    step?: string | null;
    title: string;
    dirty: boolean;
    /** Only a save holds the drawer, because nothing else changes anything. */
    saving: boolean;
    outcome: Outcome | null;
    /** The button that `outcome` came from, such as Connect. */
    action: string;
    signIn?: SignInKind;
    /** The step changes something that is saved already, not a new source. */
    editing?: boolean;
    /** The mailbox this opening saved last, which closing leaves as it is. */
    added?: string | null;
    /** Called before each opening, which starts empty. */
    onopen: () => void;
    /** Called once the drawer has closed by Escape, Close, Cancel, or Back. */
    onclose: () => void;
    children: Snippet;
    /** What to know before pressing the step's button, above it. */
    note?: Snippet;
    /** The step's buttons, after the one that closes. */
    submit: Snippet;
  } = $props();

  let dialog: HTMLDialogElement;
  let discardDialog: DiscardSource;
  let heading: HTMLHeadingElement;
  let body: HTMLDivElement;
  let outcomeBox: HTMLDivElement;

  const guard = guardForm({
    dialog: () => dialog,
    dirty: () => dirty,
    saving: () => saving,
    ask: (discard) => discardDialog.open(discard),
  });

  // The address decides whether the drawer is open, so Back and a direct
  // address work.
  const modal = new ModalDrawer({
    dialog: () => dialog,
    place: "drawer",
    open: () => open,
    onOpen: () => {
      guard.hold();
      onopen();
    },
    // showModal() would focus Close, the first control.
    afterOpen: () => void startStep(),
    onClose: () => onclose(),
    onScrimClose: guard.close,
  });

  /** Where a step's focus starts, other than on its title. */
  const FOCUS = {
    field: "form input",
    "user name": 'form input[autocomplete="username"]',
  };

  /**
   * Shows a step from its top, with focus on its first field or its user name,
   * or on its title where it has no such field or the title is asked for.
   */
  export async function startStep(
    focus: keyof typeof FOCUS | "title" = "field",
  ) {
    await tick();
    if (!dialog.open) return;
    // On a low screen the drawer scrolls instead of its body.
    body.scrollTop = 0;
    dialog.scrollTop = 0;
    const field =
      focus === "title" ? null : body.querySelector<HTMLElement>(FOCUS[focus]);
    (field ?? heading).focus();
  }

  /** Moves focus to the first field that was refused, so its line is heard. */
  export async function focusRefused() {
    await tick();
    body
      .querySelector<HTMLElement>(
        '[aria-invalid="true"], fieldset[aria-describedby] input',
      )
      ?.focus();
  }

  /** Scrolls to the outcome, which is after the fields so they never move. */
  export async function showOutcome() {
    await tick();
    outcomeBox.scrollIntoView({ block: "nearest" });
  }

  /** Lets the next navigation pass, once the source is saved. */
  export function release() {
    guard.release();
  }
</script>

<dialog
  bind:this={dialog}
  class="drawer"
  aria-labelledby="{id}-kind {id}-title"
  onclose={modal.onclose}
  oncancel={guard.oncancel}
  onpointerdown={modal.onpointerdown}
  onclick={modal.onclick}
>
  <header>
    <div class="titles">
      <p id="{id}-kind" class="kind">
        <span>{kind}</span>
        {#if step !== null}
          <span class="steps">{step}</span>
        {/if}
      </p>
      <h2 id="{id}-title" bind:this={heading} tabindex="-1">{title}</h2>
    </div>
    <button
      class="button ghost icon-only"
      type="button"
      aria-label="Close"
      aria-disabled={saving ? "true" : undefined}
      onclick={guard.close}
    >
      <CloseIcon />
    </button>
  </header>

  <div class="main">
    <div class="body" bind:this={body}>
      {@render children()}
      <div class="result" bind:this={outcomeBox}>
        <FormOutcome {outcome} {action} {signIn} ending="Nothing was saved." />
      </div>
    </div>
    <!-- The page's toasts are inert behind this modal, so the drawer has its
         own. -->
    <Toasts place="drawer" />
  </div>

  <footer>
    {@render note?.()}
    <div class="buttons">
      <button
        class="button large"
        type="button"
        aria-disabled={saving ? "true" : undefined}
        onclick={guard.close}
      >
        {added === null ? "Cancel" : "Close"}
      </button>
      {@render submit()}
    </div>
  </footer>
</dialog>

<DiscardSource bind:this={discardDialog} {editing} {added} />

<style>
  dialog {
    grid-template-rows: auto minmax(0, 1fr) auto;
  }

  /* What the drawer does, small, over the step it's on, as the history
     drawer names what it shows over which message. */
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-12);
    min-height: var(--header-height);
    padding: var(--space-8) var(--space-12) var(--space-8) var(--space-16);
    border-bottom: 1px solid var(--line);
  }

  .titles {
    display: grid;
    min-width: 0;
  }

  .kind {
    color: var(--text-3);
    font-size: var(--size-label);
    font-weight: var(--weight-medium);
    line-height: var(--leading-label);
  }

  .steps {
    font-variant-numeric: tabular-nums;
  }

  /* Empty alt text, so screen readers don't say the dot. */
  .steps::before {
    content: "·" / "";
    margin-right: var(--space-4);
  }

  /* Its focus ring would cut through the small line above it, so it goes
     inside, with room for it beside the words. */
  h2 {
    margin-inline: calc(-1 * var(--space-4));
    padding-inline: var(--space-4);
    outline-offset: -2px;
    font-size: var(--size-section);
    font-weight: var(--weight-strong);
    letter-spacing: var(--tracking-section);
  }

  /* Holds the scrolling body and the toasts over its end. */
  .main {
    position: relative;
    display: grid;
    min-height: 0;
  }

  /* --toast-room is set by the toasts, so their stack never hides the end of
     the form or a focused control in it. */
  .body {
    padding: var(--space-16);
    padding-bottom: calc(var(--space-16) + var(--toast-room, 0px));
    overflow-y: auto;
    overscroll-behavior: contain;
    scroll-padding-bottom: var(--toast-room, 0px);
  }

  .body > :global(form) {
    display: grid;
    gap: var(--space-16);
    min-width: 0;
  }

  .body :global(.intro) {
    color: var(--text-3);
    text-wrap: pretty;
  }

  /* What an earlier step settled, with a button that goes back to it. */
  .body :global(.settled) {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-8) var(--space-12);
    min-width: 0;
    padding-bottom: var(--space-16);
    border-bottom: 1px solid var(--line);
  }

  .body :global(.settled p) {
    flex: 1 1 0;
    min-width: 12em;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }

  /* Below a line, or a checkbox here would look like one more folder. */
  .body :global(.apart) {
    display: grid;
    gap: var(--space-16);
    min-width: 0;
    padding-top: var(--space-16);
    border-top: 1px solid var(--line);
  }

  /* Empty until an attempt fails, and only then apart from the fields. */
  .result:has(:global(p)) {
    margin-top: var(--space-20);
  }

  footer {
    display: grid;
    gap: var(--space-12);
    padding: var(--space-12) var(--space-16);
    border-top: 1px solid var(--line);
  }

  .buttons {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: var(--space-8);
  }

  /* On a low screen, such as at 400 % zoom, a pinned footer with a warning
     leaves the fields no room, so the whole drawer scrolls. */
  @media (max-height: 480px) {
    dialog {
      grid-template-rows: auto 1fr auto;
      overscroll-behavior: contain;
    }

    .main {
      min-height: auto;
    }

    .body {
      overflow-y: visible;
    }
  }
</style>
