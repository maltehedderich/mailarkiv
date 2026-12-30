import * as v from "valibot";
import { describe, expect, test } from "vitest";

import { MessageSchema } from "./messages";
import {
  searchMessages,
  selectAllResults,
  startRebuild,
  type SearchQuery,
} from "./search";
import { answer, failing, HASH, timeout } from "./testing";

describe("searchMessages", () => {
  const query: SearchQuery = {
    words: "quartals müller",
    from: "anna@example.com",
    to: "",
    subject: "",
    attachment: "",
    listDateFrom: "2026-01-01T00:00:00.000+01:00",
    listDateBefore: null,
    hasAttachments: true,
    page: 2,
  };
  const row = {
    id: 17,
    content_hash: HASH,
    size: 18234,
    processing: "processed",
    list_date: "2026-11-02T08:14:55.000Z",
    list_date_is_archive_time: false,
    sender: { name: "Anna Schmidt", address: "anna@example.com", more: 0 },
    subject: "Quartalsbericht Q3",
    has_attachments: true,
    observation_count: 1,
    latest: {
      source_type: "manual_import",
      observed_at: "2026-11-06T15:50:52.123Z",
      account_email: "admin@example.test",
      file_name: "q3.eml",
    },
  };
  const results = {
    items: [row],
    page: 2,
    page_size: 50,
    total: 51,
    not_included: 17,
    full_list: false,
    may_be_incomplete: false,
  };

  // The words name people and topics, so they travel only in the body.
  test("posts the query as the contract's body, never in the address", async () => {
    const { fetch, calls } = answer(200, results);
    await searchMessages(query, fetch);
    expect(calls[0].url).toBe("/api/search");
    expect(calls[0].init?.method).toBe("POST");
    expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      words: "quartals müller",
      from: "anna@example.com",
      to: "",
      subject: "",
      attachment: "",
      list_date_from: "2026-01-01T00:00:00.000+01:00",
      list_date_before: null,
      has_attachments: true,
      page: 2,
    });
  });

  test("reads the results", async () => {
    const { fetch } = answer(200, results);
    const result = await searchMessages(query, fetch);
    expect(result).toEqual({
      kind: "ok",
      value: {
        items: [v.parse(MessageSchema, row)],
        page: 2,
        pageSize: 50,
        total: 51,
        notIncluded: 17,
        fullList: false,
        mayBeIncomplete: false,
      },
    });
  });

  test("reads the full list", async () => {
    const { fetch } = answer(200, {
      ...results,
      not_included: 0,
      full_list: true,
    });
    const result = await searchMessages(query, fetch);
    expect(result.kind === "ok" && result.value.fullList).toBe(true);
  });

  test.each([
    [
      "the fields that broke a rule",
      400,
      { error: "invalid_fields", fields: ["words", "page"] },
      { kind: "invalid_fields", fields: ["words", "page"] },
    ],
    [
      "a refusal that names no field",
      400,
      { error: "invalid_fields", fields: [] },
      { kind: "invalid_fields", fields: [] },
    ],
    [
      "a page too deep",
      400,
      { error: "page_too_deep" },
      { kind: "page_too_deep" },
    ],
    [
      "a search that took too long",
      422,
      { error: "search_took_too_long" },
      { kind: "search_took_too_long" },
    ],
    [
      "search unavailable with its next start",
      503,
      {
        error: "search_unavailable",
        cause: "search_process_stopped",
        next_start_at: "2026-11-06T15:51:00.000Z",
      },
      {
        kind: "search_unavailable",
        cause: "search_process_stopped",
        nextStartAt: "2026-11-06T15:51:00.000Z",
      },
    ],
    [
      "search unavailable while it starts",
      503,
      {
        error: "search_unavailable",
        cause: "search_process_did_not_start",
        next_start_at: null,
      },
      {
        kind: "search_unavailable",
        cause: "search_process_did_not_start",
        nextStartAt: null,
      },
    ],
    [
      "search unavailable because its index couldn't be written",
      503,
      {
        error: "search_unavailable",
        cause: "index_write_failed",
        next_start_at: null,
      },
      {
        kind: "search_unavailable",
        cause: "index_write_failed",
        nextStartAt: null,
      },
    ],
    [
      "search unavailable because the index needs a rebuild",
      503,
      {
        error: "search_unavailable",
        cause: "index_needs_rebuild",
        next_start_at: null,
      },
      {
        kind: "search_unavailable",
        cause: "index_needs_rebuild",
        nextStartAt: null,
      },
    ],
    [
      "a search the process didn't answer",
      503,
      { error: "search_did_not_answer" },
      { kind: "search_did_not_answer" },
    ],
    [
      "a search that wasn't recorded",
      503,
      { error: "access_not_recorded" },
      { kind: "access_not_recorded" },
    ],
  ])("reads %s", async (_name, status, body, expected) => {
    const { fetch } = answer(status, body);
    expect(await searchMessages(query, fetch)).toEqual(expected);
  });

  test.each([
    ["a marked 500", answer(500, { error: "internal_error" }).fetch],
    [
      "an unknown field",
      answer(400, { error: "invalid_fields", fields: ["sender"] }).fetch,
    ],
    [
      "an unknown cause",
      answer(503, {
        error: "search_unavailable",
        cause: "storage_full",
        next_start_at: null,
      }).fetch,
    ],
    [
      "a next start that isn't a time",
      answer(503, {
        error: "search_unavailable",
        cause: "search_process_stopped",
        next_start_at: "soon",
      }).fetch,
    ],
    [
      "no next start",
      answer(503, {
        error: "search_unavailable",
        cause: "search_process_stopped",
      }).fetch,
    ],
    [
      "results with no count left out",
      answer(200, { ...results, not_included: undefined }).fetch,
    ],
    [
      "results with no full list flag",
      answer(200, { ...results, full_list: undefined }).fetch,
    ],
    [
      "results with no incomplete flag",
      answer(200, { ...results, may_be_incomplete: undefined }).fetch,
    ],
    [
      "results with a broken row",
      answer(200, { ...results, items: [{ ...row, processing: "parsed" }] })
        .fetch,
    ],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await searchMessages(query, fetch)).toEqual({ kind: "unavailable" });
  });
});

