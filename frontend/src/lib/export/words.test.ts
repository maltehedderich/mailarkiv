import { describe, expect, test } from "vitest";

import type { ExportRecord, FailedOriginal, Message } from "#lib/api.js";

import {
  exportWords,
  missingWords,
  notStartedWords,
  unavailableWords,
} from "./words";

// Each export state tells the administrator what happened: Sending counts
// messages, Sent and Incomplete say what the file holds, and Stopped and Not
// started say why there is no usable file and what to do.

const RUNNING: ExportRecord = {
  id: "5Vq0cXJ3m1o4b2s9n8k7aA",
  fileName: "mailarkiv-export-20261206T140322Z.zip",
  fileAddress: "/api/exports/5Vq0cXJ3m1o4b2s9n8k7aA/file",
  startedAt: "2026-12-06T14:03:22.418Z",
  state: "sending",
  selected: 1_204,
  done: 37,
  exported: 37,
  leftOut: [],
  bytesSent: 4_812_000,
  reason: null,
};

const UNUSABLE = "The file is incomplete and can't be used.";

describe("exportWords", () => {
  test.each(["waiting", "sending"] as const)(
    "%s counts the messages sent of those in the export",
    (state) => {
      expect(exportWords({ ...RUNNING, state })).toEqual({
        tone: "neutral",
        word: "Sending",
        what: "37 of 1,204 messages sent.",
      });
    },
  );

  test("Sent gives the count and size, and points to the download list", () => {
    expect(
      exportWords({
        ...RUNNING,
        state: "sent",
        done: 1_204,
        exported: 1_204,
        bytesSent: 812_000_000,
      }),
    ).toEqual({
      tone: "ok",
      word: "Sent",
      size: 812_000_000,
      what: "The file holds 1,204 messages.",
      next: "The browser's download list shows when the file is saved.",
    });
  });

  test.each([
    [
      "one missing original",
      [{ id: 9, reason: "stored_original_missing" }],
      "1 message left out, because its stored original is missing.",
      "The manifest lists it.",
    ],
    [
      "one damaged original",
      [{ id: 9, reason: "stored_original_damaged" }],
      "1 message left out, because its stored original is damaged.",
      "The manifest lists it.",
    ],
    [
      "two damaged originals",
      [
        { id: 9, reason: "stored_original_damaged" },
        { id: 4, reason: "stored_original_damaged" },
      ],
      "2 messages left out, because their stored originals are damaged.",
      "The manifest lists them.",
    ],
    [
      "both reasons",
      [
        { id: 9, reason: "stored_original_missing" },
        { id: 4, reason: "stored_original_damaged" },
        { id: 2, reason: "stored_original_missing" },
      ],
      "3 messages left out, because their stored originals are missing or damaged.",
      "The manifest lists them.",
    ],
  ] as const)(
    "Incomplete says how many were left out and why: %s",
    (_name, leftOut, what, next) => {
      expect(
        exportWords({
          ...RUNNING,
          state: "incomplete",
          done: 1_204,
          exported: 1_204 - leftOut.length,
          leftOut: [...leftOut],
          bytesSent: 812_000_000,
        }),
      ).toEqual({
        tone: "warn",
        word: "Incomplete",
        size: 812_000_000,
        what,
        next,
      });
    },
  );

  test.each([
    ["transfer_broke", "The transfer broke off.", "Export again."],
    [
      "no_progress",
      "The transfer made no progress for 60 seconds.",
      "Export again.",
    ],
    ["session_ended", "The session ended.", "Export again."],
    ["server_stopped", "MailArkiv stopped.", "Export again."],
    [
      "read_failed",
      "MailArkiv couldn't read a stored original.",
      "Export again. If this repeats, check the server log.",
    ],
  ] as const)(
    "Stopped with %s says why and that the file can't be used",
    (reason, meaning, next) => {
      expect(exportWords({ ...RUNNING, state: "stopped", reason })).toEqual({
        tone: "bad",
        word: "Stopped",
        what: `${meaning} ${UNUSABLE}`,
        next,
      });
    },
  );

  test("Not started says the browser didn't start the download", () => {
    expect(
      exportWords({
        ...RUNNING,
        state: "not_started",
        reason: "browser_did_not_fetch",
        done: 0,
        exported: 0,
        bytesSent: 0,
      }),
    ).toEqual({
      tone: "bad",
      word: "Not started",
      what: "The browser didn't start the download within 60 seconds. Nothing was sent.",
      next: "Export again.",
    });
  });

  test("a restart shows Stopped and says MailArkiv restarted", () => {
    expect(exportWords(RUNNING, "restarted")).toEqual({
      tone: "bad",
      word: "Stopped",
      what: `MailArkiv restarted. ${UNUSABLE}`,
      next: "Export again.",
    });
  });

  test("while MailArkiv can't be reached, keeps the last count and says so", () => {
    expect(exportWords(RUNNING, "unreachable")).toEqual({
      tone: "neutral",
      word: "Sending",
      what: "37 of 1,204 messages sent.",
      next: "MailArkiv can't be reached, so the export's progress can't be shown. Trying again.",
    });
  });
});

