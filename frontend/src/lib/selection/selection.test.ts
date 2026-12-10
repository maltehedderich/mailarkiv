import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { SearchQuery } from "#lib/api.js";
import { emptyForm, readForm, type SearchForm } from "#lib/search/form.js";

import {
  LIMIT_REASON,
  LIST_SCOPE,
  MAX_SELECTED,
  sameScope,
  searchScope,
  Selection,
  SELECTION_KEY,
  type Row,
} from "./selection.svelte";

// The messages chosen for the next export. The selection belongs to one list
// or one search in one tab, lasts across pages, screens, and reloads, and
// never passes 10,000 messages.

/** sessionStorage, which Node doesn't provide the way a browser tab does. */
function memoryStorage(): Storage {
  const items = new Map<string, string>();
  return {
    get length() {
      return items.size;
    },
    clear: () => items.clear(),
    getItem: (key) => items.get(key) ?? null,
    key: (index) => [...items.keys()][index] ?? null,
    removeItem: (key) => void items.delete(key),
    setItem: (key, value) => void items.set(key, String(value)),
  };
}

/** Storage a browser has blocked, for example in some private windows. */
function blockedStorage(): Storage {
  const refuse = () => {
    throw new DOMException("The operation is insecure.", "SecurityError");
  };
  return {
    length: 0,
    clear: refuse,
    getItem: refuse,
    key: refuse,
    removeItem: refuse,
    setItem: refuse,
  };
}

function rows(from: number, count: number, size = 1_000): Row[] {
  return Array.from({ length: count }, (_, index) => ({
    id: from + index,
    size,
  }));
}

function searchFor(changes: Partial<SearchForm>, page = 1): SearchQuery {
  const reading = readForm({ ...emptyForm(), ...changes }, page);
  if (reading.kind !== "search") throw new Error(`no search: ${reading.kind}`);
  return reading.query;
}