describe("startRebuild", () => {
  test("sends POST with no body and reads the running rebuild", async () => {
    const { fetch, calls } = answer(202, {
      rebuild: {
        id: 4,
        started_at: "2026-11-15T08:00:00.000Z",
        started_by: "admin@example.test",
      },
    });
    expect(await startRebuild(fetch)).toEqual({
      kind: "ok",
      value: {
        id: 4,
        startedAt: "2026-11-15T08:00:00.000Z",
        startedBy: "admin@example.test",
      },
    });
    expect(calls[0].url).toBe("/api/search/rebuild");
    expect(calls[0].init?.method).toBe("POST");
    expect(calls[0].init?.body).toBeUndefined();
  });

  test("reads not_enough_space with the space it needs", async () => {
    const { fetch } = answer(409, {
      error: "not_enough_space",
      needed_bytes: 8589934592,
      free_bytes: 6442450944,
    });
    expect(await startRebuild(fetch)).toEqual({
      kind: "not_enough_space",
      neededBytes: 8589934592,
      freeBytes: 6442450944,
    });
  });

  test.each([
    [409, "rebuild_running"],
    [409, "no_index"],
    [503, "search_unavailable"],
  ] as const)("reads %d %s", async (status, error) => {
    const { fetch } = answer(status, { error });
    expect(await startRebuild(fetch)).toEqual({ kind: error });
  });

  test.each([
    [
      "not_enough_space without its sizes",
      answer(409, { error: "not_enough_space" }).fetch,
      "unavailable",
    ],
    [
      "an error the interface doesn't know",
      answer(409, { error: "too_soon" }).fetch,
      "unavailable",
    ],
    ["a 202 without the rebuild", answer(202, {}).fetch, "unavailable"],
    [
      "a server error",
      answer(500, { error: "internal_error" }).fetch,
      "unavailable",
    ],
    ["a timeout", failing(timeout), "unavailable"],
  ] as const)("reads %s as %s", async (_name, fetch, kind) => {
    expect(await startRebuild(fetch)).toEqual({ kind });
  });
});

