import { tick } from "svelte";

import { focusAfterDeletion, placeOf, type RowsPage } from "./steps.js";

/**
 * Where focus goes once the message sheet has closed on a message it
 * deleted: the row that takes the message's place when the list refreshes,
 * or the row before it when it was the last. Until then a row near its place
 * holds focus, and a move a person makes meanwhile is kept. Where no row can
 * take its place, the list's heading takes focus. Create it while the page's
 * component starts.
 */
export class DeletionFocus {
  #rows: () => RowsPage | null | undefined;
  #focusRow: (id: string) => boolean;
  #heading: () => HTMLElement | undefined;
  /**
   * The open message's place, kept after the refreshed list drops its row.
   * Null when the rows it opened from can't hold its place, even if the
   * list shows it later, as it does while a search pauses. `open` is false
   * once the sheet has closed, so opening it again starts afresh.
   */
  #seen: { id: string; place: number | null; open: boolean } | null = null;
  #pending: {
    id: string;
    place: number;
    /** What holds focus meanwhile, so a person's own move can be told. */
    holding: Element | null;
  } | null = null;

  /**
   * @param rows The list's rows, undefined while they load, or null where
   * they can't hold the message's place, such as a failed list or search
   * results, which load afresh.
   * @param openId The message open in the sheet.
   * @param focusRow Focuses a message's row, if the page shows it.
   */
  constructor(options: {
    rows: () => RowsPage | null | undefined;
    openId: () => string | null;
    focusRow: (id: string) => boolean;
    heading: () => HTMLElement | undefined;
  }) {
    this.#rows = options.rows;
    this.#focusRow = options.focusRow;
    this.#heading = options.heading;

    // The list refreshes as soon as the deletion is accepted, and can arrive
    // before the sheet has closed, so the place is noted while the row shows.
    $effect(() => {
      const id = options.openId();
      const rows = this.#rows();
      const seen = this.#seen;
      if (id === null) {
        if (seen !== null) seen.open = false;
        return;
      }
      if (rows === undefined) return;
      const place = rows === null ? null : placeOf(rows, id);
      if (seen?.id !== id || !seen.open) {
        this.#seen = { id, place, open: true };
      } else if (seen.place !== null && place !== null) {
        seen.place = place;
      }
    });
  }

  /** The sheet has closed on `id`, which it deleted. */
  closed(id: string | null): void {
    const seen = this.#seen;
    this.#pending =
      id !== null && seen?.id === id && seen.place !== null
        ? { id, place: seen.place, holding: null }
        : null;
    if (this.#pending === null) this.#heading()?.focus();
    else this.#settle(true);
  }

  /** A list has arrived and is about to render. */
  async arrived(): Promise<void> {
    if (this.#pending === null) return;
    await tick();
    this.#settle(false);
  }

  #settle(first: boolean): void {
    const pending = this.#pending;
    if (pending === null) return;
    const focused = document.activeElement;
    if (!first && focused !== document.body && focused !== pending.holding) {
      this.#pending = null;
      return;
    }
    const rows = this.#rows();
    const next =
      rows === undefined
        ? ({ kind: "waiting", hold: null } as const)
        : rows === null
          ? ({ kind: "heading" } as const)
          : focusAfterDeletion(rows, pending.id, pending.place);
    const id =
      next.kind === "row"
        ? next.id
        : next.kind === "waiting"
          ? next.hold
          : null;
    if (id === null || !this.#focusRow(String(id))) this.#heading()?.focus();
    if (next.kind === "waiting") pending.holding = document.activeElement;
    else this.#pending = null;
  }
}
