import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Fetch, SearchPage, SearchQuery } from "#lib/api.js";
import { emptyForm, readForm, type SearchForm } from "#lib/search/form.js";

import {
  NARROW_REASON,
  NOT_INCLUDED_REASON,
  selectAll,
  selectAllOffer,
} from "./select-all";

import {
  LIMIT_REASON,
  LIST_SCOPE,
  MAX_SELECTED,
  PROBLEMS_SCOPE,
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
    expect(sameScope(search, PROBLEMS_SCOPE)).toBe(false);
    expect(sameScope(LIST_SCOPE, PROBLEMS_SCOPE)).toBe(false);
    expect(sameScope(LIST_SCOPE, { kind: "list" })).toBe(true);
    expect(sameScope(PROBLEMS_SCOPE, { kind: "problems" })).toBe(true);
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

  it("keeps its processing-problems scope across a reload", () => {
    const before = new Selection();
    before.show(PROBLEMS_SCOPE);
    before.toggle(4, 1_500);

    const after = new Selection();

    expect(after.scope).toEqual(PROBLEMS_SCOPE);
    after.show(PROBLEMS_SCOPE);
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

  it("keeps Messages and Processing problems separate until one changes", () => {
    const selection = new Selection();
    selection.show(PROBLEMS_SCOPE);
    selection.toggle(4, 1_500);

    selection.show(LIST_SCOPE);
    expect(selection.count).toBe(0);
    expect(selection.has(4)).toBe(false);

    // Back to Processing problems still has the selection.
    selection.show(PROBLEMS_SCOPE);
    expect(selection.ids).toEqual([4]);

    // Selecting on Messages replaces it.
    selection.show(LIST_SCOPE);
    selection.toggle(9, 2_000);
    expect(selection.scope).toEqual(LIST_SCOPE);
    expect(selection.ids).toEqual([9]);

    selection.show(PROBLEMS_SCOPE);
    expect(selection.count).toBe(0);
    expect(selection.has(9)).toBe(false);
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

/** A fetch that gives one marked JSON answer. */
function answering(status: number, body: unknown): Fetch {
  return async () =>
    new Response(JSON.stringify(body), {
      status,
      headers: {
        "Content-Type": "application/json",
        "MailArkiv-Response": "1",
      },
    });
}

function resultsOf(total: number): SearchPage {
  return {
    items: [],
    page: 1,
    pageSize: 50,
    total,
    notIncluded: 0,
    fullList: false,
    mayBeIncomplete: false,
  };
}

describe("Select all", () => {
  it("replaces the selection with every message of the answer", () => {
    const scope = searchScope(searchFor({ from: "kunde" }));
    const selection = new Selection();
    selection.switchTo(scope);
    selection.toggle(9_999, 1_000);

    selection.selectAll(scope, rows(1, 312, 2_000));

    expect(selection.count).toBe(312);
    expect(selection.totalSize).toBe(624_000);
    expect(selection.has(9_999)).toBe(false);
    expect(selection.refusal).toBeNull();
    expect(new Selection().ids).toEqual(rows(1, 312).map(({ id }) => id));
  });

  it("keeps every other message when one row is cleared", () => {
    const selection = new Selection();
    selection.show(LIST_SCOPE);
    selection.selectAll(LIST_SCOPE, rows(1, 312));

    selection.toggle(5, 1_000);

    expect(selection.count).toBe(311);
    expect(selection.has(5)).toBe(false);
    expect(selection.has(6)).toBe(true);
  });

  it("changes nothing when the page shows another list or search by now", () => {
    const scope = searchScope(searchFor({ from: "kunde" }));
    const selection = new Selection();
    selection.switchTo(scope);
    selection.toggle(4, 1_000);

    selection.switchTo(LIST_SCOPE);
    selection.selectAll(scope, rows(1, 312));
    selection.refuseAll(scope, NARROW_REASON);

    expect(selection.scope).toEqual(LIST_SCOPE);
    expect(selection.count).toBe(0);
    expect(selection.refusal).toBeNull();
  });

  it("says that messages not included in the results yet aren't selected", async () => {
    const scope = searchScope(searchFor({ from: "kunde" }));
    const selection = new Selection();
    selection.switchTo(scope);

    const fetch = answering(200, {
      messages: [
        { id: 17, size: 18_234 },
        { id: 12, size: 4_000 },
      ],
      not_included: 3,
      full_list: false,
    });
    expect(await selectAll(selection, scope, fetch)).toBe("done");

    expect(selection.ids).toEqual([17, 12]);
    expect(selection.totalSize).toBe(22_234);
    expect(NOT_INCLUDED_REASON).toBe(
      "Messages not included in the results yet aren't selected.",
    );
    expect(selection.refusal?.reason).toBe(NOT_INCLUDED_REASON);

    // The note goes with the next change.
    selection.toggle(12, 4_000);
    expect(selection.refusal).toBeNull();
  });

  it("says to narrow a search that found more than one export holds", async () => {
    const scope = searchScope(searchFor({ from: "kunde" }));
    const selection = new Selection();
    selection.switchTo(scope);
    selection.toggle(4, 1_000);

    const fetch = answering(409, { error: "too_many_results", total: 10_312 });
    expect(await selectAll(selection, scope, fetch)).toBe("done");

    expect(NARROW_REASON).toBe("Narrow the search to 10,000 results or fewer.");
    expect(selection.refusal?.reason).toBe(NARROW_REASON);
    expect(selection.ids).toEqual([4]);
  });

  it("says one export's limit when the list has grown past it", async () => {
    const selection = new Selection();
    selection.show(LIST_SCOPE);

    const fetch = answering(409, { error: "too_many_messages", total: 12_811 });
    expect(await selectAll(selection, LIST_SCOPE, fetch)).toBe("done");

    expect(selection.refusal?.reason).toBe(LIMIT_REASON);
    expect(selection.count).toBe(0);
  });

  it("takes every message on Processing problems from its endpoint", async () => {
    const selection = new Selection();
    selection.show(PROBLEMS_SCOPE);
    const urls: string[] = [];
    const fetch: Fetch = async (input) => {
      urls.push(String(input));
      return new Response(
        JSON.stringify({
          messages: [
            { id: 19, size: 1_200 },
            { id: 11, size: 800 },
          ],
        }),
        {
          status: 200,
          headers: {
            "Content-Type": "application/json",
            "MailArkiv-Response": "1",
          },
        },
      );
    };

    expect(await selectAll(selection, PROBLEMS_SCOPE, fetch)).toBe("done");
    expect(urls).toEqual(["/api/processing-problems/ids"]);
    expect(selection.scope).toEqual(PROBLEMS_SCOPE);
    expect(selection.ids).toEqual([19, 11]);
    expect(selection.totalSize).toBe(2_000);
    expect(selection.refusal).toBeNull();
  });

  it("says one export's limit when Processing problems grew past it", async () => {
    const selection = new Selection();
    selection.show(PROBLEMS_SCOPE);

    const fetch = answering(409, { error: "too_many_messages", total: 10_044 });
    expect(await selectAll(selection, PROBLEMS_SCOPE, fetch)).toBe("done");

    expect(selection.refusal?.reason).toBe(LIMIT_REASON);
    expect(selection.count).toBe(0);
  });

  it("takes the list from a search with nothing to search for", async () => {
    const scope = searchScope(searchFor({ words: "invoice" }));
    const selection = new Selection();
    selection.switchTo(scope);

    const fetch = answering(200, {
      messages: [{ id: 3, size: 900 }],
      not_included: 0,
      full_list: true,
    });
    await selectAll(selection, scope, fetch);

    expect(selection.ids).toEqual([3]);
    expect(selection.refusal).toBeNull();
  });

  it("says it didn't finish, and keeps the selection, when MailArkiv can't answer", async () => {
    const scope = searchScope(searchFor({ from: "kunde" }));
    const selection = new Selection();
    selection.switchTo(scope);
    selection.toggle(4, 1_000);

    const fetch = answering(503, { error: "search_did_not_answer" });
    expect(await selectAll(selection, scope, fetch)).toBe("done");

    expect(selection.refusal?.reason).toBe(
      "Select all didn't finish. Try again.",
    );
    expect(selection.ids).toEqual([4]);
  });

  it("reports an ended session and changes nothing", async () => {
    const selection = new Selection();
    selection.show(LIST_SCOPE);

    const fetch = answering(401, { error: "no_session" });
    expect(await selectAll(selection, LIST_SCOPE, fetch)).toBe("session_ended");
    expect(selection.count).toBe(0);
    expect(selection.refusal).toBeNull();
  });
});

describe("what Select all offers", () => {
  const query = searchFor({ from: "kunde" });

  it("is offered for a list of 1 to 10,000 messages", () => {
    expect(selectAllOffer({ kind: "list", total: 10_000 })).toEqual({
      kind: "offered",
      scope: LIST_SCOPE,
      total: 10_000,
    });
    expect(selectAllOffer({ kind: "list", total: 1 }).kind).toBe("offered");
  });

  it("isn't offered for an empty list, one past 10,000, or one still loading", () => {
    for (const total of [0, 10_001, null]) {
      expect(selectAllOffer({ kind: "list", total }), String(total)).toEqual({
        kind: "none",
      });
    }
  });

  it("is offered for Processing problems with 1 to 10,000 messages, and not past 10,000", () => {
    expect(selectAllOffer({ kind: "problems", total: 44 })).toEqual({
      kind: "offered",
      scope: PROBLEMS_SCOPE,
      total: 44,
    });
    expect(selectAllOffer({ kind: "problems", total: 10_000 })).toEqual({
      kind: "offered",
      scope: PROBLEMS_SCOPE,
      total: 10_000,
    });
    expect(selectAllOffer({ kind: "problems", total: 1 }).kind).toBe("offered");
    for (const total of [0, 10_001, null]) {
      expect(
        selectAllOffer({ kind: "problems", total }),
        String(total),
      ).toEqual({ kind: "none" });
    }
  });

  it("is offered for a search with 1 to 10,000 results", () => {
    expect(
      selectAllOffer({ kind: "search", query, result: ok(resultsOf(312)) }),
    ).toEqual({ kind: "offered", scope: searchScope(query), total: 312 });
    expect(
      selectAllOffer({ kind: "search", query, result: ok(resultsOf(10_000)) })
        .kind,
    ).toBe("offered");
  });

  it("asks to narrow a search past 10,000 results", () => {
    expect(
      selectAllOffer({ kind: "search", query, result: ok(resultsOf(10_001)) }),
    ).toEqual({ kind: "narrow" });
  });

  it("isn't offered for a search that hasn't answered, found nothing, or can't run", () => {
    for (const result of [
      null,
      ok(resultsOf(0)),
      {
        kind: "search_unavailable",
        cause: "search_process_stopped",
        nextStartAt: null,
      } as const,
      { kind: "search_took_too_long" } as const,
      { kind: "unavailable" } as const,
    ]) {
      expect(
        selectAllOffer({ kind: "search", query, result }),
        JSON.stringify(result),
      ).toEqual({ kind: "none" });
    }
  });
});

function ok(value: SearchPage) {
  return { kind: "ok", value } as const;
}
