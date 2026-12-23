import { describe, expect, test } from "vitest";

import type { FailureEvent, IntegrityCheck } from "#lib/api.js";

import {
  checkKey,
  checkProgress,
  checkWords,
  countSummary,
  findingsNote,
  STOP_CAUSE_WORDS,
} from "./integrity";

const NONE = {
  missingOriginal: 0,
  damagedOriginal: 0,
  unreferencedOriginal: 0,
  catalogDamaged: 0,
};
const EARLIER = "2026-12-21T12:15:30.000Z";
const LATER = "2026-12-21T13:15:30.000Z";

const NOT_RUN: IntegrityCheck = { state: "not_run", counts: NONE };
const RUNNING: IntegrityCheck = {
  state: "running",
  startedAt: LATER,
  checked: 1,
  total: 3,
  lastFinishedAt: EARLIER,
  counts: NONE,
};
const FINISHED: IntegrityCheck = {
  state: "finished",
  lastFinishedAt: EARLIER,
  counts: NONE,
};
const STOPPED: IntegrityCheck = {
  state: "stopped",
  lastFinishedAt: EARLIER,
  stoppedAt: LATER,
  stopCause: "permission_denied",
  counts: NONE,
};

describe("checkWords", () => {
  test.each<[IntegrityCheck, string, string]>([
    [NOT_RUN, "Not run since the server started", "neutral"],
    [RUNNING, "Checking", "neutral"],
    [FINISHED, "No problems found", "ok"],
    [STOPPED, "Stopped", "bad"],
  ])("$state", (check, word, tone) => {
    expect(checkWords(check)).toEqual({ word, tone });
  });

  test("a finished check shows its counts, as a problem", () => {
    expect(
      checkWords({ ...FINISHED, counts: { ...NONE, missingOriginal: 2 } }),
    ).toEqual({ word: "2 missing originals", tone: "bad" });
    expect(
      checkWords({ ...FINISHED, counts: { ...NONE, catalogDamaged: 1 } }),
    ).toEqual({ word: "Catalog damaged", tone: "bad" });
  });

  test("unreferenced originals alone are a warning", () => {
    expect(
      checkWords({ ...FINISHED, counts: { ...NONE, unreferencedOriginal: 1 } }),
    ).toEqual({ word: "1 unreferenced original", tone: "warn" });
  });
});

describe("countSummary", () => {
  test("is null without a finding", () => {
    expect(countSummary(NONE)).toBeNull();
  });

  test("names each kind once, one original in the singular", () => {
    expect(
      countSummary({
        missingOriginal: 1,
        damagedOriginal: 1,
        unreferencedOriginal: 1,
        catalogDamaged: 1,
      }),
    ).toBe(
      "1 missing original, 1 damaged original, 1 unreferenced original, catalog damaged",
    );
    expect(
      countSummary({
        ...NONE,
        damagedOriginal: 2,
        unreferencedOriginal: 1234,
      }),
    ).toBe("2 damaged originals, 1,234 unreferenced originals");
  });
});

test("checkProgress counts originals", () => {
  expect(checkProgress(1204, 5000)).toBe("1,204 of 5,000 originals checked");
  expect(checkProgress(0, 1)).toBe("0 of 1 original checked");
  expect(checkProgress(0, 0)).toBe("0 of 0 originals checked");
});

test("each stop cause says what happened and what to do", () => {
  expect(STOP_CAUSE_WORDS).toEqual({
    permission_denied: {
      what: "MailArkiv isn't allowed to read all of the stored originals.",
      next: "Fix the permissions on the storage location, then check again.",
    },
    storage_unreadable: {
      what: "The folder with the stored originals is missing or isn't a folder.",
      next: "Check that the storage location is mounted, then check again.",
    },
    storage_error: {
      what: "Reading the catalog or the stored originals failed.",
      next: "Check the disk and the server log, then check again.",
    },
  });
});

describe("checkKey", () => {
  test("differs between states, and between two finished checks", () => {
    const keys = [
      NOT_RUN,
      RUNNING,
      FINISHED,
      { ...FINISHED, lastFinishedAt: LATER },
      STOPPED,
      { ...STOPPED, stoppedAt: EARLIER },
    ].map(checkKey);
    expect(new Set(keys).size).toBe(keys.length);
  });

  test("stays while only the progress or the counts change", () => {
    expect(checkKey({ ...RUNNING, checked: 2, total: 4 })).toBe(
      checkKey(RUNNING),
    );
    expect(
      checkKey({ ...FINISHED, counts: { ...NONE, missingOriginal: 1 } }),
    ).toBe(checkKey(FINISHED));
  });
});

describe("findingsNote", () => {
  function event(
    category: FailureEvent["category"],
    restored = false,
  ): FailureEvent {
    return {
      at: EARLIER,
      category,
      messageId: null,
      contentHash: null,
      capturedAt: null,
      size: null,
      source: null,
      restored,
      repeats: 1,
      lastAt: EARLIER,
      detail: null,
    };
  }

  test("is null when Problems lists every finding", () => {
    expect(
      findingsNote({
        failures: [
          event("catalog_damaged"),
          event("stored_original_missing"),
          event("storage_full"),
        ],
        unreferenced: [{}],
        unreferencedTotal: 1,
        missingOriginalTotal: 1,
        damagedOriginalTotal: 0,
      }),
    ).toBeNull();
  });

  // Other failures and restored originals aren't findings, so neither number
  // includes them.
  test("counts the findings shown and all of them", () => {
    expect(
      findingsNote({
        failures: [
          event("storage_full"),
          event("catalog_damaged"),
          event("stored_original_missing"),
          event("stored_original_damaged"),
          event("stored_original_damaged", true),
        ],
        unreferenced: Array.from({ length: 97 }, () => ({})),
        unreferencedTotal: 1200,
        missingOriginalTotal: 1,
        damagedOriginalTotal: 1,
      }),
    ).toBe(
      "Showing 100 of 1,203 findings. The server log lists up to 1,000 from each check.",
    );
  });
});
