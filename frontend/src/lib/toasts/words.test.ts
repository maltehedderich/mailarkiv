import { describe, expect, test } from "vitest";

import type { Message } from "#lib/api.js";
import type { DownloadFailure } from "#lib/download/save.js";
import type { FailedReason, RefusedReason } from "#lib/import/classify.js";

import { toastWords } from "./words";

// An import's toast shows one outcome word, and says what happened to the
// file and what to do next. A download that failed gives a reason only when
// MailArkiv named one.

const MESSAGE: Message = {
  id: 17,
  contentHash:
    "ea9449bf2f2e4ba3d3c4f3d61a1f6b8e0c3e5f8b0a9d2c7e6f5a4b3c2d1e0f9a",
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
    fileName: "stub.eml",
  },
};

/** The name of the file sent, which can differ from the stored entry's. */
const SENT = "synthetic.eml";

const NOT_ARCHIVED = "The file is not archived.";
const TRY_AGAIN = "Try again. If this repeats, check the server log.";

describe("the toast about what the session's end cut off", () => {
  test("a file that was refused wasn't imported", () => {
    expect(toastWords({ kind: "interrupted", what: "import" })).toEqual({
      tone: "bad",
      word: "Not imported",
      what: "The session had ended.",
      next: "Choose the file again.",
    });
  });

  test("anything else may have gone through", () => {
    expect(toastWords({ kind: "interrupted", what: "unknown" })).toEqual({
      tone: "warn",
      word: "Session ended",
      what: "What you did last may not have gone through.",
      next: "Check it, and do it again if needed.",
    });
  });
});

describe("an import's toast", () => {
  // A stored message is named by its entry, and links to its history.
  test("Archived names the stored entry and gives its size", () => {
    expect(
      toastWords({
        kind: "import",
        fileName: SENT,
        result: { outcome: "archived", message: MESSAGE },
      }),
    ).toEqual({
      tone: "ok",
      word: "Archived",
      name: "stub.eml",
      size: 31,
      historyId: 17,
    });
  });

  test("Already archived says no second copy was stored", () => {
    expect(
      toastWords({
        kind: "import",
        fileName: SENT,
        result: { outcome: "already_archived", message: MESSAGE },
      }),
    ).toEqual({
      tone: "neutral",
      word: "Already archived",
      name: "stub.eml",
      what: "This import was added to the history, and no second copy was stored.",
      historyId: 17,
    });
  });

  test("Restored says the stored copy came from this file", () => {
    expect(
      toastWords({
        kind: "import",
        fileName: SENT,
        result: { outcome: "restored", message: MESSAGE },
      }),
    ).toEqual({
      tone: "warn",
      word: "Restored",
      name: "stub.eml",
      what: "The stored copy was restored from this file.",
      historyId: 17,
    });
  });

  test.each<[RefusedReason, string]>([
    ["empty", "This file is empty. Nothing was stored."],
    [
      "no_mail_header",
      "This file doesn't start with a mail header line. Nothing was stored.",
    ],
    ["too_large", "This file is over the 150 MB limit. Nothing was stored."],
  ])("Refused as %s says why, and that nothing was stored", (reason, what) => {
    expect(
      toastWords({
        kind: "import",
        fileName: SENT,
        result: { outcome: "refused", reason },
      }),
    ).toEqual({ tone: "bad", word: "Refused", name: SENT, what });
  });

  // Only a proxy's limit names the proxy.
  test.each<[FailedReason, string, string]>([
    [
      "storage_full",
      "The disk holding the archive ran out of space during an import.",
      "Free disk space, then import the file again.",
    ],
    [
      "storage_write_failed",
      "The server could not write to its storage location, such as through denied permissions.",
      "Fix the storage location, then import the file again.",
    ],
    [
      "catalog_write_failed",
      "The original was stored but its catalog entry was not written.",
      "Import the same file again. If this repeats, check the server log.",
    ],
    [
      "access_not_recorded",
      "MailArkiv couldn't record the import in the access log.",
      TRY_AGAIN,
    ],
    [
      "proxy_limit",
      "The reverse proxy's upload limit refused it.",
      "Ask the operator to let the reverse proxy accept uploads up to 150 MB.",
    ],
    ["refused_by_server", "MailArkiv refused the request.", TRY_AGAIN],
  ])(
    "Failed with %s says the file is not archived, why, and what to do",
    (reason, meaning, next) => {
      expect(
        toastWords({
          kind: "import",
          fileName: SENT,
          result: { outcome: "failed", reason },
        }),
      ).toEqual({
        tone: "bad",
        word: "Failed",
        name: SENT,
        what: `${NOT_ARCHIVED} ${meaning}`,
        next,
      });
    },
  );

  test("Unconfirmed says the file may be archived and importing again is safe", () => {
    expect(
      toastWords({
        kind: "import",
        fileName: SENT,
        result: { outcome: "unconfirmed" },
      }),
    ).toEqual({
      tone: "warn",
      word: "Unconfirmed",
      name: SENT,
      what: "The file may be archived, and importing it again is safe and stores no second copy.",
    });
  });
});

describe("a failed download's toast", () => {
  const NOT_DOWNLOADED = "This message wasn't downloaded.";
  // Missing and damaged originals share the same recovery step.
  const IMPORT_AGAIN =
    "Import the original again, for example by extracting the file named by the hash from an older backup, or delete the message if it was deleted on purpose, such as during a backup.";

  function failed(reason: DownloadFailure) {
    return toastWords({
      kind: "download_failed",
      messageId: 17,
      fileName: SENT,
      reason,
    });
  }

  test.each<[DownloadFailure, string, string]>([
    [
      "stored_original_missing",
      "The message's stored file is gone.",
      IMPORT_AGAIN,
    ],
    [
      "stored_original_damaged",
      "The stored file can't be read or does not match its content hash.",
      IMPORT_AGAIN,
    ],
    [
      "interrupted",
      "The download stopped before the whole file arrived.",
      TRY_AGAIN,
    ],
  ])("%s says why and what to do", (reason, meaning, next) => {
    expect(failed(reason)).toEqual({
      tone: "bad",
      word: "Download failed",
      name: SENT,
      what: `${NOT_DOWNLOADED} ${meaning}`,
      next,
    });
  });

  // An answer from something other than MailArkiv, such as a proxy's 502,
  // carries no reason the page could know, so the toast offers none.
  test("an unrecognized answer gives no reason, and says to try again", () => {
    expect(failed("unavailable")).toEqual({
      tone: "bad",
      word: "Download failed",
      name: SENT,
      what: NOT_DOWNLOADED,
      next: TRY_AGAIN,
    });
  });
});
