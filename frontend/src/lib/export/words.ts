import type { ExportRecord, ExportRefusal, StopReason } from "#lib/api.js";
import type { Tone } from "#lib/toasts/words.js";

/** Why pressing Export started nothing. */
export type NotStarted = ExportRefusal | "unavailable";

export interface ExportWords {
  tone: Tone;
  /** The state word, such as "Sending". */
  word: string;
  /** The bytes sent, once the whole file is. */
  size?: number;
  what: string;
  next?: string;
}

const numbers = new Intl.NumberFormat("en-US");

function messages(count: number): string {
  return `${numbers.format(count)} ${count === 1 ? "message" : "messages"}`;
}

const TRY_AGAIN = "Try again. If this repeats, check the server log.";

const UNUSABLE = "The file is incomplete and can't be used.";

const STOPPED: Record<StopReason, { meaning: string; next: string }> = {
  transfer_broke: { meaning: "The transfer broke off.", next: "Export again." },
  no_progress: {
    meaning: "The transfer made no progress for 60 seconds.",
    next: "Export again.",
  },
  session_ended: { meaning: "The session ended.", next: "Export again." },
  server_stopped: { meaning: "MailArkiv stopped.", next: "Export again." },
  read_failed: {
    meaning: "MailArkiv couldn't read a stored original.",
    next: "Export again. If this repeats, check the server log.",
  },
};

/** What an export's toast says in each state. */
export function exportWords(record: ExportRecord): ExportWords {
  switch (record.state) {
    // Waiting lasts until the browser asks for the file, which it does at
    // once, so it reads as the start of sending.
    case "waiting":
    case "sending":
      return {
        tone: "neutral",
        word: "Sending",
        what: `${numbers.format(record.done)} of ${messages(record.selected)} sent.`,
      };
    case "sent":
      return {
        tone: "ok",
        word: "Sent",
        size: record.bytesSent,
        what: `The file holds ${messages(record.exported)}.`,
        next: "The browser's download list shows when the file is saved.",
      };
    case "incomplete": {
      const left = record.leftOut.length;
      return {
        tone: "warn",
        word: "Incomplete",
        size: record.bytesSent,
        what: `${messages(left)} left out, because ${left === 1 ? "its stored original" : "their stored originals"} failed the check.`,
        next: "The manifest lists them.",
      };
    }
    case "stopped": {
      const { meaning, next } = STOPPED[record.reason];
      return {
        tone: "bad",
        word: "Stopped",
        what: `${meaning} ${UNUSABLE}`,
        next,
      };
    }
    case "not_started":
      return {
        tone: "bad",
        word: "Not started",
        what: "The browser didn't start the download within 60 seconds. Nothing was sent.",
        next: "Export again.",
      };
  }
}

const NOT_STARTED: Record<NotStarted, { meaning: string; next?: string }> = {
  no_messages: { meaning: "No messages were selected." },
  too_many_messages: {
    meaning: "One export holds at most 10,000 messages.",
    next: "Select fewer and export again.",
  },
  bad_message_id: {
    meaning: "MailArkiv refused the selection.",
    next: TRY_AGAIN,
  },
  repeated_message_id: {
    meaning: "MailArkiv refused the selection.",
    next: TRY_AGAIN,
  },
  unknown_message: {
    meaning: "A selected message is no longer in the archive.",
    next: "Select the messages again and export.",
  },
  originals_unavailable: {
    meaning:
      "The stored originals of some selected messages are missing or damaged.",
  },
  unavailable: { meaning: "MailArkiv didn't answer.", next: TRY_AGAIN },
};

/** What the toast says when pressing Export started nothing. */
export function notStartedWords(reason: NotStarted): ExportWords {
  const { meaning, next } = NOT_STARTED[reason];
  return {
    tone: "bad",
    word: "Not started",
    what: `Nothing was exported. ${meaning}`,
    ...(next === undefined ? {} : { next }),
  };
}
