import { describe, expect, test } from "vitest";

import {
  deleteMessage,
  problemOperation,
  addSource,
  attachmentAddress,
  checkNewSource,
  checkSource,
  editSource,
  getMessage,
  getMessageContent,
  getMessageText,
  getSession,
  getStatus,
  listMessages,
  listProcessingProblems,
  listSources,
  parseExport,
  parseMessage,
  pauseSource,
  previewAddress,
  readExport,
  readSource,
  removeSource,
  resumeSource,
  searchMessages,
  selectAllMessages,
  selectAllProcessingProblems,
  selectAllResults,
  SIGN_IN_TIMEOUT_MS,
  signIn,
  signOut,
  startExport,
  startRebuild,
  syncSource,
  type Fetch,
  type SearchQuery,
} from "./api";

// API results: every call ends in success, session_ended for a marked 401, or
// unavailable for anything else.

const HASH = "ea9449bf2f2e4ba3d3c4f3d61a1f6b8e0c3e5f8b0a9d2c7e6f5a4b3c2d1e0f9a";

interface Call {
  url: string;
  init: RequestInit | undefined;
}

function answer(
  status: number,
  body: unknown,
  { marked = true } = {},
): { fetch: Fetch; calls: Call[] } {
  const calls: Call[] = [];
  const fetch: Fetch = async (input, init) => {
    calls.push({ url: String(input), init });
    const headers = new Headers({ "Content-Type": "application/json" });
    if (marked) headers.set("MailArkiv-Response", "1");
    const text =
      body === undefined
        ? null
        : typeof body === "string"
          ? body
          : JSON.stringify(body);
    return new Response(text, { status, headers });
  };
  return { fetch, calls };
}

function failing(error: unknown): Fetch {
  return async () => {
    throw error;
  };
}

const networkError = new TypeError("Failed to fetch");
const timeout = new DOMException("The operation timed out.", "TimeoutError");

describe("getSession", () => {
  test("reads the problem count and the time left", async () => {
    const { fetch, calls } = answer(200, {
      problem_count: 2,
      expires_in: 39599,
    });
    expect(await getSession(fetch)).toEqual({
      kind: "ok",
      value: { problemCount: 2, expiresIn: 39599 },
    });
    expect(calls[0].url).toBe("/api/session");
  });

  test("gives every call a timeout signal", async () => {
    const { fetch, calls } = answer(200, { problem_count: 0, expires_in: 60 });
    await getSession(fetch);
    expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
  });

  test("a marked 401 means the session ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await getSession(fetch)).toEqual({ kind: "session_ended" });
  });

  test.each([
    [
      "an unmarked 401",
      answer(401, { error: "no_session" }, { marked: false }).fetch,
    ],
    ["a marked 500", answer(500, { error: "internal_error" }).fetch],
    [
      "an unmarked 200",
      answer(200, { problem_count: 0, expires_in: 60 }, { marked: false })
        .fetch,
    ],
    [
      "an unmarked 502",
      answer(502, "<html>Bad Gateway</html>", { marked: false }).fetch,
    ],
    ["a body that doesn't parse", answer(200, "{").fetch],
    [
      "a count as text",
      answer(200, { problem_count: "0", expires_in: 60 }).fetch,
    ],
    ["no count", answer(200, { expires_in: 60 }).fetch],
    ["no time left", answer(200, { problem_count: 0 }).fetch],
    [
      "a negative time left",
      answer(200, { problem_count: 0, expires_in: -1 }).fetch,
    ],
    [
      "a fractional time left",
      answer(200, { problem_count: 0, expires_in: 1.5 }).fetch,
    ],
    ["a network error", failing(networkError)],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await getSession(fetch)).toEqual({ kind: "unavailable" });
  });
});

// The problem list takes the list's query and answers with its rows.
describe("listProcessingProblems", () => {
  test("asks for the page as typed", async () => {
    const { fetch, calls } = answer(200, {
      items: [],
      page: 3,
      page_size: 50,
      total: 101,
    });
    expect(await listProcessingProblems("3", fetch)).toEqual({
      kind: "ok",
      value: { items: [], page: 3, pageSize: 50, total: 101 },
    });
    expect(calls[0].url).toBe("/api/processing-problems?page=3");
  });

  test("asks for no page when none is given", async () => {
    const { fetch, calls } = answer(200, {
      items: [],
      page: 1,
      page_size: 50,
      total: 0,
    });
    await listProcessingProblems(null, fetch);
    expect(calls[0].url).toBe("/api/processing-problems");
  });

  test("a marked 401 means the session ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await listProcessingProblems(null, fetch)).toEqual({
      kind: "session_ended",
    });
  });
});

describe("listMessages", () => {
  const item = {
    id: 17,
    content_hash: HASH,
    size: 31,
    processing: "not_processed",
    list_date: "2026-11-06T15:50:52.123Z",
    list_date_is_archive_time: true,
    sender: null,
    subject: null,
    has_attachments: false,
    observation_count: 3,
    latest: {
      source_type: "manual_import",
      observed_at: "2026-11-06T15:50:52.123Z",
      account_email: "admin@example.test",
      file_name: null,
    },
  };
  const collected = {
    id: 18,
    content_hash: HASH,
    size: 42,
    processing: "processed",
    list_date: "2026-11-02T08:14:55.000Z",
    list_date_is_archive_time: false,
    sender: { name: "Anna Schmidt", address: "anna@example.com", more: 0 },
    subject: "Quartalsbericht Q3",
    has_attachments: true,
    observation_count: 1,
    latest: {
      source_type: "imap_collection",
      observed_at: "2026-11-08T09:10:04.123Z",
      source: {
        id: 3,
        name: "Anna",
        host: "imap.example.test",
        user_name: "anna@example.test",
        removed: false,
      },
      folder: "Entwürfe",
      received_at: "2026-11-08T09:07:55.000Z",
    },
  };

  test("reads a page with both kinds of latest entry", async () => {
    const { fetch, calls } = answer(200, {
      items: [collected, item],
      page: 2,
      page_size: 50,
      total: 52,
    });
    expect(await listMessages("2", fetch)).toEqual({
      kind: "ok",
      value: {
        items: [
          {
            id: 18,
            contentHash: HASH,
            size: 42,
            processing: "processed",
            listDate: "2026-11-02T08:14:55.000Z",
            listDateIsArchiveTime: false,
            sender: {
              name: "Anna Schmidt",
              address: "anna@example.com",
              more: 0,
            },
            subject: "Quartalsbericht Q3",
            hasAttachments: true,
            observationCount: 1,
            latest: {
              sourceType: "imap_collection",
              observedAt: "2026-11-08T09:10:04.123Z",
              source: {
                id: 3,
                name: "Anna",
                host: "imap.example.test",
                userName: "anna@example.test",
                removed: false,
              },
              folder: "Entwürfe",
              receivedAt: "2026-11-08T09:07:55.000Z",
            },
          },
          {
            id: 17,
            contentHash: HASH,
            size: 31,
            processing: "not_processed",
            listDate: "2026-11-06T15:50:52.123Z",
            listDateIsArchiveTime: true,
            sender: null,
            subject: null,
            hasAttachments: false,
            observationCount: 3,
            latest: {
              sourceType: "manual_import",
              observedAt: "2026-11-06T15:50:52.123Z",
              accountEmail: "admin@example.test",
              fileName: null,
            },
          },
        ],
        page: 2,
        pageSize: 50,
        total: 52,
      },
    });
    expect(calls[0].url).toBe("/api/messages?page=2");
  });

  test("asks for no page when none is given", async () => {
    const { fetch, calls } = answer(200, {
      items: [],
      page: 1,
      page_size: 50,
      total: 0,
    });
    await listMessages(null, fetch);
    expect(calls[0].url).toBe("/api/messages");
  });

  // A hand-edited ?page= goes to the server as typed, which answers 400.
  test("passes a page as typed", async () => {
    const { fetch, calls } = answer(400, { error: "bad_page" });
    expect(await listMessages("two&x=1", fetch)).toEqual({
      kind: "unavailable",
    });
    expect(calls[0].url).toBe("/api/messages?page=two%26x%3D1");
  });

  test("a marked 401 means the session ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await listMessages(null, fetch)).toEqual({ kind: "session_ended" });
  });

  test.each([
    ["a bad page", answer(400, { error: "bad_page" }).fetch],
    ["a marked 500", answer(500, { error: "internal_error" }).fetch],
    ["no items", answer(200, { page: 1, page_size: 50, total: 0 }).fetch],
    [
      "a broken item",
      answer(200, {
        items: [{ ...item, id: "17" }],
        page: 1,
        page_size: 50,
        total: 1,
      }).fetch,
    ],
    [
      "an item with the old import fields",
      answer(200, {
        items: [
          {
            id: 17,
            content_hash: HASH,
            size: 31,
            file_name: null,
            imported_at: "2026-11-06T15:50:52.123Z",
            import_count: 3,
          },
        ],
        page: 1,
        page_size: 50,
        total: 1,
      }).fetch,
    ],
    [
      "an item with no latest entry",
      answer(200, {
        items: [{ ...item, latest: null }],
        page: 1,
        page_size: 50,
        total: 1,
      }).fetch,
    ],
    [
      "an item with no count",
      answer(200, {
        items: [{ ...item, observation_count: undefined }],
        page: 1,
        page_size: 50,
        total: 1,
      }).fetch,
    ],
    [
      "a latest entry of an unknown source type",
      answer(200, {
        items: [{ ...item, latest: { ...item.latest, source_type: "pop3" } }],
        page: 1,
        page_size: 50,
        total: 1,
      }).fetch,
    ],
    ["no total", answer(200, { items: [], page: 1, page_size: 50 }).fetch],
    ["a network error", failing(networkError)],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await listMessages(null, fetch)).toEqual({ kind: "unavailable" });
  });
});

describe("parseMessage", () => {
  const row = {
    id: 17,
    content_hash: HASH,
    size: 18234,
    processing: "processed",
    list_date: "2026-11-02T08:14:55.000Z",
    list_date_is_archive_time: false,
    sender: { name: "Anna Schmidt", address: "anna@example.com", more: 2 },
    subject: "Quartalsbericht Q3",
    has_attachments: true,
    observation_count: 2,
    latest: {
      source_type: "manual_import",
      observed_at: "2026-11-06T15:50:52.123Z",
      account_email: "admin@example.test",
      file_name: "q3.eml",
    },
  };

  test("reads the contract's row", () => {
    expect(parseMessage(row)).toEqual({
      id: 17,
      contentHash: HASH,
      size: 18234,
      processing: "processed",
      listDate: "2026-11-02T08:14:55.000Z",
      listDateIsArchiveTime: false,
      sender: { name: "Anna Schmidt", address: "anna@example.com", more: 2 },
      subject: "Quartalsbericht Q3",
      hasAttachments: true,
      observationCount: 2,
      latest: {
        sourceType: "manual_import",
        observedAt: "2026-11-06T15:50:52.123Z",
        accountEmail: "admin@example.test",
        fileName: "q3.eml",
      },
    });
  });

  test.each([
    "not_processed",
    "processed",
    "processed_with_problems",
    "unreadable",
  ])("reads processing %s", (processing) => {
    expect(parseMessage({ ...row, processing })?.processing).toBe(processing);
  });

  test("reads a sender with only an address, or only a name", () => {
    expect(
      parseMessage({
        ...row,
        sender: { name: null, address: "anna@example.com", more: 0 },
      })?.sender,
    ).toEqual({ name: null, address: "anna@example.com", more: 0 });
    expect(
      parseMessage({
        ...row,
        sender: { name: "Undisclosed recipients", address: null, more: 0 },
      })?.sender,
    ).toEqual({ name: "Undisclosed recipients", address: null, more: 0 });
  });

  test("reads a row with no summary", () => {
    expect(parseMessage({ ...row, sender: null, subject: null })).toMatchObject(
      { sender: null, subject: null },
    );
  });

  // The names are untrusted, so they come through as sent, codes and all.
  test("reads a row whose latest entry is an archive import", () => {
    const latest = {
      source_type: "archive_import",
      observed_at: "2026-12-11T10:02:03.456Z",
      source_label: "MailArchiva",
      archive_name: "export.tar.gz",
      entry_path: "ab/cd/\u202Egpj.eml\u0007",
    };
    expect(parseMessage({ ...row, latest })?.latest).toEqual({
      sourceType: "archive_import",
      observedAt: "2026-12-11T10:02:03.456Z",
      sourceLabel: "MailArchiva",
      archiveName: "export.tar.gz",
      entryPath: "ab/cd/\u202Egpj.eml\u0007",
    });
  });

  test.each([
    ["an unknown processing word", { ...row, processing: "parsed" }],
    ["no processing word", { ...row, processing: undefined }],
    ["a list date that isn't a time", { ...row, list_date: "yesterday" }],
    ["no archive time flag", { ...row, list_date_is_archive_time: undefined }],
    ["a sender as text", { ...row, sender: "anna@example.com" }],
    [
      "a sender with no count",
      { ...row, sender: { name: null, address: "a@example.com" } },
    ],
    [
      "a sender with a negative count",
      { ...row, sender: { name: null, address: "a@example.com", more: -1 } },
    ],
    [
      "a sender with a number for a name",
      { ...row, sender: { name: 7, address: null, more: 0 } },
    ],
    ["a subject that isn't text", { ...row, subject: 7 }],
    ["no attachments flag", { ...row, has_attachments: undefined }],
    [
      "an archive import with an empty entry path",
      {
        ...row,
        latest: {
          source_type: "archive_import",
          observed_at: "2026-12-11T10:02:03.456Z",
          source_label: "MailArchiva",
          archive_name: "export.tar.gz",
          entry_path: "",
        },
      },
    ],
  ])("%s is no row", (_name, value) => {
    expect(parseMessage(value)).toBeNull();
  });
});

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
        items: [parseMessage(row)],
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
  ])("reads %s", async (_name, status, body, expected) => {
    const { fetch } = answer(status, body);
    expect(await searchMessages(query, fetch)).toEqual(expected);
  });

  test("a marked 401 means the session ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await searchMessages(query, fetch)).toEqual({
      kind: "session_ended",
    });
  });

  test.each([
    [
      "an unmarked 503",
      answer(503, "<html>Unavailable</html>", { marked: false }).fetch,
    ],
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
    ["a network error", failing(networkError)],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await searchMessages(query, fetch)).toEqual({ kind: "unavailable" });
  });
});

