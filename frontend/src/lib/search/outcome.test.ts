import { describe, expect, test } from "vitest";

import type { SearchPage, SearchQuery, SearchResult } from "#lib/api.js";

import { searchOutcome, type SearchOutcome } from "./outcome";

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

function query(changes: Partial<SearchQuery>): SearchQuery {
  return {
    words: "quartals",
    from: "",
    to: "",
    subject: "",
    attachment: "",
    listDateFrom: null,
    listDateBefore: null,
    hasAttachments: false,
    page: 1,
    ...changes,
  };
}

test("a search still running says so", () => {
  expect(searchOutcome(null, NOW)).toEqual({ what: "Searching…", next: "" });
});

describe("an answer says what matched, then what it left out", () => {
  test.each<[Partial<SearchPage>, SearchOutcome]>([
    [{ total: 0 }, { what: "No messages match.", next: "" }],
    [{ total: 1 }, { what: "1 message matches.", next: "" }],
    [{ total: 1234 }, { what: "1,234 messages match.", next: "" }],
    [
      { total: 99, fullList: true },
      {
        what: "These words have nothing to search for, so this is the whole list.",
        next: "",
      },
    ],
    [
      { total: 3, notIncluded: 1 },
      {
        what: "3 messages match.",
        next: "1 message can't be searched yet, because processing or indexing hasn't reached it.",
      },
    ],
    [
      { total: 0, notIncluded: 2500 },
      {
        what: "No messages match.",
        next: "2,500 messages can't be searched yet, because processing or indexing hasn't reached them.",
      },
    ],
  ])("%o", (page, outcome) => {
    expect(searchOutcome(found(page), NOW)).toEqual(outcome);
  });
});

describe("an empty answer names the filters the search used", () => {
  test.each<[Partial<SearchQuery>, string]>([
    [{ from: "anna" }, "Filters in use: From."],
    [
      { from: "anna", hasAttachments: true },
      "Filters in use: From and Has attachments.",
    ],
    [
      {
        to: "example.com",
        subject: "Planung",
        attachment: "pdf",
        listDateFrom: "2026-03-29T00:00:00.000+01:00",
        listDateBefore: "2026-03-31T00:00:00.000+02:00",
      },
      "Filters in use: To, Subject, Attachment name, First day, and Last day.",
    ],
  ])("%o", (submitted, note) => {
    expect(
      searchOutcome(found({ total: 0 }), NOW, { query: query(submitted) }),
    ).toEqual({ what: "No messages match.", next: note });
  });

  test("before what search couldn't look at yet", () => {
    expect(
      searchOutcome(found({ total: 0, notIncluded: 1 }), NOW, {
        query: query({ hasAttachments: true }),
      }).next,
    ).toBe(
      "Filters in use: Has attachments. 1 message can't be searched yet, because processing or indexing hasn't reached it.",
    );
  });

  test("but not text that search ignores", () => {
    expect(
      searchOutcome(found({ total: 0 }), NOW, {
        query: query({ from: "@", subject: "--" }),
      }),
    ).toEqual({ what: "No messages match.", next: "" });
  });

  test("and not when messages match", () => {
    expect(
      searchOutcome(found({ total: 2 }), NOW, {
        query: query({ from: "anna" }),
      }),
    ).toEqual({ what: "2 messages match.", next: "" });
  });
});

describe("unavailable search says why, then when it starts again", () => {
  test.each<[SearchResult, SearchOutcome]>([
    [
      {
        kind: "search_unavailable",
        cause: "search_process_stopped",
        nextStartAt: "2026-11-29T13:05:30Z",
      },
      {
        what: "Search is unavailable. The search process exited or crashed.",
        next: "Search starts again at 14:05:30 +01:00. The list below still works.",
      },
    ],
    [
      {
        kind: "search_unavailable",
        cause: "search_process_did_not_start",
        nextStartAt: "2026-11-30T00:30:00Z",
      },
      {
        what: "Search is unavailable. The search process couldn't be started, such as when its program is missing.",
        next: "Search starts again at 30 Nov 2026, 01:30:00 +01:00. The list below still works.",
      },
    ],
    [
      {
        kind: "search_unavailable",
        cause: "index_write_failed",
        nextStartAt: null,
      },
      {
        what: "Search is unavailable. A batch couldn't be saved to the index, such as through a denied write.",
        next: "Search is starting again now. The list below still works.",
      },
    ],
  ])("%o", (result, outcome) => {
    expect(searchOutcome(result, NOW)).toEqual(outcome);
  });
});

describe("a search that didn't answer with results says what to do", () => {
  test.each<[SearchResult, SearchOutcome]>([
    [
      { kind: "search_took_too_long" },
      { what: "This search took too long.", next: "Add words or filters." },
    ],
    [
      { kind: "search_did_not_answer" },
      {
        what: "Search didn't answer.",
        next: "Try again. If this repeats, check Status.",
      },
    ],
    [
      { kind: "access_not_recorded" },
      {
        what: "MailArkiv couldn't record this search in the access log, so it didn't run.",
        next: "Try again. If this repeats, check the server log.",
      },
    ],
    [
      { kind: "invalid_fields", fields: ["words"] },
      { what: "Search words can be at most 1,000 characters.", next: "" },
    ],
    [
      { kind: "unavailable" },
      {
        what: "Search didn't finish.",
        next: "Try again. If this repeats, check Status.",
      },
    ],
    [
      { kind: "session_ended" },
      {
        what: "Search didn't finish.",
        next: "Try again. If this repeats, check Status.",
      },
    ],
    [
      { kind: "page_too_deep" },
      {
        what: "Search didn't finish.",
        next: "Try again. If this repeats, check Status.",
      },
    ],
  ])("%o", (result, outcome) => {
    expect(searchOutcome(result, NOW)).toEqual(outcome);
  });
});

describe("a search the pages can't show whole", () => {
  test("past the last page it says how far the pages reach", () => {
    expect(
      searchOutcome(found({ total: 100_001 }), NOW, { reach: 100_000 }),
    ).toEqual({
      what: "100,001 messages match.",
      next: "Only the first 100,000 can be shown. Add words or filters to narrow the search.",
    });
    expect(
      searchOutcome(found({ total: 100_000 }), NOW, { reach: 100_000 }),
    ).toEqual({ what: "100,000 messages match.", next: "" });
  });

  test("a page past the reach asks for more words or filters", () => {
    expect(
      searchOutcome({ kind: "page_too_deep" }, NOW, { reach: 100_000 }),
    ).toEqual({
      what: "Search shows at most the first 100,000 results.",
      next: "Add words or filters.",
    });
  });
});

test("fields search couldn't use are named as the form names them", () => {
  expect(
    searchOutcome({ kind: "invalid_fields", fields: ["from"] }, NOW),
  ).toEqual({
    what: "Search couldn't use From.",
    next: "Change it and search again.",
  });
  expect(
    searchOutcome(
      { kind: "invalid_fields", fields: ["words", "list_date_from"] },
      NOW,
    ),
  ).toEqual({
    what: "Search couldn't use Search messages and First day.",
    next: "Change them and search again.",
  });
  expect(
    searchOutcome(
      { kind: "invalid_fields", fields: ["from", "to", "has_attachments"] },
      NOW,
    ).what,
  ).toBe("Search couldn't use From, To, and Has attachments.");
});

test("fields search couldn't use are named in form order", () => {
  expect(
    searchOutcome(
      { kind: "invalid_fields", fields: ["list_date_from", "from"] },
      NOW,
    ).what,
  ).toBe("Search couldn't use From and First day.");
});
