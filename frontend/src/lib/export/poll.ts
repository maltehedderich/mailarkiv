import { readExport, type ExportRecord, type Fetch } from "#lib/api.js";

/** How long the page waits between reads of a running export. */
export const POLL_MS = 1_000;

/**
 * The waits after each read in a row that got no answer from MailArkiv. The
 * last repeats until it answers.
 */
export const BACKOFF_MS = [1_000, 2_000, 5_000, 10_000] as const;

/** What one read of a running export found. */
export type PollReport =
  | { kind: "ok"; value: ExportRecord }
  /** No answer, or one that isn't MailArkiv's. The export may still run. */
  | { kind: "unreachable" }
  /** MailArkiv no longer knows the export, so it restarted and stopped it. */
  | { kind: "restarted" }
  | { kind: "session_ended" };

/** Whether the export may still change: it waits for the browser or sends. */
export function isRunning(record: ExportRecord): boolean {
  return record.state === "waiting" || record.state === "sending";
}

/**
 * Follows an export until it ends. While it runs, reads its state, each read
 * after the last one answered, and reports every read. It reads every second
 * while MailArkiv answers and backs off while it doesn't. It stops at a final
 * state, a restart, or when the session ended. The returned function stops it
 * sooner.
 */
export function pollExport(
  record: ExportRecord,
  report: (result: PollReport) => void,
  fetch: Fetch = globalThis.fetch,
): () => void {
  let stopped = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let unanswered = 0;

  async function read() {
    const result = await readExport(record.id, fetch);
    if (stopped) return;
    switch (result.kind) {
      case "ok":
        unanswered = 0;
        report(result);
        if (!isRunning(result.value)) return;
        break;
      case "unavailable":
        unanswered += 1;
        report({ kind: "unreachable" });
        break;
      case "not_found":
        report({ kind: "restarted" });
        return;
      case "session_ended":
        report(result);
        return;
    }
    const wait =
      unanswered === 0
        ? POLL_MS
        : BACKOFF_MS[Math.min(unanswered, BACKOFF_MS.length) - 1];
    timer = setTimeout(read, wait);
  }

  if (isRunning(record)) timer = setTimeout(read, POLL_MS);
  return () => {
    stopped = true;
    clearTimeout(timer);
  };
}
