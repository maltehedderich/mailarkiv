// Starting an export of selected messages and following its state. The file
// itself comes from the export's own address.

import * as v from "valibot";

import { sendJSON, type ApiResult, type Fetch } from "./http.js";
import { MessageSchema } from "./messages.js";
import {
  camel,
  count,
  messageId,
  parseValue,
  readError,
  time,
} from "./schema.js";

/** Why an export stopped. */
const STOP_REASONS = [
  "transfer_broke",
  "no_progress",
  "session_ended",
  "server_stopped",
  "read_failed",
] as const;

export type StopReason = (typeof STOP_REASONS)[number];

/** Why a message's stored original can't go in an export. */
const UNAVAILABLE_REASONS = [
  "stored_original_missing",
  "stored_original_damaged",
] as const;

export type UnavailableReason = (typeof UNAVAILABLE_REASONS)[number];

const recordEntries = {
  id: v.pipe(v.string(), v.regex(/^[A-Za-z0-9_-]+$/)),
  file_name: v.string(),
  /** The file's route, which the page clicks once. */
  file_address: v.string(),
  started_at: time,
  selected: count,
  /** Messages written or left out so far. */
  done: count,
  exported: count,
  /** In list order. */
  left_out: v.array(
    v.object({ id: count, reason: v.picklist(UNAVAILABLE_REASONS) }),
  ),
  bytes_sent: count,
};

/**
 * One export as the server holds it, and as the tab saves it to follow after
 * a reload. Only Stopped and Not started carry a reason.
 */
export const ExportRecordSchema = v.pipe(
  v.variant("state", [
    v.object({
      ...recordEntries,
      state: v.picklist(["waiting", "sending", "sent", "incomplete"]),
      reason: v.null(),
    }),
    v.object({
      ...recordEntries,
      state: v.literal("stopped"),
      reason: v.picklist(STOP_REASONS),
    }),
    v.object({
      ...recordEntries,
      state: v.literal("not_started"),
      reason: v.picklist(["browser_did_not_fetch"]),
    }),
  ]),
  // The page clicks the file address, so it must be this export's own route.
  v.check(({ id, file_address }) => file_address === `/api/exports/${id}/file`),
  v.transform(camel),
);

export type ExportRecord = v.InferOutput<typeof ExportRecordSchema>;

/** `{ "export": … }`, the answer to a start or a read. */
const ExportAnswerSchema = v.pipe(
  v.object({ export: ExportRecordSchema }),
  v.transform((answer) => answer.export),
);

/** The 400 errors for a selection the server refuses. */
const EXPORT_BAD_REQUEST = [
  "no_messages",
  "too_many_messages",
  "bad_message_id",
  "repeated_message_id",
] as const;

export type ExportRefusal =
  | (typeof EXPORT_BAD_REQUEST)[number]
  | "unknown_message"
  | "originals_unavailable";

/** A message whose stored original failed the check before the download. */
const FailedOriginalSchema = v.object({
  reason: v.picklist(UNAVAILABLE_REASONS),
  /** The message as the list shows it. */
  row: MessageSchema,
});

export type FailedOriginal = v.InferOutput<typeof FailedOriginalSchema>;

const ExportErrorSchema = v.variant("error", [
  v.object({ error: v.picklist(EXPORT_BAD_REQUEST) }),
  v.object({
    error: v.literal("unknown_message"),
    // A list that isn't one of message IDs names no message, so the answer
    // reads as a plain refusal rather than as unavailable.
    removed_ids: v.fallback(v.optional(v.array(messageId)), undefined),
  }),
  v.object({
    error: v.literal("originals_unavailable"),
    /** In list order. */
    messages: v.pipe(v.array(FailedOriginalSchema), v.minLength(1)),
  }),
]);

const EXPORT_ERROR_STATUS: Record<ExportRefusal, number> = {
  no_messages: 400,
  too_many_messages: 400,
  bad_message_id: 400,
  repeated_message_id: 400,
  unknown_message: 409,
  originals_unavailable: 409,
};

export type StartExportResult =
  | ApiResult<ExportRecord>
  | { kind: "refused"; code: Exclude<ExportRefusal, "originals_unavailable"> }
  /** In list order. */
  | { kind: "originals_unavailable"; messages: FailedOriginal[] }
  /**
   * Selected messages no longer in the archive, each one of those sent. An
   * answer that names others, or none, reads as refused unknown_message.
   */
  | { kind: "unknown_messages"; removed: number[] };

/** Checks a selection and starts its export. The file comes separately. */
export async function startExport(
  ids: readonly number[],
  fetch: Fetch = globalThis.fetch,
): Promise<StartExportResult> {
  const reply = await sendJSON(fetch, "POST", "/api/exports", {
    body: { message_ids: ids },
  });
  if (reply.kind !== "answer") {
    return reply.kind === "timed_out" ? { kind: "unavailable" } : reply;
  }
  if (reply.status === 201) return parseValue(ExportAnswerSchema, reply.body);
  const error = readError(
    ExportErrorSchema,
    EXPORT_ERROR_STATUS,
    reply.status,
    reply.body,
  );
  if (error === null) return { kind: "unavailable" };
  if (error.error === "originals_unavailable") {
    return { kind: error.error, messages: error.messages };
  }
  if (error.error === "unknown_message") {
    const removed = error.removed_ids;
    const sent = new Set(ids);
    if (
      removed !== undefined &&
      removed.length > 0 &&
      new Set(removed).size === removed.length &&
      removed.every((id) => sent.has(id))
    ) {
      return { kind: "unknown_messages", removed };
    }
  }
  return { kind: "refused", code: error.error };
}

type ReadExportResult =
  | ApiResult<ExportRecord>
  /** MailArkiv holds no such export: it restarted since the start. */
  | { kind: "not_found" };

const NotFoundSchema = v.object({ error: v.literal("not_found") });

/** Reads an export's state. */
export async function readExport(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ReadExportResult> {
  const reply = await sendJSON(
    fetch,
    "GET",
    `/api/exports/${encodeURIComponent(id)}`,
  );
  if (reply.kind !== "answer") {
    return reply.kind === "timed_out" ? { kind: "unavailable" } : reply;
  }
  if (reply.status === 404 && v.is(NotFoundSchema, reply.body)) {
    return { kind: "not_found" };
  }
  return reply.status === 200
    ? parseValue(ExportAnswerSchema, reply.body)
    : { kind: "unavailable" };
}
