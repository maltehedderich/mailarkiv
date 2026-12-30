import * as v from "valibot";
import { describe, expect, test } from "vitest";

import { PROBLEM_NAMES } from "#lib/message/words.js";

import type { Fetch } from "./http";
import {
  attachmentAddress,
  getMessage,
  getMessageContent,
  getMessageText,
  listMessages,
  listProcessingProblems,
  MessageSchema,
  previewAddress,
  selectAllMessages,
  selectAllProcessingProblems,
} from "./messages";
import { answer, failing, HASH, networkError, timeout } from "./testing";

/** The row the list's schema reads, or null when it reads none. */
function parseMessage(value: unknown) {
  const result = v.safeParse(MessageSchema, value);
  return result.success ? result.output : null;
}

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

  test.each([
    ["a bad page", answer(400, { error: "bad_page" }).fetch],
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
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await listMessages(null, fetch)).toEqual({ kind: "unavailable" });
  });
});

describe("MessageSchema", () => {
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
  const DELIVERY = {
    source_type: "smtp_delivery",
    observed_at: "2026-12-23T15:04:05.000Z",
    source: { id: 3, name: "Office Postfix", removed: false },
    envelope_sender: "anna@example.test",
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

  test("reads deliveries, with and without a sender", async () => {
    const { fetch } = answer(200, {
      ...HISTORY,
      observations: [
        DELIVERY,
        {
          ...DELIVERY,
          source: { ...DELIVERY.source, removed: true },
          envelope_sender: null,
        },
      ],
    });
    expect(await getMessage("17", fetch)).toEqual({
      kind: "ok",
      value: {
        id: 17,
        contentHash: HASH,
        size: 31,
        observations: [
          {
            sourceType: "smtp_delivery",
            observedAt: "2026-12-23T15:04:05.000Z",
            source: { id: 3, name: "Office Postfix", removed: false },
            envelopeSender: "anna@example.test",
          },
          {
            sourceType: "smtp_delivery",
            observedAt: "2026-12-23T15:04:05.000Z",
            source: { id: 3, name: "Office Postfix", removed: true },
            envelopeSender: null,
          },
        ],
      },
    });
  });

  test.each([
    ["no source", { source: undefined }],
    ["a source with no name", { source: { id: 3, removed: false } }],
    [
      "a source that may or may not be removed",
      { source: { id: 3, name: "Office Postfix" } },
    ],
    ["no sender field", { envelope_sender: undefined }],
    ["a sender that isn't text", { envelope_sender: 7 }],
  ])("reads a delivery with %s as unavailable", async (_name, change) => {
    const { fetch } = answer(200, {
      ...HISTORY,
      observations: [{ ...DELIVERY, ...change }],
    });
    expect(await getMessage("17", fetch)).toEqual({ kind: "unavailable" });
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

  test.each([
    ["an unknown ID", 404, { error: "not_found" }],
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
    journal: null,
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
          journal: null,
        },
      },
    });
    expect(calls[0].url).toBe("/api/messages/17/content");
  });

  // The contract's envelope, which has no on-behalf-of address.
  const JOURNAL = {
    sender: "sender@example.com",
    on_behalf_of: null,
    recipients: [
      {
        type: "bcc",
        address: "dl-bcc-member@example.com",
        redirection: { kind: "expanded", address: "dl-bcc@example.com" },
      },
      { type: "recipient", address: "user-unk@example.com", redirection: null },
    ],
  };

  test.each([
    ["the contract's envelope", {}, {}],
    [
      "every type, and a message sent on behalf of someone",
      {
        on_behalf_of: "boss@example.com",
        recipients: [
          { type: "to", address: "to@example.com", redirection: null },
          {
            type: "cc",
            address: "[EX:/o=Example, Inc/cn=member]",
            redirection: { kind: "forwarded", address: "old@example.com" },
          },
          ...JOURNAL.recipients,
        ],
      },
      { onBehalfOf: "boss@example.com" },
    ],
    ["an empty sender", { sender: null }, { sender: null }],
  ])("reads a journal report with %s", async (_name, change, read) => {
    const journal = { ...JOURNAL, ...change };
    const { fetch } = answer(200, { ...CONTENT, journal });
    const result = await getMessageContent("17", fetch);
    expect(result.kind === "ok" && result.value.parsed?.journal).toEqual({
      sender: "sender@example.com",
      onBehalfOf: null,
      recipients: journal.recipients,
      ...read,
    });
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
      journal: null,
    });
    const result = await getMessageContent("17", fetch);
    expect(result.kind === "ok" && result.value.parsed).toBeNull();
  });

  test.each([
    ["malformed_journal_report", "Malformed journal report"],
    ["unknown_envelope_line", "Unknown line in the journal envelope"],
  ])("reads and names the problem %s", async (kind, name) => {
    const { fetch } = answer(200, {
      ...CONTENT,
      problems: [{ position: null, declared_type: null, kind }],
    });
    const result = await getMessageContent("17", fetch);
    const problems = result.kind === "ok" ? result.value.problems : [];
    expect(problems.map((problem) => PROBLEM_NAMES[problem.kind])).toEqual([
      name,
    ]);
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
    ["a missing journal field", { journal: undefined }],
    [
      "an envelope without recipients",
      { journal: { ...JOURNAL, recipients: [] } },
    ],
    [
      "an unknown recipient type",
      {
        journal: {
          ...JOURNAL,
          recipients: [{ ...JOURNAL.recipients[1], type: "resent" }],
        },
      },
    ],
    [
      "an unknown redirection",
      {
        journal: {
          ...JOURNAL,
          recipients: [
            {
              ...JOURNAL.recipients[0],
              redirection: { kind: "moved", address: "old@example.com" },
            },
          ],
        },
      },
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
    [503, "access_not_recorded"],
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

  test.each([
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

  test.each([
    ["no messages", answer(200, {}).fetch],
    [
      "a search's past-the-limit answer",
      answer(409, { error: "too_many_results", total: 10_044 }).fetch,
    ],
    ["a server error", answer(500, { error: "internal_error" }).fetch],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await selectAllProcessingProblems(fetch)).toEqual({
      kind: "unavailable",
    });
  });
});
