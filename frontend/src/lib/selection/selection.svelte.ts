import { SvelteMap } from "svelte/reactivity";

/**
 * The messages chosen for the next export, each with its size, so the page
 * shows the total without asking the server. It lives in this tab's memory
 * and holds only rows the list shows.
 */
class Selection {
  #sizes = new SvelteMap<number, number>();

  has(id: number): boolean {
    return this.#sizes.has(id);
  }

  toggle(id: number, size: number): void {
    if (!this.#sizes.delete(id)) this.#sizes.set(id, size);
  }

  clear(): void {
    this.#sizes.clear();
  }

  /** Drops every message but these, the rows now shown. */
  retain(ids: readonly number[]): void {
    const shown = new Set(ids);
    for (const id of this.#sizes.keys()) {
      if (!shown.has(id)) this.#sizes.delete(id);
    }
  }

  get count(): number {
    return this.#sizes.size;
  }

  get totalSize(): number {
    let total = 0;
    for (const size of this.#sizes.values()) total += size;
    return total;
  }

  /** In the order they were selected. The server sorts them into list order. */
  get ids(): number[] {
    return [...this.#sizes.keys()];
  }
}

export const selection = new Selection();
