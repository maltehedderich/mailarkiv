import { refreshAll } from "$app/navigation";
import {
  problemOperation,
  type ProblemAction,
  type ProblemOperation,
} from "#lib/api.js";
import { selection } from "#lib/selection/selection.svelte.js";
import { dismissToast, showToast } from "#lib/toasts/store.svelte.js";
import { POLL_MS } from "#lib/export/poll.js";

const key = "mailarkiv:problem-operation";
let timer: ReturnType<typeof setTimeout>;
let current = "";
let lastRemoved = 0;
let channel: BroadcastChannel | undefined;
let ended: () => void;
export const problems = $state({ busy: false, revision: 0 });

function remember(id: string) {
  current = id;
  lastRemoved = 0;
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
  if (result.kind === "session_ended") {
    ended();
    return;
  }
  if (result.kind === "missing") {
    forgetOperation();
    showToast({
      kind: "operation",
      running: false,
      words: {
        tone: "warn",
        word: "Operation not found",
        what: "Refresh the list and review your selection before trying again.",
      },
    });
    return;
  }
  if (result.kind === "ok") {
    accept(result.value);
    return;
  }
  showToast({
    kind: "operation",
    running: true,
    words: {
      tone: "warn",
      word: "Checking progress",
      what: "MailArkiv couldn't read the result. Trying again.",
    },
  });
  timer = setTimeout(() => void poll(id), 5000);
}

function reconcile(removed: number[], action: ProblemAction) {
  if (action === "delete" || selection.scope.kind === "problems")
    selection.remove(removed);
  problems.revision++;
  void refreshAll();
}

function accept(op: ProblemOperation) {
  const finished = op.done === op.total;
  problems.busy = !finished;
  const failed = op.original + op.worker;
  const count = op.total + " message" + (op.total === 1 ? "" : "s");
  const what =
    op.action === "delete"
      ? undefined
      : op.removed.length +
        " cleared, " +
        op.remaining +
        " still have problems, " +
        failed +
        " failed.";
  const next = [
    op.original ? "Restore unavailable originals and retry." : "",
    op.worker ? "A worker stopped. Retry processing." : "",
    failed ? "Previous results were kept." : "",
  ]
    .filter(Boolean)
    .join(" ");
  showToast({
    kind: "operation",
    running: !finished,
    words: finished
      ? {
          tone: failed ? "warn" : "ok",
          word:
            count +
            (op.action === "delete"
              ? " permanently deleted."
              : " reprocessed."),
          what,
          next: next || undefined,
        }
      : {
          tone: "neutral",
          word:
            op.action === "delete"
              ? "Deleting messages"
              : "Retrying processing",
          what:
            op.done +
            " of " +
            op.total +
            " complete. Check Status if progress stops.",
          fraction: op.done / op.total,
        },
  });
  if (finished || op.removed.length !== lastRemoved) {
    lastRemoved = op.removed.length;
    reconcile(op.removed, op.action);
    channel?.postMessage({ removed: op.removed, action: op.action });
  }
  if (!finished) timer = setTimeout(() => void poll(op.id), POLL_MS);
}

export async function startOperation(action: ProblemAction, ids: number[]) {
  if (problems.busy) return "";
  problems.busy = true;
  const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) =>
    b.toString(16).padStart(2, "0"),
  ).join("");
  dismissToast("operation");
  remember(id);
  const result = await problemOperation(id, { action, ids });
  if (current !== id) return "";
  if (result.kind === "ok") {
    accept(result.value);
    return "";
  }
  if (result.kind === "session_ended") {
    ended();
    return "";
  }
  if (result.kind === "unavailable") {
    showToast({
      kind: "operation",
      running: true,
      words: { tone: "warn", word: "Checking whether the operation started" },
    });
    timer = setTimeout(() => void poll(id), POLL_MS);
    return "";
  }
  forgetOperation();
  if (result.kind === "stale") {
    selection.remove(result.removed);
    problems.revision++;
    void refreshAll();
    return "Some messages disappeared or no longer have problems. No action was taken. Review the updated selection and try again.";
  }
  return "A selected message is in use. Wait for the export or processing to finish, then try again.";
}
