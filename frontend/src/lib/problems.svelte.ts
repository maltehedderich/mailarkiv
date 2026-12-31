import { refreshAll } from "$app/navigation";
import {
  deleteMessage,
  problemOperation,
  type ProblemAction,
  type ProblemOperation,
} from "#lib/api.js";
import { takeInterruption } from "#lib/interrupted.js";
import { selection } from "#lib/selection/selection.svelte.js";
import { dismissToast, showToast } from "#lib/toasts/store.svelte.js";
import type { ToastWords } from "#lib/toasts/words.js";
import { POLL_MS } from "#lib/export/poll.js";

const key = "mailarkiv:problem-operation";
/** The wait before reading again after an answer that proved nothing. */
const RETRY_MS = 5_000;
let timer: ReturnType<typeof setTimeout>;
let current = "";
let lastRemoved = 0;
/** The last snapshot read for the current key, which proves acceptance. */
let known: ProblemOperation | null = null;
/**
 * What this tab started under the current key. It stays in memory only, so
 * a message's name never reaches storage, and after a reload the words fall
 * back to a count.
 */
let started: {
  action: ProblemAction;
  /** A deletion from the message sheet, with the name its dialog showed. */
  sheet: { name: string | null } | null;
} | null = null;
let channel: BroadcastChannel | undefined;
let ended: () => void;
export const problems = $state({
  busy: false,
  revision: 0,
  /** The messages the last reconciled deletion removed from the catalog. */
  deleted: [] as number[],
});

function remember(id: string) {
  current = id;
  lastRemoved = 0;
  known = null;
  started = null;
  try {
    if (id) sessionStorage.setItem(key, id);
    else sessionStorage.removeItem(key);
  } catch {
    // Storage may be blocked. Polling still works until reload.
  }
}

export function forgetOperation() {
  clearTimeout(timer);
  remember("");
  problems.busy = false;
  dismissToast("operation");
}

export function followOperation(onEnded: () => void) {
  ended = onEnded;
  if (typeof BroadcastChannel !== "undefined") {
    channel = new BroadcastChannel("mailarkiv:problem-updates");
    channel.onmessage = ({ data }) => {
      if (
        !Array.isArray(data?.removed) ||
        !data.removed.every(Number.isSafeInteger)
      )
        return;
      reconcile(data.removed, data.action);
    };
  }
  known = null;
  started = null;
  try {
    current = sessionStorage.getItem(key) ?? "";
  } catch {
    current = "";
  }
  if (current) {
    problems.busy = true;
    void poll(current);
  }
  return () => {
    clearTimeout(timer);
    channel?.close();
    channel = undefined;
    current = "";
    problems.busy = false;
  };
}

async function poll(id: string) {
  const result = await problemOperation(id);
  if (id !== current) return;
  switch (result.kind) {
    case "session_ended":
      ended();
      return;
    case "missing": {
      // The start may never have reached MailArkiv, or it rolled back. Only
      // the messages themselves can tell, so the administrator looks first.
      const named = subjectOf();
      const sheet = Boolean(started?.sheet);
      forgetOperation();
      showToast({
        kind: "operation",
        running: false,
        words: sheet
          ? {
              tone: "warn",
              word: "Deletion not found",
              ...named,
              what: "MailArkiv has no record of this deletion. The message may still be in the archive.",
              next: "Refresh the page and review the message before trying again.",
            }
          : {
              tone: "warn",
              word: "Operation not found",
              what: "MailArkiv has no record of the last deletion or retry from this tab.",
              next: "Refresh the page and review the messages before trying again.",
            },
      });
      return;
    }
    case "ok":
      accept(result.value);
      return;
  }
  unanswered(id);
}

/**
 * Nothing proved the operation's state, so the toast claims no outcome the
 * tab hasn't read, and the same key is read again. Nothing is sent again.
 */
function unanswered(id: string, wait = RETRY_MS) {
  showToast({
    kind: "operation",
    running: true,
    words:
      known === null
        ? {
            tone: "warn",
            word: "Unconfirmed",
            ...subjectOf(),
            what: `MailArkiv hasn't confirmed whether the ${startedNoun()} started. Checking again.`,
          }
        : {
            ...progressWords(known),
            what: "MailArkiv can't be reached, so progress can't be shown. Checking again.",
          },
  });
  timer = setTimeout(() => void poll(id), wait);
}

/** What the tab started, or either kind after a reload. */
function startedNoun(): string {
  if (started === null) return "deletion or retry";
  return started.action === "delete" ? "deletion" : "retry";
}

/**
 * The name of the message a sheet deletion removes, while this tab holds
 * it. Without it, the toast falls back to a count.
 */
function subjectOf(): { subject?: string } {
  const name = started?.sheet?.name;
  return name ? { subject: name } : {};
}

function reconcile(removed: number[], action: ProblemAction) {
  if (action === "delete" || selection.scope.kind === "problems")
    selection.remove(removed);
  problems.deleted = action === "delete" ? removed : [];
  problems.revision++;
  void refreshAll();
}

/**
 * A deletion says Deleting from acceptance, when its messages left the
 * catalog, and Deleted only once their index entries and originals are gone.
 * One message has no count of done or bar, since it can only jump to done.
 */
