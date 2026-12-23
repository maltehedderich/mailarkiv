import { untrack } from "svelte";

import { afterNavigate, beforeNavigate, goto } from "$app/navigation";
import { navigating, page } from "$app/state";

import type { Message } from "#lib/api.js";
import { historyHref } from "#lib/history.js";

import { sheetHref } from "./pages.js";
import {
  placeOf,
  stepFrom,
  stopsShort,
  turnEnd,
  type ListRows,
  type PageTurn,
} from "./steps.js";

/** A step past the first or last row of a page, while the page turns. */
interface Turn extends PageTurn {
  /** The message the sheet stays open on until the turn ends. */
  from: string;
  number: number;
  total: number;
  /**
   * `turning` while the list's address changes, `loading` while the page's
   * rows load, and `opening` while the sheet's address is pushed on it.
   */
  phase: "turning" | "loading" | "opening";
}

/**
 * Whether the tab is on the sheet's own history entry. The sheet opens before
 * its address lands, and until then the entry is still the list's: replacing
 * it would make closing the sheet leave the list. Read from the browser,
 * because after Forward `page.url` is behind it until the navigation lands.
 */
function onSheetEntry(): boolean {
  return new URL(location.href).searchParams.has("open");
}

/**
 * The message sheet over a list page: which message is open, where Previous
 * and Next go, and the history entries they make. Opening pushes an entry, a
 * step replaces it, and closing goes back to the list, so Back always closes
 * the sheet. Create it while the page's component starts.
 */
export class ListSheet {
  #rows: () => ListRows;
  #turnTo: (page: number) => string;
  #turn = $state.raw<Turn | null>(null);
  /** The sheet's entry sits on the list's own, so going back closes it. */
  #pushed = false;
  /** History in the sheet added the drawer's entry. */
  #historyPushed = false;

