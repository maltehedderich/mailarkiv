// SMTP sources: mail servers that may deliver to MailArkiv, and the calls that
// add and read them.

import * as v from "valibot";

import {
  sendJSON,
  type ApiResult,
  type Fetch,
  type JSONReply,
} from "./http.js";
import {
  camel,
  count,
  parseValue,
  readError,
  refused,
  time,
  type Refused,
} from "./schema.js";

/** What the list entry and the page share: all but `address`. */
export const smtpSourceEntries = {
  type: v.literal("smtp"),
  id: count,
  /** Untrusted. */
  name: v.string(),
  /** The address ranges it may deliver from, such as `192.0.2.10/32`. */
  networks: v.pipe(v.array(v.string()), v.minLength(1)),
  /** Marked as sending nothing but journal reports. */
  journal_reports: v.boolean(),
  created_at: time,
  /** Distinct messages with an entry from this source. */
  archived: count,
  /** Null before the first delivery. A repeated delivery moves it too. */
  last_delivery_at: v.nullable(time),
};

/** An SMTP source as its own page shows it. */
const SmtpSourceDetailSchema = v.pipe(
  v.object({
    ...smtpSourceEntries,
    /** The part before the @. It works like a password. */
    address: v.pipe(v.string(), v.regex(/^[a-z2-7]{26}$/)),
  }),
  v.transform(camel),
);

export type SmtpSourceDetail = v.InferOutput<typeof SmtpSourceDetailSchema>;

/**
 * The fields a form can fill in wrong, with the server's names. A checkbox can
 * only send a boolean, so `journal_reports` isn't one.
 */
const SMTP_SOURCE_FIELDS = ["name", "networks"] as const;

export type SmtpSourceField = (typeof SMTP_SOURCE_FIELDS)[number];

interface NewSmtpSource {
  name: string;
  /** Single addresses or ranges, as typed. */
  networks: string[];
  journalReports: boolean;
}

const SmtpSourceErrorSchema = v.variant("error", [
  /** The server started without an SMTP listen address. */
  v.object({ error: v.literal("intake_off") }),
  v.object({
    error: v.literal("invalid_fields"),
    fields: v.pipe(v.array(v.picklist(SMTP_SOURCE_FIELDS)), v.minLength(1)),
  }),
  v.object({ error: v.literal("not_found") }),
]);

const SMTP_SOURCE_ERROR_STATUS = {
  intake_off: 409,
  invalid_fields: 400,
  not_found: 404,
};

type Refusal = Refused<v.InferOutput<typeof SmtpSourceErrorSchema>>;

type RefusalOf<K extends Refusal["kind"]> = Extract<Refusal, { kind: K }>;

/** Adds a source, whose address works at once. */
export async function addSmtpSource(
  source: NewSmtpSource,
  fetch: Fetch = globalThis.fetch,
): Promise<
  ApiResult<SmtpSourceDetail> | RefusalOf<"intake_off" | "invalid_fields">
> {
  const reply = await sendJSON(fetch, "POST", "/api/sources/smtp", {
    body: {
      name: source.name,
      networks: source.networks,
      journal_reports: source.journalReports,
    },
  });
  return read(reply, 201, ["intake_off", "invalid_fields"]);
}

/** Reads one source's page. `id` goes to the server as typed. */
export async function readSmtpSource(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<SmtpSourceDetail> | RefusalOf<"not_found">> {
  const path = `/api/sources/smtp/${encodeURIComponent(id)}`;
  return read(await sendJSON(fetch, "GET", path), 200, ["not_found"]);
}

/**
 * Reads a reply as the expected status with a source, or as one of the
 * refusals the call can meet. Anything else is unavailable.
 */
function read<K extends Refusal["kind"]>(
  reply: JSONReply,
  status: number,
  refusals: readonly K[],
): ApiResult<SmtpSourceDetail> | RefusalOf<K> {
  if (reply.kind === "session_ended") return reply;
  if (reply.kind !== "answer") return { kind: "unavailable" };
  if (reply.status === status) {
    return parseValue(SmtpSourceDetailSchema, reply.body);
  }
  const error = readError(
    SmtpSourceErrorSchema,
    SMTP_SOURCE_ERROR_STATUS,
    reply.status,
    reply.body,
  );
  if (error === null) return { kind: "unavailable" };
  const refusal = refused(error);
  return isRefusalOf(refusal, refusals) ? refusal : { kind: "unavailable" };
}

function isRefusalOf<K extends Refusal["kind"]>(
  refusal: Refusal,
  kinds: readonly K[],
): refusal is RefusalOf<K> {
  return kinds.some((kind) => kind === refusal.kind);
}
