import { afterEach, expect, test, vi } from "vitest";

import { MARKER } from "#lib/api.js";

import { identify, loadMessage } from "./load";

// The sheet stops a read it no longer needs, so the server stops reading for
// it too.

afterEach(() => {
  vi.unstubAllGlobals();
});

/** A server that never answers. Each request's signal is kept. */
function silentServer(): AbortSignal[] {
  const signals: AbortSignal[] = [];
  vi.stubGlobal("fetch", (_input: RequestInfo | URL, init?: RequestInit) => {
    const signal = init?.signal;
    if (signal == null) throw new Error("a request without a signal");
    signals.push(signal);
    return new Promise((_resolve, reject) => {
      if (signal.aborted) reject(signal.reason);
      signal.addEventListener("abort", () => reject(signal.reason));
    });
  });
  return signals;
}

test("a stopped read stops its requests and ends as unavailable", async () => {
  const signals = silentServer();
  const stop = new AbortController();

  const read = loadMessage("17", stop.signal);
  expect(signals).toHaveLength(1);
  expect(signals[0]!.aborted).toBe(false);
  stop.abort();

  expect(await read).toMatchObject({
    kind: "loaded",
    message: { id: "17", content: { kind: "unavailable" }, original: null },
  });
  expect(signals.length).toBeGreaterThan(0);
  for (const signal of signals) expect(signal.aborted).toBe(true);
});

// Deletion names the message from whatever could be read. A preview that
// fails leaves the capture history, so a missing or damaged original never
// hides which message is deleted.

const HASH = "ea9449bf2f2e4ba3d3c4f3d61a1f6b8e0c3e5f8b0a9d2c7e6f5a4b3c2d1e0f9a";
const marked = (status: number) => ({ status, headers: { [MARKER]: "1" } });

const HISTORY = {
  id: 17,
  content_hash: HASH,
  size: 4321,
  observations: [
    {
      source_type: "manual_import",
      observed_at: "2026-11-08T09:10:04.123Z",
      account_email: "admin@example.test",
      file_name: "second.eml",
    },
    {
      source_type: "manual_import",
      observed_at: "2026-11-06T15:50:52.123Z",
      account_email: "admin@example.test",
      file_name: "first.eml",
    },
  ],
};

const UNREAD = {
  id: 17,
  content_hash: HASH,
  size: 4321,
  processing: "not_processed",
  problems: [],
  list_date: "2026-11-06T15:50:52.123Z",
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
  journal: null,
};

const READ = {
  ...UNREAD,
  processing: "processed_with_problems",
  problems: [{ position: null, declared_type: null, kind: "malformed_header" }],
  list_date: "2026-11-02T08:14:55.000Z",
  date_header: "Mon, 2 Nov 2026 09:14:55 +0100",
  subject: "Quartalsbericht",
  from: [
    { name: "Anna Schmidt", address: "anna@example.test" },
    { name: null, address: "ben@example.test" },
  ],
  to: [],
  cc: [],
  bcc: [],
  encrypted: false,
  text: { truncated: false },
};

/** A server with one content answer. History answers when asked. */
function server(status: number, content: unknown): string[] {
  const asked: string[] = [];
  vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
    const path = String(input);
    asked.push(path);
    if (path.endsWith("/content"))
      return Response.json(content, marked(status));
    if (path.endsWith("/text")) return new Response("body", marked(200));
    return Response.json(HISTORY, marked(200));
  });
  return asked;
}

const FROM_HISTORY = {
  parsed: false,
  subject: null,
  entry: {
    sourceType: "manual_import",
    observedAt: "2026-11-08T09:10:04.123Z",
    accountEmail: "admin@example.test",
    fileName: "second.eml",
  },
  sender: null,
  date: "2026-11-06T15:50:52.123Z",
  dateIsArchiveTime: true,
  size: 4321,
};