describe("signIn", () => {
  test("sends the credentials as JSON and succeeds on a marked 204", async () => {
    const { fetch, calls } = answer(204, undefined);
    expect(
      await signIn("admin@example.test", "correct horse battery", fetch),
    ).toEqual({ kind: "ok" });
    expect(calls[0].url).toBe("/api/session");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      email: "admin@example.test",
      password: "correct horse battery",
    });
    expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
  });

  test("a marked 401 means wrong credentials", async () => {
    const { fetch } = answer(401, { error: "invalid_credentials" });
    expect(await signIn("a@example.test", "x", fetch)).toEqual({
      kind: "invalid",
    });
  });

  test("a marked 429 means blocked", async () => {
    const { fetch } = answer(429, { error: "sign_in_blocked" });
    expect(await signIn("a@example.test", "x", fetch)).toEqual({
      kind: "blocked",
    });
  });

  // A failure must never show the wrong-password message.
  test.each([
    ["an unmarked 401", answer(401, "", { marked: false }).fetch],
    ["an unmarked 204", answer(204, undefined, { marked: false }).fetch],
    ["an unmarked 429", answer(429, "", { marked: false }).fetch],
    ["a marked 500", answer(500, { error: "internal_error" }).fetch],
    ["sign-in overload", answer(503, { error: "sign_in_unavailable" }).fetch],
    ["an unmarked 502", answer(502, "", { marked: false }).fetch],
    ["a network error", failing(networkError)],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await signIn("a@example.test", "x", fetch)).toEqual({
      kind: "unavailable",
    });
  });
});

describe("signOut", () => {
  test("sends DELETE and succeeds on a marked 204", async () => {
    const { fetch, calls } = answer(204, undefined);
    expect(await signOut(fetch)).toEqual({ kind: "ok" });
    expect(calls[0].url).toBe("/api/session");
    expect(calls[0].init?.method).toBe("DELETE");
    expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
  });

  // The session had already ended, so the browser is signed out either way.
  test("a marked 401 means the session ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await signOut(fetch)).toEqual({ kind: "session_ended" });
  });

  // The administrator is told they're still signed in.
  test.each([
    ["an unmarked 204", answer(204, undefined, { marked: false }).fetch],
    ["an unmarked 401", answer(401, "", { marked: false }).fetch],
    ["a marked 403", answer(403, { error: "cross_origin" }).fetch],
    ["a marked 500", answer(500, { error: "internal_error" }).fetch],
    ["an unmarked 502", answer(502, "", { marked: false }).fetch],
    ["a network error", failing(networkError)],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await signOut(fetch)).toEqual({ kind: "unavailable" });
  });
});

describe("getMessage", () => {
  const OBSERVATION = {
    source_type: "manual_import",
    observed_at: "2026-11-06T15:50:52.123Z",
    account_email: "admin@example.test",
    file_name: "invoice.eml",
  };
  const COLLECTION = {
    source_type: "imap_collection",
    observed_at: "2026-11-08T09:10:04.123Z",
    source: {
      id: 3,
      name: "Anna",
      host: "imap.example.test",
      user_name: "anna@example.test",
      removed: false,
    },
    folder: "INBOX",
    received_at: "2026-11-08T09:07:55.000Z",
  };
  const ARCHIVE = {
    source_type: "archive_import",
    observed_at: "2026-12-11T10:02:03.456Z",
    source_label: "MailArchiva",
    archive_name: "export.tar.gz",
    entry_path: "ab/cd/1234.eml",
  };
  const HISTORY = {
    id: 17,
    content_hash: HASH,
    size: 31,
    observations: [
      COLLECTION,
      // A removed source keeps its labels, and a server may report no time.
      {
        ...COLLECTION,
        source: { ...COLLECTION.source, removed: true },
        folder: "Entwürfe",
        received_at: null,
      },
      OBSERVATION,
      { ...OBSERVATION, file_name: null },
    ],
  };

  test("reads the contract's history, keeping its order", async () => {
    const { fetch, calls } = answer(200, HISTORY);
    expect(await getMessage("17", fetch)).toEqual({
      kind: "ok",
      value: {
        id: 17,
        contentHash: HASH,
        size: 31,
        observations: [
          {
            sourceType: "imap_collection",
            observedAt: "2026-11-08T09:10:04.123Z",
            source: {
              id: 3,
              name: "Anna",
              host: "imap.example.test",
              userName: "anna@example.test",
              removed: false,
            },
            folder: "INBOX",
            receivedAt: "2026-11-08T09:07:55.000Z",
          },
          {
            sourceType: "imap_collection",
            observedAt: "2026-11-08T09:10:04.123Z",
            source: {
              id: 3,
              name: "Anna",
              host: "imap.example.test",
              userName: "anna@example.test",
              removed: true,
            },
            folder: "Entwürfe",
            receivedAt: null,
          },
          {
            sourceType: "manual_import",
            observedAt: "2026-11-06T15:50:52.123Z",
            accountEmail: "admin@example.test",
            fileName: "invoice.eml",
          },
          {
            sourceType: "manual_import",
            observedAt: "2026-11-06T15:50:52.123Z",
            accountEmail: "admin@example.test",
            fileName: null,
          },
        ],
      },
    });
    expect(calls[0].url).toBe("/api/messages/17");
    expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
  });

  test("reads an archive import's entry beside an import's", async () => {
    const { fetch } = answer(200, {
      ...HISTORY,
      observations: [ARCHIVE, OBSERVATION],
    });
    expect(await getMessage("17", fetch)).toEqual({
      kind: "ok",
      value: {
        id: 17,
        contentHash: HASH,
        size: 31,
        observations: [
          {
            sourceType: "archive_import",
            observedAt: "2026-12-11T10:02:03.456Z",
            sourceLabel: "MailArchiva",
            archiveName: "export.tar.gz",
            entryPath: "ab/cd/1234.eml",
          },
          {
            sourceType: "manual_import",
            observedAt: "2026-11-06T15:50:52.123Z",
            accountEmail: "admin@example.test",
            fileName: "invoice.eml",
          },
        ],
      },
    });
  });

  // One broken entry makes the whole history unavailable, as for the other
  // kinds, so a drawer never shows an entry with a name left out.
  test.each([
    ["no label", { source_label: undefined }],
    ["a null label", { source_label: null }],
    ["an empty label", { source_label: "" }],
    ["a label that isn't text", { source_label: 7 }],
    ["no archive name", { archive_name: undefined }],
    ["a null archive name", { archive_name: null }],
    ["an empty archive name", { archive_name: "" }],
    ["an archive name that isn't text", { archive_name: false }],
    ["no entry path", { entry_path: undefined }],
    ["a null entry path", { entry_path: null }],
    ["an empty entry path", { entry_path: "" }],
    ["an entry path that isn't text", { entry_path: ["ab", "cd.eml"] }],
    ["no time", { observed_at: undefined }],
    ["a time that can't be read", { observed_at: "soon" }],
  ])(
    "reads an archive import with %s as unavailable",
    async (_name, change) => {
      const { fetch } = answer(200, {
        ...HISTORY,
        observations: [{ ...ARCHIVE, ...change }],
      });
      expect(await getMessage("17", fetch)).toEqual({ kind: "unavailable" });
    },
  );

  test("escapes an ID typed into the address", async () => {
    const { fetch, calls } = answer(404, { error: "not_found" });
    await getMessage("1/original?x=1", fetch);
    expect(calls[0].url).toBe("/api/messages/1%2Foriginal%3Fx%3D1");
  });

  test("reads a marked 401 as session_ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await getMessage("17", fetch)).toEqual({ kind: "session_ended" });
  });

  test.each([
    ["an unknown ID", 404, { error: "not_found" }],
    ["a server error", 500, { error: "internal_error" }],
    ["a body that isn't JSON", 200, "<!doctype html>"],
    ["no observations field", 200, { ...HISTORY, observations: undefined }],
    ["a short hash", 200, { ...HISTORY, content_hash: "ea94" }],
    [
      "a source type the interface doesn't know",
      200,
      {
        ...HISTORY,
        observations: [{ ...OBSERVATION, source_type: "imap" }],
      },
    ],
    [
      "a time that can't be read",
      200,
      { ...HISTORY, observations: [{ ...OBSERVATION, observed_at: "soon" }] },
    ],
    [
      "an observation with no account",
      200,
      {
        ...HISTORY,
        observations: [{ ...OBSERVATION, account_email: undefined }],
      },
    ],
    [
      "a collection with no folder",
      200,
      { ...HISTORY, observations: [{ ...COLLECTION, folder: undefined }] },
    ],
    [
      "a collection with no source",
      200,
      { ...HISTORY, observations: [{ ...COLLECTION, source: null }] },
    ],
    [
      "a collection source with no removed flag",
      200,
      {
        ...HISTORY,
        observations: [
          {
            ...COLLECTION,
            source: { ...COLLECTION.source, removed: undefined },
          },
        ],
      },
    ],
    [
      "a collection source with a text ID",
      200,
      {
        ...HISTORY,
        observations: [
          { ...COLLECTION, source: { ...COLLECTION.source, id: "3" } },
        ],
      },
    ],
    [
      "a received time that can't be read",
      200,
      { ...HISTORY, observations: [{ ...COLLECTION, received_at: "soon" }] },
    ],
    [
      "a collection with no received time field",
      200,
      { ...HISTORY, observations: [{ ...COLLECTION, received_at: undefined }] },
    ],
  ])("reads %s as unavailable", async (_name, status, body) => {
    const { fetch } = answer(status, body);
    expect(await getMessage("17", fetch)).toEqual({ kind: "unavailable" });
  });

  test("reads an unmarked answer as unavailable", async () => {
    const { fetch } = answer(200, HISTORY, { marked: false });
    expect(await getMessage("17", fetch)).toEqual({ kind: "unavailable" });
  });

  test("reads a network error as unavailable", async () => {
    expect(await getMessage("17", failing(networkError))).toEqual({
      kind: "unavailable",
    });
  });
});

// The contract's example problem sources.
const PROBLEM_SOURCES = [
  {
    id: 3,
    name: "Anna",
    category: "timed_out",
    since: "2026-11-08T09:15:00.000Z",
    failed_attempts: 3,
  },
  {
    id: 5,
    name: "Office",
    category: "folder_unavailable",
    since: "2026-11-08T08:00:00.000Z",
    failed_attempts: null,
  },
];

// The contract's search object, during a rebuild.
const SEARCH = {
  state: "available",
  next_start_at: null,
  needs_rebuild: null,
  restarts: 2,
  indexing: {
    state: "rebuilding",
    waiting: 12,
    done: 1200000,
    to_do: 5000000,
    free_bytes: 41234567890,
    pause_below_bytes: 2147483648,
    resume_at_bytes: 3221225472,
  },
  rebuild: {
    id: 4,
    started_at: "2026-11-15T08:00:00.000Z",
    started_by: "admin@example.test",
  },
};

