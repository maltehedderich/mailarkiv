import type {
  ExportRecord,
  ExportRefusal,
  FailedOriginal,
  StopReason,
  UnavailableReason,
} from "#lib/api.js";
import { CATEGORIES } from "#lib/status/categories.js";
import type { Tone } from "#lib/toasts/words.js";

/**
 * Why pressing Export started nothing. Failed originals have their own words,
 * because they list the messages.
 */
export type NotStarted =
  Exclude<ExportRefusal, "originals_unavailable"> | "unavailable";

/**
 * What the page last heard about an export, when it isn't a record: MailArkiv
 * no longer knows it, or didn't answer the last read.
 */
export type ExportNote = "restarted" | "unreachable";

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

const FAILED: Record<UnavailableReason, string> = {
  stored_original_missing: "missing",
  stored_original_damaged: "damaged",
};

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

/** What an export's toast says in each state, and after a note. */
export function exportWords(
  record: ExportRecord,
  note: ExportNote | null = null,
): ExportWords {
  if (note === "restarted") {
    return {
      tone: "bad",
      word: "Stopped",
      what: `MailArkiv restarted. ${UNUSABLE}`,
      next: "Export again.",
    };
  }
  const words = stateWords(record);
  // The last state stays, because the export may still run. Polling stops at
  // a final state, so this note only follows a running one.
  return note === "unreachable"
    ? {
        ...words,
        next: "MailArkiv can't be reached, so the export's progress can't be shown. Trying again.",
      }
    : words;
}

function stateWords(record: ExportRecord): ExportWords {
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
      const reasons = new Set(record.leftOut.map(({ reason }) => reason));
      return {
        tone: "warn",
        word: "Incomplete",
        size: record.bytesSent,
        what: `${messages(left)} left out, because ${left === 1 ? "its stored original is" : "their stored originals are"} ${reasons.size === 1 ? FAILED[[...reasons][0]] : "missing or damaged"}.`,
        next: `The manifest lists ${left === 1 ? "it" : "them"}.`,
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

/**
 * What the toast says when selected messages were deleted since they were
 * chosen. They have left the selection, and others counts those still in it.
 */
export function missingWords(missing: number, others: number): ExportWords {
  const one = missing === 1;
  return {
    tone: "bad",
    word: "Not started",
    what: `Nothing was exported. ${one ? "1 selected message is" : `${numbers.format(missing)} selected messages are`} no longer in the archive, so ${one ? "it was" : "they were"} removed from the selection.`,
    next:
      others === 0
        ? "Select the messages again and export."
        : `Review the ${others === 1 ? "message" : messages(others)} still selected, then export again.`,
  };
}

export interface UnavailableWords extends ExportWords {
  /** Each failed message's reason, in the order of the messages. */
  reasons: string[];
  /** The button that exports the other selected messages, if there are any. */
  offer?: string;
}

/**
 * What the toast says when the check before the download found failed
 * originals. others counts the selected messages that passed.
 */
export function unavailableWords(
  failed: FailedOriginal[],
  others: number,
): UnavailableWords {
  const one = failed.length === 1;
  return {
    tone: "bad",
    word: "Not started",
    what: `Nothing was exported. ${numbers.format(failed.length)} selected ${one ? "message's stored original is" : "messages' stored originals are"} missing or damaged:`,
    reasons: failed.map(({ reason }) => CATEGORIES[reason].name),
    // Both categories share this step.
    next: CATEGORIES.stored_original_missing.nextStep,
    ...(others === 0
      ? {}
      : {
          offer: `Export the other ${others === 1 ? "message" : messages(others)}`,
        }),
  };
}
