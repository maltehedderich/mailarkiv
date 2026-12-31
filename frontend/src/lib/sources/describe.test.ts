import { describe, expect, test } from "vitest";

import { SYNC_CATEGORIES } from "#lib/api.js";

import {
  problemSummary,
  problemTone,
  reloadDelay,
  stateTone,
} from "./describe";

// The expected words and tones are written out in full, so changing a
// state's word or dot takes a change in both places.

describe("stateTone", () => {
  test.each([
    ["waiting", "ok"],
    ["syncing", "neutral"],
    ["retrying", "warn"],
    ["limit_reached", "neutral"],
    ["needs_attention", "bad"],
    ["paused", "neutral"],
  ] as const)("%s has a %s dot", (state, tone) => {
    expect(stateTone(state)).toBe(tone);
  });
});

describe("problemTone", () => {
  test.each(SYNC_CATEGORIES)("a sync failure, %s, is bad", (category) => {
    expect(problemTone(category)).toBe("bad");
  });

  test.each(["folder_unavailable", "message_unavailable"] as const)(
    "%s is a warning",
    (category) => {
      expect(problemTone(category)).toBe("warn");
    },
  );
});

describe("problemSummary", () => {
  test("is null with no problems", () => {
    expect(
      problemSummary({
        unavailableFolders: 0,
        waitingForRetry: 0,
        notArchived: 0,
      }),
    ).toBeNull();
  });

  test("names one of each in the singular", () => {
    expect(
      problemSummary({
        unavailableFolders: 1,
        waitingForRetry: 1,
        notArchived: 1,
      }),
    ).toBe(
      "1 folder unavailable, 1 message waiting for retry, 1 message not archived",
    );
  });

  test("names only the counts above zero, with separators", () => {
    expect(
      problemSummary({
        unavailableFolders: 0,
        waitingForRetry: 1284,
        notArchived: 2,
      }),
    ).toBe("1,284 messages waiting for retry, 2 messages not archived");
    expect(
      problemSummary({
        unavailableFolders: 3,
        waitingForRetry: 0,
        notArchived: 0,
      }),
    ).toBe("3 folders unavailable");
  });
});

describe("reloadDelay", () => {
  const now = Date.parse("2026-12-31T09:00:00Z");

  test("is 3 seconds while the mailbox syncs", () => {
    expect(reloadDelay({ state: "syncing", nextSyncAt: null }, now)).toBe(
      3_000,
    );
  });

  test("ends a second after the next sync is due", () => {
    expect(
      reloadDelay(
        { state: "waiting", nextSyncAt: "2026-12-31T09:05:00Z" },
        now,
      ),
    ).toBe(301_000);
  });

  test("is 3 seconds when the next sync is overdue", () => {
    expect(
      reloadDelay(
        { state: "retrying", nextSyncAt: "2026-12-31T08:00:00Z" },
        now,
      ),
    ).toBe(3_000);
  });

  test("is a day at most, when the browser clock is far behind", () => {
    expect(
      reloadDelay(
        { state: "waiting", nextSyncAt: "2027-12-31T09:00:00Z" },
        now,
      ),
    ).toBe(86_400_000);
  });

  test.each(["paused", "needs_attention"] as const)(
    "is null for %s, which waits for a person",
    (state) => {
      expect(reloadDelay({ state, nextSyncAt: null }, now)).toBeNull();
    },
  );
});
