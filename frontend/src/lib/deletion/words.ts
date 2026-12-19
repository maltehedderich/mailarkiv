// What a deletion removes and where copies remain. The message sheet's
// confirmation and Processing problems' confirmation both say it in these
// words, so both promise the same.

/**
 * The confirmation's two paragraphs: what MailArkiv deletes, then where a
 * copy can still come from. `keep` is how to keep a copy first: the sheet
 * offers Download original, and Processing problems offers Export.
 */
export function deletionText(
  count: number,
  keep: "download" | "export",
): [string, string] {
  const one = count === 1;
  const copy =
    keep === "download"
      ? "Download the original"
      : one
        ? "Export the message"
        : "Export the messages";
  return [
    one
      ? "MailArkiv deletes the original, its attachments, and its entire archive history. Importing or collecting the same message later archives it as a new message."
      : "MailArkiv deletes the originals, their attachments, and their entire archive history. Importing or collecting the same messages later archives them as new messages.",
    `This can't be undone. ${copy} first if you need a copy. Backups made before now keep a copy until they rotate out. Nothing changes in any mailbox.`,
  ];
}
