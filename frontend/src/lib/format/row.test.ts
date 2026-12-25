import { describe, expect, test } from "vitest";

import type { Message, Observation, Processing } from "#lib/api.js";

import { entryName, PROBLEMS_NOTE, rowDisplay, selectionName } from "./row";

// A row shows what processing read, or, before it has or when it couldn't,
// the message's capture data and its state. Placeholders for a missing
// sender or subject belong only to rows processing read.

function message(
  processing: Processing,
  change: Partial<Message> = {},
): Message {
  const summarized =
    processing === "processed" || processing === "processed_with_problems";
  return {
    id: 17,
    contentHash: "ea9449bf".padEnd(64, "0"),
    size: 18_234,
    processing,
    listDate: "2026-11-02T08:14:55.000Z",
    listDateIsArchiveTime: !summarized,
    sender: summarized
      ? { name: "Anna Schmidt", address: "anna@example.com", more: 0 }
      : null,
    subject: summarized ? "Quartalsbericht Q3" : null,
    hasAttachments: false,
    observationCount: 1,
    latest: {
      sourceType: "manual_import",
      observedAt: "2026-11-06T15:50:52.123Z",
      accountEmail: "admin@example.test",
      fileName: "q3.eml",
    },
    ...change,
  };
}

describe("rowDisplay", () => {
  test("a processed row shows its sender and subject, with no mark", () => {
    expect(rowDisplay(message("processed"))).toEqual({
      kind: "summary",
      sender: {
        kind: "sender",
        name: {
          text: "Anna Schmidt",
          start: [{ kind: "text", text: "Anna Schmidt" }],
          end: [],
        },
        address: {
          text: "anna@example.com",
          start: [{ kind: "text", text: "anna" }],
          end: [{ kind: "text", text: "@example.com" }],
        },
        more: null,
      },
      subject: {
        kind: "subject",
        subject: {
          text: "Quartalsbericht Q3",
          start: [{ kind: "text", text: "Quartalsbericht Q3" }],
          end: [],
        },
      },
      label: "Quartalsbericht Q3",
      problems: null,
    });
  });

  test("a row processed with problems carries the problem mark", () => {
    expect(rowDisplay(message("processed_with_problems"))).toMatchObject({
      kind: "summary",
      subject: { kind: "subject", subject: { text: "Quartalsbericht Q3" } },
      problems: "Processed with problems",
    });
  });

  test("the note under the list names the problem mark as the row does", () => {
    const shown = rowDisplay(message("processed_with_problems"));
    expect(shown.kind === "summary" && shown.problems).toBe(
      "Processed with problems",
    );
    expect(PROBLEMS_NOTE).toBe(
      "Processed with problems: some parts couldn't be read or a limit was reached. The rest shows and is searchable.",
    );
  });

  test("a row not processed yet shows its capture data and its state", () => {
    expect(rowDisplay(message("not_processed"))).toEqual({
      kind: "capture",
      entry: {
        sourceType: "manual_import",
        observedAt: "2026-11-06T15:50:52.123Z",
        accountEmail: "admin@example.test",
        fileName: "q3.eml",
      },
      label: "q3.eml",
      state: "Not processed yet",
      tone: "neutral",
    });
  });

  test("a row that couldn't be read shows its capture data and its state", () => {
    expect(rowDisplay(message("unreadable"))).toMatchObject({
      kind: "capture",
      label: "q3.eml",
      state: "Couldn't be read",
      tone: "warn",
    });
  });

  test("a summary row without sender or subject shows placeholders", () => {
    const shown = rowDisplay(
      message("processed", { sender: null, subject: null }),
    );
    expect(shown).toMatchObject({
      kind: "summary",
      sender: { kind: "missing", text: "(no sender)" },
      subject: { kind: "missing", text: "(no subject)" },
      label: "(no subject)",
    });
  });

  test("a row without a summary shows no placeholder", () => {
    for (const processing of ["not_processed", "unreadable"] as const) {
      const shown = JSON.stringify(rowDisplay(message(processing)));
      expect(shown).not.toContain("(no sender)");
      expect(shown).not.toContain("(no subject)");
    }
  });

  test("a subject's control and bidi characters become badges in the label too", () => {
    const shown = rowDisplay(
      message("processed", { subject: "Rechnung‮fdp.exe\u0000" }),
    );
    expect(shown).toMatchObject({
      subject: {
        kind: "subject",
        subject: {
          start: [
            { kind: "text", text: "Rechnung" },
            { kind: "code", text: "U+202E" },
            { kind: "text", text: "fdp.exe" },
            { kind: "code", text: "U+0000" },
          ],
          end: [],
        },
      },
      label: "RechnungU+202Efdp.exeU+0000",
    });
  });

  test("an import without a file name is labelled as the list names it", () => {
    const shown = rowDisplay(
      message("unreadable", {
        latest: {
          sourceType: "manual_import",
          observedAt: "2026-11-06T15:50:52.123Z",
          accountEmail: "admin@example.test",
          fileName: null,
        },
      }),
    );
    expect(shown).toMatchObject({ kind: "capture", label: "(no file name)" });
  });

  test("an archive import not processed yet is named by its label and entry path", () => {
    const latest = {
      sourceType: "archive_import",
      observedAt: "2026-12-11T10:02:03.456Z",
      sourceLabel: "MailArchiva",
      archiveName: "export.tar.gz",
      entryPath: "ab/cd/1234.eml",
    } as const;
    expect(rowDisplay(message("not_processed", { latest }))).toEqual({
      kind: "capture",
      entry: latest,
      label: "MailArchiva, ab/cd/1234.eml",
      state: "Not processed yet",
      tone: "neutral",
    });
  });

  test("an archive import's entry path keeps its codes in the label", () => {
    const shown = rowDisplay(
      message("unreadable", {
        latest: {
          sourceType: "archive_import",
          observedAt: "2026-12-11T10:02:03.456Z",
          sourceLabel: "MailArchiva",
          archiveName: "export.tar.gz",
          entryPath: "ab/\u001B[2Jcd/\u202Egpj.eml",
        },
      }),
    );
    expect(shown).toMatchObject({
      kind: "capture",
      label: "MailArchiva, ab/U+001B[2Jcd/U+202Egpj.eml",
      tone: "warn",
    });
    expect(selectionName(shown)).toBe(
      "MailArchiva, ab/U+001B[2Jcd/U+202Egpj.eml",
    );
  });
});

