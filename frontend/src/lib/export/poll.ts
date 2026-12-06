import {
  readExport,
  type ApiResult,
  type ExportRecord,
  type Fetch,
} from "#lib/api.js";

/** How long the page waits between reads of a running export. */
export const POLL_MS = 1_000;

/** Whether the export may still change: it waits for the browser or sends. */
export function isRunning(record: ExportRecord): boolean {
  return record.state === "waiting" || record.state === "sending";
}

/**
 * Follows an export until it ends. While it runs, reads its state every
 * second, each read after the last one answered, and reports every answer.
 * Stops at a final state or when the session ended. The returned function
 * stops it sooner.
 */
export function pollExport(
  record: ExportRecord,
  report: (result: ApiResult<ExportRecord>) => void,
  fetch: Fetch = globalThis.fetch,
): () => void {
  let stopped = false;
  let timer: ReturnType<typeof setTimeout> | undefined;

  async function read() {
    const result = await readExport(record.id, fetch);
    if (stopped) return;
    report(result);
    if (result.kind === "session_ended") return;
    if (result.kind === "ok" && !isRunning(result.value)) return;
    timer = setTimeout(read, POLL_MS);
  }

  if (isRunning(record)) timer = setTimeout(read, POLL_MS);
  return () => {
    stopped = true;
    clearTimeout(timer);
  };
}
