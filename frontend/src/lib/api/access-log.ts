// The access log: who did what in the archive. Only a server that another
// program extends keeps one.

import * as v from "valibot";

import { sendJSON, type ApiResult, type Fetch } from "./http.js";
import {
  camel,
  count,
  messageId,
  parseValue,
  readError,
  time,
} from "./schema.js";

/** The mailbox or mail server that an action was about. */
const RecordedSourceSchema = v.object({
  type: v.picklist(["imap", "smtp"]),
  id: count,
  /** Null when a request named a source that never existed. */
  name: v.nullable(v.string()),
  removed: v.boolean(),
});

const AccessRecordSchema = v.pipe(
  v.object({
    id: count,
    recorded_at: time,
    /** A person, an account command on the server, or MailArkiv itself. */
    actor: v.picklist(["person", "host", "server"]),
    /** Null unless a person acted. */
    account_email: v.nullable(v.string()),
    /**
     * Any name, because a catalog may hold records from a newer version that
     * knows more actions.
     */
    action: v.string(),
    /** Unknown until the request has ended, and for good after a crash. */
    outcome: v.picklist(["unknown", "done", "refused", "failed", "cut"]),
    /** How many messages it was about. They may be gone. */
    messages: count,
    /** The message, when it was about exactly one. */
    message_id: v.nullable(messageId),
    /** The account that was changed, or null. */
    about_account_email: v.nullable(v.string()),
    source: v.nullable(RecordedSourceSchema),
  }),
  v.transform(camel),
);

const AccessPageSchema = v.pipe(
  v.object({
    items: v.array(AccessRecordSchema),
    page: count,
    page_size: count,
    total: count,
    /** All there are, disabled ones too. */
    accounts: v.array(v.object({ id: count, email: v.string() })),
  }),
  v.transform(camel),
);

export type AccessRecord = v.InferOutput<typeof AccessRecordSchema>;

export type AccessOutcome = AccessRecord["outcome"];

type AccessPage = v.InferOutput<typeof AccessPageSchema>;

export type AccessAccount = AccessPage["accounts"][number];

/**
 * Which records to read, as the server takes it. What is left out narrows
 * nothing.
 */
export type AccessQuery = Partial<
  Record<"account_id" | "message_id" | "action" | "from" | "before", string>
>;

/** The address of the matching records as a CSV file. */
export function accessLogFileAddress(query: AccessQuery): string {
  return withQuery("/api/access-log/csv", query);
}

function withQuery(path: string, query: Record<string, string>): string {
  const text = new URLSearchParams(query).toString();
  return text === "" ? path : `${path}?${text}`;
}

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
  query: AccessQuery,
  fetch: Fetch = globalThis.fetch,
): Promise<AccessLogResult> {
  const reply = await sendJSON(
    fetch,
    "GET",
    withQuery("/api/access-log", {
      ...query,
      ...(page === null ? {} : { page }),
    }),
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