const PARSED_SEARCH = {
  state: "available",
  nextStartAt: null,
  needsRebuild: null,
  restarts: 2,
  indexing: {
    state: "rebuilding",
    waiting: 12,
    done: 1200000,
    toDo: 5000000,
    freeBytes: 41234567890,
    pauseBelowBytes: 2147483648,
    resumeAtBytes: 3221225472,
  },
  rebuild: {
    id: 4,
    startedAt: "2026-11-15T08:00:00.000Z",
    startedBy: "admin@example.test",
  },
};

/** A detail with none of its keys set. */
const NO_DETAIL = {
  exitStatus: null,
  signal: null,
  cause: null,
  operation: null,
  generationId: null,
  rebuildId: null,
  firstMessageId: null,
  lastMessageId: null,
  freeBytes: null,
};

describe("getStatus", () => {
  const STATUS = {
    started_at: "2026-11-06T15:00:00.000Z",
    processing: {
      not_processed: 1204,
      processed_with_problems: 3,
      unreadable: 1,
    },
    search: SEARCH,
    recovery: {
      finished_at: "2026-11-06T15:00:00.410Z",
      temp_files_removed: 1,
      temp_files_not_removed: 0,
      unreferenced_found: 1,
    },
    sources: [],
    unreferenced: [{ content_hash: HASH, size: 2048 }],
    failures: [
      {
        at: "2026-11-06T15:20:00.000Z",
        category: "stored_original_damaged",
        message_id: 17,
        content_hash: HASH,
        restored: false,
        repeats: 1,
        last_at: "2026-11-06T15:20:00.000Z",
      },
      {
        at: "2026-11-06T15:21:00.000Z",
        category: "temp_file_not_removed",
        restored: false,
        repeats: 1,
        last_at: "2026-11-06T15:21:00.000Z",
      },
    ],
  };

  test("reads the contract's status, keeping its order", async () => {
    const { fetch, calls } = answer(200, STATUS);
    expect(await getStatus(fetch)).toEqual({
      kind: "ok",
      value: {
        startedAt: "2026-11-06T15:00:00.000Z",
        processing: {
          notProcessed: 1204,
          processedWithProblems: 3,
          unreadable: 1,
        },
        search: PARSED_SEARCH,
        recovery: {
          finishedAt: "2026-11-06T15:00:00.410Z",
          tempFilesRemoved: 1,
          tempFilesNotRemoved: 0,
          unreferencedFound: 1,
        },
        sources: [],
        unreferenced: [{ contentHash: HASH, size: 2048 }],
        failures: [
          {
            at: "2026-11-06T15:20:00.000Z",
            category: "stored_original_damaged",
            messageId: 17,
            contentHash: HASH,
            restored: false,
            source: null,
            repeats: 1,
            lastAt: "2026-11-06T15:20:00.000Z",
            detail: null,
          },
          {
            at: "2026-11-06T15:21:00.000Z",
            category: "temp_file_not_removed",
            messageId: null,
            contentHash: null,
            restored: false,
            source: null,
            repeats: 1,
            lastAt: "2026-11-06T15:21:00.000Z",
            detail: null,
          },
        ],
      },
    });
    expect(calls[0].url).toBe("/api/status");
    expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
  });

  test("reads a search that is starting again", async () => {
    const { fetch } = answer(200, {
      ...STATUS,
      search: {
        ...SEARCH,
        state: "unavailable",
        next_start_at: "2026-11-15T09:00:04.000Z",
        indexing: {
          ...SEARCH.indexing,
          state: "stopped",
          done: null,
          to_do: null,
          free_bytes: null,
        },
        rebuild: null,
      },
    });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.search).toEqual({
      ...PARSED_SEARCH,
      state: "unavailable",
      nextStartAt: "2026-11-15T09:00:04.000Z",
      indexing: {
        ...PARSED_SEARCH.indexing,
        state: "stopped",
        done: null,
        toDo: null,
        freeBytes: null,
      },
      rebuild: null,
    });
  });

  test.each([
    "search_process_stopped",
    "index_maintenance_failed",
    "index_damaged",
  ])("reads a search that needs a rebuild after %s", async (cause) => {
    const { fetch } = answer(200, {
      ...STATUS,
      search: {
        ...SEARCH,
        state: "needs_rebuild",
        needs_rebuild: { cause, since: "2026-11-15T09:00:01.000Z" },
        indexing: { ...SEARCH.indexing, state: "stopped" },
        rebuild: null,
      },
    });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.search.state).toBe("needs_rebuild");
    expect(status.value.search.needsRebuild).toEqual({
      cause,
      since: "2026-11-15T09:00:01.000Z",
    });
  });

  test.each([
    "up_to_date",
    "catching_up",
    "building",
    "rebuilding",
    "paused",
    "stopped",
  ])("reads the indexing state %s", async (state) => {
    const { fetch } = answer(200, {
      ...STATUS,
      search: { ...SEARCH, indexing: { ...SEARCH.indexing, state } },
    });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.search.indexing.state).toBe(state);
  });

  test("reads search failures with their repeats and detail", async () => {
    const { fetch } = answer(200, {
      ...STATUS,
      failures: [
        {
          at: "2026-11-15T09:00:01.000Z",
          category: "search_process_stopped",
          restored: false,
          repeats: 3,
          last_at: "2026-11-15T09:00:09.000Z",
          detail: { signal: 9 },
        },
        {
          at: "2026-11-15T09:01:00.000Z",
          category: "index_write_failed",
          restored: false,
          repeats: 1,
          last_at: "2026-11-15T09:01:00.000Z",
          detail: {
            generation_id: 3,
            first_message_id: 17,
            last_message_id: 40,
            cause: "no_space",
          },
        },
        {
          at: "2026-11-15T09:02:00.000Z",
          category: "search_process_did_not_answer",
          restored: false,
          repeats: 1,
          last_at: "2026-11-15T09:02:00.000Z",
          detail: { operation: "search" },
        },
        {
          at: "2026-11-15T09:03:00.000Z",
          category: "low_disk_space",
          restored: false,
          repeats: 1,
          last_at: "2026-11-15T09:03:00.000Z",
          detail: { free_bytes: 1610612736 },
        },
        {
          at: "2026-11-15T09:04:00.000Z",
          category: "rebuild_failed",
          restored: false,
          repeats: 1,
          last_at: "2026-11-15T09:04:00.000Z",
          detail: { rebuild_id: 4, generation_id: 5 },
        },
        {
          at: "2026-11-15T09:05:00.000Z",
          category: "search_process_stopped",
          restored: false,
          repeats: 1,
          last_at: "2026-11-15T09:05:00.000Z",
          detail: { exit_status: 0 },
        },
      ],
    });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    const common = {
      messageId: null,
      contentHash: null,
      source: null,
      restored: false,
    };
    expect(status.value.failures).toEqual([
      {
        ...common,
        at: "2026-11-15T09:00:01.000Z",
        category: "search_process_stopped",
        repeats: 3,
        lastAt: "2026-11-15T09:00:09.000Z",
        detail: { ...NO_DETAIL, signal: 9 },
      },
      {
        ...common,
        at: "2026-11-15T09:01:00.000Z",
        category: "index_write_failed",
        repeats: 1,
        lastAt: "2026-11-15T09:01:00.000Z",
        detail: {
          ...NO_DETAIL,
          generationId: 3,
          firstMessageId: 17,
          lastMessageId: 40,
          cause: "no_space",
        },
      },
      {
        ...common,
        at: "2026-11-15T09:02:00.000Z",
        category: "search_process_did_not_answer",
        repeats: 1,
        lastAt: "2026-11-15T09:02:00.000Z",
        detail: { ...NO_DETAIL, operation: "search" },
      },
      {
        ...common,
        at: "2026-11-15T09:03:00.000Z",
        category: "low_disk_space",
        repeats: 1,
        lastAt: "2026-11-15T09:03:00.000Z",
        detail: { ...NO_DETAIL, freeBytes: 1610612736 },
      },
      {
        ...common,
        at: "2026-11-15T09:04:00.000Z",
        category: "rebuild_failed",
        repeats: 1,
        lastAt: "2026-11-15T09:04:00.000Z",
        detail: { ...NO_DETAIL, rebuildId: 4, generationId: 5 },
      },
      {
        ...common,
        at: "2026-11-15T09:05:00.000Z",
        category: "search_process_stopped",
        repeats: 1,
        lastAt: "2026-11-15T09:05:00.000Z",
        detail: { ...NO_DETAIL, exitStatus: 0 },
      },
    ]);
  });

  test("reads every failure category", async () => {
    const categories = [
      "storage_full",
      "storage_write_failed",
      "catalog_write_failed",
      "stored_original_missing",
      "stored_original_damaged",
      "temp_file_not_removed",
      "message_too_large",
      "message_removed",
      "search_process_stopped",
      "search_process_did_not_start",
      "search_process_did_not_answer",
      "index_write_failed",
      "index_maintenance_failed",
      "index_needs_rebuild",
      "low_disk_space",
      "rebuild_failed",
    ];
    const failures = categories.map((category) => ({
      at: "2026-11-06T15:20:00.000Z",
      category,
      ...(category.startsWith("message_")
        ? { source_id: 3, source_name: "Anna" }
        : {}),
      restored: false,
      repeats: 1,
      last_at: "2026-11-06T15:20:00.000Z",
    }));
    const { fetch } = answer(200, { ...STATUS, failures });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.failures.map((failure) => failure.category)).toEqual(
      categories,
    );
  });

  test("reads message events with the source they name", async () => {
    const { fetch } = answer(200, {
      ...STATUS,
      failures: [
        {
          at: "2026-11-08T09:00:01.000Z",
          category: "message_too_large",
          source_id: 3,
          source_name: "Anna",
          restored: false,
          repeats: 1,
          last_at: "2026-11-08T09:00:01.000Z",
        },
        {
          at: "2026-11-08T09:05:00.000Z",
          category: "message_removed",
          source_id: 5,
          source_name: "<b>Büro</b>",
          restored: false,
          repeats: 1,
          last_at: "2026-11-08T09:05:00.000Z",
        },
      ],
    });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.failures).toEqual([
      {
        at: "2026-11-08T09:00:01.000Z",
        category: "message_too_large",
        messageId: null,
        contentHash: null,
        source: { id: 3, name: "Anna" },
        restored: false,
        repeats: 1,
        lastAt: "2026-11-08T09:00:01.000Z",
        detail: null,
      },
      {
        at: "2026-11-08T09:05:00.000Z",
        category: "message_removed",
        messageId: null,
        contentHash: null,
        source: { id: 5, name: "<b>Büro</b>" },
        restored: false,
        repeats: 1,
        lastAt: "2026-11-08T09:05:00.000Z",
        detail: null,
      },
    ]);
  });

  test("reads problem sources in the server's order", async () => {
    const { fetch } = answer(200, { ...STATUS, sources: PROBLEM_SOURCES });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.sources).toEqual([
      {
        id: 3,
        name: "Anna",
        category: "timed_out",
        since: "2026-11-08T09:15:00.000Z",
        failedAttempts: 3,
      },
      {
        id: 5,
        name: "Office",
        category: "folder_unavailable",
        since: "2026-11-08T08:00:00.000Z",
        failedAttempts: null,
      },
    ]);
  });

  test("reads a marked 401 as session_ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await getStatus(fetch)).toEqual({ kind: "session_ended" });
  });

  const PROBLEM_SOURCE = PROBLEM_SOURCES[0];
  const FAILURE = STATUS.failures[0];
  const MESSAGE_EVENT = {
    at: "2026-11-08T09:00:01.000Z",
    category: "message_removed",
    source_id: 3,
    source_name: "Anna",
    restored: false,
    repeats: 1,
    last_at: "2026-11-08T09:00:01.000Z",
  };
  const SEARCH_EVENT = {
    at: "2026-11-15T09:00:01.000Z",
    category: "search_process_did_not_start",
    restored: false,
    repeats: 2,
    last_at: "2026-11-15T09:00:02.000Z",
    detail: { cause: "missing" },
  };
  const withIndexing = (change: object) => ({
    ...STATUS,
    search: { ...SEARCH, indexing: { ...SEARCH.indexing, ...change } },
  });
  test.each([
    ["a server error", 500, { error: "internal_error" }],
    ["a body that isn't JSON", 200, "<!doctype html>"],
    ["no recovery result", 200, { ...STATUS, recovery: null }],
    ["no failures field", 200, { ...STATUS, failures: undefined }],
    ["a start time that can't be read", 200, { ...STATUS, started_at: "soon" }],
    [
      "an unreferenced original with a short hash",
      200,
      { ...STATUS, unreferenced: [{ content_hash: "ea94", size: 1 }] },
    ],
    [
      "a category the interface doesn't know",
      200,
      { ...STATUS, failures: [{ ...FAILURE, category: "disk_on_fire" }] },
    ],
    [
      "a failure with no restored flag",
      200,
      { ...STATUS, failures: [{ ...FAILURE, restored: undefined }] },
    ],
    [
      "a failure with a negative message ID",
      200,
      { ...STATUS, failures: [{ ...FAILURE, message_id: -1 }] },
    ],
    [
      "a message event with no source",
      200,
      {
        ...STATUS,
        failures: [
          { ...MESSAGE_EVENT, source_id: undefined, source_name: undefined },
        ],
      },
    ],
    [
      "a message event whose source has no name",
      200,
      { ...STATUS, failures: [{ ...MESSAGE_EVENT, source_name: null }] },
    ],
    [
      "a message event with a negative source ID",
      200,
      { ...STATUS, failures: [{ ...MESSAGE_EVENT, source_id: -3 }] },
    ],
    ["no sources field", 200, { ...STATUS, sources: undefined }],
    [
      "a problem source with a category the interface doesn't know",
      200,
      { ...STATUS, sources: [{ ...PROBLEM_SOURCE, category: "disk_on_fire" }] },
    ],
    [
      "a problem source with an import category",
      200,
      {
        ...STATUS,
        sources: [{ ...PROBLEM_SOURCE, category: "stored_original_missing" }],
      },
    ],
    [
      "a problem source with no start time",
      200,
      { ...STATUS, sources: [{ ...PROBLEM_SOURCE, since: null }] },
    ],
    [
      "a problem source with negative failed attempts",
      200,
      { ...STATUS, sources: [{ ...PROBLEM_SOURCE, failed_attempts: -1 }] },
    ],
    ["no processing counts", 200, { ...STATUS, processing: undefined }],
    [
      "a negative processing count",
      200,
      { ...STATUS, processing: { ...STATUS.processing, unreadable: -1 } },
    ],
    ["no search object", 200, { ...STATUS, search: undefined }],
    [
      "a search state the interface doesn't know",
      200,
      { ...STATUS, search: { ...SEARCH, state: "degraded" } },
    ],
    [
      "an indexing state the interface doesn't know",
      200,
      withIndexing({ state: "compacting" }),
    ],
    [
      "a Needs rebuild cause the interface doesn't know",
      200,
      {
        ...STATUS,
        search: {
          ...SEARCH,
          state: "needs_rebuild",
          needs_rebuild: { cause: "cosmic_ray", since: "2026-11-15T09:00:01Z" },
        },
      },
    ],
    [
      "a next start that can't be read",
      200,
      { ...STATUS, search: { ...SEARCH, next_start_at: "soon" } },
    ],
    [
      "negative restarts",
      200,
      { ...STATUS, search: { ...SEARCH, restarts: -1 } },
    ],
    ["no waiting count", 200, withIndexing({ waiting: undefined })],
    ["no free space threshold", 200, withIndexing({ pause_below_bytes: null })],
    [
      "a free space that isn't a number",
      200,
      withIndexing({ free_bytes: "1" }),
    ],
    [
      "a rebuild with no account",
      200,
      {
        ...STATUS,
        search: { ...SEARCH, rebuild: { ...SEARCH.rebuild, started_by: null } },
      },
    ],
    [
      "a failure with no repeats",
      200,
      { ...STATUS, failures: [{ ...FAILURE, repeats: undefined }] },
    ],
    [
      "a failure that repeated 0 times",
      200,
      { ...STATUS, failures: [{ ...FAILURE, repeats: 0 }] },
    ],
    [
      "a last time that can't be read",
      200,
      { ...STATUS, failures: [{ ...FAILURE, last_at: "later" }] },
    ],
    [
      "a detail cause the interface doesn't know",
      200,
      {
        ...STATUS,
        failures: [{ ...SEARCH_EVENT, detail: { cause: "gremlins" } }],
      },
    ],
    [
      "a detail operation the interface doesn't know",
      200,
      {
        ...STATUS,
        failures: [{ ...SEARCH_EVENT, detail: { operation: "reticulate" } }],
      },
    ],
    [
      "a detail ID that isn't a count",
      200,
      {
        ...STATUS,
        failures: [{ ...SEARCH_EVENT, detail: { generation_id: -3 } }],
      },
    ],
    [
      "a detail that isn't an object",
      200,
      { ...STATUS, failures: [{ ...SEARCH_EVENT, detail: "signal 9" }] },
    ],
  ])("reads %s as unavailable", async (_name, status, body) => {
    const { fetch } = answer(status, body);
    expect(await getStatus(fetch)).toEqual({ kind: "unavailable" });
  });

  test("reads an unmarked answer as unavailable", async () => {
    const { fetch } = answer(200, STATUS, { marked: false });
    expect(await getStatus(fetch)).toEqual({ kind: "unavailable" });
  });

  test("reads a network error as unavailable", async () => {
    expect(await getStatus(failing(networkError))).toEqual({
      kind: "unavailable",
    });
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
      "a marked 401",
      answer(401, { error: "no_session" }).fetch,
      "session_ended",
    ],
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
      "an unmarked 202",
      answer(202, { rebuild: null }, { marked: false }).fetch,
      "unavailable",
    ],
    [
      "a server error",
      answer(500, { error: "internal_error" }).fetch,
      "unavailable",
    ],
    ["a timeout", failing(timeout), "unavailable"],
    ["a network error", failing(networkError), "unavailable"],
  ] as const)("reads %s as %s", async (_name, fetch, kind) => {
    expect(await startRebuild(fetch)).toEqual({ kind });
  });
});

