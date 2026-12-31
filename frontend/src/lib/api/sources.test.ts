import { describe, expect, test } from "vitest";

import {
  addImapSource,
  addOAuthSource,
  checkNewImapSource,
  checkImapSource,
  editImapSource,
  finishOAuthSignIn,
  listSources,
  pauseImapSource,
  readImapSource,
  readOAuthClient,
  removeImapSource,
  resumeImapSource,
  saveOAuthClient,
  SIGN_IN_TIMEOUT_MS,
  startOAuthSignIn,
  syncImapSource,
  type ImapSource,
} from "./sources";
import { answer, failing, timeout } from "./testing";

/** The mailboxes of a list, which is all these answers hold. */
function mailboxes(
  list: Awaited<ReturnType<typeof listSources>>,
): ImapSource[] {
  if (list.kind !== "ok") throw new Error(`the list is ${list.kind}`);
  return list.value.sources.filter((source) => source.type === "imap");
}

// A mailbox's list entry, retrying after three timeouts.
const RETRYING = {
  type: "imap",
  id: 3,
  name: "Anna",
  host: "imap.example.test",
  port: 993,
  security: "tls",
  user_name: "anna@example.test",
  sign_in: "password",
  state: "retrying",
  journal_mailbox: true,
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
  type: "imap",
  id: 3,
  name: "Anna",
  host: "imap.example.test",
  port: 993,
  security: "tls",
  userName: "anna@example.test",
  signIn: "password",
  state: "retrying",
  journalMailbox: true,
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
  journal_mailbox: false,
  progress: { archived: 120, found: 4000 },
  last_success: null,
  collected: 120,
  next_sync_at: null,
  failure: null,
  problems: { unavailable_folders: 0, waiting_for_retry: 0, not_archived: 0 },
};

// The contract's mail server, which can share its ID with a mailbox.
const POSTFIX = {
  type: "smtp",
  id: 3,
  name: "Office Postfix",
  networks: ["192.0.2.10/32", "2001:db8::/64"],
  journal_reports: false,
  created_at: "2026-12-23T09:00:00.000Z",
  archived: 1284,
  last_delivery_at: "2026-12-23T15:04:05.000Z",
  quiet: false,
};

