// The access log: who did what in the archive. Only a server that another
// program extends keeps one.

import * as v from "valibot";

import { sendJSON, type ApiResult, type Fetch } from "./http.js";
import {
  camel,
  count,
  messageId,
  pageQuery,
  parseValue,
  readError,
  time,
} from "./schema.js";

const AccessRecordSchema = v.pipe(
  v.object({
    id: count,
    recorded_at: time,
    /** Null when MailArkiv itself acted. */
    account_email: v.nullable(v.string()),
    /**
     * Any name, because a catalog may hold records from a newer version that
     * knows more actions.
     */
    action: v.string(),
    /** Unknown until the request has ended, and for good after a crash. */
    outcome: v.picklist(["unknown", "done", "refused", "failed", "cut"]),
    /** Null when it was about no message. The message may be gone. */
    message_id: v.nullable(messageId),
  }),
  v.transform(camel),
);

const AccessPageSchema = v.pipe(
  v.object({
    items: v.array(AccessRecordSchema),
    page: count,
    page_size: count,
    total: count,
  }),
  v.transform(camel),
);

export type AccessRecord = v.InferOutput<typeof AccessRecordSchema>;

export type AccessOutcome = AccessRecord["outcome"];

type AccessPage = v.InferOutput<typeof AccessPageSchema>;

const RefusalSchema = v.object({
  error: v.picklist(["access_log_closed", "not_found"]),
});

export type AccessLogResult =
  | ApiResult<AccessPage>
  /** The server goes on recording, and shows nobody the records. */
  | { kind: "closed" }
  /** The server keeps no access log. */
  | { kind: "off" };

/** Lists one page, newest first. `page` is passed as typed. */
export async function listAccessRecords(
  page: string | null,
  fetch: Fetch = globalThis.fetch,
): Promise<AccessLogResult> {
  const reply = await sendJSON(
    fetch,
    "GET",
    `/api/access-log${pageQuery(page)}`,
  );
  if (reply.kind === "session_ended") return reply;
  if (reply.kind !== "answer") return { kind: "unavailable" };
  if (reply.status === 200) return parseValue(AccessPageSchema, reply.body);
  const refusal = readError(
    RefusalSchema,
    { access_log_closed: 403, not_found: 404 },
    reply.status,
    reply.body,
  );
  switch (refusal?.error) {
    case "access_log_closed":
      return { kind: "closed" };
    case "not_found":
      return { kind: "off" };
    default:
      return { kind: "unavailable" };
  }
}