// The contract's list entry, retrying after three timeouts.
const RETRYING = {
  id: 3,
  name: "Anna",
  host: "imap.example.test",
  port: 993,
  security: "tls",
  user_name: "anna@example.test",
  state: "retrying",
  folders: ["INBOX", "Gesendete Objekte"],
  progress: null,
  last_success: { at: "2026-11-08T09:10:00.000Z", archived: 12 },
  collected: 18044,
  next_sync_at: "2026-11-08T09:24:00.000Z",
  paused_at: null,
  failure: {
    category: "timed_out",
    since: "2026-11-08T09:15:00.000Z",
    failed_attempts: 3,
    last_at: "2026-11-08T09:20:00.000Z",
    reply: null,
  },
  problems: { unavailable_folders: 0, waiting_for_retry: 2, not_archived: 1 },
};

const RETRYING_PARSED = {
  id: 3,
  name: "Anna",
  host: "imap.example.test",
  port: 993,
  security: "tls",
  userName: "anna@example.test",
  state: "retrying",
  folders: ["INBOX", "Gesendete Objekte"],
  progress: null,
  lastSuccess: { at: "2026-11-08T09:10:00.000Z", archived: 12 },
  collected: 18044,
  nextSyncAt: "2026-11-08T09:24:00.000Z",
  pausedAt: null,
  failure: {
    category: "timed_out",
    since: "2026-11-08T09:15:00.000Z",
    failedAttempts: 3,
    lastAt: "2026-11-08T09:20:00.000Z",
    reply: null,
  },
  problems: { unavailableFolders: 0, waitingForRetry: 2, notArchived: 1 },
};

// A first sync that is running: everything a sync sets later is null.
const SYNCING = {
  ...RETRYING,
  id: 4,
  name: "Büro",
  security: "starttls",
  port: 143,
  state: "syncing",
  progress: { archived: 120, found: 4000 },
  last_success: null,
  collected: 120,
  next_sync_at: null,
  failure: null,
  problems: { unavailable_folders: 0, waiting_for_retry: 0, not_archived: 0 },
};

describe("listSources", () => {
  test("reads the contract's list, keeping its order", async () => {
    const { fetch, calls } = answer(200, {
      collection: "available",
      sources: [RETRYING, SYNCING],
    });
    expect(await listSources(fetch)).toEqual({
      kind: "ok",
      value: {
        collection: "available",
        sources: [
          RETRYING_PARSED,
          {
            ...RETRYING_PARSED,
            id: 4,
            name: "Büro",
            security: "starttls",
            port: 143,
            state: "syncing",
            progress: { archived: 120, found: 4000 },
            lastSuccess: null,
            collected: 120,
            nextSyncAt: null,
            failure: null,
            problems: {
              unavailableFolders: 0,
              waitingForRetry: 0,
              notArchived: 0,
            },
          },
        ],
      },
    });
    expect(calls[0].url).toBe("/api/sources");
    expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
  });

  test("reads every state", async () => {
    const states = [
      "waiting",
      "syncing",
      "retrying",
      "needs_attention",
      "paused",
    ];
    const sources = states.map((state, i) => ({
      ...RETRYING,
      id: i + 1,
      state,
    }));
    const { fetch } = answer(200, { collection: "available", sources });
    const list = await listSources(fetch);
    expect(list.kind).toBe("ok");
    if (list.kind !== "ok") return;
    expect(list.value.sources.map((source) => source.state)).toEqual(states);
  });

  test("reads every failure category a source can have", async () => {
    const categories = [
      "server_not_reachable",
      "secure_connection_failed",
      "sign_in_rejected",
      "password_unreadable",
      "timed_out",
      "server_error",
      "storage_full",
      "storage_write_failed",
      "catalog_write_failed",
    ];
    const sources = categories.map((category, i) => ({
      ...RETRYING,
      id: i + 1,
      failure: { ...RETRYING.failure, category },
    }));
    const { fetch } = answer(200, { collection: "available", sources });
    const list = await listSources(fetch);
    expect(list.kind).toBe("ok");
    if (list.kind !== "ok") return;
    expect(
      list.value.sources.map((source) => source.failure?.category),
    ).toEqual(categories);
  });

  test("reads an unreadable password, which no sign-in tried", async () => {
    const failure = {
      category: "password_unreadable",
      since: "2026-11-08T09:00:00.000Z",
      failed_attempts: null,
      last_at: null,
      reply: null,
    };
    const { fetch } = answer(200, {
      collection: "no_key",
      sources: [
        { ...RETRYING, state: "needs_attention", next_sync_at: null, failure },
      ],
    });
    const list = await listSources(fetch);
    expect(list.kind).toBe("ok");
    if (list.kind !== "ok") return;
    expect(list.value.collection).toBe("no_key");
    expect(list.value.sources[0].failure).toEqual({
      category: "password_unreadable",
      since: "2026-11-08T09:00:00.000Z",
      failedAttempts: null,
      lastAt: null,
      reply: null,
    });
  });

  test("keeps the server's reply as it came", async () => {
    const reply = "[UNAVAILABLE] ‮Backend down";
    const { fetch } = answer(200, {
      collection: "available",
      sources: [{ ...RETRYING, failure: { ...RETRYING.failure, reply } }],
    });
    const list = await listSources(fetch);
    expect(list.kind === "ok" && list.value.sources[0].failure?.reply).toBe(
      reply,
    );
  });

  test("reads an empty list", async () => {
    const { fetch } = answer(200, { collection: "available", sources: [] });
    expect(await listSources(fetch)).toEqual({
      kind: "ok",
      value: { collection: "available", sources: [] },
    });
  });

  test("reads a marked 401 as session_ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await listSources(fetch)).toEqual({ kind: "session_ended" });
  });

  const list = (source: unknown) => ({
    collection: "available",
    sources: [source],
  });
  test.each([
    ["a server error", 500, { error: "internal_error" }],
    [
      "an unknown path, as without the preview flag",
      404,
      { error: "not_found" },
    ],
    ["a body that isn't JSON", 200, "<!doctype html>"],
    ["no sources field", 200, { collection: "available" }],
    ["an unknown collection", 200, { collection: "maybe", sources: [] }],
    [
      "a state the interface doesn't know",
      200,
      list({ ...RETRYING, state: "napping" }),
    ],
    [
      "a failure category the interface doesn't know",
      200,
      list({
        ...RETRYING,
        failure: { ...RETRYING.failure, category: "disk_on_fire" },
      }),
    ],
    ["an unknown security", 200, list({ ...RETRYING, security: "ssl" })],
    ["a port of 0", 200, list({ ...RETRYING, port: 0 })],
    ["a port over 65535", 200, list({ ...RETRYING, port: 65536 })],
    [
      "folders that aren't names",
      200,
      list({ ...RETRYING, folders: [{ name: "INBOX" }] }),
    ],
    [
      "progress with no found count",
      200,
      list({ ...SYNCING, progress: { archived: 1 } }),
    ],
    [
      "a last success with no time",
      200,
      list({ ...RETRYING, last_success: { archived: 1 } }),
    ],
    ["a negative collected count", 200, list({ ...RETRYING, collected: -1 })],
    [
      "a next sync time that can't be read",
      200,
      list({ ...RETRYING, next_sync_at: "soon" }),
    ],
    [
      "a failure with no start time",
      200,
      list({ ...RETRYING, failure: { ...RETRYING.failure, since: null } }),
    ],
    [
      "a reply that isn't text",
      200,
      list({ ...RETRYING, failure: { ...RETRYING.failure, reply: 7 } }),
    ],
    ["no problem counts", 200, list({ ...RETRYING, problems: null })],
  ])("reads %s as unavailable", async (_name, status, body) => {
    const { fetch } = answer(status, body);
    expect(await listSources(fetch)).toEqual({ kind: "unavailable" });
  });

  test("reads an unmarked answer as unavailable", async () => {
    const { fetch } = answer(
      200,
      { collection: "available", sources: [] },
      { marked: false },
    );
    expect(await listSources(fetch)).toEqual({ kind: "unavailable" });
  });

  test("reads a timeout as unavailable", async () => {
    expect(await listSources(failing(timeout))).toEqual({
      kind: "unavailable",
    });
  });
});