describe("listSources", () => {
  test("reads the contract's list, keeping its order", async () => {
    const { fetch, calls } = answer(200, {
      collection: "available",
      intake: "off",
      sources: [RETRYING, SYNCING],
    });
    expect(await listSources(fetch)).toEqual({
      kind: "ok",
      value: {
        collection: "available",
        intake: "off",
        sources: [
          RETRYING_PARSED,
          {
            ...RETRYING_PARSED,
            id: 4,
            name: "Büro",
            security: "starttls",
            port: 143,
            state: "syncing",
            journalMailbox: false,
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

  test("reads mail servers beside a mailbox with the same ID", async () => {
    const { fetch } = answer(200, {
      collection: "no_key",
      intake: "listening",
      sources: [
        RETRYING,
        POSTFIX,
        {
          ...POSTFIX,
          id: 4,
          journal_reports: true,
          archived: 0,
          last_delivery_at: null,
          quiet: true,
        },
      ],
    });
    const postfix = {
      type: "smtp",
      id: 3,
      name: "Office Postfix",
      networks: ["192.0.2.10/32", "2001:db8::/64"],
      journalReports: false,
      createdAt: "2026-12-23T09:00:00.000Z",
      archived: 1284,
      lastDeliveryAt: "2026-12-23T15:04:05.000Z",
      quiet: false,
    };
    expect(await listSources(fetch)).toEqual({
      kind: "ok",
      value: {
        collection: "no_key",
        intake: "listening",
        sources: [
          RETRYING_PARSED,
          postfix,
          {
            ...postfix,
            id: 4,
            journalReports: true,
            archived: 0,
            lastDeliveryAt: null,
            quiet: true,
          },
        ],
      },
    });
  });

  test("reads every state", async () => {
    const states = [
      "waiting",
      "syncing",
      "retrying",
      "limit_reached",
      "needs_attention",
      "paused",
    ];
    const sources = states.map((state, i) => ({
      ...RETRYING,
      id: i + 1,
      state,
    }));
    const { fetch } = answer(200, {
      collection: "available",
      intake: "off",
      sources,
    });
    const listed = mailboxes(await listSources(fetch));
    expect(listed.map((source) => source.state)).toEqual(states);
  });

  test("reads a failure that stays while the next attempt runs", async () => {
    const { fetch } = answer(200, {
      collection: "available",
      intake: "off",
      sources: [{ ...SYNCING, failure: RETRYING.failure }],
    });
    const [source] = mailboxes(await listSources(fetch));
    expect(source.state).toBe("syncing");
    expect(source.failure).toEqual(RETRYING_PARSED.failure);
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
    const { fetch } = answer(200, {
      collection: "available",
      intake: "off",
      sources,
    });
    const listed = mailboxes(await listSources(fetch));
    expect(listed.map((source) => source.failure?.category)).toEqual(
      categories,
    );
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
      intake: "off",
      sources: [
        { ...RETRYING, state: "needs_attention", next_sync_at: null, failure },
      ],
    });
    const list = await listSources(fetch);
    expect(list.kind).toBe("ok");
    if (list.kind !== "ok") return;
    expect(list.value.collection).toBe("no_key");
    expect(mailboxes(list)[0].failure).toEqual({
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
      intake: "off",
      sources: [{ ...RETRYING, failure: { ...RETRYING.failure, reply } }],
    });
    const listed = mailboxes(await listSources(fetch));
    expect(listed[0].failure?.reply).toBe(reply);
  });

  test("reads an empty list", async () => {
    const { fetch } = answer(200, {
      collection: "available",
      intake: "off",
      sources: [],
    });
    expect(await listSources(fetch)).toEqual({
      kind: "ok",
      value: { collection: "available", intake: "off", sources: [] },
    });
  });

  const list = (source: unknown) => ({
    collection: "available",
    intake: "listening",
    sources: [source],
  });
  test.each([
    [
      "an unknown path, as without the preview flag",
      404,
      { error: "not_found" },
    ],
    ["no sources field", 200, { collection: "available", intake: "listening" }],
    [
      "an unknown collection",
      200,
      { collection: "maybe", intake: "listening", sources: [] },
    ],
    ["no intake", 200, { collection: "available", sources: [] }],
    [
      "an unknown intake",
      200,
      { collection: "available", intake: "maybe", sources: [] },
    ],
    ["a source with no type", 200, list({ ...RETRYING, type: undefined })],
    ["a source of an unknown type", 200, list({ ...RETRYING, type: "pop3" })],
    [
      "a mailbox passed off as a mail server",
      200,
      list({ ...RETRYING, type: "smtp" }),
    ],
    ["a mail server with no networks", 200, list({ ...POSTFIX, networks: [] })],
    [
      "a mail server with no journal report setting",
      200,
      list({ ...POSTFIX, journal_reports: undefined }),
    ],
    [
      "a last delivery that isn't a time",
      200,
      list({ ...POSTFIX, last_delivery_at: "recently" }),
    ],
    [
      "a mail server with no last delivery field",
      200,
      list({ ...POSTFIX, last_delivery_at: undefined }),
    ],
    [
      "a mail server that may or may not be quiet",
      200,
      list({ ...POSTFIX, quiet: undefined }),
    ],
    [
      "a negative count of archived messages",
      200,
      list({ ...POSTFIX, archived: -1 }),
    ],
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
    [
      "no journal mailbox setting",
      200,
      list({ ...RETRYING, journal_mailbox: undefined }),
    ],
    [
      "a journal mailbox setting that isn't a boolean",
      200,
      list({ ...RETRYING, journal_mailbox: "true" }),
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
});

describe("readImapSource", () => {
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
    expect(await readImapSource("3", fetch)).toEqual({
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
    expect(await readImapSource("a/b?c", fetch)).toEqual({
      kind: "unavailable",
    });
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
    const page = await readImapSource("3", fetch);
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
    const page = await readImapSource("3", fetch);
    expect(
      page.kind === "ok" && page.value.messages.notArchived.items[0].category,
    ).toBe("message_removed");
  });

  test("reads a marked 401 as session_ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await readImapSource("3", fetch)).toEqual({ kind: "session_ended" });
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
    expect(await readImapSource("3", fetch)).toEqual({ kind: "unavailable" });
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

describe("checkNewImapSource", () => {
  test("posts the details and reads the folders in the server's order", async () => {
    const { fetch, calls } = answer(200, {
      folders: [
        { name: "INBOX", messages: 1204 },
        { name: "Gesendete Objekte", messages: 311 },
        { name: "Archiv/2025", messages: null },
        { name: "Papierkorb", messages: 40, trash: true },
        { name: "Spamverdacht", messages: 12, spam: true },
        { name: "shared/ben/Trash", messages: 3, trash: true, shared: true },
      ],
    });
    expect(await checkNewImapSource(DETAILS, fetch)).toEqual({
      kind: "ok",
      value: [
        { name: "INBOX", messages: 1204 },
        { name: "Gesendete Objekte", messages: 311 },
        { name: "Archiv/2025", messages: null },
        { name: "Papierkorb", messages: 40, trash: true },
        { name: "Spamverdacht", messages: 12, spam: true },
        { name: "shared/ben/Trash", messages: 3, trash: true, shared: true },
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
    await checkNewImapSource({ ...DETAILS, port: null }, fetch);
    expect(JSON.parse(String(calls[0].init?.body)).port).toBeNull();
  });

  test("reads a failed sign-in with its category and the server's reply", async () => {
    const { fetch } = answer(422, {
      error: "check_failed",
      category: "sign_in_rejected",
      reply: "[AUTHENTICATIONFAILED] Invalid credentials",
    });
    expect(await checkNewImapSource(DETAILS, fetch)).toEqual({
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
    expect(await checkNewImapSource(DETAILS, fetch)).toEqual({
      kind: "check_failed",
      category,
      reply: null,
    });
  });

  test("reads an existing source with its ID", async () => {
    const { fetch } = answer(409, { error: "source_exists", source_id: 3 });
    expect(await checkNewImapSource(DETAILS, fetch)).toEqual({
      kind: "source_exists",
      sourceId: 3,
    });
  });

  test("reads a server without its key", async () => {
    const { fetch } = answer(409, { error: "no_key" });
    expect(await checkNewImapSource(DETAILS, fetch)).toEqual({
      kind: "no_key",
    });
  });

  test("reads the fields that broke a rule", async () => {
    const { fetch } = answer(400, {
      error: "invalid_fields",
      fields: ["port", "password"],
    });
    expect(await checkNewImapSource(DETAILS, fetch)).toEqual({
      kind: "invalid_fields",
      fields: ["port", "password"],
    });
  });

  // A body that isn't JSON or has unknown fields names no field.
  test("reads a refusal that names no field", async () => {
    const { fetch } = answer(400, { error: "invalid_fields", fields: [] });
    expect(await checkNewImapSource(DETAILS, fetch)).toEqual({
      kind: "invalid_fields",
      fields: [],
    });
  });

  test("reads the client's timeout as timed out", async () => {
    expect(await checkNewImapSource(DETAILS, failing(timeout))).toEqual({
      kind: "timed_out",
    });
  });

  test.each([
    ["an internal error", answer(500, { error: "internal_error" }).fetch],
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
    expect(await checkNewImapSource(DETAILS, fetch)).toEqual({
      kind: "unavailable",
    });
  });
});

describe("addImapSource", () => {
  test("posts the details, name, folders, and setting, and reads the new source", async () => {
    const { fetch, calls } = answer(201, RETRYING);
    expect(
      await addImapSource(
        {
          ...DETAILS,
          name: "Anna",
          folders: ["INBOX", "Gesendete Objekte"],
          journalMailbox: true,
        },
        fetch,
      ),
    ).toEqual({ kind: "ok", value: RETRYING_PARSED });
    expect(calls[0].url).toBe("/api/sources");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      ...DETAILS_JSON,
      name: "Anna",
      folders: ["INBOX", "Gesendete Objekte"],
      journal_mailbox: true,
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
      await addImapSource(
        { ...DETAILS, name: "Anna", folders: [], journalMailbox: false },
        fetch,
      ),
    ).toEqual(want);
  });

  test("reads the client's timeout as timed out", async () => {
    expect(
      await addImapSource(
        {
          ...DETAILS,
          name: "Anna",
          folders: ["INBOX"],
          journalMailbox: false,
        },
        failing(timeout),
      ),
    ).toEqual({ kind: "timed_out" });
  });

  test("reads a 201 that isn't a source as unavailable", async () => {
    const { fetch } = answer(201, { ...RETRYING, state: "napping" });
    expect(
      await addImapSource(
        { ...DETAILS, name: "Anna", folders: ["INBOX"], journalMailbox: false },
        fetch,
      ),
    ).toEqual({ kind: "unavailable" });
  });
});

describe("editImapSource", () => {
  test("sends only the given fields and reads the source's page", async () => {
    const { fetch, calls } = answer(200, EMPTY_DETAIL);
    const result = await editImapSource(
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

  test.each([true, false])(
    "sends the journal mailbox setting %j when given",
    async (journalMailbox) => {
      const { fetch, calls } = answer(200, EMPTY_DETAIL);
      await editImapSource("3", { journalMailbox }, fetch);
      expect(JSON.parse(String(calls[0].init?.body))).toEqual({
        journal_mailbox: journalMailbox,
      });
    },
  );

  test("sends a port, security, and password when given", async () => {
    const { fetch, calls } = answer(200, EMPTY_DETAIL);
    await editImapSource(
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
    expect(await editImapSource("3", { name: "Anna" }, fetch)).toEqual(want);
  });

  test("reads the client's timeout as timed out", async () => {
    expect(
      await editImapSource("3", { password: "new" }, failing(timeout)),
    ).toEqual({ kind: "timed_out" });
  });
});

describe("checkImapSource", () => {
  test("posts the changed details and reads the folders", async () => {
    const { fetch, calls } = answer(200, {
      folders: [{ name: "INBOX", messages: 3 }],
    });
    expect(await checkImapSource("3", { port: 1993 }, fetch)).toEqual({
      kind: "ok",
      value: [{ name: "INBOX", messages: 3 }],
    });
    expect(calls[0].url).toBe("/api/sources/3/check");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({ port: 1993 });
  });

  test("posts an empty object when nothing changed", async () => {
    const { fetch, calls } = answer(200, { folders: [] });
    await checkImapSource("3", {}, fetch);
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
    expect(await checkImapSource("3", {}, fetch)).toEqual(want);
  });

  test("reads the client's timeout as timed out", async () => {
    expect(await checkImapSource("3", {}, failing(timeout))).toEqual({
      kind: "timed_out",
    });
  });
});

describe("pauseImapSource, resumeImapSource, and syncImapSource", () => {
  test.each([
    ["pause", pauseImapSource],
    ["resume", resumeImapSource],
    ["sync", syncImapSource],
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
    expect(await syncImapSource("4", fetch)).toEqual(want);
  });

  test.each([
    ["pause", pauseImapSource],
    ["resume", resumeImapSource],
  ] as const)("%s reads a sync refusal as unavailable", async (_path, act) => {
    const { fetch } = answer(409, { error: "already_syncing" });
    expect(await act("4", fetch)).toEqual({ kind: "unavailable" });
  });

  test.each([
    ["a 404", answer(404, { error: "not_found" }).fetch, "unavailable"],
    // Only a sign-in waits long enough to call a timeout timed out.
    ["a timeout", failing(timeout), "unavailable"],
  ] as const)("sync reads %s as %s", async (_name, fetch, kind) => {
    expect(await syncImapSource("4", fetch)).toEqual({ kind });
  });
});

describe("removeImapSource", () => {
  test("sends DELETE and succeeds on a marked 204", async () => {
    const { fetch, calls } = answer(204, undefined);
    expect(await removeImapSource("3", fetch)).toEqual({
      kind: "ok",
      value: null,
    });
    expect(calls[0].url).toBe("/api/sources/3");
    expect(calls[0].init?.method).toBe("DELETE");
  });

  test.each([
    ["a 404", answer(404, { error: "not_found" }).fetch, "unavailable"],
    ["a timeout", failing(timeout), "unavailable"],
  ] as const)("reads %s as %s", async (_name, fetch, kind) => {
    expect(await removeImapSource("3", fetch)).toEqual({ kind });
  });
});

// Google mailboxes: the client, the sign-in at Google, and what it opened.

const CLIENT_ID = "1234.apps.googleusercontent.com";
const GOOGLE = {
  ...RETRYING,
  sign_in: "google",
  state: "waiting",
  failure: null,
};
const GOOGLE_PARSED = {
  ...RETRYING_PARSED,
  signIn: "google",
  state: "waiting",
  failure: null,
};
const sent = (call: { init: RequestInit | undefined }) =>
  JSON.parse(String(call.init?.body));

describe("readOAuthClient", () => {
  test.each([CLIENT_ID, null])("reads the client ID %j", async (id) => {
    const { fetch, calls } = answer(200, { client_id: id });
    expect(await readOAuthClient(fetch)).toEqual({ kind: "ok", value: id });
    expect(calls[0].url).toBe("/api/sources/google");
  });
});

describe("saveOAuthClient", () => {
  const client = { clientId: CLIENT_ID, clientSecret: "secret" };

  test("posts the client and reads its ID", async () => {
    const { fetch, calls } = answer(200, { client_id: CLIENT_ID });
    expect(await saveOAuthClient(client, fetch)).toEqual({
      kind: "ok",
      value: CLIENT_ID,
    });
    expect(calls[0].url).toBe("/api/sources/google/client");
    expect(sent(calls[0])).toEqual({
      client_id: CLIENT_ID,
      client_secret: "secret",
    });
  });

  test("reads the fields that broke a rule", async () => {
    const fields = ["client_id", "client_secret"];
    const { fetch } = answer(400, { error: "invalid_fields", fields });
    expect(await saveOAuthClient(client, fetch)).toEqual({
      kind: "invalid_fields",
      fields,
    });
  });
});

describe("startOAuthSignIn", () => {
  const url = "https://accounts.google.com/o/oauth2/v2/auth?state=abc";

  test.each([
    [null, {}],
    [3, { source_id: 3 }],
  ])("for source %j posts %j and reads the page", async (id, body) => {
    const { fetch, calls } = answer(200, { url });
    expect(await startOAuthSignIn(id, fetch)).toEqual({
      kind: "ok",
      value: url,
    });
    expect(calls[0].url).toBe("/api/sources/google/sign-in");
    expect(sent(calls[0])).toEqual(body);
  });

  test("reads that no client is set up", async () => {
    const { fetch } = answer(409, { error: "no_oauth_client" });
    expect(await startOAuthSignIn(null, fetch)).toEqual({
      kind: "no_oauth_client",
    });
  });

  test("reads a page that isn't an address as unavailable", async () => {
    const { fetch } = answer(200, { url: "accounts" });
    expect(await startOAuthSignIn(null, fetch)).toEqual({
      kind: "unavailable",
    });
  });
});

describe("finishOAuthSignIn", () => {
  test("reads a new mailbox, with the folder that holds all mail", async () => {
    const { fetch, calls } = answer(200, {
      reconnected: null,
      mailbox: {
        sign_in_id: "ABC",
        user_name: "ben@example.test",
        folders: [
          { name: "INBOX", messages: 2 },
          { name: "[Gmail]/All Mail", messages: 5, all_mail: true },
        ],
      },
    });
    expect(await finishOAuthSignIn("state", "code", fetch)).toEqual({
      kind: "ok",
      value: {
        reconnected: null,
        mailbox: {
          signInId: "ABC",
          userName: "ben@example.test",
          folders: [
            { name: "INBOX", messages: 2 },
            { name: "[Gmail]/All Mail", messages: 5, allMail: true },
          ],
        },
      },
    });
    expect(calls[0].url).toBe("/api/sources/google/finish");
    expect(sent(calls[0])).toEqual({ state: "state", code: "code" });
  });

  test("reads a source that was connected again", async () => {
    const { fetch } = answer(200, { reconnected: GOOGLE, mailbox: null });
    expect(await finishOAuthSignIn("state", "code", fetch)).toEqual({
      kind: "ok",
      value: { reconnected: GOOGLE_PARSED, mailbox: null },
    });
  });

  test("reads an answer with neither as unavailable", async () => {
    const { fetch } = answer(200, { reconnected: null, mailbox: null });
    expect(await finishOAuthSignIn("state", "code", fetch)).toEqual({
      kind: "unavailable",
    });
  });

  test.each([
    [409, { error: "sign_in_over" }, { kind: "sign_in_over" }],
    [422, { error: "no_mail_access" }, { kind: "no_mail_access" }],
    [
      422,
      { error: "other_account", user_name: "carla@example.test" },
      { kind: "other_account", userName: "carla@example.test" },
    ],
    [
      409,
      { error: "source_exists", source_id: 3 },
      { kind: "source_exists", sourceId: 3 },
    ],
    [
      422,
      {
        error: "check_failed",
        category: "sign_in_rejected",
        reply: "invalid_client: Unauthorized",
      },
      {
        kind: "check_failed",
        category: "sign_in_rejected",
        reply: "invalid_client: Unauthorized",
      },
    ],
  ])("reads a %d %j", async (status, body, want) => {
    const { fetch } = answer(status, body);
    expect(await finishOAuthSignIn("state", "code", fetch)).toEqual(want);
  });
});

describe("addOAuthSource", () => {
  const source = {
    signInId: "ABC",
    name: "Ben",
    folders: ["[Gmail]/All Mail"],
    journalMailbox: false,
  };

  test("posts the choice and reads the new source", async () => {
    const { fetch, calls } = answer(201, GOOGLE);
    expect(await addOAuthSource(source, fetch)).toEqual({
      kind: "ok",
      value: GOOGLE_PARSED,
    });
    expect(calls[0].url).toBe("/api/sources/google");
    expect(sent(calls[0])).toEqual({
      sign_in_id: "ABC",
      name: "Ben",
      folders: ["[Gmail]/All Mail"],
      journal_mailbox: false,
    });
  });

  test("reads a sign-in that is over", async () => {
    const { fetch } = answer(409, { error: "sign_in_over" });
    expect(await addOAuthSource(source, fetch)).toEqual({
      kind: "sign_in_over",
    });
  });
});