describe("notStartedWords", () => {
  test("a refusal says nothing was exported, and why", () => {
    expect(notStartedWords("too_many_messages")).toEqual({
      tone: "bad",
      word: "Not started",
      what: "Nothing was exported. One export holds at most 10,000 messages.",
      next: "Select fewer and export again.",
    });
  });
});

function failed(id: number, reason: FailedOriginal["reason"]): FailedOriginal {
  const row: Message = {
    id,
    contentHash: "a".repeat(64),
    size: 31,
    processing: "not_processed",
    listDate: "2026-11-06T15:50:52.123Z",
    listDateIsArchiveTime: true,
    sender: null,
    subject: null,
    hasAttachments: false,
    observationCount: 1,
    latest: {
      sourceType: "manual_import",
      observedAt: "2026-11-06T15:50:52.123Z",
      accountEmail: "admin@example.test",
      fileName: `${id}.eml`,
    },
  };
  return { reason, row };
}

// The status screen's next step for both categories.
const RESTORE =
  "Import the original again, for example by extracting the file named by the hash from an older backup, or delete the message if it was deleted on purpose, such as during a backup.";

describe("unavailableWords", () => {
  test("names the reason of each failed message and offers the others", () => {
    expect(
      unavailableWords(
        [
          failed(17, "stored_original_missing"),
          failed(12, "stored_original_damaged"),
        ],
        5,
      ),
    ).toEqual({
      tone: "bad",
      word: "Not started",
      what: "Nothing was exported. 2 selected messages' stored originals are missing or damaged:",
      reasons: ["Missing original", "Damaged original"],
      next: RESTORE,
      offer: "Export the other 5 messages",
    });
  });

  test("offers nothing when every selected message failed", () => {
    expect(
      unavailableWords([failed(17, "stored_original_missing")], 0),
    ).toEqual({
      tone: "bad",
      word: "Not started",
      what: "Nothing was exported. 1 selected message's stored original is missing or damaged:",
      reasons: ["Missing original"],
      next: RESTORE,
    });
  });

  test("offers the one other message", () => {
    expect(
      unavailableWords([failed(17, "stored_original_damaged")], 1).offer,
    ).toBe("Export the other message");
  });
});

describe("missingWords", () => {
  test("says the deleted messages left the selection and the rest wait for a new export", () => {
    expect(missingWords(2, 3)).toEqual({
      tone: "bad",
      word: "Not started",
      what: "Nothing was exported. 2 selected messages are no longer in the archive, so they were removed from the selection.",
      next: "Review the 3 messages still selected, then export again.",
    });
    expect(missingWords(1, 1)).toEqual({
      tone: "bad",
      word: "Not started",
      what: "Nothing was exported. 1 selected message is no longer in the archive, so it was removed from the selection.",
      next: "Review the message still selected, then export again.",
    });
  });

  test("asks for a new selection when none is left", () => {
    expect(missingWords(1_204, 0).next).toBe(
      "Select the messages again and export.",
    );
    expect(missingWords(1_204, 0).what).toContain("1,204 selected messages");
  });
});
