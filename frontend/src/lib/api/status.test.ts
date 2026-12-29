import { describe, expect, test } from "vitest";

import { getStatus, startIntegrityCheck } from "./status";
import { answer, failing, HASH, networkError, timeout } from "./testing";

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

const COUNTS = {
  missing_original: 1,
  damaged_original: 2,
  unreferenced_original: 3,
  catalog_damaged: 1,
};

const PARSED_COUNTS = {
  missingOriginal: 1,
  damagedOriginal: 2,
  unreferencedOriginal: 3,
  catalogDamaged: 1,
};

const FINISHED_AT = "2026-12-21T12:15:30.000Z";
const STARTED_AT = "2026-12-21T12:20:00.000Z";

// The server sends every key in every state.
const NOT_RUN = {
  state: "not_run",
  started_at: null,
  checked: null,
  total: null,
  last_finished_at: null,
  stopped_at: null,
  stop_cause: null,
  counts: COUNTS,
};

const RUNNING = {
  ...NOT_RUN,
  state: "running",
  started_at: STARTED_AT,
  checked: 0,
  total: 1284,
};

const PARSED_RUNNING = {
  state: "running",
  startedAt: STARTED_AT,
  checked: 0,
  total: 1284,
  lastFinishedAt: null,
  counts: PARSED_COUNTS,
};

// The contract's smtp object, with a refusal whose source isn't known.
const SMTP = {
  intake: "listening",
  quiet: [
    {
      id: 3,
      name: "Office Postfix",
      last_delivery_at: null,
      since: "2026-12-22T09:00:00.000Z",
    },
  ],
  refused: [
    {
      reason: "network_not_allowed",
      source_id: 3,
      source_name: "Office Postfix",
      count: 12,
      last_at: "2026-12-23T15:04:05.000Z",
    },
    {
      reason: "tls_failed",
      source_id: null,
      source_name: null,
      count: 1,
      last_at: "2026-12-23T15:05:00.000Z",
    },
  ],
  turned_away: {
    count: 841,
    last_at: "2026-12-23T15:04:05.000Z",
    last_address: "198.51.100.7",
  },
  certificate_problem: { since: "2026-12-23T03:00:00.000Z" },
  certificate_expiry: {
    expires_at: "2027-01-02T03:00:00.000Z",
    expired: false,
  },
};

const PARSED_SMTP = {
  intake: "listening",
  quiet: [
    {
      id: 3,
      name: "Office Postfix",
      lastDeliveryAt: null,
      since: "2026-12-22T09:00:00.000Z",
    },
  ],
  refused: [
    {
      reason: "network_not_allowed",
      source: { id: 3, name: "Office Postfix" },
      count: 12,
      lastAt: "2026-12-23T15:04:05.000Z",
    },
    {
      reason: "tls_failed",
      source: null,
      count: 1,
      lastAt: "2026-12-23T15:05:00.000Z",
    },
  ],
  turnedAway: {
    count: 841,
    lastAt: "2026-12-23T15:04:05.000Z",
    lastAddress: "198.51.100.7",
  },
  certificateProblem: { since: "2026-12-23T03:00:00.000Z" },
  certificateExpiry: { expiresAt: "2027-01-02T03:00:00.000Z", expired: false },
};