describe("selectAllResults", () => {
  const query: SearchQuery = {
    words: "quartals müller",
    from: "anna@example.com",
    to: "",
    subject: "",
    attachment: "",
    listDateFrom: "2026-01-01T00:00:00.000+01:00",
    listDateBefore: null,
    hasAttachments: true,
    page: 3,
  };
  const found = {
    messages: [
      { id: 17, size: 18_234 },
      { id: 9, size: 2_048 },
    ],
    not_included: 3,
    full_list: false,
  };

  // The words name people and topics, so they travel only in the body.
  test("posts the search without its page, never in the address", async () => {
    const { fetch, calls } = answer(200, found);
    await selectAllResults(query, fetch);
    expect(calls[0].url).toBe("/api/search/ids");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      words: "quartals müller",
      from: "anna@example.com",
      to: "",
      subject: "",
      attachment: "",
      list_date_from: "2026-01-01T00:00:00.000+01:00",
      list_date_before: null,
      has_attachments: true,
    });
  });

  test("reads every result's ID and size, and what isn't included", async () => {
    const { fetch } = answer(200, found);
    expect(await selectAllResults(query, fetch)).toEqual({
      kind: "ok",
      value: { messages: found.messages, notIncluded: 3, fullList: false },
    });
  });

  test("reads the full list", async () => {
    const { fetch } = answer(200, {
      ...found,
      not_included: 0,
      full_list: true,
    });
    const result = await selectAllResults(query, fetch);
    expect(result.kind === "ok" && result.value.fullList).toBe(true);
  });

  test.each([
    ["results", "too_many_results"],
    ["the full list", "too_many_messages"],
  ])("reads %s past the limit with the total", async (_name, error) => {
    const { fetch } = answer(409, { error, total: 10_312 });
    expect(await selectAllResults(query, fetch)).toEqual({
      kind: "too_many",
      total: 10_312,
    });
  });

  test.each([
    [
      "the fields that broke a rule",
      400,
      { error: "invalid_fields", fields: ["words"] },
      { kind: "invalid_fields", fields: ["words"] },
    ],
    [
      "a search that took too long",
      422,
      { error: "search_took_too_long" },
      { kind: "search_took_too_long" },
    ],
    [
      "search unavailable",
      503,
      {
        error: "search_unavailable",
        cause: "search_process_stopped",
        next_start_at: "2026-11-06T15:51:00.000Z",
      },
      {
        kind: "search_unavailable",
        cause: "search_process_stopped",
        nextStartAt: "2026-11-06T15:51:00.000Z",
      },
    ],
    [
      "a search the process didn't answer",
      503,
      { error: "search_did_not_answer" },
      { kind: "search_did_not_answer" },
    ],
    [
      "a search that wasn't recorded",
      503,
      { error: "access_not_recorded" },
      { kind: "access_not_recorded" },
    ],
  ])("reads %s", async (_name, status, body, expected) => {
    const { fetch } = answer(status, body);
    expect(await selectAllResults(query, fetch)).toEqual(expected);
  });

  test.each([
    ["a page too deep", answer(400, { error: "page_too_deep" }).fetch],
    [
      "results with no count left out",
      answer(200, { ...found, not_included: undefined }).fetch,
    ],
    [
      "results with no full list flag",
      answer(200, { ...found, full_list: undefined }).fetch,
    ],
    [
      "a broken message",
      answer(200, { ...found, messages: [{ id: "17", size: 1 }] }).fetch,
    ],
    [
      "a past-the-limit answer without its total",
      answer(409, { error: "too_many_results" }).fetch,
    ],
    ["a server error", answer(500, { error: "internal_error" }).fetch],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await selectAllResults(query, fetch)).toEqual({
      kind: "unavailable",
    });
  });
});