describe("readSource", () => {
  const WAITING_ITEM = {
    folder: "INBOX",
    size: 48211,
    received_at: "2026-11-07T17:02:11.000Z",
    recorded_at: "2026-11-08T09:00:03.000Z",
    category: "message_unavailable",
  };
  const DETAIL = {
    ...RETRYING,
    folders: [
      {
        name: "INBOX",
        unavailable_since: null,
        renumbered_at: "2026-11-08T08:00:00.000Z",
      },
      {
        name: "Projekte",
        unavailable_since: "2026-11-08T09:00:00.000Z",
        renumbered_at: null,
      },
    ],
    messages: {
      waiting_for_retry: { total: 2, items: [WAITING_ITEM] },
      not_archived: {
        total: 1,
        items: [
          {
            folder: "INBOX",
            size: 160000000,
            received_at: null,
            recorded_at: "2026-11-08T09:00:01.000Z",
            category: "message_too_large",
          },
        ],
      },
    },
  };

  test("reads the contract's page", async () => {
    const { fetch, calls } = answer(200, DETAIL);
    expect(await readSource("3", fetch)).toEqual({
      kind: "ok",
      value: {
        ...RETRYING_PARSED,
        folders: [
          {
            name: "INBOX",
            unavailableSince: null,
            renumberedAt: "2026-11-08T08:00:00.000Z",
          },
          {
            name: "Projekte",
            unavailableSince: "2026-11-08T09:00:00.000Z",
            renumberedAt: null,
          },
        ],
        messages: {
          waitingForRetry: {
            total: 2,
            items: [
              {
                folder: "INBOX",
                size: 48211,
                receivedAt: "2026-11-07T17:02:11.000Z",
                recordedAt: "2026-11-08T09:00:03.000Z",
                category: "message_unavailable",
              },
            ],
          },
          notArchived: {
            total: 1,
            items: [
              {
                folder: "INBOX",
                size: 160000000,
                receivedAt: null,
                recordedAt: "2026-11-08T09:00:01.000Z",
                category: "message_too_large",
              },
            ],
          },
        },
      },
    });
    expect(calls[0].url).toBe("/api/sources/3");
    expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
  });

  test("sends the ID as typed, encoded", async () => {
    const { fetch, calls } = answer(404, { error: "not_found" });
    expect(await readSource("a/b?c", fetch)).toEqual({ kind: "unavailable" });
    expect(calls[0].url).toBe("/api/sources/a%2Fb%3Fc");
  });

  test("reads a message with no size", async () => {
    const { fetch } = answer(200, {
      ...DETAIL,
      messages: {
        ...DETAIL.messages,
        waiting_for_retry: {
          total: 1,
          items: [{ ...WAITING_ITEM, size: null }],
        },
      },
    });
    const page = await readSource("3", fetch);
    expect(
      page.kind === "ok" && page.value.messages.waitingForRetry.items[0].size,
    ).toBeNull();
  });

  test("reads a removed message", async () => {
    const removed = { ...WAITING_ITEM, category: "message_removed" };
    const { fetch } = answer(200, {
      ...DETAIL,
      messages: {
        ...DETAIL.messages,
        not_archived: { total: 1, items: [removed] },
      },
    });
    const page = await readSource("3", fetch);
    expect(
      page.kind === "ok" && page.value.messages.notArchived.items[0].category,
    ).toBe("message_removed");
  });

  test("reads a marked 401 as session_ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await readSource("3", fetch)).toEqual({ kind: "session_ended" });
  });

  const withWaiting = (item: unknown) => ({
    ...DETAIL,
    messages: {
      ...DETAIL.messages,
      waiting_for_retry: { total: 1, items: [item] },
    },
  });
  test.each([
    ["an unknown source", 404, { error: "not_found" }],
    ["the list's folder names", 200, { ...DETAIL, folders: RETRYING.folders }],
    ["no messages", 200, { ...DETAIL, messages: undefined }],
    [
      "a list with no total",
      200,
      {
        ...DETAIL,
        messages: { ...DETAIL.messages, not_archived: { items: [] } },
      },
    ],
    [
      "a state the interface doesn't know",
      200,
      { ...DETAIL, state: "napping" },
    ],
    [
      "a message category the interface doesn't know",
      200,
      withWaiting({ ...WAITING_ITEM, category: "message_lost" }),
    ],
    [
      "a sync category on a message",
      200,
      withWaiting({ ...WAITING_ITEM, category: "timed_out" }),
    ],
    [
      "a message with no folder",
      200,
      withWaiting({ ...WAITING_ITEM, folder: null }),
    ],
    [
      "a message with no recorded time",
      200,
      withWaiting({ ...WAITING_ITEM, recorded_at: null }),
    ],
    [
      "a folder whose unavailable time can't be read",
      200,
      {
        ...DETAIL,
        folders: [{ ...DETAIL.folders[0], unavailable_since: "soon" }],
      },
    ],
  ])("reads %s as unavailable", async (_name, status, body) => {
    const { fetch } = answer(status, body);
    expect(await readSource("3", fetch)).toEqual({ kind: "unavailable" });
  });
});

// Calls that change a source. Each ends in one of a closed set of results,
// so a form can't mistake a refusal for success. The answers come from the
// HTTP contract.

const DETAILS = {
  host: "imap.example.test",
  port: 993,
  security: "tls",
  userName: "anna@example.test",
  password: "MARKER-PW-4f1c",
} as const;

const DETAILS_JSON = {
  host: "imap.example.test",
  port: 993,
  security: "tls",
  user_name: "anna@example.test",
  password: "MARKER-PW-4f1c",
};

const EMPTY_DETAIL = {
  ...RETRYING,
  folders: [{ name: "INBOX", unavailable_since: null, renumbered_at: null }],
  messages: {
    waiting_for_retry: { total: 0, items: [] },
    not_archived: { total: 0, items: [] },
  },
};

describe("SIGN_IN_TIMEOUT_MS", () => {
  // The server has 120 seconds and raises its write deadline to 130.
  test("is 150 seconds", () => {
    expect(SIGN_IN_TIMEOUT_MS).toBe(150_000);
  });
});

describe("checkNewSource", () => {
  test("posts the details and reads the folders in the server's order", async () => {
    const { fetch, calls } = answer(200, {
      folders: [
        { name: "INBOX", messages: 1204 },
        { name: "Gesendete Objekte", messages: 311 },
        { name: "Archiv/2025", messages: null },
      ],
    });
    expect(await checkNewSource(DETAILS, fetch)).toEqual({
      kind: "ok",
      value: [
        { name: "INBOX", messages: 1204 },
        { name: "Gesendete Objekte", messages: 311 },
        { name: "Archiv/2025", messages: null },
      ],
    });
    expect(calls[0].url).toBe("/api/sources/check");
    expect(calls[0].init?.method).toBe("POST");
    expect(new Headers(calls[0].init?.headers).get("Content-Type")).toBe(
      "application/json",
    );
    expect(JSON.parse(String(calls[0].init?.body))).toEqual(DETAILS_JSON);
    expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
  });

  test("sends a port that isn't a number as null, for the server to refuse", async () => {
    const { fetch, calls } = answer(200, { folders: [] });
    await checkNewSource({ ...DETAILS, port: null }, fetch);
    expect(JSON.parse(String(calls[0].init?.body)).port).toBeNull();
  });

  test("reads a failed sign-in with its category and the server's reply", async () => {
    const { fetch } = answer(422, {
      error: "check_failed",
      category: "sign_in_rejected",
      reply: "[AUTHENTICATIONFAILED] Invalid credentials",
    });
    expect(await checkNewSource(DETAILS, fetch)).toEqual({
      kind: "check_failed",
      category: "sign_in_rejected",
      reply: "[AUTHENTICATIONFAILED] Invalid credentials",
    });
  });

  test.each([
    "server_not_reachable",
    "secure_connection_failed",
    "sign_in_rejected",
    "timed_out",
    "server_error",
  ])("reads the check category %s, with no reply", async (category) => {
    const { fetch } = answer(422, { error: "check_failed", category });
    expect(await checkNewSource(DETAILS, fetch)).toEqual({
      kind: "check_failed",
      category,
      reply: null,
    });
  });

  test("reads an existing source with its ID", async () => {
    const { fetch } = answer(409, { error: "source_exists", source_id: 3 });
    expect(await checkNewSource(DETAILS, fetch)).toEqual({
      kind: "source_exists",
      sourceId: 3,
    });
  });

  test("reads a server without its key", async () => {
    const { fetch } = answer(409, { error: "no_key" });
    expect(await checkNewSource(DETAILS, fetch)).toEqual({ kind: "no_key" });
  });

  test("reads the fields that broke a rule", async () => {
    const { fetch } = answer(400, {
      error: "invalid_fields",
      fields: ["port", "password"],
    });
    expect(await checkNewSource(DETAILS, fetch)).toEqual({
      kind: "invalid_fields",
      fields: ["port", "password"],
    });
  });

  // A body that isn't JSON or has unknown fields names no field.
  test("reads a refusal that names no field", async () => {
    const { fetch } = answer(400, { error: "invalid_fields", fields: [] });
    expect(await checkNewSource(DETAILS, fetch)).toEqual({
      kind: "invalid_fields",
      fields: [],
    });
  });

  test("reads the client's timeout as timed out", async () => {
    expect(await checkNewSource(DETAILS, failing(timeout))).toEqual({
      kind: "timed_out",
    });
  });

  test("reads a marked 401 as session_ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await checkNewSource(DETAILS, fetch)).toEqual({
      kind: "session_ended",
    });
  });

  test.each([
    ["a network error", failing(networkError)],
    [
      "an unmarked answer",
      answer(200, { folders: [] }, { marked: false }).fetch,
    ],
    ["an internal error", answer(500, { error: "internal_error" }).fetch],
    ["a body that isn't JSON", answer(200, "<html>").fetch],
    [
      "a folder with no name",
      answer(200, { folders: [{ name: null, messages: 1 }] }).fetch,
    ],
    [
      "a count that isn't a count",
      answer(200, { folders: [{ name: "INBOX", messages: -1 }] }).fetch,
    ],
    [
      "a check category the interface doesn't know",
      answer(422, { error: "check_failed", category: "storage_full" }).fetch,
    ],
    [
      "a reply that isn't text",
      answer(422, {
        error: "check_failed",
        category: "server_error",
        reply: 5,
      }).fetch,
    ],
    [
      "a field the interface doesn't know",
      answer(400, { error: "invalid_fields", fields: ["colour"] }).fetch,
    ],
    [
      "an existing source with no ID",
      answer(409, { error: "source_exists" }).fetch,
    ],
    // Sync now's refusals don't answer a check.
    ["a sync refusal", answer(409, { error: "already_syncing" }).fetch],
  ])("reads %s as unavailable", async (_name, fetch) => {
    expect(await checkNewSource(DETAILS, fetch)).toEqual({
      kind: "unavailable",
    });
  });
});

