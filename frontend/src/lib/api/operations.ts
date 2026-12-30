// Operations the tab follows by its own request key: a retry or deletion on
// Processing problems, and deleting one message from its sheet.

import * as v from "valibot";

import { sendJSON, type ApiResult, type Fetch } from "./http.js";
import { count, messageId, parseOrNull, readError } from "./schema.js";

const OperationSchema = v.pipe(
  v.object({
    id: v.string(),
    action: v.picklist(["retry", "delete"]),
    total: count,
    done: count,
    remaining: count,
    original: count,
    worker: count,
    removed_ids: v.array(messageId),
  }),
  v.check(({ done, total }) => done <= total),
  v.check(
    (operation) =>
      operation.removed_ids.length +
        operation.remaining +
        operation.original +
        operation.worker <=
      operation.total,
  ),
  // A deletion removes every target in the transaction that accepts it, and
  // only a retry can leave problems or fail.
  v.check(
    (operation) =>
      operation.action === "retry" ||
      (operation.removed_ids.length === operation.total &&
        operation.remaining + operation.original + operation.worker === 0),
  ),
  v.transform(({ removed_ids, ...operation }) => ({
    ...operation,
    removed: removed_ids,
  })),
);

export type ProblemOperation = v.InferOutput<typeof OperationSchema>;

export type ProblemAction = ProblemOperation["action"];

const OperationErrorSchema = v.variant("error", [
  v.object({ error: v.literal("unknown_operation") }),
  v.object({ error: v.literal("selection_busy") }),
  v.object({
    error: v.literal("stale_selection"),
    removed_ids: v.array(messageId),
  }),
  v.object({ error: v.literal("catalog_write_failed") }),
  v.object({ error: v.literal("access_not_recorded") }),
]);

const OPERATION_ERROR_STATUS = {
  unknown_operation: 404,
  selection_busy: 409,
  stale_selection: 409,
  catalog_write_failed: 500,
  access_not_recorded: 503,
};

type OperationResult =
  | ApiResult<ProblemOperation>
  | { kind: "stale"; removed: number[] }
  | { kind: "busy" }
  | { kind: "missing" }
  /** The access log couldn't take it, so nothing started. */
  | { kind: "not_recorded" };

/**
 * Starts a retry or deletion of Processing problems under the key `id`, or,
 * without `start`, reads that operation's progress.
 */
export async function problemOperation(
  id: string,
  start?: { action: ProblemAction; ids: number[] },
  fetch: Fetch = globalThis.fetch,
): Promise<OperationResult> {
  const reply = start
    ? await sendJSON(
        fetch,
        "POST",
        "/api/processing-problems/" + start.action,
        {
          body: { request_id: id, message_ids: start.ids },
        },
      )
    : await sendJSON(fetch, "GET", "/api/operations/" + encodeURIComponent(id));
  if (reply.kind !== "answer")
    return reply.kind === "session_ended" ? reply : { kind: "unavailable" };
  if (reply.status === (start ? 202 : 200)) {
    const operation = parseOrNull(OperationSchema, reply.body);
    return operation !== null && operation.id === id
      ? { kind: "ok", value: operation }
      : { kind: "unavailable" };
  }
  const error = readError(
    OperationErrorSchema,
    OPERATION_ERROR_STATUS,
    reply.status,
    reply.body,
  );
  switch (error?.error) {
    // Only unknown_operation proves there is no such operation. Any other 404
    // leaves the outcome unknown, so the tab reads the key again.
    case "unknown_operation":
      return start ? { kind: "unavailable" } : { kind: "missing" };
    case "selection_busy":
      return { kind: "busy" };
    case "stale_selection":
      return { kind: "stale", removed: error.removed_ids };
    case "access_not_recorded":
      return { kind: "not_recorded" };
    default:
      return { kind: "unavailable" };
  }
}

/**
 * What starting a deletion from the message sheet ends in. Only a marked
 * answer proves a refusal. Anything else, a lost reply included, is
 * unavailable: the deletion may have been accepted, so the tab follows the
 * key instead.
 */
type DeletionStart =
  | ApiResult<ProblemOperation>
  | { kind: "stale" }
  | { kind: "busy" }
  | { kind: "rolled_back" }
  | { kind: "not_recorded" };

export async function deleteMessage(
  id: string,
  target: number,
  fetch: Fetch = globalThis.fetch,
): Promise<DeletionStart> {
  const reply = await sendJSON(
    fetch,
    "POST",
    `/api/messages/${target}/delete`,
    {
      body: { request_id: id },
    },
  );
  if (reply.kind !== "answer")
    return reply.kind === "session_ended" ? reply : { kind: "unavailable" };
  if (reply.status === 202) {
    const operation = parseOrNull(OperationSchema, reply.body);
    // Acceptance removes the one target from the catalog at once.
    return operation !== null &&
      operation.id === id &&
      operation.action === "delete" &&
      operation.total === 1 &&
      operation.removed.length === 1 &&
      operation.removed[0] === target
      ? { kind: "ok", value: operation }
      : { kind: "unavailable" };
  }
  const error = readError(
    OperationErrorSchema,
    OPERATION_ERROR_STATUS,
    reply.status,
    reply.body,
  );
  switch (error?.error) {
    case "selection_busy":
      return { kind: "busy" };
    case "catalog_write_failed":
      return { kind: "rolled_back" };
    case "access_not_recorded":
      return { kind: "not_recorded" };
    case "stale_selection":
      return error.removed_ids.length === 1 && error.removed_ids[0] === target
        ? { kind: "stale" }
        : { kind: "unavailable" };
    default:
      return { kind: "unavailable" };
  }
}
