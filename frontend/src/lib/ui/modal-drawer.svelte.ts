import { afterNavigate } from "$app/navigation";

import { setModalOpen } from "#lib/toasts/store.svelte.js";

import { answerEscape } from "./escape.js";

type ModalPlace = Parameters<typeof setModalOpen>[0];

/**
 * The modal that opened last in each place. When one drawer leads to another,
 * the first one's close event comes after the second has opened.
 */
const latest = new Map<ModalPlace, ModalDrawer>();

interface ModalGuard {
  /** Closes the modal, or asks first, or doesn't. */
  close: () => void;
  /** The modal mustn't close by itself now. */
  holds: () => boolean;
}

/**
 * Shared modal-drawer lifecycle for right-edge `<dialog>` components
 * (`AddMailboxDrawer`, `FormDrawer`, `HistoryDrawer`, `MessageSheet`):
 * `showModal()`, `inert` / `aria-hidden` while sliding out, `setModalOpen`
 * toast-layer coordination, unmount cleanup, scrim-click guarding, and a guard
 * that decides about every way to close it.
 */
export class ModalDrawer {
  #dialog: () => HTMLDialogElement | undefined;
  #place: ModalPlace;
  #onOpen?: () => void;
  #open: () => boolean;
  #onClose: () => void;
  #guard?: ModalGuard;
  #stopEscape?: () => void;
  /** What had focus as the browser asked to close the modal. */
  #focused: Element | null = null;
  #pressedOnScrim = false;
  #navigations = $state(0);

  constructor(options: {
    dialog: () => HTMLDialogElement | undefined;
    place: ModalPlace;
    open: () => boolean;
    /** Runs right before `showModal()` when transitioning from closed to open. */
    onOpen?: () => void;
    /** Runs right after `showModal()` when transitioning from closed to open. */
    afterOpen?: () => void;
    /** Runs after the dialog closes (ignoring stale close events after reopen). */
    onClose: () => void;
    /** Decides about closing. Without one, nothing keeps the modal open. */
    guard?: ModalGuard;
    /** Runs on unmount, before the toasts move to the place below. */
    onDestroy?: () => void;
  }) {
    this.#dialog = options.dialog;
    this.#place = options.place;
    this.#onOpen = options.onOpen;
    this.#open = options.open;
    this.#onClose = options.onClose;
    this.#guard = options.guard;

    // The modal can be asked for again while its close is still leaving its
    // address. That cancels the leaving, so the address never changes, and only
    // the end of the navigation tells that the modal must open again.
    afterNavigate(() => {
      this.#navigations += 1;
    });

    $effect(() => {
      void this.#navigations;
      const dialog = this.#dialog();
      if (dialog === undefined) return;
      const shouldOpen = options.open();
      if (shouldOpen && !dialog.open) {
        this.#onOpen?.();
        dialog.inert = false;
        dialog.removeAttribute("aria-hidden");
        dialog.showModal();
        this.#stopEscape?.();
        this.#stopEscape =
          options.guard && answerEscape(dialog, options.guard.close);
        latest.set(this.#place, this);
        setModalOpen(this.#place, true);
        options.afterOpen?.();
      } else if (!shouldOpen && dialog.open) {
        dialog.close();
      }
    });

    // Leaving the page with the modal open fires no close event.
    $effect(() => () => {
      this.#stopEscape?.();
      options.onDestroy?.();
      this.#leave();
    });
  }

  /** Gives the place up, unless another modal has taken it since. */
  #leave(): void {
    if (latest.get(this.#place) !== this) return;
    latest.delete(this.#place);
    setModalOpen(this.#place, false);
  }

  /**
   * Handles `<dialog onclose>`. The modal stays visible while it slides out,
   * so it leaves screen readers and the pointer immediately. A stale close
   * event after Forward reopens the modal is ignored.
   */
  readonly onclose = (): void => {
    const dialog = this.#dialog();
    if (dialog === undefined || dialog.open) return;
    // The browser closed it without asking the guard, so it opens again as it
    // was, and the guard decides.
    if (this.#open() && this.#guard?.holds()) {
      dialog.showModal();
      if (this.#focused instanceof HTMLElement) this.#focused.focus();
      this.#guard.close();
      return;
    }
    this.#stopEscape?.();
    dialog.inert = true;
    dialog.setAttribute("aria-hidden", "true");
    this.#leave();
    this.#onClose();
  };

  /**
   * Handles `<dialog oncancel>` of a guarded modal, for a close request that
   * isn't Escape, such as Android's back gesture. One that the page may not
   * stop closes the modal, and `onclose` goes on from there.
   */
  readonly oncancel = (event: Event): void => {
    this.#focused = document.activeElement;
    if (this.#guard === undefined || !event.cancelable) return;
    event.preventDefault();
    this.#guard.close();
  };

  /** Guarded scrim click: both pointerdown and click must land on the scrim. */
  readonly onpointerdown = (event: PointerEvent): void => {
    this.#pressedOnScrim = this.#isOnScrim(event);
  };

  readonly onclick = (event: MouseEvent): void => {
    const dialog = this.#dialog();
    if (this.#pressedOnScrim && this.#isOnScrim(event)) {
      if (this.#guard !== undefined) this.#guard.close();
      else dialog?.close();
    }
    this.#pressedOnScrim = false;
  };

  #isOnScrim(event: MouseEvent): boolean {
    const dialog = this.#dialog();
    if (dialog === undefined || event.target !== dialog) return false;
    const bounds = dialog.getBoundingClientRect();
    return (
      event.clientX < bounds.left ||
      event.clientX > bounds.right ||
      event.clientY < bounds.top ||
      event.clientY > bounds.bottom
    );
  }
}
