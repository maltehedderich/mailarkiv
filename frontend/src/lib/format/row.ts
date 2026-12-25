import type { Message, Observation } from "#lib/api.js";

import { senderDisplay, type SenderDisplay } from "./sender.js";
import { displayName, displayParts, type DisplayText } from "./untrusted.js";

/** Stands after the name of a mail server that is no longer a source. */
export const REMOVED = "(removed)";

/** Stands in for the sender a mail server didn't give with its delivery. */
export const NO_SENDER_GIVEN = "(no sender given)";

/**
 * The words that name a message by one of its entries, as its row does: an
 * import's file name, a collection's source name and folder, an archive
 * import's label and entry path, or a delivery's source name and envelope
 * sender. They are untrusted text. Null is an import that supplied no file
 * name.
 */
export function entryName(entry: Observation): string | null {
  switch (entry.sourceType) {
    case "manual_import":
      return entry.fileName;
    case "imap_collection":
      return `${entry.source.name}, ${entry.folder}`;
    case "archive_import":
      return `${entry.sourceLabel}, ${entry.entryPath}`;
    case "smtp_delivery": {
      const { name, removed } = entry.source;
      return `${name}${removed ? ` ${REMOVED}` : ""}, ${entry.envelopeSender ?? NO_SENDER_GIVEN}`;
    }
  }
}

export type SubjectDisplay =
  { kind: "subject"; subject: DisplayText } | { kind: "missing"; text: string };

export type RowDisplay =
  | {
      /** Processing read the message, so the row shows what it found. */
      kind: "summary";
      sender: SenderDisplay;
      subject: SubjectDisplay;
      /** What the row's link and download are named by, codes in place. */
      label: string;
      /** The problem mark's words, or null for a message read whole. */
      problems: string | null;
    }
  | {
      /** The message names itself by its latest entry, beside its state. */
      kind: "capture";
      entry: Observation;
      label: string;
      state: string;
      /** The state dot: neutral while waiting, warn when it couldn't be read. */
      tone: "neutral" | "warn";
    };

const PROBLEMS = "Processed with problems";

/**
 * What the problem mark means, under a list that shows it. It opens with the
 * words the row gives the mark, so a reader can match the two.
 */
export const PROBLEMS_NOTE = `${PROBLEMS}: some parts couldn't be read or a limit was reached. The rest shows and is searchable.`;

/** What a message's row shows, by its processing state. */
export function rowDisplay(message: Message): RowDisplay {
  switch (message.processing) {
    case "processed":
    case "processed_with_problems": {
      const subject: SubjectDisplay =
        message.subject === null
          ? { kind: "missing", text: "(no subject)" }
          : { kind: "subject", subject: displayParts(message.subject) };
      return {
        kind: "summary",
        sender: senderDisplay(message.sender),
        subject,
        label: subject.kind === "missing" ? subject.text : subject.subject.text,
        problems:
          message.processing === "processed_with_problems" ? PROBLEMS : null,
      };
    }
    case "not_processed":
    case "unreadable":
      return {
        kind: "capture",
        entry: message.latest,
        label: displayName(entryName(message.latest)).text,
        state:
          message.processing === "not_processed"
            ? "Not processed yet"
            : "Couldn't be read",
        tone: message.processing === "not_processed" ? "neutral" : "warn",
      };
  }
}

/**
 * What a row's selection control is named by: its sender and subject, or the
 * entry's name for a row processing hasn't read. Codes stay in place.
 */
export function selectionName(shown: RowDisplay): string {
  if (shown.kind === "capture") return shown.label;
  const { sender } = shown;
  const from =
    sender.kind === "missing"
      ? sender.text
      : (sender.name?.text ?? sender.address?.text ?? "");
  return `${from}, ${shown.label}`;
}
