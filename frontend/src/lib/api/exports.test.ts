import * as v from "valibot";
import { describe, expect, test } from "vitest";

import { ExportRecordSchema, readExport, startExport } from "./exports";
import { MessageSchema } from "./messages";
import { answer, failing, HASH, timeout } from "./testing";

/** The record a start's or read's body holds, as the schema reads it, or null. */
function parseExport({ export: record }: { export: unknown }) {
  const result = v.safeParse(ExportRecordSchema, record);
  return result.success ? result.output : null;
}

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

describe("ExportRecordSchema", () => {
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

  test("a start's body without the export is unavailable", async () => {
    const { fetch } = answer(201, STARTED.export);
    expect(await startExport([17], fetch)).toEqual({ kind: "unavailable" });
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
        {
          reason: "stored_original_missing",
          row: v.parse(MessageSchema, missingRow),
        },
        {
          reason: "stored_original_damaged",
          row: v.parse(MessageSchema, damagedRow),
        },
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
      "a 404 with another error",
      answer(404, { error: "no_route" }).fetch,
      "unavailable",
    ],
    ["a timeout", failing(timeout), "unavailable"],
  ] as const)("reads %s as %s", async (_name, fetch, kind) => {
    expect(await readExport("5Vq0cXJ3m1o4b2s9n8k7aA", fetch)).toEqual({
      kind,
    });
  });
});