  /**
   * @param rows The rows the list shows now.
   * @param turnTo Shows another page of the list, and gives the list's
   * address for it. A search turns in the page's state, so its address stays.
   */
  constructor({
    rows,
    turnTo,
  }: {
    rows: () => ListRows;
    turnTo: (page: number) => string;
  }) {
    this.#rows = rows;
    this.#turnTo = turnTo;

    // Back during a turn leaves the sheet's entry behind, so the turn ends.
    beforeNavigate(({ type }) => {
      if (type === "popstate") this.#turn = null;
    });

    afterNavigate((navigation) => {
      const { from, to, type } = navigation;
      if (to === null) return;
      if (!to.url.searchParams.has("open")) {
        this.#pushed = false;
        this.#historyPushed = false;
        return;
      }
      // A tab's first navigation has a `from` whose url is null, though its
      // type says otherwise. A throw here stops SvelteKit starting its
      // router, and then Back and links don't work in the tab.
      const fromUrl = (from?.url as URL | null | undefined) ?? null;
      const sameList = fromUrl !== null && fromUrl.pathname === to.url.pathname;
      // The new address is in the entry after the old one, so going back
      // returns to it. The gotos here that replace an entry never open the
      // sheet or a history over it.
      const added =
        type === "link" ||
        type === "goto" ||
        (navigation.type === "popstate" && navigation.delta > 0);
      // History over the sheet, by its button, a link, or Forward onto the
      // drawer's entry.
      if (!to.url.searchParams.has("message")) {
        this.#historyPushed = false;
      } else if (
        sameList &&
        fromUrl.searchParams.has("open") &&
        !fromUrl.searchParams.has("message")
      ) {
        this.#historyPushed = added;
      }
      // A step, or a history over the sheet, keeps the entry the sheet had.
      if (sameList && fromUrl.searchParams.has("open")) return;
      // A reload, or an address from elsewhere, may have no list entry
      // before it, so closing then replaces the address instead.
      this.#pushed = sameList && added;
    });

    $effect(() => this.#finishTurn());

    // The open message's row scrolls into view behind the sheet, so the list
    // shows where the reader is.
    $effect(() => {
      const id = this.openId;
      if (id === null || this.#rows().kind !== "rows") return;
      untrack(() =>
        document
          .getElementById(`history-${id}`)
          ?.closest("li")
          ?.scrollIntoView({ block: "nearest" }),
      );
    });
  }

  /**
   * The list's address, or the one a navigation within the list is going
   * to, so a click or a step shows in the sheet and the row mark at once.
   */
  readonly address = $derived.by(() => {
    const to = navigating.to?.url;
    return to !== undefined && to.pathname === page.url.pathname
      ? to
      : page.url;
  });

  /** The open message, or the one a page turn steps from. */
  readonly openId: string | null = $derived(
    this.address.searchParams.get("open") ?? this.#turn?.from ?? null,
  );

  get turning(): boolean {
    return this.#turn !== null;
  }

  /** The open message's row, while the list shows it. */
  readonly row: Message | null = $derived.by(() => {
    const rows = this.#rows();
    const id = this.openId;
    if (rows.kind !== "rows" || id === null) return null;
    return rows.items.find((message) => String(message.id) === id) ?? null;
  });

  /** The open message's place in the whole list, and the list's total. */
  readonly position: { number: number; total: number } | null = $derived.by(
    () => {
      if (this.#turn !== null) {
        return { number: this.#turn.number, total: this.#turn.total };
      }
      const rows = this.#rows();
      const id = this.openId;
      if (rows.kind !== "rows" || id === null) return null;
      const number = placeOf(rows, id);
      return number === null ? null : { number, total: rows.total };
    },
  );

  readonly can: { previous: boolean; next: boolean } = $derived.by(() => {
    const turn = this.#turn;
    if (turn !== null) {
      return { previous: turn.number > 1, next: turn.number < turn.total };
    }
    const rows = this.#rows();
    const id = this.openId;
    if (rows.kind !== "rows" || id === null) {
      return { previous: false, next: false };
    }
    return {
      previous: stepFrom(rows, id, -1) !== null,
      next: stepFrom(rows, id, 1) !== null,
    };
  });

  /**
   * How many messages the list can show, when Next is off only because the
   * open message is the last of them.
   */
  readonly reach: number | null = $derived.by(() => {
    const rows = this.#rows();
    const id = this.openId;
    if (this.#turn !== null || rows.kind !== "rows" || id === null) {
      return null;
    }
    return stopsShort(rows, id);
  });

  async step(direction: 1 | -1): Promise<void> {
    const rows = this.#rows();
    const id = this.openId;
    if (this.#turn !== null || rows.kind !== "rows" || id === null) return;
    const step = stepFrom(rows, id, direction);
    if (step === null) return;
    if (step.kind === "row") {
      await goto(sheetHref(this.address, String(step.id)), {
        replace: onSheetEntry(),
        reset: false,
      });
      return;
    }
    // The sheet's entry becomes the list at its new page, and the sheet's
    // own is pushed on it once the page's rows arrive. Back from the sheet
    // then shows the page the reader ended on.
    const turn: Turn = {
      source: rows.source,
      from: id,
      page: step.page,
      edge: step.edge,
      number: step.number,
      total: rows.total,
      phase: "turning",
    };
    this.#turn = turn;
    await goto(this.#turnTo(step.page), { replace: true, reset: false });
    if (this.#turn === turn) this.#turn = { ...turn, phase: "loading" };
  }

  #finishTurn(): void {
    const turn = this.#turn;
    if (turn === null || turn.phase !== "loading") return;
    const end = turnEnd(this.#rows(), turn);
    if (end.kind === "loading") return;
    const opening: Turn = { ...turn, phase: "opening" };
    this.#turn = opening;
    void untrack(async () => {
      const id = end.kind === "row" ? String(end.id) : turn.from;
      await goto(sheetHref(page.url, id), { reset: false });
      if (this.#turn === opening) this.#turn = null;
    });
  }

  /**
   * Leaves the sheet's address after the sheet has closed. Back has already
   * left it, and a turn has replaced it. A turn whose address hasn't changed
   * yet is called off, so the list stays on the page the sheet was over,
   * with the row it was open on.
   */
  async close(): Promise<void> {
    const url = this.#turn?.phase === "turning" ? page.url : this.address;
    this.#turn = null;
    if (!url.searchParams.has("open")) return;
    if (this.#pushed) {
      this.#pushed = false;
      history.back();
      return;
    }
    await goto(sheetHref(url, null), { replace: true, reset: false });
  }

  /**
   * Opens the message's history in a drawer over the sheet. A step still on
   * its way lands first, so the entry under the drawer's is the message the
   * history is for. Does nothing while a page turns, as Previous and Next.
   */
  async openHistory(id: string): Promise<void> {
    if (this.#turn !== null) return;
    const address = this.address;
    if (address.href !== page.url.href) {
      await goto(address.pathname + address.search, {
        replace: onSheetEntry(),
        reset: false,
      });
    }
    await goto(historyHref(address, id), { reset: false });
  }

  /**
   * Leaves a history drawer's address after it closed over the sheet:
   * back when History added the entry, so Back next closes the sheet.
   * False when the sheet isn't open, so the list closes it its own way.
   */
  closeHistory(): boolean {
    const url = new URL(page.url.href);
    if (!url.searchParams.has("open")) return false;
    // Back has already left the drawer's address.
    if (!url.searchParams.has("message")) return true;
    if (this.#historyPushed) {
      this.#historyPushed = false;
      history.back();
      return true;
    }
    url.searchParams.delete("message");
    void goto(url.pathname + url.search, { replace: true, reset: false });
    return true;
  }
}
