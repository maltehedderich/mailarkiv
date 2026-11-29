import { describe, expect, test } from "vitest";

import type { SearchPage, SearchResult } from "#lib/api.js";

import { searchOutcome } from "./outcome";

function found(page: Partial<SearchPage>): SearchResult {
  return {
    kind: "ok",
    value: {
      items: [],
      page: 1,
      pageSize: 50,
      total: 0,
      notIncluded: 0,
      fullList: false,
      mayBeIncomplete: false,
      ...page,
    },
  };
}

test("a search still running says so", () => {
  expect(searchOutcome(null)).toBe("Searching…");
});

describe("an answer", () => {
  test.each([
    [{ total: 0 }, "No messages match."],
    [{ total: 1 }, "1 message matches."],
    [{ total: 1234 }, "1,234 messages match."],
    [
      { total: 99, fullList: true },
      "These words have nothing to search for, so this is the whole list.",
    ],
    [
      { total: 3, notIncluded: 1 },
      "3 messages match. 1 message isn't included yet, because processing or indexing hasn't reached them.",
    ],
    [
      { total: 0, notIncluded: 2500 },
      "No messages match. 2,500 messages aren't included yet, because processing or indexing hasn't reached them.",
    ],
  ])("%o says what matched", (page, sentence) => {
    expect(searchOutcome(found(page))).toBe(sentence);
  });
});

describe("a search that didn't answer with results", () => {
  test.each<[SearchResult, string]>([
    [
      { kind: "search_took_too_long" },
      "This search took too long. Add words or filters.",
    ],
    [
      {
        kind: "search_unavailable",
        cause: "search_process_stopped",
        nextStartAt: null,
      },
      "Search is unavailable: Search process stopped. The list and downloads still work.",
    ],
    [
      {
        kind: "search_unavailable",
        cause: "search_process_did_not_start",
        nextStartAt: "2026-11-29T13:05:30Z",
      },
      "Search is unavailable: Search process didn't start. The list and downloads still work.",
    ],
    [
      {
        kind: "search_unavailable",
        cause: "index_write_failed",
        nextStartAt: null,
      },
      "Search is unavailable: Index write failed. The list and downloads still work.",
    ],
    [{ kind: "search_did_not_answer" }, "Search didn't answer. Try again."],
    [
      { kind: "invalid_fields", fields: ["words"] },
      "Search words can be at most 1,000 characters.",
    ],
    [{ kind: "unavailable" }, "Search didn't finish. Try again."],
    [{ kind: "session_ended" }, "Search didn't finish. Try again."],
    [{ kind: "page_too_deep" }, "Search didn't finish. Try again."],
  ])("%o says why", (result, sentence) => {
    expect(searchOutcome(result)).toBe(sentence);
  });
});
