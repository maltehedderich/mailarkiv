import {
  startExport as postExport,
  type ExportRecord,
  type ExportRefusal,
  type Fetch,
} from "#lib/api.js";

export type StartResult =
  | { kind: "started"; export: ExportRecord }
  | { kind: "refused"; code: ExportRefusal }
  | { kind: "session_ended" }
  | { kind: "unavailable" };

/**
 * Starts an export and, once MailArkiv accepts the selection, has the browser
 * fetch the file. The browser saves it as it arrives, so the page holds none
 * of it, and the download shows in the browser's own list.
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
