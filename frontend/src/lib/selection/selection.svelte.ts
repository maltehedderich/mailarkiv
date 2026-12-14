import { SvelteMap } from "svelte/reactivity";

import {
  decodeSelection,
  encodeSelection,
  LIMIT_REASON,
  LIST_SCOPE,
  MAX_SELECTED,
  SELECTION_KEY,
  sameScope,
  type Scope,
} from "./rules.js";

export {
  LIMIT_REASON,
  LIST_SCOPE,
  MAX_SELECTED,
  PROBLEMS_SCOPE,
  SELECTION_KEY,
  sameScope,
  searchScope,
  type Scope,
} from "./rules.js";

/** A row the list shows, with the size the bar adds up. */
export interface Row {
  id: number;
  size: number;
}

/** How much of a page is selected, for the page control. */
export type PageState = "none" | "some" | "all";

/**
 * The messages chosen for the next export, each with its size, so the page
 * shows the total without asking the server. It belongs to one list or
 * search, and lives in this tab's sessionStorage, so it lasts across pages,
 * screens, and reloads.
 *
 * The page says which list or search it shows. While that isn't the
 * selection's own, the selection reads as empty but stays stored, because
 * a reload or Back shows the list before the page restores its search. The
 * first change made there replaces it.
 */
export class Selection {
  #storage: () => Storage;
  #scope = $state.raw<Scope>(LIST_SCOPE);
  #sizes = new SvelteMap<number, number>();
  #shown = $state.raw<Scope | null>(null);
  #visible = $derived(
    this.#shown === null || sameScope(this.#shown, this.#scope),
  );

  /**
   * Why messages asked for aren't selected: a refused addition, or what
   * Select all couldn't take. A new object each time, until the next change.
   */
  refusal = $state.raw<{ reason: string } | null>(null);

  constructor(storage: () => Storage = () => sessionStorage) {
    this.#storage = storage;
    const stored = this.#read();
    if (stored === null) return;
    this.#scope = stored.scope;
    for (const [id, size] of stored.sizes) this.#sizes.set(id, size);
  }

  /** The list or search the selection belongs to. */
  get scope(): Scope {
    return this.#scope;
  }

  /** The rows on screen belong to this list or search. Nothing is emptied. */
  show(scope: Scope): void {
    if (this.#shown !== null && sameScope(this.#shown, scope)) return;
    this.#shown = scope;
    this.refusal = null;
  }

  /**
   * A list or search the administrator chose. Another one than the
   * selection's own empties it, and a turn of the page doesn't.
   */
  switchTo(scope: Scope): void {
    this.show(scope);
    if (sameScope(scope, this.#scope)) return;
    this.#take(scope);
    this.#write();
  }

  has(id: number): boolean {
    return this.#visible && this.#sizes.has(id);
  }

  get count(): number {
    return this.#visible ? this.#sizes.size : 0;
  }

  get totalSize(): number {
    if (!this.#visible) return 0;
    let total = 0;
    for (const size of this.#sizes.values()) total += size;
    return total;
  }

  /** In the order they were selected. The server sorts them into list order. */
  get ids(): number[] {
    return this.#visible ? [...this.#sizes.keys()] : [];
  }

  /** Adds or removes one row. Returns why an addition was refused. */
  toggle(id: number, size: number): string | null {
    this.#own();
    if (this.#sizes.delete(id)) return this.#changed();
    if (this.#sizes.size >= MAX_SELECTED) return this.#refuse();
    this.#sizes.set(id, size);
    return this.#changed();
  }

  /**
   * Adds every row on the page, or removes them when all are selected.
   * Returns why an addition was refused.
   */
  selectPage(rows: readonly Row[]): string | null {
    this.#own();
    const missing = rows.filter(({ id }) => !this.#sizes.has(id));
    if (rows.length > 0 && missing.length === 0) {
      for (const { id } of rows) this.#sizes.delete(id);
      return this.#changed();
    }
    if (this.#sizes.size + missing.length > MAX_SELECTED) {
      return this.#refuse();
    }
    for (const { id, size } of missing) this.#sizes.set(id, size);
    return this.#changed();
  }

  /**
   * Select all's answer for scope: every message it held when asked, which
   * replace the selection. `reason` says what it couldn't take. An answer
   * for a list or search no longer on screen changes nothing.
   */
  selectAll(
    scope: Scope,
    rows: readonly Row[],
    reason: string | null = null,
  ): void {
    if (!this.#onScreen(scope)) return;
    if (rows.length > MAX_SELECTED) {
      this.#refuse();
      return;
    }
    this.#take(scope);
    for (const { id, size } of rows) this.#sizes.set(id, size);
    this.#changed();
    if (reason !== null) this.refusal = { reason };
  }

  /** Says why Select all for scope selected nothing, while it is on screen. */
  refuseAll(scope: Scope, reason: string): void {
    if (this.#onScreen(scope)) this.refusal = { reason };
  }

  pageState(ids: readonly number[]): PageState {
    const selected = ids.filter((id) => this.has(id)).length;
    if (selected === 0) return "none";
    return selected === ids.length ? "all" : "some";
  }

  /** Drops the named messages. */
  remove(ids: readonly number[]): void {
    for (const id of ids) this.#sizes.delete(id);
    this.#changed();
  }

  /** Clear and sign-out. */
  clear(): void {
    this.#take(this.#shown ?? this.#scope);
    this.#changed();
  }

  #onScreen(scope: Scope): boolean {
    return sameScope(this.#shown ?? this.#scope, scope);
  }

  /** A change on screen first replaces a selection made elsewhere. */
  #own(): void {
    if (!this.#visible && this.#shown !== null) this.#take(this.#shown);
  }

  #take(scope: Scope): void {
    this.#scope = scope;
    this.#sizes.clear();
    this.refusal = null;
  }

  #changed(): null {
    this.refusal = null;
    this.#write();
    return null;
  }

  #refuse(): string {
    this.refusal = { reason: LIMIT_REASON };
    return LIMIT_REASON;
  }

  #read() {
    try {
      const text = this.#storage().getItem(SELECTION_KEY);
      return text === null ? null : decodeSelection(text);
    } catch {
      // Storage is blocked, or this isn't a browser.
      return null;
    }
  }

  #write(): void {
    try {
      this.#storage().setItem(
        SELECTION_KEY,
        encodeSelection({ scope: this.#scope, sizes: this.#sizes }),
      );
    } catch {
      // Storage is blocked or full. The selection still works in this
      // page, and a reload starts empty.
    }
  }
}

export const selection = new Selection();