function progressWords(op: ProblemOperation): ToastWords {
  const finished = op.done === op.total;
  const count = op.total + " message" + (op.total === 1 ? "" : "s");
  if (op.action === "delete") {
    const named = subjectOf();
    if (finished) {
      return {
        tone: "ok",
        word: "Deleted",
        ...named,
        what: count + " permanently deleted.",
      };
    }
    const deleting = {
      tone: "neutral",
      word: "Deleting",
      next: "If this stops, check Status for search or storage failures.",
    } as const;
    if (op.total === 1) {
      return named.subject === undefined
        ? { ...deleting, what: "1 message is being deleted." }
        : { ...deleting, ...named };
    }
    return {
      ...deleting,
      what: op.done + " of " + op.total + " complete.",
      fraction: op.done / op.total,
    };
  }
  if (!finished) {
    return {
      tone: "neutral",
      word: "Retrying processing",
      what:
        op.done +
        " of " +
        op.total +
        " complete. Check Status if progress stops.",
      fraction: op.done / op.total,
    };
  }
  const failed = op.original + op.worker;
  const next = [
    op.original ? "Restore unavailable originals and retry." : "",
    op.worker ? "A worker stopped. Retry processing." : "",
    failed ? "Previous results were kept." : "",
  ]
    .filter(Boolean)
    .join(" ");
  return {
    tone: failed ? "warn" : "ok",
    word: count + " reprocessed.",
    what:
      op.removed.length +
      " cleared, " +
      op.remaining +
      " still have problems, " +
      failed +
      " failed.",
    next: next || undefined,
  };
}

function accept(op: ProblemOperation) {
  known = op;
  const finished = op.done === op.total;
  problems.busy = !finished;
  showToast({
    kind: "operation",
    running: !finished,
    words: progressWords(op),
  });
  if (finished || op.removed.length !== lastRemoved) {
    lastRemoved = op.removed.length;
    reconcile(op.removed, op.action);
    channel?.postMessage({ removed: op.removed, action: op.action });
  }
  if (!finished) timer = setTimeout(() => void poll(op.id), POLL_MS);
}

/**
 * Claims the tab's one operation and remembers a new random key before
 * anything is sent, so a lost answer can still be followed by that key.
 */
function begin(): string {
  problems.busy = true;
  const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) =>
    b.toString(16).padStart(2, "0"),
  ).join("");
  dismissToast("operation");
  remember(id);
  return id;
}

/**
 * After sign-in the tab asks for the key and says more than the note about
 * what the session's end cut off, so it drops the note.
 */
function refusedForNow() {
  takeInterruption();
  ended();
}

/** The answer didn't prove either outcome, so the tab reads the key instead. */
function follow(id: string) {
  unanswered(id, POLL_MS);
}

export async function startOperation(action: ProblemAction, ids: number[]) {
  if (problems.busy) return "";
  const id = begin();
  started = { action, sheet: null };
  const result = await problemOperation(id, { action, ids });
  if (current !== id) return "";
  if (result.kind === "ok") {
    accept(result.value);
    return "";
  }
  if (result.kind === "session_ended") {
    refusedForNow();
    return "";
  }
  if (result.kind === "unavailable") {
    follow(id);
    return "";
  }
  forgetOperation();
  if (result.kind === "stale") {
    selection.remove(result.removed);
    problems.revision++;
    void refreshAll();
    return "Some messages disappeared or no longer have problems. No action was taken. Review the updated selection and try again.";
  }
  if (result.kind === "not_recorded") {
    return "MailArkiv couldn't record this in the access log, so nothing changed. Try again. If this repeats, check the server log.";
  }
  return "A selected message is in use. Wait for the export or processing to finish, then try again.";
}

/**
 * What a deletion from the message sheet came to. Only `refused` proves that
 * nothing was deleted. `unknown` means the tab follows the key, or stopped
 * following it, and the outcome arrives as a toast.
 */
export type DeletionOutcome =
  | { kind: "accepted" }
  | { kind: "unknown" }
  | { kind: "refused"; reason: string }
  | { kind: "ended" };

/**
 * Why the confirmation can't delete yet, shown as it opens while the tab
 * follows another operation. Nothing was tried, so it isn't a refusal.
 */
export const DELETION_WAITING =
  "Another deletion or retry from this tab is still running. Wait for it to finish, then delete this message.";

/** Why a refused deletion changed nothing, and when to try again. */
export const DELETION_REFUSED = {
  occupied:
    "Couldn't delete. Another deletion or retry from this tab is still running. Wait for it to finish, then try again.",
  stale:
    "Couldn't delete. This message is no longer in the archive. Close the message and review the list.",
  busy: "Couldn't delete. An export or processing is using this message. Wait for it to finish, then try again.",
  rolled_back:
    "Couldn't delete. MailArkiv couldn't save the deletion, so nothing changed. Try again. If this repeats, check the server log.",
  not_recorded:
    "Couldn't delete. MailArkiv couldn't record the deletion in the access log, so nothing changed. Try again. If this repeats, check the server log.",
} as const;

/**
 * Deletes one message from its sheet. `name` is what the confirmation called
 * it, such as its subject: the toasts name the message by it while this tab
 * holds it, and it is never stored.
 */
export async function startDeletion(
  messageId: number,
  name?: string | null,
): Promise<DeletionOutcome> {
  if (problems.busy)
    return { kind: "refused", reason: DELETION_REFUSED.occupied };
  const id = begin();
  started = { action: "delete", sheet: { name: name ?? null } };
  const result = await deleteMessage(id, messageId);
  if (current !== id) return { kind: "unknown" };
  switch (result.kind) {
    case "ok":
      accept(result.value);
      return { kind: "accepted" };
    case "session_ended":
      refusedForNow();
      return { kind: "ended" };
    case "unavailable":
      follow(id);
      return { kind: "unknown" };
  }
  forgetOperation();
  if (result.kind === "stale") {
    selection.remove([messageId]);
    problems.revision++;
    void refreshAll();
  }
  return { kind: "refused", reason: DELETION_REFUSED[result.kind] };
}
