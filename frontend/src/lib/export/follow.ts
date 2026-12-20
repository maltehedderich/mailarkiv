import {
  startExport as postExport,
  type ExportRecord,
  type Fetch,
  type StartExportResult,
} from "#lib/api.js";
import { selection } from "#lib/selection/selection.svelte.js";
import {
  dismissToast,
  EXPORT_NOT_STARTED_KEY,
  exportKey,
  showToast,
} from "#lib/toasts/store.svelte.js";

import { isRunning, pollExport } from "./poll.js";
import { exports, type Followed } from "./store.svelte.js";

export type StartResult =
  | { kind: "started"; export: ExportRecord }
  | Exclude<StartExportResult, { kind: "ok" }>;

/**
 * Starts an export and, once MailArkiv accepts the selection and every
 * original passed its check, has the browser fetch the file so it saves as it
 * arrives without buffering in the page.
 */
export async function startExport(
  ids: readonly number[],
  fetch: Fetch = globalThis.fetch,
): Promise<StartResult> {
  const result = await postExport(ids, fetch);
  if (result.kind !== "ok") return result;
  fetchFile(result.value.fileAddress);
  return { kind: "started", export: result.value };
}

// An empty download attribute keeps the name the server sends.
function fetchFile(address: string): void {
  const link = document.createElement("a");
  link.href = address;
  link.download = "";
  link.hidden = true;
  document.body.append(link);
  link.click();
  link.remove();
}

// The toasts follow each export on every screen, because they live outside
// the page that started it. One poll per export, whichever screen asks.

const polling = new Map<string, () => void>();

/**
 * Starts an export of ids and follows it. Failed originals get a toast that
 * names them and offers to drop them from the selection and export the rest.
 */
export async function exportMessages(
  ids: readonly number[],
  onSessionEnded: () => void,
): Promise<void> {
  dismissToast(EXPORT_NOT_STARTED_KEY);
  const result = await startExport(ids);
  switch (result.kind) {
    case "started":
      follow({ record: result.export, note: null }, onSessionEnded);
      return;
    case "session_ended":
      onSessionEnded();
      return;
    case "refused":
      showToast({ kind: "export_not_started", reason: result.code });
      return;
    case "unavailable":
      showToast({ kind: "export_not_started", reason: "unavailable" });
      return;
    // Another tab or screen deleted them. The rest stay selected, and only
    // a new press of Export sends them.
    case "unknown_messages":
      selection.remove(result.removed);
      showToast({
        kind: "export_missing",
        missing: result.removed.length,
        others: ids.length - result.removed.length,
      });
      return;
    case "originals_unavailable": {
      const failed = new Set(result.messages.map(({ row }) => row.id));
      const others = ids.filter((id) => !failed.has(id));
      showToast({
        kind: "export_unavailable",
        messages: result.messages,
        others: others.length,
        offer: () => {
          selection.remove([...failed]);
          void exportMessages(others, onSessionEnded);
        },
      });
    }
  }
}

/** Shows the exports this tab kept, and follows those still running. */
export function restoreExports(onSessionEnded: () => void): void {
  for (const entry of exports.all) follow(entry, onSessionEnded);
}

/**
 * Stops reading every export, keeping them, for when the screens that show
 * their toasts go away.
 */
export function stopFollowing(): void {
  for (const stop of polling.values()) stop();
  polling.clear();
}

/** Sign-out: drops every export and its toast. */
export function forgetExports(): void {
  stopFollowing();
  for (const { record } of exports.all) dismissToast(exportKey(record.id));
  exports.clear();
}

function follow(entry: Followed, onSessionEnded: () => void): void {
  let last: ExportRecord = entry.record;
  const show = (note: Followed["note"]) =>
    showToast({ kind: "export", export: last, note });

  exports.save(last, entry.note);
  show(entry.note);
  if (entry.note === "restarted" || polling.has(last.id)) return;
  if (!isRunning(last)) return;

  const id = last.id;
  const stop = pollExport(last, (report) => {
    switch (report.kind) {
      case "ok":
        last = report.value;
        exports.save(last);
        show(null);
        if (!isRunning(last)) polling.delete(id);
        return;
      // Kept out of storage: after a reload the first answer says more.
      case "unreachable":
        show("unreachable");
        return;
      case "restarted":
        exports.save(last, "restarted");
        show("restarted");
        polling.delete(id);
        return;
      // The export stays, so the next sign-in in this tab shows how it ended.
      case "session_ended":
        polling.delete(id);
        onSessionEnded();
    }
  });
  polling.set(id, stop);
}
