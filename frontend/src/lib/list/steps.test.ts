import { describe, expect, test } from "vitest";

import type { Message } from "#lib/api.js";

import {
  placeOf,
  positionWords,
  stepFrom,
  stopsShort,
  turnEnd,
  type ListRows,
  type RowsPage,
} from "./steps";

// The sheet steps through the rows as the list shows them, and turns the
// page at either end of one.

function rows(
  ids: number[],
  page: number,
  total: number,
  maxPage?: number,
): RowsPage {
  return {
    items: ids.map((id) => ({ id }) as Message),
    page,
    pageSize: 3,
    total,
    maxPage,
  };
}

describe("placeOf", () => {
  test("counts across the pages before", () => {
    expect(placeOf(rows([7, 8, 9], 3, 20), "8")).toBe(8);
  });

  test("a message on another page has no place", () => {
    expect(placeOf(rows([7, 8, 9], 3, 20), "42")).toBeNull();
  });
});

describe("stepFrom", () => {
  const middle = rows([7, 8, 9], 3, 20);

  test("steps to the row below and the row above", () => {
    expect(stepFrom(middle, "8", 1)).toEqual({ kind: "row", id: 9, number: 9 });
    expect(stepFrom(middle, "8", -1)).toEqual({
      kind: "row",
      id: 7,
      number: 7,
    });
  });

  test("past the last row, turns to the next page's first", () => {
    expect(stepFrom(middle, "9", 1)).toEqual({
      kind: "turn",
      page: 4,
      edge: "first",
      number: 10,
    });
  });

  test("before the first row, turns to the last row of the page before", () => {
    expect(stepFrom(middle, "7", -1)).toEqual({
      kind: "turn",
      page: 2,
      edge: "last",
      number: 6,
    });
  });

  test("stops at the first and last message of the whole list", () => {
    expect(stepFrom(rows([1, 2, 3], 1, 5), "1", -1)).toBeNull();
    expect(stepFrom(rows([4, 5], 2, 5), "5", 1)).toBeNull();
  });

  test("stops at the last page a search can ask for", () => {
    expect(stepFrom(rows([4, 5, 6], 2, 20, 2), "6", 1)).toBeNull();
  });

  test("a message on another page can't step", () => {
    expect(stepFrom(middle, "42", 1)).toBeNull();
    expect(stepFrom(middle, "42", -1)).toBeNull();
  });
});

describe("stopsShort", () => {
  test("names how many a search can show at its last reachable message", () => {
    expect(stopsShort(rows([4, 5, 6], 2, 20, 2), "6")).toBe(6);
  });

  test("is null before that message", () => {
    expect(stopsShort(rows([4, 5, 6], 2, 20, 2), "5")).toBeNull();
  });

  test("is null when the results end there anyway", () => {
    expect(stopsShort(rows([4, 5, 6], 2, 6, 2), "6")).toBeNull();
  });

  test("is null for a list that can show every page", () => {
    expect(stopsShort(rows([4, 5, 6], 2, 20), "6")).toBeNull();
  });
});

describe("turnEnd", () => {
  const forward = { source: "search", page: 4, edge: "first" } as const;

  function shown(source: string, page: RowsPage): ListRows {
    return { source, kind: "rows", ...page };
  }

  test("opens the first row of the next page, or the last of the one before", () => {
    expect(turnEnd(shown("search", rows([10, 11], 4, 11)), forward)).toEqual({
      kind: "row",
      id: 10,
    });
    const back = { ...forward, page: 2, edge: "last" } as const;
    expect(turnEnd(shown("search", rows([4, 5, 6], 2, 20)), back)).toEqual({
      kind: "row",
      id: 6,
    });
  });

  test("waits while the page loads", () => {
    expect(turnEnd({ source: "search", kind: "loading" }, forward)).toEqual({
      kind: "loading",
    });
  });

  test("stays when the page failed, came back empty, or is another page", () => {
    const stay = { kind: "stay" };
    expect(turnEnd({ source: "search", kind: "failed" }, forward)).toEqual(
      stay,
    );
    expect(turnEnd(shown("search", rows([], 4, 9)), forward)).toEqual(stay);
    expect(turnEnd(shown("search", rows([7, 8, 9], 3, 20)), forward)).toEqual(
      stay,
    );
  });

  test("stays when the rows come from elsewhere, as the list after a failed search", () => {
    const stay = { kind: "stay" };
    expect(turnEnd(shown("list", rows([10, 11], 4, 11)), forward)).toEqual(
      stay,
    );
    expect(turnEnd({ source: "list", kind: "loading" }, forward)).toEqual(stay);
  });
});

describe("positionWords", () => {
  test("groups thousands", () => {
    expect(positionWords(12, 1284)).toBe("12 of 1,284");
  });
});