describe("selectionName", () => {
  test("names a read row by its sender and subject", () => {
    expect(selectionName(rowDisplay(message("processed")))).toBe(
      "Anna Schmidt, Quartalsbericht Q3",
    );
  });

  test("uses the address when the sender has no name", () => {
    const shown = rowDisplay(
      message("processed", {
        sender: { name: null, address: "anna@example.com", more: 2 },
      }),
    );
    expect(selectionName(shown)).toBe("anna@example.com, Quartalsbericht Q3");
  });

  test("names placeholders as the row shows them", () => {
    const shown = rowDisplay(
      message("processed", { sender: null, subject: null }),
    );
    expect(selectionName(shown)).toBe("(no sender), (no subject)");
  });

  test("names a row processing hasn't read by its entry", () => {
    expect(selectionName(rowDisplay(message("not_processed")))).toBe("q3.eml");
  });

  test("keeps codes in place", () => {
    const shown = rowDisplay(
      message("processed", {
        sender: { name: "Anna‮", address: null, more: 0 },
      }),
    );
    expect(selectionName(shown)).toBe("AnnaU+202E, Quartalsbericht Q3");
  });
});

describe("entryName", () => {
  const source = {
    id: 3,
    name: "Anna",
    host: "imap.example.test",
    userName: "anna@example.test",
    removed: false,
  };

  test("an import is named by its file name", () => {
    const entry: Observation = {
      sourceType: "manual_import",
      observedAt: "2026-11-06T15:50:52.123Z",
      accountEmail: "admin@example.test",
      fileName: "statement.eml",
    };
    expect(entryName(entry)).toBe("statement.eml");
  });

  test("an import with no file name has no name", () => {
    const entry: Observation = {
      sourceType: "manual_import",
      observedAt: "2026-11-06T15:50:52.123Z",
      accountEmail: "admin@example.test",
      fileName: null,
    };
    expect(entryName(entry)).toBeNull();
  });

  test("a collection is named by its source and folder", () => {
    const entry: Observation = {
      sourceType: "imap_collection",
      observedAt: "2026-11-08T09:08:01.000Z",
      source,
      folder: "Entwürfe",
      receivedAt: "2026-11-08T09:07:55.000Z",
    };
    expect(entryName(entry)).toBe("Anna, Entwürfe");
  });

  test("an archive import is named by its label and entry path", () => {
    const entry: Observation = {
      sourceType: "archive_import",
      observedAt: "2026-12-11T10:02:03.456Z",
      sourceLabel: "MailArchiva",
      archiveName: "export.tar.gz",
      entryPath: "ab/cd/1234.eml",
    };
    expect(entryName(entry)).toBe("MailArchiva, ab/cd/1234.eml");
  });

  test.each([
    [
      "its source and sender",
      false,
      "anna@example.test",
      "Office Postfix, anna@example.test",
    ],
    [
      "a sender it didn't have",
      false,
      null,
      "Office Postfix, (no sender given)",
    ],
    [
      "a source since removed",
      true,
      "anna@example.test",
      "Office Postfix (removed), anna@example.test",
    ],
  ])("a delivery is named by %s", (_name, removed, envelopeSender, want) => {
    const entry: Observation = {
      sourceType: "smtp_delivery",
      observedAt: "2026-12-23T15:04:05.000Z",
      source: { id: 3, name: "Office Postfix", removed },
      envelopeSender,
    };
    expect(entryName(entry)).toBe(want);
  });

  test("a removed source keeps its name", () => {
    const entry: Observation = {
      sourceType: "imap_collection",
      observedAt: "2026-11-08T09:08:01.000Z",
      source: { ...source, removed: true },
      folder: "INBOX",
      receivedAt: null,
    };
    expect(entryName(entry)).toBe("Anna, INBOX");
  });
});