describe("addSource", () => {
  test("posts the details, name, and folders, and reads the new source", async () => {
    const { fetch, calls } = answer(201, RETRYING);
    expect(
      await addSource(
        { ...DETAILS, name: "Anna", folders: ["INBOX", "Gesendete Objekte"] },
        fetch,
      ),
    ).toEqual({ kind: "ok", value: RETRYING_PARSED });
    expect(calls[0].url).toBe("/api/sources");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      ...DETAILS_JSON,
      name: "Anna",
      folders: ["INBOX", "Gesendete Objekte"],
    });
  });

  test.each([
    [
      422,
      { error: "check_failed", category: "timed_out" },
      { kind: "check_failed", category: "timed_out", reply: null },
    ],
    [
      409,
      { error: "source_exists", source_id: 3 },
      { kind: "source_exists", sourceId: 3 },
    ],
    [409, { error: "no_key" }, { kind: "no_key" }],
    [
      400,
      { error: "invalid_fields", fields: ["folders"] },
      { kind: "invalid_fields", fields: ["folders"] },
    ],
  ])("reads a %d %j", async (status, body, want) => {
    const { fetch } = answer(status, body);
    expect(
      await addSource({ ...DETAILS, name: "Anna", folders: [] }, fetch),
    ).toEqual(want);
  });

  test("reads the client's timeout as timed out", async () => {
    expect(
      await addSource(
        { ...DETAILS, name: "Anna", folders: ["INBOX"] },
        failing(timeout),
      ),
    ).toEqual({ kind: "timed_out" });
  });

  test("reads a 201 that isn't a source as unavailable", async () => {
    const { fetch } = answer(201, { ...RETRYING, state: "napping" });
    expect(
      await addSource({ ...DETAILS, name: "Anna", folders: ["INBOX"] }, fetch),
    ).toEqual({ kind: "unavailable" });
  });
});

describe("editSource", () => {
  test("sends only the given fields and reads the source's page", async () => {
    const { fetch, calls } = answer(200, EMPTY_DETAIL);
    const result = await editSource(
      "3",
      { name: "Anna B", folders: ["INBOX"] },
      fetch,
    );
    expect(result.kind).toBe("ok");
    expect(calls[0].url).toBe("/api/sources/3");
    expect(calls[0].init?.method).toBe("PATCH");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      name: "Anna B",
      folders: ["INBOX"],
    });
  });

  test("sends a port, security, and password when given", async () => {
    const { fetch, calls } = answer(200, EMPTY_DETAIL);
    await editSource(
      "3",
      { port: 143, security: "starttls", password: "new password" },
      fetch,
    );
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      port: 143,
      security: "starttls",
      password: "new password",
    });
  });

  test.each([
    [
      422,
      { error: "check_failed", category: "sign_in_rejected", reply: "No" },
      { kind: "check_failed", category: "sign_in_rejected", reply: "No" },
    ],
    [409, { error: "no_key" }, { kind: "no_key" }],
    [
      400,
      { error: "invalid_fields", fields: ["host", "user_name"] },
      { kind: "invalid_fields", fields: ["host", "user_name"] },
    ],
    // A removed source, or one another administrator just removed.
    [404, { error: "not_found" }, { kind: "unavailable" }],
    // Only a new source can exist already.
    [409, { error: "source_exists", source_id: 3 }, { kind: "unavailable" }],
  ])("reads a %d %j", async (status, body, want) => {
    const { fetch } = answer(status, body);
    expect(await editSource("3", { name: "Anna" }, fetch)).toEqual(want);
  });

  test("reads the client's timeout as timed out", async () => {
    expect(
      await editSource("3", { password: "new" }, failing(timeout)),
    ).toEqual({ kind: "timed_out" });
  });
});

describe("checkSource", () => {
  test("posts the changed details and reads the folders", async () => {
    const { fetch, calls } = answer(200, {
      folders: [{ name: "INBOX", messages: 3 }],
    });
    expect(await checkSource("3", { port: 1993 }, fetch)).toEqual({
      kind: "ok",
      value: [{ name: "INBOX", messages: 3 }],
    });
    expect(calls[0].url).toBe("/api/sources/3/check");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({ port: 1993 });
  });

  test("posts an empty object when nothing changed", async () => {
    const { fetch, calls } = answer(200, { folders: [] });
    await checkSource("3", {}, fetch);
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({});
  });

  test.each([
    [
      422,
      { error: "check_failed", category: "server_error", reply: "BAD" },
      { kind: "check_failed", category: "server_error", reply: "BAD" },
    ],
    [409, { error: "no_key" }, { kind: "no_key" }],
    [
      400,
      { error: "invalid_fields", fields: ["password"] },
      { kind: "invalid_fields", fields: ["password"] },
    ],
    [404, { error: "not_found" }, { kind: "unavailable" }],
  ])("reads a %d %j", async (status, body, want) => {
    const { fetch } = answer(status, body);
    expect(await checkSource("3", {}, fetch)).toEqual(want);
  });

  test("reads the client's timeout as timed out", async () => {
    expect(await checkSource("3", {}, failing(timeout))).toEqual({
      kind: "timed_out",
    });
  });
});

describe("pauseSource, resumeSource, and syncSource", () => {
  test.each([
    ["pause", pauseSource],
    ["resume", resumeSource],
    ["sync", syncSource],
  ] as const)(
    "%s posts with no body and reads the source",
    async (path, act) => {
      const { fetch, calls } = answer(200, SYNCING);
      const result = await act("4", fetch);
      expect(result.kind).toBe("ok");
      expect(result.kind === "ok" && result.value.state).toBe("syncing");
      expect(calls[0].url).toBe(`/api/sources/4/${path}`);
      expect(calls[0].init?.method).toBe("POST");
      expect(calls[0].init?.body).toBeUndefined();
      expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
    },
  );

  test.each([
    [{ error: "already_syncing" }, { kind: "already_syncing" }],
    [{ error: "paused" }, { kind: "paused" }],
    [{ error: "no_key" }, { kind: "no_key" }],
  ])("sync reads a 409 %j", async (body, want) => {
    const { fetch } = answer(409, body);
    expect(await syncSource("4", fetch)).toEqual(want);
  });

  test.each([
    ["pause", pauseSource],
    ["resume", resumeSource],
  ] as const)("%s reads a sync refusal as unavailable", async (_path, act) => {
    const { fetch } = answer(409, { error: "already_syncing" });
    expect(await act("4", fetch)).toEqual({ kind: "unavailable" });
  });

  test.each([
    [
      "a marked 401",
      answer(401, { error: "no_session" }).fetch,
      "session_ended",
    ],
    ["a 404", answer(404, { error: "not_found" }).fetch, "unavailable"],
    // Only a sign-in waits long enough to call a timeout timed out.
    ["a timeout", failing(timeout), "unavailable"],
    ["a network error", failing(networkError), "unavailable"],
  ] as const)("sync reads %s as %s", async (_name, fetch, kind) => {
    expect(await syncSource("4", fetch)).toEqual({ kind });
  });
});

describe("removeSource", () => {
  test("sends DELETE and succeeds on a marked 204", async () => {
    const { fetch, calls } = answer(204, undefined);
    expect(await removeSource("3", fetch)).toEqual({ kind: "ok", value: null });
    expect(calls[0].url).toBe("/api/sources/3");
    expect(calls[0].init?.method).toBe("DELETE");
  });

  test.each([
    [
      "a marked 401",
      answer(401, { error: "no_session" }).fetch,
      "session_ended",
    ],
    ["a 404", answer(404, { error: "not_found" }).fetch, "unavailable"],
    [
      "an unmarked 204",
      answer(204, undefined, { marked: false }).fetch,
      "unavailable",
    ],
    ["a timeout", failing(timeout), "unavailable"],
  ] as const)("reads %s as %s", async (_name, fetch, kind) => {
    expect(await removeSource("3", fetch)).toEqual({ kind });
  });
});

describe("getMessageContent", () => {
  // The contract's example, with every part kind and both bodies.
  const CONTENT = {
    id: 17,
    content_hash: HASH,
    size: 18234,
    processing: "processed_with_problems",
    problems: [
      { position: "2", declared_type: "text/plain", kind: "unknown_charset" },
      { position: null, declared_type: null, kind: "too_many_parts" },
    ],
    list_date: "2026-11-02T08:14:55.000Z",
    date_reason: null,
    date_header: "Mon, 2 Nov 2026 09:14:55 +0100",
    subject: "Quartalsbericht Q3",
    from: [{ name: "Anna Schmidt", address: "anna@example.com" }],
    to: [{ name: null, address: "team@example.com" }],
    cc: [],
    bcc: [{ name: "not an address", address: null }],
    encrypted: false,
    html: {
      truncated: false,
      remote_images: true,
      embedded_images_left_out: false,
    },
    text: { truncated: true },
    attachments: [
      {
        position: "1.2",
        name: null,
        declared_type: "image/png",
        size: 9120,
        damaged: false,
        kind: "embedded_image",
      },
      {
        position: "3",
        name: "Vertrag_2026.pdf",
        declared_type: "application/pdf",
        size: 48211,
        damaged: true,
        kind: "file",
      },
      {
        position: "4",
        name: "Weitergeleitet",
        declared_type: null,
        size: 50,
        damaged: false,
        kind: "message",
      },
    ],
  };

  test("reads the contract's answer", async () => {
    const { fetch, calls } = answer(200, CONTENT);
    expect(await getMessageContent("17", fetch)).toEqual({
      kind: "ok",
      value: {
        id: 17,
        contentHash: HASH,
        size: 18234,
        processing: "processed_with_problems",
        problems: [
          {
            position: "2",
            declaredType: "text/plain",
            kind: "unknown_charset",
          },
          { position: null, declaredType: null, kind: "too_many_parts" },
        ],
        listDate: "2026-11-02T08:14:55.000Z",
        dateReason: null,
        dateHeader: "Mon, 2 Nov 2026 09:14:55 +0100",
        parsed: {
          subject: "Quartalsbericht Q3",
          from: [{ name: "Anna Schmidt", address: "anna@example.com" }],
          to: [{ name: null, address: "team@example.com" }],
          cc: [],
          bcc: [{ name: "not an address", address: null }],
          encrypted: false,
          html: {
            truncated: false,
            remoteImages: true,
            embeddedImagesLeftOut: false,
          },
          text: { truncated: true },
          attachments: [
            {
              position: "1.2",
              name: null,
              declaredType: "image/png",
              size: 9120,
              damaged: false,
              kind: "embedded_image",
            },
            {
              position: "3",
              name: "Vertrag_2026.pdf",
              declaredType: "application/pdf",
              size: 48211,
              damaged: true,
              kind: "file",
            },
            {
              position: "4",
              name: "Weitergeleitet",
              declaredType: null,
              size: 50,
              damaged: false,
              kind: "message",
            },
          ],
        },
      },
    });
    expect(calls[0].url).toBe("/api/messages/17/content");
  });

  test("reads a message processing hasn't read, with no parsed fields", async () => {
    const { fetch } = answer(200, {
      ...CONTENT,
      processing: "not_processed",
      problems: [],
      date_reason: null,
      date_header: null,
      subject: null,
      from: null,
      to: null,
      cc: null,
      bcc: null,
      encrypted: null,
      html: null,
      text: null,
      attachments: [],
    });
    const result = await getMessageContent("17", fetch);
    expect(result.kind === "ok" && result.value.parsed).toBeNull();
  });

  test("reads a list date that is the archive time, with its reason", async () => {
    const { fetch } = answer(200, {
      ...CONTENT,
      date_reason: "ahead",
      date_header: "Fri, 1 Jan 2027 00:00:00 +0000",
    });
    const result = await getMessageContent("17", fetch);
    expect(result.kind === "ok" && result.value.dateReason).toBe("ahead");
  });

  test.each([
    [
      "an unknown attachment kind",
      { attachments: [{ ...CONTENT.attachments[1], kind: "inline" }] },
    ],
    [
      "an unknown problem kind",
      { problems: [{ position: null, declared_type: null, kind: "odd" }] },
    ],
    ["an unknown date reason", { date_reason: "late" }],
    ["a missing address list", { to: null }],
    ["a missing encrypted flag", { encrypted: null }],
    ["a body without its flags", { html: {} }],
    [
      "a negative size",
      { attachments: [{ ...CONTENT.attachments[1], size: -1 }] },
    ],
  ])("reads %s as unavailable", async (_name, change) => {
    const { fetch } = answer(200, { ...CONTENT, ...change });
    expect(await getMessageContent("17", fetch)).toEqual({
      kind: "unavailable",
    });
  });

  test.each([
    [404, "not_found"],
    [404, "stored_original_missing"],
    [500, "stored_original_damaged"],
    [503, "busy"],
    [500, "could_not_read"],
  ] as const)("reads a marked %i %s as that failure", async (status, error) => {
    const { fetch } = answer(status, { error });
    expect(await getMessageContent("17", fetch)).toEqual({
      kind: "failed",
      reason: error,
    });
  });

  test.each([
    [
      "a marked 401",
      "session_ended",
      answer(401, { error: "no_session" }).fetch,
    ],
    [
      "a 500 internal_error",
      "unavailable",
      answer(500, { error: "internal_error" }).fetch,
    ],
    ["busy with a 500", "unavailable", answer(500, { error: "busy" }).fetch],
    [
      "an unmarked 503",
      "unavailable",
      answer(503, { error: "busy" }, { marked: false }).fetch,
    ],
    ["a network error", "unavailable", failing(networkError)],
  ] as const)("reads %s as %s", async (_name, kind, fetch) => {
    expect(await getMessageContent("17", fetch)).toEqual({ kind });
  });

  test("sends an ID as typed, escaped", async () => {
    const { fetch, calls } = answer(404, { error: "not_found" });
    await getMessageContent("1/../2", fetch);
    expect(calls[0].url).toBe("/api/messages/1%2F..%2F2/content");
  });
});

