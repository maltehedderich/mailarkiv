import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { MARKER, type ExportRecord, type Fetch } from "#lib/api.js";

import { pollExport } from "./poll";

// A running export is read every second until it ends. Each read waits for
// the last one's answer, and every answer is reported.

const ID = "5Vq0cXJ3m1o4b2s9n8k7aA";

const WAITING: ExportRecord = {
  id: ID,
  fileName: "mailarkiv-export-20261206T140322Z.zip",
  fileAddress: `/api/exports/${ID}/file`,
  startedAt: "2026-12-06T14:03:22.418Z",
  state: "waiting",
  selected: 3,
  done: 0,
  exported: 0,
  leftOut: [],
  bytesSent: 0,
  reason: null,
};

function body(change: Record<string, unknown>) {
  return {
    export: {
      id: ID,
      file_name: WAITING.fileName,
      file_address: WAITING.fileAddress,
      started_at: WAITING.startedAt,
      state: "waiting",
      selected: 3,
      done: 0,
      exported: 0,
      left_out: [],
      bytes_sent: 0,
      reason: null,
      ...change,
    },
  };
}

/** Answers each read with the next of `answers`, and records its address. */
function server(...answers: [number, unknown][]): {
  fetch: Fetch;
  reads: string[];
} {
  const reads: string[] = [];
  const fetch: Fetch = async (input) => {
    reads.push(String(input));
    const [status, json] = answers[reads.length - 1];
    return new Response(JSON.stringify(json), {
      status,
      headers: { "Content-Type": "application/json", [MARKER]: "1" },
    });
  };
  return { fetch, reads };
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("pollExport", () => {
  test("reads every second while running and stops at a final state", async () => {
    const { fetch, reads } = server(
      [200, body({ state: "sending", done: 1, bytes_sent: 900 })],
      [200, body({ state: "sending", done: 2, bytes_sent: 1_800 })],
      [200, body({ state: "sent", done: 3, exported: 3, bytes_sent: 3_200 })],
    );
    const reported: unknown[] = [];
    pollExport(WAITING, (result) => reported.push(result), fetch);

    await vi.advanceTimersByTimeAsync(999);
    expect(reads).toEqual([]);
    await vi.advanceTimersByTimeAsync(1);
    expect(reads).toEqual([`/api/exports/${ID}`]);
    await vi.advanceTimersByTimeAsync(2_000);
    expect(reads).toHaveLength(3);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(reads).toHaveLength(3);

    expect(reported).toEqual([
      {
        kind: "ok",
        value: { ...WAITING, state: "sending", done: 1, bytesSent: 900 },
      },
      {
        kind: "ok",
        value: { ...WAITING, state: "sending", done: 2, bytesSent: 1_800 },
      },
      {
        kind: "ok",
        value: {
          ...WAITING,
          state: "sent",
          done: 3,
          exported: 3,
          bytesSent: 3_200,
        },
      },
    ]);
  });

  test.each([
    ["incomplete", null],
    ["stopped", "transfer_broke"],
    ["not_started", "browser_did_not_fetch"],
  ])("stops after %s", async (state, reason) => {
    const { fetch, reads } = server([200, body({ state, reason })]);
    const reported: unknown[] = [];
    pollExport(WAITING, (result) => reported.push(result), fetch);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(reads).toHaveLength(1);
    expect(reported).toEqual([
      { kind: "ok", value: expect.objectContaining({ state, reason }) },
    ]);
  });

  test("doesn't read an export that has already ended", async () => {
    const { fetch, reads } = server();
    const reported: unknown[] = [];
    pollExport(
      { ...WAITING, state: "sent", done: 3, exported: 3 },
      (result) => reported.push(result),
      fetch,
    );
    await vi.advanceTimersByTimeAsync(10_000);
    expect(reads).toEqual([]);
    expect(reported).toEqual([]);
  });

  test("stops when the session ended", async () => {
    const { fetch, reads } = server([401, { error: "no_session" }]);
    const reported: unknown[] = [];
    pollExport(WAITING, (result) => reported.push(result), fetch);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(reads).toHaveLength(1);
    expect(reported).toEqual([{ kind: "session_ended" }]);
  });

  test("keeps reading after an answer it can't use", async () => {
    const { fetch, reads } = server(
      [500, { error: "internal_error" }],
      [200, body({ state: "sent", done: 3, exported: 3 })],
    );
    const reported: unknown[] = [];
    pollExport(WAITING, (result) => reported.push(result), fetch);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(reads).toHaveLength(2);
    expect(reported).toEqual([
      { kind: "unavailable" },
      { kind: "ok", value: expect.objectContaining({ state: "sent" }) },
    ]);
  });

  test("waits for each answer before the next second starts", async () => {
    let answerRead: (response: Response) => void = () => {};
    const reads: string[] = [];
    const fetch: Fetch = (input) => {
      reads.push(String(input));
      return new Promise((resolve) => {
        answerRead = resolve;
      });
    };
    pollExport(WAITING, () => {}, fetch);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(reads).toHaveLength(1);
    answerRead(
      new Response(JSON.stringify(body({ state: "sending" })), {
        headers: { [MARKER]: "1" },
      }),
    );
    await vi.advanceTimersByTimeAsync(999);
    expect(reads).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(reads).toHaveLength(2);
  });

  test("reports nothing more once stopped", async () => {
    const { fetch, reads } = server([200, body({ state: "sending" })]);
    const reported: unknown[] = [];
    const stop = pollExport(WAITING, (result) => reported.push(result), fetch);
    stop();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(reads).toEqual([]);
    expect(reported).toEqual([]);
  });
});
