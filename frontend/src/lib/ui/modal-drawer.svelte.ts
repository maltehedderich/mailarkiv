import { setModalOpen } from "#lib/toasts/store.svelte.js";

type ModalPlace = Parameters<typeof setModalOpen>[0];

/**
 * The modal that opened last in each place. When one drawer leads to another,
 * the first one's close event comes after the second has opened.
 */
const latest = new Map<ModalPlace, ModalDrawer>();

/**
 * Shared modal-drawer lifecycle for right-edge `<dialog>` components
 * (`AddMailboxDrawer`, `MailServerDrawer`, `HistoryDrawer`, `MessageSheet`):
 * `showModal()`, `inert` / `aria-hidden` while sliding out, `setModalOpen`
 * toast-layer coordination, unmount cleanup, and scrim-click guarding.
 */
export class ModalDrawer {
  #dialog: () => HTMLDialogElement | undefined;
  #place: ModalPlace;
  #onOpen?: () => void;
  #onClose: () => void;
  #onScrimClose?: () => void;
  #pressedOnScrim = false;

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
    /** Runs when the user clicks the scrim. Defaults to `dialog.close()`. */
    onScrimClose?: () => void;
    /** Runs on unmount, before the toasts move to the place below. */
    onDestroy?: () => void;
  }) {
    this.#dialog = options.dialog;
    this.#place = options.place;
    this.#onOpen = options.onOpen;
    this.#onClose = options.onClose;
    this.#onScrimClose = options.onScrimClose;

    $effect(() => {
      const dialog = this.#dialog();
      if (dialog === undefined) return;
      const shouldOpen = options.open();
      if (shouldOpen && !dialog.open) {
        this.#onOpen?.();
        dialog.inert = false;
        dialog.removeAttribute("aria-hidden");
        dialog.showModal();
        latest.set(this.#place, this);
        setModalOpen(this.#place, true);
        options.afterOpen?.();
      } else if (!shouldOpen && dialog.open) {
        dialog.close();
      }
    });

    // Leaving the page with the modal open fires no close event.
    $effect(() => () => {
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
    dialog.inert = true;
    dialog.setAttribute("aria-hidden", "true");
    this.#leave();
    this.#onClose();
  };

  /** Guarded scrim click: both pointerdown and click must land on the scrim. */
  readonly onpointerdown = (event: PointerEvent): void => {
    this.#pressedOnScrim = this.#isOnScrim(event);
  };

  readonly onclick = (event: MouseEvent): void => {
    const dialog = this.#dialog();
    if (this.#pressedOnScrim && this.#isOnScrim(event)) {
      if (this.#onScrimClose !== undefined) this.#onScrimClose();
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