describe("getMessageText", () => {
  test("reads the body as text, never as markup", async () => {
    const calls: string[] = [];
    const fetch: Fetch = async (input) => {
      calls.push(String(input));
      return new Response("<b>Hallo</b>\nZeile 2", {
        status: 200,
        headers: {
          "MailArkiv-Response": "1",
          "Content-Type": "text/plain; charset=utf-8",
        },
      });
    };
    expect(await getMessageText(17, fetch)).toEqual({
      kind: "ok",
      value: "<b>Hallo</b>\nZeile 2",
    });
    expect(calls).toEqual(["/api/messages/17/text"]);
  });

  test.each([
    [503, "busy"],
    [404, "stored_original_missing"],
  ] as const)("reads a marked %i %s as that failure", async (status, error) => {
    const { fetch } = answer(status, { error });
    expect(await getMessageText(17, fetch)).toEqual({
      kind: "failed",
      reason: error,
    });
  });

  test("reads a body an unmarked answer sent as unavailable", async () => {
    const { fetch } = answer(200, "Text", { marked: false });
    expect(await getMessageText(17, fetch)).toEqual({ kind: "unavailable" });
  });
});

describe("view addresses", () => {
  test("the preview asks for images only when told to", () => {
    expect(previewAddress(17, false)).toBe("/api/messages/17/html");
    expect(previewAddress(17, true)).toBe("/api/messages/17/html?images=1");
  });

  test("an attachment's address names its part", () => {
    expect(attachmentAddress(17, "1.2")).toBe(
      "/api/messages/17/attachments/1.2",
    );
  });
});

// The contract's 201 body.
const STARTED = {
  export: {
    id: "5Vq0cXJ3m1o4b2s9n8k7aA",
    file_name: "mailarkiv-export-20261206T140322Z.zip",
    file_address: "/api/exports/5Vq0cXJ3m1o4b2s9n8k7aA/file",
    started_at: "2026-12-06T14:03:22.418Z",
    state: "waiting",
    selected: 3,
    done: 0,
    exported: 0,
    left_out: [],
    bytes_sent: 0,
    reason: null,
  },
};

const STARTED_RECORD = {
  id: "5Vq0cXJ3m1o4b2s9n8k7aA",
  fileName: "mailarkiv-export-20261206T140322Z.zip",
  fileAddress: "/api/exports/5Vq0cXJ3m1o4b2s9n8k7aA/file",
  startedAt: "2026-12-06T14:03:22.418Z",
  state: "waiting",
  selected: 3,
  done: 0,
  exported: 0,
  leftOut: [],
  bytesSent: 0,
  reason: null,
};

function exportWith(change: Record<string, unknown>) {
  return { export: { ...STARTED.export, ...change } };
}

describe("parseExport", () => {
  test("reads the contract's 201 body", () => {
    expect(parseExport(STARTED)).toEqual(STARTED_RECORD);
  });

  test("reads each state with the reason it carries", () => {
    expect(
      parseExport(
        exportWith({
          state: "incomplete",
          done: 3,
          exported: 2,
          left_out: [{ id: 12, reason: "stored_original_damaged" }],
          bytes_sent: 41_872,
        }),
      ),
    ).toMatchObject({
      state: "incomplete",
      reason: null,
      leftOut: [{ id: 12, reason: "stored_original_damaged" }],
      bytesSent: 41_872,
    });
    expect(
      parseExport(exportWith({ state: "stopped", reason: "no_progress" })),
    ).toMatchObject({ state: "stopped", reason: "no_progress" });
    expect(
      parseExport(
        exportWith({ state: "not_started", reason: "browser_did_not_fetch" }),
      ),
    ).toMatchObject({ state: "not_started", reason: "browser_did_not_fetch" });
  });

  test.each([
    ["an unknown state", { state: "paused" }],
    ["an unknown stop reason", { state: "stopped", reason: "too_slow" }],
    ["a stop without its reason", { state: "stopped", reason: null }],
    [
      "a stop reason on Not started",
      { state: "not_started", reason: "transfer_broke" },
    ],
    ["a reason on Sent", { state: "sent", reason: "transfer_broke" }],
    [
      "an unknown left-out reason",
      { left_out: [{ id: 12, reason: "stored_original_lost" }] },
    ],
    ["a file address of another route", { file_address: "/api/exports/x" }],
    [
      "a file address on another host",
      { file_address: "https://example.test/api/exports/x/file" },
    ],
    ["an ID that isn't base64url", { id: "../x" }],
    ["a count that isn't whole", { done: 1.5 }],
    ["a start time that isn't a time", { started_at: "yesterday" }],
  ])("refuses %s", (_name, change) => {
    expect(parseExport(exportWith(change))).toBeNull();
  });

  test("refuses a body without the export", () => {
    expect(parseExport(STARTED.export)).toBeNull();
  });
});

describe("selectAllMessages", () => {
  const messages = [
    { id: 17, size: 18_234 },
    { id: 12, size: 4_000 },
  ];

  test("reads every message's ID and size in list order", async () => {
    const { fetch, calls } = answer(200, { messages });
    expect(await selectAllMessages(fetch)).toEqual({
      kind: "ok",
      value: messages,
    });
    expect(calls[0].url).toBe("/api/messages/ids");
    expect(calls[0].init?.method).toBe("GET");
    expect(calls[0].init?.body).toBeUndefined();
  });

  test("reads an empty archive", async () => {
    const { fetch } = answer(200, { messages: [] });
    expect(await selectAllMessages(fetch)).toEqual({ kind: "ok", value: [] });
  });

  test("reads a list past the limit with its total", async () => {
    const { fetch } = answer(409, {
      error: "too_many_messages",
      total: 12_811,
    });
    expect(await selectAllMessages(fetch)).toEqual({
      kind: "too_many",
      total: 12_811,
    });
  });

  test("a marked 401 means the session ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await selectAllMessages(fetch)).toEqual({ kind: "session_ended" });
  });

  test.each([
    ["an unmarked 200", answer(200, { messages }, { marked: false }).fetch],
    ["no messages", answer(200, {}).fetch],
    ["a message without a size", answer(200, { messages: [{ id: 17 }] }).fetch],
    [
      "a size that isn't a count",
      answer(200, { messages: [{ id: 17, size: -1 }] }).fetch,
    ],
    [
      "a past-the-limit answer without its total",
      answer(409, { error: "too_many_messages" }).fetch,
    ],
    [
      "a search's past-the-limit answer",
      answer(409, { error: "too_many_results", total: 12_811 }).fetch,
    ],
    ["a server error", answer(500, { error: "internal_error" }).fetch],
    ["a network error", failing(networkError)],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await selectAllMessages(fetch)).toEqual({ kind: "unavailable" });
  });
});

describe("selectAllProcessingProblems", () => {
  const messages = [
    { id: 19, size: 8_192 },
    { id: 11, size: 512 },
  ];

  test("reads every problem message's ID and size in list order", async () => {
    const { fetch, calls } = answer(200, { messages });
    expect(await selectAllProcessingProblems(fetch)).toEqual({
      kind: "ok",
      value: messages,
    });
    expect(calls[0].url).toBe("/api/processing-problems/ids");
    expect(calls[0].init?.method).toBe("GET");
    expect(calls[0].init?.body).toBeUndefined();
  });

  test("reads an empty problem list", async () => {
    const { fetch } = answer(200, { messages: [] });
    expect(await selectAllProcessingProblems(fetch)).toEqual({
      kind: "ok",
      value: [],
    });
  });

  test("reads a list past the limit with its total", async () => {
    const { fetch } = answer(409, {
      error: "too_many_messages",
      total: 10_044,
    });
    expect(await selectAllProcessingProblems(fetch)).toEqual({
      kind: "too_many",
      total: 10_044,
    });
  });

  test("a marked 401 means the session ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await selectAllProcessingProblems(fetch)).toEqual({
      kind: "session_ended",
    });
  });

  test.each([
    ["an unmarked 200", answer(200, { messages }, { marked: false }).fetch],
    ["no messages", answer(200, {}).fetch],
    [
      "a search's past-the-limit answer",
      answer(409, { error: "too_many_results", total: 10_044 }).fetch,
    ],
    ["a server error", answer(500, { error: "internal_error" }).fetch],
    ["a network error", failing(networkError)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await selectAllProcessingProblems(fetch)).toEqual({
      kind: "unavailable",
    });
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
  ])("reads %s", async (_name, status, body, expected) => {
    const { fetch } = answer(status, body);
    expect(await selectAllResults(query, fetch)).toEqual(expected);
  });

  test("a marked 401 means the session ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await selectAllResults(query, fetch)).toEqual({
      kind: "session_ended",
    });
  });

  test.each([
    ["an unmarked 200", answer(200, found, { marked: false }).fetch],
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
    ["a network error", failing(networkError)],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await selectAllResults(query, fetch)).toEqual({
      kind: "unavailable",
    });
  });
});

describe("startExport", () => {
  test("sends the IDs and reads the started export", async () => {
    const { fetch, calls } = answer(201, STARTED);
    expect(await startExport([17, 12, 9], fetch)).toEqual({
      kind: "ok",
      value: STARTED_RECORD,
    });
    expect(calls[0].url).toBe("/api/exports");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      message_ids: [17, 12, 9],
    });
  });

  test.each([
    [400, "no_messages"],
    [400, "too_many_messages"],
    [400, "bad_message_id"],
    [400, "repeated_message_id"],
    [409, "unknown_message"],
  ] as const)("reads %d %s as refused", async (status, error) => {
    const { fetch } = answer(status, { error });
    expect(await startExport([17], fetch)).toEqual({
      kind: "refused",
      code: error,
    });
  });

  test("reads 409 unknown_message with the selected IDs that are gone", async () => {
    const { fetch } = answer(409, {
      error: "unknown_message",
      removed_ids: [12, Number.MAX_SAFE_INTEGER],
    });
    expect(await startExport([17, 12, Number.MAX_SAFE_INTEGER], fetch)).toEqual(
      {
        kind: "unknown_messages",
        removed: [12, Number.MAX_SAFE_INTEGER],
      },
    );
  });

  // Only IDs that were sent can leave the selection. Anything else names no
  // message, so the selection stays as it was.
  test.each([
    ["no IDs", []],
    ["an ID that wasn't selected", [12, 99]],
    ["a repeated ID", [12, 12]],
    ["an ID as text", ["12"]],
    ["zero", [0]],
    ["a fraction", [12.5]],
    ["not a list", 12],
  ])("reads 409 unknown_message with %s as refused", async (_name, removed) => {
    const { fetch } = answer(409, {
      error: "unknown_message",
      removed_ids: removed,
    });
    expect(await startExport([17, 12, 9], fetch)).toEqual({
      kind: "refused",
      code: "unknown_message",
    });
  });

  // The rows are the list's, so the page names each message as its row does.
  const missingRow = {
    id: 17,
    content_hash: HASH,
    size: 31,
    processing: "not_processed",
    list_date: "2026-11-06T15:50:52.123Z",
    list_date_is_archive_time: true,
    sender: null,
    subject: null,
    has_attachments: false,
    observation_count: 1,
    latest: {
      source_type: "manual_import",
      observed_at: "2026-11-06T15:50:52.123Z",
      account_email: "admin@example.test",
      file_name: "lost.eml",
    },
  };
  const damagedRow = { ...missingRow, id: 12, size: 44 };

  test("reads 409 originals_unavailable with each failed message's row, in list order", async () => {
    const { fetch } = answer(409, {
      error: "originals_unavailable",
      messages: [
        { reason: "stored_original_missing", row: missingRow },
        { reason: "stored_original_damaged", row: damagedRow },
      ],
    });
    expect(await startExport([12, 17, 9], fetch)).toEqual({
      kind: "originals_unavailable",
      messages: [
        { reason: "stored_original_missing", row: parseMessage(missingRow) },
        { reason: "stored_original_damaged", row: parseMessage(damagedRow) },
      ],
    });
  });

  test.each([
    ["no messages", []],
    [
      "an unknown reason",
      [{ reason: "stored_original_lost", row: missingRow }],
    ],
    [
      "a broken row",
      [{ reason: "stored_original_missing", row: { ...missingRow, id: "17" } }],
    ],
    ["no row", [{ reason: "stored_original_missing" }]],
  ])(
    "reads 409 originals_unavailable with %s as unavailable",
    async (_name, messages) => {
      const { fetch } = answer(409, {
        error: "originals_unavailable",
        messages,
      });
      expect(await startExport([17], fetch)).toEqual({ kind: "unavailable" });
    },
  );

  test.each([
    [
      "a marked 401",
      answer(401, { error: "no_session" }).fetch,
      "session_ended",
    ],
    [
      "an unmarked 201",
      answer(201, STARTED, { marked: false }).fetch,
      "unavailable",
    ],
    [
      "a 201 without the export",
      answer(201, { export: null }).fetch,
      "unavailable",
    ],
    [
      "an error the interface doesn't know",
      answer(409, { error: "export_running" }).fetch,
      "unavailable",
    ],
    [
      "a known error with another status",
      answer(409, { error: "no_messages" }).fetch,
      "unavailable",
    ],
    [
      "a 403 from another site",
      answer(403, { error: "cross_origin" }).fetch,
      "unavailable",
    ],
    [
      "a server error",
      answer(500, { error: "internal_error" }).fetch,
      "unavailable",
    ],
    ["a timeout", failing(timeout), "unavailable"],
    ["a network error", failing(networkError), "unavailable"],
  ] as const)("reads %s as %s", async (_name, fetch, kind) => {
    expect(await startExport([17], fetch)).toEqual({ kind });
  });
});