test.each([
  ["not processed", 200, UNREAD],
  ["unreadable", 200, { ...UNREAD, processing: "unreadable" }],
  ["missing its original", 404, { error: "stored_original_missing" }],
  ["with a damaged original", 500, { error: "stored_original_damaged" }],
  ["still busy", 503, { error: "busy" }],
])(
  "a message %s is named by its capture history",
  async (_name, status, content) => {
    const asked = server(status, content);
    const result = await loadMessage("17");
    expect(asked).toContain("/api/messages/17");
    if (result.kind !== "loaded") throw new Error(result.kind);
    expect(result.message.size).toBe(4321);
    expect(result.message.original).toEqual({ id: 17, contentHash: HASH });
    // A direct link has no row to fall back on.
    const identity = identify(result.message, null);
    if (status === 200) {
      expect(identity).toEqual({ ...FROM_HISTORY, date: UNREAD.list_date });
    } else {
      expect(identity).toEqual(FROM_HISTORY);
    }
  },
);

test("a processed message is named by its own fields without its history", async () => {
  const asked = server(200, READ);
  const result = await loadMessage("17");
  expect(asked).not.toContain("/api/messages/17");
  if (result.kind !== "loaded") throw new Error(result.kind);
  expect(identify(result.message, null)).toEqual({
    parsed: true,
    subject: "Quartalsbericht",
    entry: null,
    sender: { name: "Anna Schmidt", address: "anna@example.test", more: 1 },
    date: "2026-11-02T08:14:55.000Z",
    dateIsArchiveTime: false,
    size: 4321,
  });
});

test("a failed read with its row still names the message from the row", async () => {
  vi.stubGlobal("fetch", async () => {
    throw new TypeError("Failed to fetch");
  });
  const result = await loadMessage("17");
  if (result.kind !== "loaded") throw new Error(result.kind);
  const row = {
    id: 17,
    contentHash: HASH,
    size: 99,
    processing: "processed" as const,
    listDate: "2026-11-02T08:14:55.000Z",
    listDateIsArchiveTime: false,
    sender: { name: null, address: "anna@example.test", more: 0 },
    subject: "From the row",
    hasAttachments: false,
    observationCount: 1,
    latest: {
      sourceType: "manual_import" as const,
      observedAt: "2026-11-06T15:50:52.123Z",
      accountEmail: "admin@example.test",
      fileName: "row.eml",
    },
  };
  expect(identify(result.message, row)).toEqual({
    parsed: true,
    subject: "From the row",
    entry: null,
    sender: row.sender,
    date: row.listDate,
    dateIsArchiveTime: false,
    size: 99,
  });

  // A row processing hasn't read is named by its newest entry.
  const unread = {
    ...row,
    processing: "not_processed" as const,
    listDateIsArchiveTime: true,
    sender: null,
    subject: null,
  };
  expect(identify(result.message, unread)).toEqual({
    parsed: false,
    subject: null,
    entry: row.latest,
    sender: null,
    date: row.listDate,
    dateIsArchiveTime: true,
    size: 99,
  });
});

// The list and the sheet say "(no subject)" for it, so its entry must not
// stand in for the subject.
test("a processed message without a subject isn't named by its entry", async () => {
  const asked = server(200, { ...READ, subject: null });
  const result = await loadMessage("17");
  expect(asked).not.toContain("/api/messages/17");
  if (result.kind !== "loaded") throw new Error(result.kind);
  expect(identify(result.message, null)).toMatchObject({
    parsed: true,
    subject: null,
    entry: null,
  });
});

test("a message the archive doesn't hold names nothing", async () => {
  vi.stubGlobal("fetch", async (input: RequestInfo | URL) =>
    String(input).endsWith("/content")
      ? Response.json({ error: "not_found" }, marked(404))
      : Response.json({ error: "not_found" }, marked(404)),
  );
  const result = await loadMessage("17");
  if (result.kind !== "loaded") throw new Error(result.kind);
  expect(result.message.content).toEqual({
    kind: "failed",
    reason: "not_found",
  });
  expect(identify(result.message, null)).toEqual({
    parsed: false,
    subject: null,
    entry: null,
    sender: null,
    date: null,
    dateIsArchiveTime: true,
    size: null,
  });
});
