// When a session ends, the page goes, and with it the answer to what someone
// did last. This tab keeps a note, so the page that opens after sign-in can say
// so. The note names nothing, because the next session may be someone else's.

const KEY = "mailarkiv:interrupted";

/** `import` proves that a file wasn't imported. `unknown` proves nothing. */
export type Interruption = "import" | "unknown";

let unanswered = 0;

/** Counts what someone asked for until its answer is there. */
export async function awaitAnswer<T>(request: Promise<T>): Promise<T> {
  unanswered++;
  try {
    return await request;
  } finally {
    unanswered--;
  }
}

/** Whether something that someone asked for still waits for its answer. */
export function awaitsAnswer(): boolean {
  return unanswered > 0;
}

export function noteInterruption(what: Interruption): void {
  try {
    sessionStorage.setItem(KEY, what);
  } catch {
    // Storage is blocked, so the next page says nothing.
  }
}

/** Reads the note and removes it, so it shows once. */
export function takeInterruption(): Interruption | null {
  try {
    const what = sessionStorage.getItem(KEY);
    sessionStorage.removeItem(KEY);
    return what === "import" || what === "unknown" ? what : null;
  } catch {
    // Storage is blocked, so there is no note.
    return null;
  }
}
