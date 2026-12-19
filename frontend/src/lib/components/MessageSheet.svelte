<script lang="ts">
  import { tick, untrack } from "svelte";
  import NextIcon from "~icons/lucide/chevron-down";
  import PreviousIcon from "~icons/lucide/chevron-up";
  import DownloadIcon from "~icons/lucide/download";
  import HistoryIcon from "~icons/lucide/history";
  import DeleteIcon from "~icons/lucide/trash-2";
  import CloseIcon from "~icons/lucide/x";

  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import type { Message } from "#lib/api.js";
  import DeleteMessage from "#lib/components/DeleteMessage.svelte";
  import MessageView from "#lib/components/MessageView.svelte";
  import Toasts from "#lib/components/Toasts.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { startDownload } from "#lib/download/start.js";
  import { entryName } from "#lib/format/entry.js";
  import { positionParts, positionWords } from "#lib/list/steps.js";
  import {
    downloadOriginal,
    identify,
    loadMessage,
    messageName,
    type LoadedMessage,
  } from "#lib/message/load.js";
  import { problems } from "#lib/problems.svelte.js";
  import { signInPath } from "#lib/session.js";
  import { setModalOpen } from "#lib/toasts/store.svelte.js";

  // A message over the list it was opened from, in a modal sheet on the right
  // edge. Previous and Next, or K and J, step through the list. The list's
  // page owns the address, which says which message is open.

  let {
    id,
    row,
    position,
    canPrevious,
    canNext,
    nextStop = null,
    turning,
    onstep,
    onhistory,
    onclose,
  }: {
    /** The open message, as the address names it. Null keeps it closed. */
    id: string | null;
    /** The open message's row, while the list shows it. */
    row: Message | null;
    /** Its place in the whole list, or null when the list doesn't show it. */
    position: { number: number; total: number } | null;
    canPrevious: boolean;
    canNext: boolean;
    /**
     * Why Next is off, in the list's own words, when the list stops before
     * its end, as search results do.
     */
    nextStop?: string | null;
    /** The list is turning its page for a step past its first or last row. */
    turning: boolean;
    onstep: (direction: 1 | -1) => void;
    onhistory: (id: string) => void;
    /**
     * The sheet has closed. `last` is the message it was last open on, and
     * `deleted` says a deletion removed it, so its row is going.
     */
    onclose: (last: string | null, deleted: boolean) => void;
  } = $props();

  const SUBJECT_ID = "sheet-subject";

  let dialog: HTMLDialogElement;
  let closeButton: HTMLButtonElement;
  let body: HTMLDivElement;
  let confirmation: DeleteMessage | undefined;
  /** The sheet is closing because its message was deleted. */
  let deleted = false;

  /**
   * The message on screen. It stays while the next one loads, so a step on a
   * quick server shows no gap, and while the sheet slides out.
   */
  let shown = $state.raw<LoadedMessage | null>(null);
  /** The message the sheet was last open on, whose row gets focus back. */
  let last: string | null = null;
  /** Said after each step, once the new message is on screen. */
  let announcement = $state("");
  /** The message on screen is changing because of a step. */
  let stepped = false;
  /** Focus is still on Close, where opening put it. */
  let untouched = false;

  // The address decides whether the sheet is open, so Back, a reload, and a
  // pasted address work.
  $effect(() => {
    // A confirmation names the message it opened for, so any change of
    // message ends it, and it closes before the sheet under it does.
    confirmation?.dismiss();
    if (id !== null && !dialog.open) {
      shown = null;
      announcement = "";
      stepped = false;
      dialog.inert = false;
      dialog.removeAttribute("aria-hidden");
      dialog.showModal();
      setModalOpen("sheet", true);
      // The subject takes focus once it has arrived.
      closeButton.focus();
      untouched = true;
    }
    if (id === null && dialog.open) dialog.close();
    if (id !== null) last = id;
  });

  /**
   * The read under way. One runs at a time, so holding J doesn't fill the
   * server's two view workers with messages already passed.
   */
  let reading: { id: string; started: number; stop: AbortController } | null =
    null;
  let abandon: ReturnType<typeof setTimeout> | undefined;
  /**
   * How long a read the sheet has moved past may run before it's stopped.
   * Most end well before. Stopping one costs the server a worker restart, so
   * holding J lets quick ones finish, but a slow one doesn't hold up the
   * message the sheet is on for the 100 s a read may take.
   */
  const ABANDON_AFTER_MS = 1_000;
  /**
   * The sheet has left the message on screen for another. Its body choices,
   * images from the internet, and scroll belong to that view, so coming
   * back to it before the other arrives builds it afresh.
   */
  let left = false;

  $effect(() => follow());

  // Leaving the page with the sheet open fires no close event. It stops the
  // read too, and nothing is read after it.
  let gone = false;
  $effect(() => () => {
    gone = true;
    clearTimeout(abandon);
    reading?.stop.abort();
    setModalOpen("sheet", false);
  });

  /** Brings the body in line with the open message. */
  function follow(): void {
    if (gone) return;
    clearTimeout(abandon);
    if (shown !== null) {
      if (id !== shown.id) left = true;
      else if (left) void show({ ...shown });
    }
    if (reading === null) {
      if (id !== null && id !== shown?.id) void read(id);
    } else if (id === null) {
      // Closing stops the read at once, so opening again doesn't wait on it.
      reading.stop.abort();
    } else if (reading.id !== id) {
      const { started, stop } = reading;
      abandon = setTimeout(
        () => stop.abort(),
        started + ABANDON_AFTER_MS - performance.now(),
      );
    }
  }

  async function read(wanted: string): Promise<void> {
    const stop = new AbortController();
    reading = { id: wanted, started: performance.now(), stop };
    const result = await loadMessage(wanted, stop.signal);
    reading = null;
    clearTimeout(abandon);
    if (gone) return;
    if (!stop.signal.aborted) {
      if (result.kind === "session_ended") {
        await goto(signInPath(page.url));
        return;
      }
      if (wanted === id) {
        await show(result.message);
        return;
      }
    }
    // The sheet moved on, or closed, while this read ran.
    follow();
  }

  async function retry(): Promise<void> {
    const wanted = id;
    if (wanted === null) return;
    const result = await loadMessage(wanted);
    if (result.kind === "session_ended") {
      await goto(signInPath(page.url));
      return;
    }
    if (wanted === id) await show(result.message);
  }

  /** Shows a message in a new view, which starts at its top. */
  async function show(message: LoadedMessage) {
    const opening = shown === null;
    left = false;
    shown = message;
    await tick();
    body.scrollTop = 0;
    const subject = document.getElementById(SUBJECT_ID);
    if (opening) {
      // A screen reader hears what opened, unless the person has moved on.
      if (untouched && document.activeElement === closeButton) {
        subject?.focus();
      }
    } else if (focusLeft()) {
      // What had focus left with the last message, such as Try again, or
      // turned off, as Delete does for a message that is gone.
      (subject ?? closeButton).focus();
    }
    if (stepped) {
      stepped = false;
      announcement = stepWords(message);
    }
  }

  function stepWords(message: LoadedMessage): string {
    const place =
      position === null
        ? "Message"
        : `Message ${positionWords(position.number, position.total)}`;
    if (message.content.kind !== "ok") return place;
    return `${place}: ${messageName(message) ?? "(no subject)"}`;
  }

  const busy = $derived(turning || (id !== null && shown?.id !== id));
  const named = $derived(shown?.content.kind === "ok");

  // A slow step dims the message being left, after a pause so a quick one
  // doesn't flicker. It changes in one step: nothing animates while waiting.
  const DIM_AFTER_MS = 150;
  let slow = $state(false);

  $effect(() => {
    if (!busy) {
      slow = false;
      return;
    }
    const timer = setTimeout(() => (slow = true), DIM_AFTER_MS);
    return () => clearTimeout(timer);
  });

  /** The subject heading has scrolled out of the body's view. */
  let subjectGone = $state(false);

  // Watches the heading of each message shown. Every message starts at its
  // top, with the heading in view.
  $effect(() => {
    if (shown === null) return;
    subjectGone = false;
    const subject = document.getElementById(SUBJECT_ID);
    if (subject === null) return;
    const observer = new IntersectionObserver(
      ([entry]) => {
        subjectGone =
          entry !== undefined &&
          !entry.isIntersecting &&
          entry.rootBounds !== null &&
          entry.boundingClientRect.bottom < entry.rootBounds.top;
      },
      { root: body },
    );
    observer.observe(subject);
    return () => observer.disconnect();
  });

  /**
   * The name the toolbar shows once the heading has gone, as the heading
   * shows it. The dialog is named by the heading, so screen readers skip it.
   */
  const toolbarName = $derived.by(() => {
    if (shown === null || shown.content.kind !== "ok") return null;
    const { parsed } = shown.content.value;
    const name = parsed === null ? messageName(shown) : parsed.subject;
    if (name !== null) return { name, missing: false };
    return {
      name: parsed === null ? "(no name)" : "(no subject)",
      missing: true,
    };
  });

  function step(direction: 1 | -1) {
    if (turning || !(direction === 1 ? canNext : canPrevious)) return;
    stepped = true;
    onstep(direction);
  }

  // Only while focus is in the sheet, and never with a modifier, so they
  // don't take a browser's or a screen reader's own keys (WCAG 2.1.4).
  function keyed(event: KeyboardEvent) {
    if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) {
      return;
    }
    // Not from a dialog over the sheet, such as the deletion's confirmation.
    if (
      event.target instanceof Element &&
      event.target.closest("dialog") !== dialog
    ) {
      return;
    }
    const key = event.key.toLowerCase();
    if (key !== "j" && key !== "k") return;
    event.preventDefault();
    step(key === "j" ? 1 : -1);
  }

  // The message on screen while it's the open one. During a step, the open
  // message's row has what Download original needs.
  const current = $derived(shown?.id === id ? shown : null);
  // History and the original can't be had for a message that isn't in the
  // archive. They stay in place, off, so the toolbar doesn't move.
  const missing = $derived(
    current?.content.kind === "failed" &&
      current.content.reason === "not_found",
  );
  const canDownload = $derived(
    !missing &&
      ((current !== null && current.original !== null) || row !== null),
  );

  // The ID the server gave, from either read or the row, so a deletion names
  // the message as the archive does and not as the address spells it.
  const deletable = $derived(
    current === null || missing
      ? null
      : (current.original?.id ?? row?.id ?? null),
  );

  // While the next message loads, Delete waits for it, because the
  // confirmation must name the message on screen. It stays focusable, so J
  // pressed on it keeps focus in the sheet.
  function confirmDelete() {
    if (busy || current === null || deletable === null) return;
    confirmation?.open(deletable, identify(current, row));
  }

  /**
   * MailArkiv answered that the message is no longer in the archive. Reading
   * it again shows that, with its actions off.
   */
  function deletedElsewhere() {
    void retry();
  }

  // A dialog over the sheet, such as the deletion's confirmation, gives
  // focus back to what opened it. When that has turned off meanwhile, as
  // Delete does once the message is gone, focus moves on to the subject or
  // Close. The check waits for the dialog's own close handler to run.
  function overClosed(event: Event) {
    if (event.target === dialog) return;
    setTimeout(() => {
      if (dialog.open && focusLeft()) {
        (document.getElementById(SUBJECT_ID) ?? closeButton).focus();
      }
    });
  }

  /**
   * Focus is outside the sheet, in a dialog over it that has closed, or on
   * a control that has turned off. The browser moves such focus to the page
   * only later, so each case is checked here.
   */
  function focusLeft(): boolean {
    const focused = document.activeElement;
    if (focused === null || !dialog.contains(focused)) return true;
    const holder = focused.closest("dialog");
    return holder === null || !holder.open || focused.matches(":disabled");
  }

  // A deletion accepted for the message on screen closes the sheet, also when
  // the tab learns of it later by reading the operation, or from another tab.
  // A sheet still loading, or showing that the message is gone, stays open.
  let seen = problems.revision;
  $effect(() => {
    const revision = problems.revision;
    if (revision === seen) return;
    seen = revision;
    untrack(() => {
      if (!dialog.open || deletable === null) return;
      if (!problems.deleted.includes(deletable)) return;
      confirmation?.dismiss();
      deleted = true;
      dialog.close();
    });
  });

  function download() {
    if (current !== null && current.original !== null) {
      downloadOriginal(current);
    } else if (row !== null) {
      void startDownload({
        id: row.id,
        contentHash: row.contentHash,
        fileName: row.subject ?? entryName(row.latest),
      });
    }
  }

  // Escape, Close, Back, and a click on the scrim all end here. The sheet is
  // still on screen as it slides out, so it leaves screen readers and the
  // pointer now. The close event comes as its own task, so Forward may have
  // opened the sheet again first.
  function closed() {
    if (dialog.open) return;
    dialog.inert = true;
    dialog.setAttribute("aria-hidden", "true");
    setModalOpen("sheet", false);
    const removed = deleted;
    deleted = false;
    onclose(last, removed);
  }

  // As on the drawers: the press must start on the scrim too, so selecting
  // text and letting go outside the sheet keeps it open.
  let pressedOnScrim = false;

  function pressed(event: PointerEvent) {
    pressedOnScrim = event.target === dialog;
  }

  function clicked(event: MouseEvent) {
    if (pressedOnScrim && event.target === dialog) dialog.close();
    pressedOnScrim = false;
  }
