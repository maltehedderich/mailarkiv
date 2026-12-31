import { CLOSED } from "#lib/access-log/words.js";
import type { Message } from "#lib/api.js";
import type { DownloadFailure } from "#lib/download/save.js";
import {
  exportWords,
  missingWords,
  notStartedWords,
  unavailableWords,
} from "#lib/export/words.js";
import { entryName } from "#lib/format/row.js";
import type {
  FailedReason,
  ImportResult,
  RefusedReason,
} from "#lib/import/classify.js";
import { CATEGORIES } from "#lib/status/categories.js";

import type { Toast } from "./store.svelte";

/** The dot colour for each state. */
export type Tone = "ok" | "neutral" | "warn" | "bad";

export interface ToastWords {
  tone: Tone;
  /** The state word, such as "Archived". */
  word: string;
  /**
   * The file name, shown as untrusted text. Null is "(no file name)", and a
   * toast about no file leaves it out.
   */
  name?: string | null;
  /**
   * The message the toast is about, by its subject or the name its
   * confirmation showed. Shown as untrusted text, cut at its end.
   */
  subject?: string;
  /** The stored size, after the name. */
  size?: number;
  /** What happened, in `--text-2`. */
  what?: string;
  /** What to do next, in `--text-3`. */
  next?: string;
  /** The message whose history the toast links to. */
  historyId?: number;
  /** A running download's progress, from 0 to 1. */
  fraction?: number;
  /** Messages the toast names, each as its row does, with why. */
  failed?: { message: Message; reason: string }[];
  /** The label of the toast's action, such as exporting the others. */
  offer?: string;
}

type Outcome = ImportResult["outcome"];

const OUTCOMES: Record<Outcome, { word: string; tone: Tone }> = {
  archived: { word: "Archived", tone: "ok" },
  already_archived: { word: "Already archived", tone: "neutral" },
  restored: { word: "Restored", tone: "warn" },
  refused: { word: "Refused", tone: "bad" },
  failed: { word: "Failed", tone: "bad" },
  unconfirmed: { word: "Unconfirmed", tone: "warn" },
};

const REFUSED: Record<RefusedReason, string> = {
  empty: "This file is empty.",
  too_large: "This file is over the 150 MB limit.",
  no_mail_header: "This file doesn't start with a mail header line.",
};

// A proxy limit and a marked 403 mean the upload was refused before capture.
const FAILED: Record<FailedReason, { meaning: string; nextStep: string }> = {
  storage_full: CATEGORIES.storage_full,
  storage_write_failed: CATEGORIES.storage_write_failed,
  catalog_write_failed: CATEGORIES.catalog_write_failed,
  access_not_recorded: {
    meaning: "MailArkiv couldn't record the import in the access log.",
    nextStep: "Try again. If this repeats, check the server log.",
  },
  proxy_limit: {
    meaning: "The reverse proxy's upload limit refused it.",
    nextStep:
      "Ask the operator to let the reverse proxy accept uploads up to 150 MB.",
  },
  refused_by_server: {
    meaning: "MailArkiv refused the request.",
    nextStep: "Try again. If this repeats, check the server log.",
  },
};

const UNCONFIRMED =
  "The file may be archived, and importing it again is safe and stores no second copy.";

export const NOT_DOWNLOADED = "This message wasn't downloaded.";

const TRY_AGAIN = "Try again. If this repeats, check the server log.";

const DOWNLOAD_FAILED: Record<
  DownloadFailure,
  { meaning?: string; nextStep: string }
> = {
  stored_original_missing: CATEGORIES.stored_original_missing,
  stored_original_damaged: CATEGORIES.stored_original_damaged,
  access_not_recorded: {
    meaning: "MailArkiv couldn't record the download.",
    nextStep: TRY_AGAIN,
  },
  access_log_closed: { meaning: CLOSED.what, nextStep: CLOSED.next },
  interrupted: {
    meaning: "The download stopped before the whole file arrived.",
    nextStep: TRY_AGAIN,
  },
  unavailable: { nextStep: TRY_AGAIN },
};

/**
 * Why a file wasn't saved and what to do, after `notSaved`, which says what
 * wasn't.
 */
export function failureWords(
  reason: DownloadFailure,
  notSaved: string,
): { what: string; next: string } {
  const { meaning, nextStep } = DOWNLOAD_FAILED[reason];
  return {
    what: meaning === undefined ? notSaved : `${notSaved} ${meaning}`,
    next: nextStep,
  };
}

export function toastWords(toast: Toast): ToastWords {
  switch (toast.kind) {
    case "operation":
      return toast.words;
    case "import":
      return importWords(toast.fileName, toast.result);
    case "interrupted":
      return toast.what === "import"
        ? {
            tone: "bad",
            word: "Not imported",
            what: "The session had ended.",
            next: "Choose the file again.",
          }
        : {
            tone: "warn",
            word: "Session ended",
            what: "What you did last may not have gone through.",
            next: "Check it, and do it again if needed.",
          };
    case "downloading":
      return {
        tone: "neutral",
        word: "Downloading",
        name: toast.fileName,
        fraction: toast.fraction,
      };
    case "download_waiting":
      return {
        tone: "neutral",
        word: "Download waiting",
        name: toast.fileName,
        what: "Waiting for the previous download to finish.",
      };
    case "download_busy":
      return {
        tone: "neutral",
        word: "Download not started",
        name: toast.fileName,
        what: "Another download is already waiting.",
        next: "Wait for it to finish, or cancel it and try again.",
      };
    case "download_canceled":
      return {
        tone: "neutral",
        word: "Download canceled",
        name: toast.fileName,
        what: "Nothing was saved.",
      };
    case "download_failed": {
      const { what, next } = failureWords(toast.reason, NOT_DOWNLOADED);
      return {
        tone: "bad",
        word: "Download failed",
        name: toast.fileName,
        what,
        next,
      };
    }
    case "export":
      return {
        ...exportWords(toast.export, toast.note),
        name: toast.export.fileName,
      };
    case "export_not_started":
      return notStartedWords(toast.reason);
    case "export_missing":
      return missingWords(toast.missing, toast.others);
    case "export_unavailable": {
      const { reasons, ...words } = unavailableWords(
        toast.messages,
        toast.others,
      );
      return {
        ...words,
        failed: toast.messages.map(({ row }, index) => ({
          message: row,
          reason: reasons[index],
        })),
      };
    }
  }
}

function importWords(fileName: string, result: ImportResult): ToastWords {
  const { word, tone } = OUTCOMES[result.outcome];
  switch (result.outcome) {
    case "archived":
      return {
        tone,
        word,
        name: entryName(result.message.latest),
        size: result.message.size,
        historyId: result.message.id,
      };
    case "already_archived":
      return {
        tone,
        word,
        name: entryName(result.message.latest),
        what: "This import was added to the history, and no second copy was stored.",
        historyId: result.message.id,
      };
    case "restored":
      return {
        tone,
        word,
        name: entryName(result.message.latest),
        what: "The stored copy was restored from this file.",
        historyId: result.message.id,
      };
    case "refused":
      return {
        tone,
        word,
        name: fileName,
        what: `${REFUSED[result.reason]} Nothing was stored.`,
      };
    case "failed": {
      const { meaning, nextStep } = FAILED[result.reason];
      return {
        tone,
        word,
        name: fileName,
        what: `The file is not archived. ${meaning}`,
        next: nextStep,
      };
    }
    case "unconfirmed":
      return { tone, word, name: fileName, what: UNCONFIRMED };
  }
}