describe("readExport", () => {
  test("reads the export's state at its address", async () => {
    const { fetch, calls } = answer(
      200,
      exportWith({ state: "sent", done: 3, exported: 3, bytes_sent: 41_872 }),
    );
    expect(await readExport("5Vq0cXJ3m1o4b2s9n8k7aA", fetch)).toEqual({
      kind: "ok",
      value: {
        ...STARTED_RECORD,
        state: "sent",
        done: 3,
        exported: 3,
        bytesSent: 41_872,
      },
    });
    expect(calls[0].url).toBe("/api/exports/5Vq0cXJ3m1o4b2s9n8k7aA");
    expect(calls[0].init?.method).toBe("GET");
  });

  test.each([
    [
      "a marked 401",
      answer(401, { error: "no_session" }).fetch,
      "session_ended",
    ],
    [
      "an unmarked 200",
      answer(200, STARTED, { marked: false }).fetch,
      "unavailable",
    ],
    [
      "an unknown state",
      answer(200, exportWith({ state: "paused" })).fetch,
      "unavailable",
    ],
    [
      "a server error",
      answer(500, { error: "internal_error" }).fetch,
      "unavailable",
    ],
    // MailArkiv keeps exports in memory, so after a restart it holds none.
    ["a marked 404", answer(404, { error: "not_found" }).fetch, "not_found"],
    [
      "an unmarked 404",
      answer(404, { error: "not_found" }, { marked: false }).fetch,
      "unavailable",
    ],
    [
      "a 404 with another error",
      answer(404, { error: "no_route" }).fetch,
      "unavailable",
    ],
    [
      "a 502 from a proxy",
      answer(502, { error: "bad_gateway" }, { marked: false }).fetch,
      "unavailable",
    ],
    ["a timeout", failing(timeout), "unavailable"],
    ["a network error", failing(networkError), "unavailable"],
  ] as const)("reads %s as %s", async (_name, fetch, kind) => {
    expect(await readExport("5Vq0cXJ3m1o4b2s9n8k7aA", fetch)).toEqual({
      kind,
    });
  });
});

test.each(["retry", "delete"] as const)(
  "starts %s on Processing problems with the request key and selection",
  async (action) => {
    const id = "saved-operation-key-" + action;
    const ids = [8, 9];
    const { fetch, calls } = answer(202, {
      id,
      action,
      total: 2,
      done: 0,
      remaining: 0,
      original: 0,
      worker: 0,
      removed_ids: action === "delete" ? ids : [],
    });
    expect(await problemOperation(id, { action, ids }, fetch)).toMatchObject({
      kind: "ok",
      value: { id, action },
    });
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/processing-problems/" + action);
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      request_id: id,
      message_ids: ids,
    });
  },
);

test("operation progress distinguishes remaining problems, failures and stale IDs", async () => {
  const body = {
    id: "job",
    action: "retry",
    total: 4,
    done: 3,
    remaining: 1,
    worker: 1,
    original: 0,
    removed_ids: [8],
  };
  expect(
    await problemOperation("job", undefined, answer(200, body).fetch),
  ).toMatchObject({ kind: "ok", value: { done: 3, removed: [8], worker: 1 } });
  expect(
    await problemOperation(
      "job",
      undefined,
      answer(200, { ...body, done: 5 }).fetch,
    ),
  ).toEqual({ kind: "unavailable" });
  expect(
    await problemOperation(
      "job",
      { action: "delete", ids: [8, 9] },
      answer(409, { error: "stale_selection", removed_ids: [9] }).fetch,
    ),
  ).toEqual({ kind: "stale", removed: [9] });
});

describe("deleteMessage", () => {
  const key = "f10c81f5588445cf9519c21c2f948bba";
  const accepted = {
    id: key,
    action: "delete",
    total: 1,
    done: 0,
    remaining: 0,
    original: 0,
    worker: 0,
    removed_ids: [17],
  };

  test("posts only the key to the message's own address", async () => {
    const { fetch, calls } = answer(202, accepted);
    expect(await deleteMessage(key, 17, fetch)).toEqual({
      kind: "ok",
      value: {
        id: key,
        action: "delete",
        total: 1,
        done: 0,
        remaining: 0,
        original: 0,
        worker: 0,
        removed: [17],
      },
    });
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/messages/17/delete");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      request_id: key,
    });
  });

  test("reads a snapshot whose cleanup already finished", async () => {
    const { fetch } = answer(202, { ...accepted, done: 1 });
    expect(await deleteMessage(key, 17, fetch)).toMatchObject({
      kind: "ok",
      value: { done: 1, total: 1, removed: [17] },
    });
  });

  test.each([
    [
      "stale_selection for the target",
      409,
      { error: "stale_selection", removed_ids: [17] },
      "stale",
    ],
    ["selection_busy", 409, { error: "selection_busy" }, "busy"],
    [
      "a proven rollback",
      500,
      { error: "catalog_write_failed" },
      "rolled_back",
    ],
  ] as const)(
    "reads a marked %s as a refusal",
    async (_name, status, body, kind) => {
      expect(await deleteMessage(key, 17, answer(status, body).fetch)).toEqual({
        kind,
      });
    },
  );

  test("reads a marked 401 as an ended session", async () => {
    expect(
      await deleteMessage(key, 17, answer(401, { error: "no_session" }).fetch),
    ).toEqual({ kind: "session_ended" });
  });

  // Anything that doesn't prove the outcome leaves it unknown, so the tab
  // follows the key instead of claiming success or failure.
  test.each([
    [
      "another operation's key",
      answer(202, { ...accepted, id: "other-key-0123456789" }).fetch,
    ],
    ["a retry", answer(202, { ...accepted, action: "retry" }).fetch],
    [
      "two targets",
      answer(202, { ...accepted, total: 2, removed_ids: [17, 18] }).fetch,
    ],
    ["another target", answer(202, { ...accepted, removed_ids: [18] }).fetch],
    ["no removed target", answer(202, { ...accepted, removed_ids: [] }).fetch],
    ["more done than total", answer(202, { ...accepted, done: 2 }).fetch],
    ["a 200 instead of 202", answer(200, accepted).fetch],
    ["an unmarked 202", answer(202, accepted, { marked: false }).fetch],
    [
      "stale_selection for another message",
      answer(409, { error: "stale_selection", removed_ids: [18] }).fetch,
    ],
    [
      "an unmarked rollback",
      answer(500, { error: "catalog_write_failed" }, { marked: false }).fetch,
    ],
    ["an internal error", answer(500, { error: "internal_error" }).fetch],
    ["a 502 from a proxy", answer(502, "Bad gateway", { marked: false }).fetch],
    ["a body that isn't JSON", answer(202, "{").fetch],
    ["a timeout", failing(timeout)],
    ["a network error", failing(networkError)],
  ])("reads %s as unknown", async (_name, fetch) => {
    expect(await deleteMessage(key, 17, fetch)).toEqual({
      kind: "unavailable",
    });
  });

  test("a one-message problem selection keeps its own address and body", async () => {
    const { fetch, calls } = answer(202, accepted);
    expect(
      await problemOperation(key, { action: "delete", ids: [17] }, fetch),
    ).toMatchObject({ kind: "ok", value: { removed: [17] } });
    expect(calls[0].url).toBe("/api/processing-problems/delete");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      request_id: key,
      message_ids: [17],
    });
  });

  test("progress reads the deletion by its key after the message is gone", async () => {
    const { fetch, calls } = answer(200, { ...accepted, done: 1 });
    expect(await problemOperation(key, undefined, fetch)).toMatchObject({
      kind: "ok",
      value: { id: key, done: 1, removed: [17] },
    });
    expect(calls[0].url).toBe("/api/operations/" + key);
    expect(calls[0].init?.method).toBe("GET");
  });
});

describe("reading an operation's progress", () => {
  const key = "f10c81f5588445cf9519c21c2f948bba";
  const deleting = {
    id: key,
    action: "delete",
    total: 1,
    done: 0,
    remaining: 0,
    original: 0,
    worker: 0,
    removed_ids: [17],
  };

  test("reads a pending and a finished deletion by the original key", async () => {
    for (const done of [0, 1]) {
      const { fetch, calls } = answer(200, { ...deleting, done });
      expect(await problemOperation(key, undefined, fetch)).toEqual({
        kind: "ok",
        value: {
          id: key,
          action: "delete",
          total: 1,
          done,
          remaining: 0,
          original: 0,
          worker: 0,
          removed: [17],
        },
      });
      expect(calls).toHaveLength(1);
      expect(calls[0].url).toBe("/api/operations/" + key);
      expect(calls[0].init?.method).toBe("GET");
      expect(calls[0].init?.body).toBeUndefined();
      expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
    }
  });

  test("only a marked unknown_operation means MailArkiv has no such operation", async () => {
    expect(
      await problemOperation(
        key,
        undefined,
        answer(404, { error: "unknown_operation" }).fetch,
      ),
    ).toEqual({ kind: "missing" });
  });

  test("a marked 401 means the session ended", async () => {
    expect(
      await problemOperation(
        key,
        undefined,
        answer(401, { error: "no_session" }).fetch,
      ),
    ).toEqual({ kind: "session_ended" });
  });

  // None of these proves the operation's state, so the tab keeps reading the
  // same key instead of claiming an outcome.
  test.each([
    [
      "a 404 from a proxy",
      answer(404, { error: "unknown_operation" }, { marked: false }).fetch,
    ],
    [
      "a marked 404 for another reason",
      answer(404, { error: "not_found" }).fetch,
    ],
    ["a marked 500", answer(500, { error: "internal_error" }).fetch],
    ["a 502 from a proxy", answer(502, "Bad gateway", { marked: false }).fetch],
    ["an unmarked snapshot", answer(200, deleting, { marked: false }).fetch],
    ["a 202 instead of 200", answer(202, deleting).fetch],
    ["a body that isn't JSON", answer(200, "{").fetch],
    [
      "another key",
      answer(200, { ...deleting, id: "other-key-0123456789" }).fetch,
    ],
    ["more done than total", answer(200, { ...deleting, done: 2 }).fetch],
    ["no removed list", answer(200, { ...deleting, removed_ids: null }).fetch],
    [
      "a deletion that left a message in the catalog",
      answer(200, { ...deleting, removed_ids: [] }).fetch,
    ],
    [
      "a deletion with remaining problems",
      answer(200, { ...deleting, remaining: 1, removed_ids: [] }).fetch,
    ],
    [
      "a deletion with a missing original",
      answer(200, { ...deleting, original: 1, removed_ids: [] }).fetch,
    ],
    [
      "a deletion with a stopped worker",
      answer(200, { ...deleting, worker: 1, removed_ids: [] }).fetch,
    ],
    ["an unknown action", answer(200, { ...deleting, action: "erase" }).fetch],
    ["a timeout", failing(timeout)],
    ["a network error", failing(networkError)],
  ])("reads %s as unavailable", async (_name, fetch) => {
    expect(await problemOperation(key, undefined, fetch)).toEqual({
      kind: "unavailable",
    });
  });
});
