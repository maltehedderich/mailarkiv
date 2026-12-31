import type { ExportRecord, FailedOriginal } from "#lib/api.js";
import type { DownloadFailure } from "#lib/download/save.js";
import type { ExportNote, NotStarted } from "#lib/export/words.js";
import type { ImportResult } from "#lib/import/classify.js";
import type { Interruption } from "#lib/interrupted.js";

// Results stay until dismissed or replaced by a newer toast with the same
// key, so they can't disappear before the administrator reads them.

export type Toast =
  | {
      kind: "operation";
      running: boolean;
      words: import("./words.js").ToastWords;
    }
  /** The latest import's result, with the name of the file sent. */
  | { kind: "import"; fileName: string; result: ImportResult }
  /** What the end of the last session cut off. */
  | { kind: "interrupted"; what: Interruption }
  /** A download that has run long enough to show. */
  | {
      kind: "downloading";
      messageId: number;
      fileName: string | null;
      /** The share received so far, from 0 to 1. */
      fraction: number;
      cancel: () => void;
    }
  | {
      kind: "download_waiting";
      messageId: number;
      fileName: string | null;
      cancel: () => void;
    }
  | {
      kind: "download_busy" | "download_canceled";
      messageId: number;
      fileName: string | null;
    }
  /** A download that saved nothing. */
  | {
      kind: "download_failed";
      messageId: number;
      fileName: string | null;
      reason: DownloadFailure;
    }
  /** An export from its start until its outcome is dismissed. */
  | { kind: "export"; export: ExportRecord; note: ExportNote | null }
  /** A selection MailArkiv refused, or a start it didn't answer. */
  | { kind: "export_not_started"; reason: NotStarted }
  /** Selected messages that are no longer in the archive. */
  | { kind: "export_missing"; missing: number; others: number }
  /** Selected messages whose stored originals failed the check. */
  | {
      kind: "export_unavailable";
      messages: FailedOriginal[];
      /** The selected messages that passed. */
      others: number;
      /** Drops the failed messages from the selection and exports the rest. */
      offer: () => void;
    };

/**
 * Drawers and the message sheet are modal dialogs, which make the rest of the
 * page inert. A toast raised while one is open shows inside the topmost, and
 * moves to the one below, or the page, when that closes. A drawer can open
 * over the sheet.
 */
export type Place = "page" | "sheet" | "drawer";

export interface Shown {
  key: string;
  place: Place;
  toast: Toast;
}

/** There is one import result at a time. */
export const IMPORT_KEY = "import";

/** One toast per message, so trying again replaces the last failure. */
export function downloadKey(messageId: number): string {
  return `download-${messageId}`;
}

let shown = $state<Shown[]>([]);
/** The modal dialogs open now, the topmost last. */
let modals: Exclude<Place, "page">[] = [];

function topmost(): Place {
  return modals.at(-1) ?? "page";
}

/** One toast per export, updated as it runs. */
export function exportKey(id: string): string {
  return `export-${id}`;
}

/** One at a time, so a new press replaces the last refusal. */
export const EXPORT_NOT_STARTED_KEY = "export-not-started";

function keyOf(toast: Toast): string {
  switch (toast.kind) {
    case "operation":
      return "operation";
    case "import":
      return IMPORT_KEY;
    case "interrupted":
      return toast.what === "import" ? IMPORT_KEY : toast.kind;
    case "export":
      return exportKey(toast.export.id);
    case "export_not_started":
    case "export_missing":
    case "export_unavailable":
      return EXPORT_NOT_STARTED_KEY;
    default:
      return downloadKey(toast.messageId);
  }
}

/** Shows a toast, in place of any with the same key. */
export function showToast(toast: Toast): void {
  const key = keyOf(toast);
  const entry: Shown = { key, place: topmost(), toast };
  const index = shown.findIndex((item) => item.key === key);
  if (index === -1) shown.push(entry);
  else shown[index] = entry;
}

export function dismissToast(key: string): void {
  const index = shown.findIndex((item) => item.key === key);
  if (index !== -1) shown.splice(index, 1);
}

/** The toasts for one place, oldest first. */
export function toastsIn(place: Place): Shown[] {
  return shown.filter((item) => item.place === place);
}

/** A drawer or the sheet calls this as it opens and closes. */
export function setModalOpen(
  place: Exclude<Place, "page">,
  open: boolean,
): void {
  modals = modals.filter((modal) => modal !== place);
  if (open) {
    modals.push(place);
    return;
  }
  const below = topmost();
  for (const item of shown) if (item.place === place) item.place = below;
}
