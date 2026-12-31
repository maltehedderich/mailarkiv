import type { AccessOutcome } from "#lib/api.js";

// The access log's words.

/** What was done. The message it was about follows, if there is one. */
const ACTIONS: Record<string, string> = {
  message_open: "Opened",
  original_download: "Downloaded",
  attachment_download: "Downloaded an attachment of",
  access_log_open: "Opened the access log",
  recording_on: "Recording turned on",
  recording_off: "Recording turned off",
};

/** An action's words, or its name when a newer version recorded it. */
export function actionWords(action: string): string {
  return ACTIONS[action] ?? action;
}

export const OUTCOMES: Record<
  AccessOutcome,
  {
    word: string;
    tone: "ok" | "neutral" | "warn" | "bad";
    /** What the word leaves open, for a note under the list. */
    note?: string;
  }
> = {
  done: { word: "Done", tone: "ok" },
  refused: { word: "Refused", tone: "warn" },
  failed: { word: "Failed", tone: "bad" },
  cut: {
    word: "Cut off",
    tone: "warn",
    note: "Cut off: the connection ended before everything had arrived. Part of it may have been seen.",
  },
  unknown: {
    word: "Unknown",
    tone: "neutral",
    note: "Unknown: MailArkiv was still working on it when this page loaded, or stopped before it ended.",
  },
};

/** In place of the list. */
export const CLOSED = {
  what: "The access log is closed, because the license has ended.",
  next: "MailArkiv still records who does what. Renew the license to open the log again.",
};

export const OFF = "This server doesn't keep an access log.";