describe("getStatus", () => {
  const STATUS = {
    started_at: "2026-11-06T15:00:00.000Z",
    license: null,
    archive: { captured: 1284, indexed: 1280, unreadable: 1 },
    processing: {
      not_processed: 1204,
      rereads: 31,
      processed_with_problems: 3,
    },
    search: SEARCH,
    recovery: {
      finished_at: "2026-11-06T15:00:00.410Z",
      temp_files_removed: 1,
      temp_files_not_removed: 0,
      unreferenced_found: 1,
    },
    integrity: NOT_RUN,
    sources: [],
    smtp: SMTP,
    unreferenced_total: 7,
    unreferenced: [{ content_hash: HASH, size: 2048 }],
    missing_original_total: 0,
    damaged_original_total: 1,
    failures: [
      {
        at: "2026-11-06T15:20:00.000Z",
        category: "stored_original_damaged",
        message_id: 17,
        content_hash: HASH,
        captured_at: "2026-11-05T09:10:00.000Z",
        size: 8192,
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
        license: null,
        archive: { captured: 1284, indexed: 1280, unreadable: 1 },
        processing: {
          notProcessed: 1204,
          rereads: 31,
          processedWithProblems: 3,
        },
        search: PARSED_SEARCH,
        recovery: {
          finishedAt: "2026-11-06T15:00:00.410Z",
          tempFilesRemoved: 1,
          tempFilesNotRemoved: 0,
          unreferencedFound: 1,
        },
        integrity: { state: "not_run", counts: PARSED_COUNTS },
        sources: [],
        smtp: PARSED_SMTP,
        unreferencedTotal: 7,
        unreferenced: [{ contentHash: HASH, size: 2048 }],
        missingOriginalTotal: 0,
        damagedOriginalTotal: 1,
        failures: [
          {
            at: "2026-11-06T15:20:00.000Z",
            category: "stored_original_damaged",
            messageId: 17,
            contentHash: HASH,
            capturedAt: "2026-11-05T09:10:00.000Z",
            size: 8192,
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
            capturedAt: null,
            size: null,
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

  test.each<[object, object]>([
    [{ state: "none" }, { state: "none" }],
    [{ state: "rejected" }, { state: "rejected" }],
    [
      { state: "valid", expires: "2027-12-31" },
      { state: "valid", expires: "2027-12-31" },
    ],
    [
      { state: "expiring", expires: "2027-12-31", days_left: 0 },
      { state: "expiring", expires: "2027-12-31", daysLeft: 0 },
    ],
    [
      { state: "expired", expires: "2027-12-31" },
      { state: "expired", expires: "2027-12-31" },
    ],
  ])("reads the license %j", async (license, parsed) => {
    const { fetch } = answer(200, { ...STATUS, license });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.license).toEqual(parsed);
  });

  test.each([
    ["no license field", undefined],
    ["an unknown license state", { state: "trial" }],
    ["a valid license without its last day", { state: "valid" }],
    [
      "a time in place of the last day",
      { state: "expired", expires: "2027-12-31T00:00:00.000Z" },
    ],
    [
      "an expiring license without the days left",
      { state: "expiring", expires: "2027-12-31" },
    ],
  ])("%s makes the status unavailable", async (_, license) => {
    const { fetch } = answer(200, { ...STATUS, license });
    expect(await getStatus(fetch)).toEqual({ kind: "unavailable" });
  });

  test.each([undefined, null, -1, "31"])(
    "refuses %s as the number of messages waiting to be read again",
    async (rereads) => {
      const { fetch } = answer(200, {
        ...STATUS,
        processing: { ...STATUS.processing, rereads },
      });
      expect((await getStatus(fetch)).kind).not.toBe("ok");
    },
  );

  test("reads SMTP intake that is off, with nothing to show", async () => {
    const { fetch } = answer(200, {
      ...STATUS,
      smtp: {
        intake: "off",
        quiet: [],
        refused: [],
        turned_away: null,
        certificate_problem: null,
        certificate_expiry: null,
      },
    });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.smtp).toEqual({
      intake: "off",
      quiet: [],
      refused: [],
      turnedAway: null,
      certificateProblem: null,
      certificateExpiry: null,
    });
  });

  test.each([
    "unknown_address",
    "network_not_allowed",
    "no_encryption",
    "tls_failed",
    "interrupted",
    "storage_full",
    "storage_write_failed",
    "catalog_write_failed",
  ])("reads deliveries refused for %s", async (reason) => {
    const { fetch } = answer(200, {
      ...STATUS,
      smtp: { ...SMTP, refused: [{ ...SMTP.refused[0], reason }] },
    });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.smtp.refused[0].reason).toBe(reason);
  });

  test.each([
    ["no smtp object", undefined],
    ["an unknown intake", { ...SMTP, intake: "maybe" }],
    [
      // The server only logs it.
      "a reason that isn't for Status",
      { ...SMTP, refused: [{ ...SMTP.refused[0], reason: "too_large" }] },
    ],
    [
      "a refusal with half a source",
      { ...SMTP, refused: [{ ...SMTP.refused[0], source_name: null }] },
    ],
    [
      "a refusal that never happened",
      { ...SMTP, refused: [{ ...SMTP.refused[0], count: 0 }] },
    ],
    ["no word on connections", { ...SMTP, turned_away: undefined }],
    [
      "a certificate problem without its time",
      { ...SMTP, certificate_problem: {} },
    ],
    [
      "a certificate's expiry without its time",
      { ...SMTP, certificate_expiry: { expired: true } },
    ],
  ])("%s makes the status unavailable", async (_, smtp) => {
    const { fetch } = answer(200, { ...STATUS, smtp });
    expect(await getStatus(fetch)).toEqual({ kind: "unavailable" });
  });

  test("reads an unknown number of indexed messages as null", async () => {
    const { fetch } = answer(200, {
      ...STATUS,
      archive: { ...STATUS.archive, indexed: null },
    });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.archive.indexed).toBeNull();
  });

  test.each<[string, object, object]>([
    ["running", RUNNING, PARSED_RUNNING],
    [
      "running after a finished one",
      { ...RUNNING, checked: 12, last_finished_at: FINISHED_AT },
      { ...PARSED_RUNNING, checked: 12, lastFinishedAt: FINISHED_AT },
    ],
    [
      "finished",
      { ...NOT_RUN, state: "finished", last_finished_at: FINISHED_AT },
      { state: "finished", lastFinishedAt: FINISHED_AT, counts: PARSED_COUNTS },
    ],
  ])("reads a check that is %s", async (_, integrity, parsed) => {
    const { fetch } = answer(200, { ...STATUS, integrity });
    const status = await getStatus(fetch);
    expect(status.kind).toBe("ok");
    if (status.kind !== "ok") return;
    expect(status.value.integrity).toEqual(parsed);
  });

  test.each(["permission_denied", "storage_unreadable", "storage_error"])(
    "reads a check stopped by %s",
    async (cause) => {
      const { fetch } = answer(200, {
        ...STATUS,
        integrity: {
          ...NOT_RUN,
          state: "stopped",
          stopped_at: STARTED_AT,
          stop_cause: cause,
        },
      });
      const status = await getStatus(fetch);
      expect(status.kind).toBe("ok");
      if (status.kind !== "ok") return;
      expect(status.value.integrity).toEqual({
        state: "stopped",
        lastFinishedAt: null,
        stoppedAt: STARTED_AT,
        stopCause: cause,
        counts: PARSED_COUNTS,
      });
    },
  );

  test.each([
    ["an unknown state", { ...NOT_RUN, state: "paused" }],
    ["a running check without progress", { ...RUNNING, checked: null }],
    ["a finished check without its time", { ...NOT_RUN, state: "finished" }],
    [
      "an unknown stop cause",
      {
        ...NOT_RUN,
        state: "stopped",
        stopped_at: STARTED_AT,
        stop_cause: "other",
      },
    ],
  ])("%s makes the status unavailable", async (_, integrity) => {
    const { fetch } = answer(200, { ...STATUS, integrity });
    expect(await getStatus(fetch)).toEqual({ kind: "unavailable" });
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
      capturedAt: null,
      size: null,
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
      "catalog_damaged",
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
        capturedAt: null,
        size: null,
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
        capturedAt: null,
        size: null,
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
    ["no archive counts", 200, { ...STATUS, archive: undefined }],
    [
      "no number of indexed messages",
      200,
      { ...STATUS, archive: { ...STATUS.archive, indexed: undefined } },
    ],
    [
      "a negative number of indexed messages",
      200,
      { ...STATUS, archive: { ...STATUS.archive, indexed: -1 } },
    ],
    [
      "a negative number of unreadable messages",
      200,
      { ...STATUS, archive: { ...STATUS.archive, unreadable: -1 } },
    ],
    ["no processing counts", 200, { ...STATUS, processing: undefined }],
    [
      "a negative processing count",
      200,
      { ...STATUS, processing: { ...STATUS.processing, not_processed: -1 } },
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
    [
      "a detail that is a list",
      200,
      { ...STATUS, failures: [{ ...SEARCH_EVENT, detail: [] }] },
    ],
  ])("reads %s as unavailable", async (_name, status, body) => {
    const { fetch } = answer(status, body);
    expect(await getStatus(fetch)).toEqual({ kind: "unavailable" });
  });
});

describe("startIntegrityCheck", () => {
  // 202 for a check it started, 200 for one that already ran.
  test.each([202, 200])("reads the running check from a %i", async (code) => {
    const { fetch, calls } = answer(code, { integrity: RUNNING });
    expect(await startIntegrityCheck(fetch)).toEqual({
      kind: "ok",
      value: PARSED_RUNNING,
    });
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/integrity/check");
    expect(calls[0].init?.method).toBe("POST");
    expect(calls[0].init?.body).toBeUndefined();
  });

  test("an ended session is told apart", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await startIntegrityCheck(fetch)).toEqual({ kind: "session_ended" });
  });

  test.each([
    ["a refused origin", answer(403, { error: "cross_origin" }).fetch],
    ["a body that isn't a check", answer(202, { integrity: {} }).fetch],
    [
      "a proxy's answer",
      answer(202, { integrity: RUNNING }, { marked: false }).fetch,
    ],
    ["no connection", failing(networkError)],
    ["no answer in time", failing(timeout)],
  ])("%s is unavailable", async (_, fetch) => {
    expect(await startIntegrityCheck(fetch)).toEqual({ kind: "unavailable" });
  });
});
