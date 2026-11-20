import { describe, expect, test } from "vitest";

import type { SearchPage, SearchResult } from "#lib/api.js";

import { searchOutcome } from "./outcome";

// Vitest runs in Europe/Berlin, so 13:05:30Z is 14:05:30 +01:00.
const NOW = new Date("2026-11-29T12:00:00Z");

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
  expect(searchOutcome(null, NOW)).toBe("Searching…");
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
      "3 messages match. 1 message can't be searched yet, because processing or indexing hasn't reached it.",
    ],
    [
      { total: 0, notIncluded: 2500 },
      "No messages match. 2,500 messages can't be searched yet, because processing or indexing hasn't reached them.",
    ],
  ])("%o says what matched and what it left out", (page, sentence) => {
    expect(searchOutcome(found(page), NOW)).toBe(sentence);
  });
});

describe("unavailable search", () => {
  test.each<[SearchResult, string]>([
    [
      {
        kind: "search_unavailable",
        cause: "search_process_stopped",
        nextStartAt: "2026-11-29T13:05:30Z",
      },
      "Search is unavailable. The search process exited or crashed. Search starts again at 14:05:30 +01:00. The list below still works.",
    ],
    [
      {
        kind: "search_unavailable",
        cause: "search_process_did_not_start",
        nextStartAt: "2026-11-30T00:30:00Z",
      },
      "Search is unavailable. The search process couldn't be started, such as when its program is missing. Search starts again at 30 Nov 2026, 01:30:00 +01:00. The list below still works.",
    ],
    [
      {
        kind: "search_unavailable",
        cause: "index_write_failed",
        nextStartAt: null,
      },
      "Search is unavailable. A batch couldn't be saved to the index, such as through a denied write. Search is starting again now. The list below still works.",
    ],
  ])("%o says why, and when it starts again", (result, sentence) => {
    expect(searchOutcome(result, NOW)).toBe(sentence);
  });
});

describe("a search that didn't answer with results", () => {
  test.each<[SearchResult, string]>([
    [
      { kind: "search_took_too_long" },
      "This search took too long. Add words or filters.",
    ],
    [
      { kind: "search_did_not_answer" },
      "Search didn't answer. Try again. If this repeats, check Status.",
    ],
    [
      { kind: "invalid_fields", fields: ["words"] },
      "Search words can be at most 1,000 characters.",
    ],
    [
      { kind: "unavailable" },
      "Search didn't finish. Try again. If this repeats, check Status.",
    ],
    [
      { kind: "session_ended" },
      "Search didn't finish. Try again. If this repeats, check Status.",
    ],
    [
      { kind: "page_too_deep" },
      "Search didn't finish. Try again. If this repeats, check Status.",
    ],
  ])("%o says what to do", (result, sentence) => {
    expect(searchOutcome(result, NOW)).toBe(sentence);
  });
});

describe("a search the pages can't show whole", () => {
  test("past the last page it says how far the pages reach", () => {
    expect(searchOutcome(found({ total: 100_001 }), NOW, 100_000)).toBe(
      "100,001 messages match. Only the first 100,000 can be shown. Add words or filters to narrow the search.",
    );
    expect(searchOutcome(found({ total: 100_000 }), NOW, 100_000)).toBe(
      "100,000 messages match.",
    );
  });

  test("a page past the reach asks for more words or filters", () => {
    expect(searchOutcome({ kind: "page_too_deep" }, NOW, 100_000)).toBe(
      "Search shows at most the first 100,000 results. Add words or filters.",
    );
  });
});

test("fields search couldn't use are named as the form names them", () => {
  expect(searchOutcome({ kind: "invalid_fields", fields: ["from"] }, NOW)).toBe(
    "Search couldn't use From. Change it and search again.",
  );
  expect(
    searchOutcome(
      { kind: "invalid_fields", fields: ["words", "list_date_from"] },
      NOW,
    ),
  ).toBe(
    "Search couldn't use Search messages, First day. Change them and search again.",
  );
});
