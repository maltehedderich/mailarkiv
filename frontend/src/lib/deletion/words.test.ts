import { expect, test } from "vitest";

import { deletionText } from "./words";

// Both confirmations promise the same. Only the way to keep a copy first
// differs: the sheet downloads the original, and a selection exports.

test("one message from the sheet", () => {
  expect(deletionText(1, "download")).toEqual([
    "MailArkiv deletes the original, its attachments, and its entire archive history. Importing or collecting the same message later archives it as a new message.",
    "This can't be undone. Download the original first if you need a copy. Backups made before now keep a copy until they rotate out. Nothing changes in any mailbox.",
  ]);
});

test("a selection says the same, with Export as the way to keep a copy", () => {
  const sheet = deletionText(1, "download");
  const one = deletionText(1, "export");
  expect(one[0]).toBe(sheet[0]);
  expect(one[1]).toBe(
    sheet[1].replace("Download the original", "Export the message"),
  );

  expect(deletionText(3, "export")).toEqual([
    "MailArkiv deletes the originals, their attachments, and their entire archive history. Importing or collecting the same messages later archives them as new messages.",
    "This can't be undone. Export the messages first if you need a copy. Backups made before now keep a copy until they rotate out. Nothing changes in any mailbox.",
  ]);
});
