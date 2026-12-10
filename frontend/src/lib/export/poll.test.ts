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
      { kind: "unreachable" },
      { kind: "ok", value: expect.objectContaining({ state: "sent" }) },
    ]);
  });

  test("waits 1, 2, 5, then 10 s while MailArkiv can't be reached, and 1 s again once it answers", async () => {
    const answers: ("down" | "unmarked" | [number, unknown])[] = [
      "down",
      "unmarked",
      "down",
      "down",
      "down",
      [200, body({ state: "sending", done: 1 })],
      "down",
      [200, body({ state: "sent", done: 3, exported: 3 })],
    ];
    const started = Date.now();
    const readAt: number[] = [];
    const fetch: Fetch = async () => {
      readAt.push(Date.now() - started);
      const answer = answers[readAt.length - 1];
      if (answer === "down") throw new TypeError("Failed to fetch");
      // A proxy's error page: an answer, but not MailArkiv's.
      if (answer === "unmarked")
        return new Response("Bad gateway", { status: 502 });
      return new Response(JSON.stringify(answer[1]), {
        status: answer[0],
        headers: { [MARKER]: "1" },
      });
    };
    const reported: { kind: string }[] = [];
    pollExport(WAITING, (result) => reported.push(result), fetch);

    await vi.advanceTimersByTimeAsync(60_000);

    expect(readAt).toEqual([
      1_000, 2_000, 4_000, 9_000, 19_000, 29_000, 30_000, 31_000,
    ]);
    expect(reported.map(({ kind }) => kind)).toEqual([
      "unreachable",
      "unreachable",
      "unreachable",
      "unreachable",
      "unreachable",
      "ok",
      "unreachable",
      "ok",
    ]);
  });

  test("never reports an outcome without an answer saying so", async () => {
    const fetch: Fetch = () => Promise.reject(new TypeError("Failed to fetch"));
    const reported: unknown[] = [];
    pollExport(
      { ...WAITING, state: "sending", done: 3 },
      (result) => reported.push(result),
      fetch,
    );
    await vi.advanceTimersByTimeAsync(10 * 60_000);
    expect(reported.length).toBeGreaterThan(50);
    expect(new Set(reported.map((result) => JSON.stringify(result)))).toEqual(
      new Set([JSON.stringify({ kind: "unreachable" })]),
    );
  });

  // MailArkiv keeps exports in memory, so a 404 for this tab's own export
  // means it restarted, which ended the transfer.
  test("reports a restart after a 404 and stops", async () => {
    const { fetch, reads } = server([404, { error: "not_found" }]);
    const reported: unknown[] = [];
    pollExport(WAITING, (result) => reported.push(result), fetch);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(reads).toHaveLength(1);
    expect(reported).toEqual([{ kind: "restarted" }]);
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
