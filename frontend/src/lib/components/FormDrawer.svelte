<script lang="ts">
  import CloseIcon from "~icons/lucide/x";
  import { tick, type Snippet } from "svelte";

  import { ModalDrawer } from "#lib/ui/modal-drawer.svelte.js";
  import { guardForm } from "#lib/ui/unsaved.js";

  import DiscardSource from "./DiscardSource.svelte";
  import Toasts from "./Toasts.svelte";

  // A form for one source, in a drawer over its page or the list. The fields
  // scroll over a pinned Cancel and Save, so a long folder list never takes Save
  // out of view.

  let {
    open,
    title,
    editing = false,
    dirty,
    saving,
    waiting = null,
    start = "input",
    onopen,
    onsubmit,
    onclose,
    children,
    note,
    result,
  }: {
    open: boolean;
    title: string;
    /** The source exists, so closing discards changes and not a source. */
    editing?: boolean;
    dirty: boolean;
    /** Holds the drawer until the save is answered. */
    saving: boolean;
    /**
     * What the form waits for, with Save off meanwhile: the mail server, which
     * a sign-in may take long to hear from, or only the save.
     */
    waiting?: "mail server" | "save" | null;
    /** Selects the field that has focus when the drawer opens. */
    start?: string;
    /** Called before each opening, to fill the fields. */
    onopen: () => void;
    onsubmit: () => void;
    /** Called once the drawer has closed, by whatever means. */
    onclose: () => void;
    children: Snippet;
    /** What to know before pressing Save, above it. */
    note?: Snippet;
    /** What the last attempt ended in, if it didn't succeed. */
    result: Snippet;
  } = $props();

  const id = $props.id();

  /** How long an answer may take before the form says what it waits for. */
  const SLOW_MS = 10_000;
  let slow = $state(false);
  $effect(() => {
    if (waiting === null) return;
    const timer = setTimeout(() => (slow = true), SLOW_MS);
    return () => {
      clearTimeout(timer);
      slow = false;
    };
  });

  let dialog: HTMLDialogElement;
  let discardDialog: DiscardSource;
  let form: HTMLFormElement;
  let body: HTMLDivElement;
  let resultBox: HTMLDivElement;

  // A line above the buttons takes its room from the fields, so the focused one
  // moves up if it would leave the view.
  $effect(() => {
    let height = body.clientHeight;
    const observer = new ResizeObserver(() => {
      const lost = height - body.clientHeight;
      height = body.clientHeight;
      const focused = document.activeElement;
      if (lost <= 0 || focused === null || !form.contains(focused)) return;
      const field = focused.getBoundingClientRect();
      const view = body.getBoundingClientRect();
      if (field.bottom > view.top && field.top < view.bottom + lost)
        focused.scrollIntoView({ block: "nearest" });
    });
    observer.observe(body);
    return () => observer.disconnect();
  });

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
    afterOpen: () => {
      // showModal() would focus Close, the first control.
      void tick().then(() => {
        if (!dialog.open) return;
        const field =
          form.querySelector<HTMLElement>(start) ?? form.querySelector("input");
        field?.focus();
      });
    },
    onClose: () => onclose(),
    guard,
  });

  /** Moves focus to the first field that was refused, so its line is heard. */
  export async function focusRefused() {
    await tick();
    form
      .querySelector<HTMLElement>(
        '[aria-invalid="true"], fieldset[aria-describedby] input',
      )
      ?.focus();
  }

  /** Scrolls to the result, which is after the fields so they never move. */
  export async function showResult() {
    await tick();
    resultBox.scrollIntoView({ block: "nearest" });
  }

  /** Lets the next navigation pass, once the form is saved. */
  export function release() {
    guard.release();
  }
</script>

<dialog
  bind:this={dialog}
  class="drawer"
  aria-labelledby="{id}-title"
  onclose={modal.onclose}
  oncancel={modal.oncancel}
  onpointerdown={modal.onpointerdown}
  onclick={modal.onclick}
>
  <header>
    <h2 id="{id}-title">{title}</h2>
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
      <form
        id="{id}-form"
        bind:this={form}
        aria-labelledby="{id}-title"
        novalidate
        onsubmit={(event) => {
          event.preventDefault();
          // aria-disabled, not disabled, keeps focus on the button while it
          // waits.
          if (waiting === null) onsubmit();
        }}
      >
        {@render children()}
      </form>
      <div class="result" bind:this={resultBox}>{@render result()}</div>
    </div>
    <!-- The page's toasts are inert behind this modal, so the drawer has its
         own. -->
    <Toasts place="drawer" />
  </div>

  <footer>
    <!-- Always there, so a line is announced when it comes, and only that line.
         Above the buttons, where it pushes no field aside. -->
    <div class="note" role="status" aria-atomic="false">
      {@render note?.()}
      {#if slow}
        <p>
          {#if waiting === "mail server"}
            Still waiting for the mail server. MailArkiv gives up after 120
            seconds.
          {:else}
            Still saving. This can take up to 2 minutes.
          {/if}
        </p>
      {/if}
    </div>
    <div class="buttons">
      <button
        class="button large"
        type="button"
        aria-disabled={saving ? "true" : undefined}
        onclick={guard.close}
      >
        Cancel
      </button>
      <button
        class="button large primary swap"
        type="submit"
        form="{id}-form"
        aria-disabled={waiting !== null ? "true" : undefined}
      >
        <span class={{ unused: saving }}>Save</span><span
          class={{ unused: !saving }}
        >
          Saving…
        </span>
      </button>
    </div>
  </footer>
</dialog>

<DiscardSource bind:this={discardDialog} {editing} />

<style>
  dialog {
    grid-template-rows: auto minmax(0, 1fr) auto;
  }

  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-12);
    min-height: var(--header-height);
    padding: var(--space-8) var(--space-12) var(--space-8) var(--space-16);
    border-bottom: 1px solid var(--line);
  }

  h2 {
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
    scroll-padding-block: var(--space-8)
      calc(var(--toast-room, 0px) + var(--space-8));
  }

  form {
    display: grid;
    gap: var(--space-16);
    min-width: 0;
  }

  /* Empty until an attempt fails, and only then apart from the fields. */
  .result:has(:global(p)) {
    margin-top: var(--space-20);
    /* Scrolled into view, it keeps off the footer's line. */
    scroll-margin-bottom: var(--space-16);
  }

  footer {
    display: grid;
    gap: var(--space-12);
    padding: var(--space-12) var(--space-16);
    border-top: 1px solid var(--line);
  }

  .note {
    display: grid;
    gap: var(--space-4);
    color: var(--text-2);
    text-wrap: pretty;
  }

  /* Empty, it takes no gap in the footer. */
  .note:not(:has(:global(p))) {
    position: absolute;
  }

  .buttons {
    display: flex;
    justify-content: flex-end;
    gap: var(--space-8);
  }

  /* On a low screen, such as at 400 % zoom, a pinned footer leaves the fields
     no room, so the whole drawer scrolls. */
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