</script>

<dialog
  bind:this={dialog}
  class="sheet"
  aria-labelledby={named ? SUBJECT_ID : undefined}
  aria-label={named ? undefined : "Message"}
  onclose={closed}
  onclosecapture={overClosed}
  onpointerdown={pressed}
  onclick={clicked}
  onkeydown={keyed}
  onfocusin={(event) => {
    if (event.target !== closeButton) untouched = false;
  }}
>
  <header>
    <!-- At an end the button stays focusable, so focus doesn't fall out of
         the sheet on the last step. -->
    <div class="steps">
      <button
        class="button ghost icon-only"
        type="button"
        aria-label="Previous message"
        aria-keyshortcuts="k"
        aria-disabled={canPrevious ? undefined : "true"}
        title="Previous message (K)"
        onclick={() => step(-1)}
      >
        <PreviousIcon />
      </button>
      <button
        class="button ghost icon-only"
        type="button"
        aria-label="Next message"
        aria-keyshortcuts="j"
        aria-disabled={canNext ? undefined : "true"}
        title={!canNext && nextStop !== null ? nextStop : "Next message (J)"}
        onclick={() => step(1)}
      >
        <NextIcon />
      </button>
    </div>
    {#if position !== null}
      {@const place = positionParts(position.number, position.total)}
      <p class="position">
        <span class="visually-hidden">Message</span>
        {place.number}<span class="of">{" "}{place.of}</span>
      </p>
    {/if}
    {#if subjectGone && toolbarName !== null}
      <p class="title" aria-hidden="true">
        {#if toolbarName.missing}<span class="missing">
            {toolbarName.name}
          </span>{:else}<UntrustedText value={toolbarName.name} full />{/if}
      </p>
    {/if}
    <div class="actions">
      <button
        class="button"
        type="button"
        aria-label="History"
        disabled={missing}
        onclick={() => {
          if (id !== null) onhistory(id);
        }}
      >
        <HistoryIcon class="icon narrow" />
        <span class="label">History</span>
      </button>
      <button
        class="button"
        type="button"
        aria-label="Download original"
        disabled={!canDownload}
        onclick={download}
      >
        <DownloadIcon class="icon narrow" />
        <span class="label">Download original</span>
      </button>
      <button
        class="button"
        type="button"
        aria-label="Delete"
        disabled={!busy && deletable === null}
        aria-disabled={busy ? "true" : undefined}
        onclick={confirmDelete}
      >
        <DeleteIcon class="icon narrow" />
        <span class="label">Delete</span>
      </button>
    </div>
    <button
      bind:this={closeButton}
      class="button ghost icon-only close"
      type="button"
      aria-label="Close"
      onclick={() => dialog.close()}
    >
      <CloseIcon />
    </button>
  </header>

  <!-- Holds the scrolling body and the toasts over its end. -->
  <div class="main">
    <div bind:this={body} class="body" aria-busy={busy}>
      {#if shown !== null}
        <!-- The message being left can't be clicked while the next loads. -->
        <div class="shown" class:stale={busy} class:slow>
          {#key shown}
            <MessageView message={shown} subjectId={SUBJECT_ID} {retry} />
          {/key}
        </div>
      {:else}
        <!-- The subject and the first facts, still, as list skeletons are. -->
        <div class="skeleton" aria-hidden="true">
          <span class="bone subject"></span>
          <span class="facts">
            {#each { length: 3 }, index (index)}
              <span class="fact">
                <span class="bone label"></span><span class="bone value"></span>
              </span>
            {/each}
          </span>
        </div>
      {/if}
    </div>
    <!-- The page's toasts are inert behind this modal, so the sheet has its
         own. -->
    <Toasts place="sheet" />
  </div>

  <p class="visually-hidden" role="status">{announcement}</p>
  <DeleteMessage bind:this={confirmation} ongone={deletedElsewhere} />
</dialog>

<style>
  /* The shell, its motion, and its scrim are global.css's dialog.sheet. Its
     rows hold in every state, so the body doesn't sink as it slides out. */
  dialog {
    grid-template-rows: auto minmax(0, 1fr);
    grid-template-columns: minmax(0, 1fr);
  }

  /* Previous's icon starts on the body's text edge. Close ends where the
     History drawer's Close does, so the two line up when History stacks
     above the sheet. */
  header {
    display: flex;
    align-items: center;
    gap: var(--space-8);
    height: var(--header-height);
    padding: 0 var(--space-12) 0
      calc(var(--space-24) - (var(--control-height) - var(--icon-size)) / 2);
    border-bottom: 1px solid var(--line);
  }

  .steps {
    display: flex;
    gap: var(--space-2);
  }

  /* Gives way only once the title has none left, and then is cut, so Close
     stays on screen however long the number. */
  .position {
    min-width: 0;
    overflow: hidden;
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    font-variant-numeric: tabular-nums;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  /* The subject, once its heading has scrolled away, cut at its end. It
     starts from nothing, so the place keeps its width before this gets any. */
  .title {
    flex: 1 1 0;
    min-width: 0;
    margin-inline-start: var(--space-8);
    overflow: hidden;
    color: var(--text-1);
    font-weight: var(--weight-medium);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .title :global(bdi) {
    white-space: pre;
  }

  .missing {
    color: var(--text-3);
    font-weight: var(--weight-regular);
  }

  .actions {
    display: flex;
    flex: none;
    gap: var(--space-8);
    margin-inline: auto var(--space-4);
  }

  .close {
    flex: none;
  }

  .actions :global(.narrow) {
    display: none;
  }

  .main {
    position: relative;
    display: grid;
    min-height: 0;
  }

  /* --frame-height lets the HTML frame fill the body below the toolbar once
     it's scrolled to. --toast-room is set by the toasts, so their stack never
     hides the end of the message or a focused control in it. */
  .body {
    --frame-height: calc(100dvh - var(--header-height) - 2 * var(--space-24));

    padding: var(--space-24);
    padding-bottom: calc(var(--space-24) + var(--toast-room, 0px));
    overflow-y: auto;
    overscroll-behavior: contain;
    scroll-padding-bottom: var(--toast-room, 0px);
  }

  .stale {
    pointer-events: none;
  }

  .slow {
    opacity: 0.5;
  }

  /* Shown only once the sheet has slid in, so a quick read doesn't flash
     it. With reduced motion there is no slide, so it shows at once. */
  .skeleton {
    display: grid;
    gap: var(--space-16);
    animation: after-slide 0s var(--motion-slide) backwards;
  }

  @keyframes after-slide {
    from {
      visibility: hidden;
    }
  }

  /* The subject's line and the facts' rows, as MessageHeader sets them for
     a processed message, so nothing jumps when it arrives. */
  .bone {
    display: block;
    height: 8px;
    border-radius: var(--radius-small);
    background: var(--fill-2);
  }

  .bone.subject {
    width: 60%;
    height: 12px;
    margin-block: calc((var(--leading-title) - 12px) / 2);
  }

  .facts {
    display: grid;
    gap: var(--space-4);
  }

  .fact {
    display: grid;
    grid-template-columns: 32px minmax(0, 1fr);
    column-gap: var(--space-16);
    align-items: center;
    height: var(--leading-body);
  }

  .bone.value {
    width: 40%;
  }

  /* 16 px gutters, the actions become icons, and the frame leaves part of
     the screen to swipe the sheet on. */
  @media (max-width: 720px) {
    header {
      padding: 0 var(--space-12) 0
        calc(
          var(--space-16) - (var(--control-height-touch) - var(--icon-size)) / 2
        );
    }

    /* The place shows its number alone, so six buttons keep their 8 px gaps
       at 360 px with a seven-digit place, such as "5,000,000". Screen readers
       still hear the total, as global.css's .visually-hidden hides it. */
    .of {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
      white-space: nowrap;
    }

    .actions .button {
      width: var(--control-height-touch);
      padding: 0;
    }

    .actions .label {
      display: none;
    }

    .actions :global(.narrow) {
      display: block;
    }

    .body {
      --frame-height: min(
        100dvh - var(--header-height) - 2 * var(--space-16),
        70dvh
      );

      padding: var(--space-16);
      padding-bottom: calc(var(--space-16) + var(--toast-room, 0px));
    }
  }
</style>