beforeEach(() => {
  vi.stubGlobal("sessionStorage", memoryStorage());
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("scope", () => {
  it("is the search's words and filters without the page", () => {
    const query = searchFor({ words: "invoice", from: "anna" }, 3);

    expect(searchScope(query)).toEqual({
      kind: "search",
      query: {
        words: "invoice",
        from: "anna",
        to: "",
        subject: "",
        attachment: "",
        listDateFrom: null,
        listDateBefore: null,
        hasAttachments: false,
      },
    });
  });

  it("is the same for queries that differ only in field order or page", () => {
    const first = searchFor({ words: "invoice", hasAttachments: true }, 1);
    const reordered: SearchQuery = {
      page: 7,
      hasAttachments: true,
      listDateBefore: null,
      listDateFrom: null,
      attachment: "",
      subject: "",
      to: "",
      from: "",
      words: "invoice",
    };

    expect(sameScope(searchScope(first), searchScope(reordered))).toBe(true);
  });

  it("differs for other words, another filter, and the list", () => {
    const search = searchScope(searchFor({ words: "invoice" }));

    expect(
      sameScope(search, searchScope(searchFor({ words: "receipt" }))),
    ).toBe(false);
    expect(
      sameScope(
        search,
        searchScope(searchFor({ words: "invoice", hasAttachments: true })),
      ),
    ).toBe(false);
    expect(
      sameScope(
        search,
        searchScope(searchFor({ words: "invoice", firstDay: "2026-03-01" })),
      ),
    ).toBe(false);
    expect(sameScope(search, LIST_SCOPE)).toBe(false);
    expect(sameScope(LIST_SCOPE, { kind: "list" })).toBe(true);
  });
});

describe("a row's control", () => {
  it("adds and removes one row", () => {
    const selection = new Selection();

    expect(selection.toggle(4, 1_500)).toBeNull();
    expect(selection.toggle(9, 2_500)).toBeNull();
    expect(selection.has(4)).toBe(true);
    expect(selection.count).toBe(2);
    expect(selection.totalSize).toBe(4_000);

    expect(selection.toggle(4, 1_500)).toBeNull();
    expect(selection.has(4)).toBe(false);
    expect(selection.ids).toEqual([9]);
    expect(selection.totalSize).toBe(2_500);
  });

  it("adds nothing past 10,000 and says why", () => {
    const selection = new Selection();
    expect(selection.selectPage(rows(1, MAX_SELECTED))).toBeNull();
    expect(selection.count).toBe(10_000);

    expect(selection.toggle(MAX_SELECTED + 1, 1_000)).toBe(LIMIT_REASON);
    expect(LIMIT_REASON).toBe("One export holds at most 10,000 messages.");
    expect(selection.refusal?.reason).toBe(LIMIT_REASON);
    expect(selection.has(MAX_SELECTED + 1)).toBe(false);
    expect(selection.count).toBe(10_000);

    // Removing a row still works at the limit, and ends the refusal.
    expect(selection.toggle(1, 1_000)).toBeNull();
    expect(selection.count).toBe(9_999);
    expect(selection.refusal).toBeNull();
  });

  it("says why again on each refused addition", () => {
    const selection = new Selection();
    selection.selectPage(rows(1, MAX_SELECTED));

    selection.toggle(MAX_SELECTED + 1, 1_000);
    const first = selection.refusal;
    selection.toggle(MAX_SELECTED + 1, 1_000);

    expect(selection.refusal?.reason).toBe(LIMIT_REASON);
    expect(selection.refusal).not.toBe(first);
  });
});

describe("the page control", () => {
  it("adds every row on the page, then removes them once all are selected", () => {
    const selection = new Selection();
    const page = rows(1, 50);
    selection.toggle(3, 1_000);
    expect(selection.pageState(page.map(({ id }) => id))).toBe("some");

    expect(selection.selectPage(page)).toBeNull();
    expect(selection.count).toBe(50);
    expect(selection.pageState(page.map(({ id }) => id))).toBe("all");

    expect(selection.selectPage(page)).toBeNull();
    expect(selection.count).toBe(0);
    expect(selection.pageState(page.map(({ id }) => id))).toBe("none");
  });

  it("removes only the page's rows", () => {
    const selection = new Selection();
    selection.selectPage(rows(1, 50));
    selection.selectPage(rows(51, 10));

    selection.selectPage(rows(1, 50));

    expect(selection.ids).toEqual(rows(51, 10).map(({ id }) => id));
  });

  it("says a page with no rows has none selected", () => {
    expect(new Selection().pageState([])).toBe("none");
  });

  it("adds nothing when the page would pass 10,000, and says why", () => {
    const selection = new Selection();
    selection.selectPage(rows(1, 9_990));
    const page = rows(9_985, 50);

    expect(selection.selectPage(page)).toBe(LIMIT_REASON);
    expect(selection.count).toBe(9_990);
    expect(selection.has(9_991)).toBe(false);
  });

  it("fills the selection to exactly 10,000", () => {
    const selection = new Selection();
    selection.selectPage(rows(1, 9_950));

    expect(selection.selectPage(rows(9_951, 50))).toBeNull();
    expect(selection.count).toBe(10_000);
  });
});

describe("what keeps the selection", () => {
  it("survives a reload, read back from sessionStorage", () => {
    const before = new Selection();
    before.toggle(4, 1_500);
    before.toggle(9, 2_500);

    const after = new Selection();

    expect(after.ids).toEqual([4, 9]);
    expect(after.totalSize).toBe(4_000);
    expect(after.scope).toEqual(LIST_SCOPE);
  });

  it("keeps its search scope across a reload", () => {
    const scope = searchScope(searchFor({ words: "invoice" }));
    const before = new Selection();
    before.switchTo(scope);
    before.toggle(4, 1_500);

    const after = new Selection();

    expect(after.scope).toEqual(scope);
    after.show(scope);
    expect(after.ids).toEqual([4]);
  });

  it("stays when the same list or search shows again, on any page", () => {
    const query = searchFor({ words: "invoice" });
    const selection = new Selection();
    selection.switchTo(searchScope(query));
    selection.toggle(4, 1_500);

    // Another page of the search, and the search restored after a message,
    // another screen, or a reload.
    const nextPage: SearchQuery = { ...query, page: 2 };
    selection.switchTo(searchScope(nextPage));
    selection.show(searchScope(query));

    expect(selection.ids).toEqual([4]);
  });

  it("isn't changed by Export reading it", () => {
    const selection = new Selection();
    selection.toggle(4, 1_500);

    expect(selection.ids).toEqual([4]);
    expect(selection.ids).toEqual([4]);
    expect(new Selection().ids).toEqual([4]);
  });
});

describe("what empties the selection", () => {
  it("empties on a new search and takes its scope", () => {
    const selection = new Selection();
    selection.toggle(4, 1_500);
    const scope = searchScope(searchFor({ words: "invoice" }));

    selection.switchTo(scope);

    expect(selection.count).toBe(0);
    expect(selection.scope).toEqual(scope);
    expect(new Selection().count).toBe(0);
  });

  it("empties on changed words or filters, and on a switch to the list", () => {
    const selection = new Selection();
    selection.switchTo(searchScope(searchFor({ words: "invoice" })));
    selection.toggle(4, 1_500);

    selection.switchTo(searchScope(searchFor({ words: "invoice", to: "bo" })));
    expect(selection.count).toBe(0);

    selection.toggle(4, 1_500);
    selection.switchTo(LIST_SCOPE);
    expect(selection.count).toBe(0);
    expect(selection.scope).toEqual(LIST_SCOPE);
  });

  it("empties on Clear", () => {
    const selection = new Selection();
    selection.toggle(4, 1_500);

    selection.clear();

    expect(selection.count).toBe(0);
    expect(selection.totalSize).toBe(0);
    expect(new Selection().count).toBe(0);
  });

  it("drops the named messages", () => {
    const selection = new Selection();
    selection.selectPage(rows(1, 5));

    selection.remove([2, 4, 99]);

    expect(selection.ids).toEqual([1, 3, 5]);
    expect(new Selection().ids).toEqual([1, 3, 5]);
  });
});

describe("another list or search on screen", () => {
  it("sees nothing selected, and keeps the stored selection", () => {
    const scope = searchScope(searchFor({ words: "invoice" }));
    const selection = new Selection();
    selection.switchTo(scope);
    selection.toggle(4, 1_500);

    // The list shows before the page restores its search.
    selection.show(LIST_SCOPE);
    expect(selection.count).toBe(0);
    expect(selection.has(4)).toBe(false);
    expect(selection.ids).toEqual([]);
    expect(selection.totalSize).toBe(0);

    selection.show(scope);
    expect(selection.ids).toEqual([4]);
  });

  it("replaces the stored selection at its first change", () => {
    const selection = new Selection();
    selection.switchTo(searchScope(searchFor({ words: "invoice" })));
    selection.toggle(4, 1_500);

    selection.show(LIST_SCOPE);
    selection.toggle(7, 500);

    expect(selection.scope).toEqual(LIST_SCOPE);
    expect(selection.ids).toEqual([7]);
    expect(new Selection().ids).toEqual([7]);
  });
});

describe("storage", () => {
  it("holds 10,000 entries in under 300 KB", () => {
    const selection = new Selection();
    selection.selectPage(rows(9_000_000_000, MAX_SELECTED, 150_000_000));

    const stored = sessionStorage.getItem(SELECTION_KEY);

    expect(stored).not.toBeNull();
    expect(new TextEncoder().encode(stored!).length).toBeLessThan(300_000);
    expect(new Selection().count).toBe(10_000);
  });

  it("starts empty from a stored value it can't read", () => {
    for (const stored of [
      "not json",
      "[]",
      JSON.stringify({ scope: { kind: "list" }, messages: [[1, -5]] }),
      JSON.stringify({ scope: { kind: "list" }, messages: [[1.5, 5]] }),
      JSON.stringify({
        scope: { kind: "list" },
        messages: [
          [1, 5],
          [1, 6],
        ],
      }),
      JSON.stringify({ scope: { kind: "search" }, messages: [] }),
      JSON.stringify({
        scope: { kind: "list" },
        messages: rows(1, 10_001).map(({ id, size }) => [id, size]),
      }),
    ]) {
      sessionStorage.setItem(SELECTION_KEY, stored);

      const selection = new Selection();

      expect(selection.count, stored.slice(0, 60)).toBe(0);
      expect(selection.scope).toEqual(LIST_SCOPE);
    }
  });

  it("works in memory when storage is blocked", () => {
    vi.stubGlobal("sessionStorage", blockedStorage());
    const selection = new Selection();

    expect(selection.toggle(4, 1_500)).toBeNull();
    expect(selection.ids).toEqual([4]);
    expect(() => selection.clear()).not.toThrow();
  });
});
