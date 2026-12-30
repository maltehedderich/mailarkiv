// SMTP sources: mail servers that may deliver to MailArkiv, and the calls that
// add, read, change, and remove them.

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

/** `off` when the server started without an SMTP listen address. */
export const intakeState = v.picklist(["listening", "off"]);

/** Why a mail server couldn't deliver, with the server's names. */
export const REFUSAL_REASONS = [
  "unknown_address",
  "network_not_allowed",
  "no_encryption",
  "tls_failed",
  "interrupted",
  "storage_full",
  "storage_write_failed",
  "catalog_write_failed",
] as const;

export type RefusalReason = (typeof REFUSAL_REASONS)[number];

/** What the list entry and the page share. */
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
  /** Nothing delivered for 24 hours, or since it was added. */
  quiet: v.boolean(),
};

/** An SMTP source as its own page shows it. */
const SmtpSourceDetailSchema = v.pipe(
  v.object({
    ...smtpSourceEntries,
    /** The part before the @. It works like a password. */
    address: v.pipe(v.string(), v.regex(/^[a-z2-7]{26}$/)),
    /**
     * Why deliveries were refused since the source was added, one entry for
     * each reason. Empty once the source has delivered.
     */
    refused: v.array(
      v.pipe(
        v.object({ reason: v.picklist(REFUSAL_REASONS), last_at: time }),
        v.transform(camel),
      ),
    ),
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

/** What an administrator enters for a mail server. */
export interface SmtpSourceInput {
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
  source: SmtpSourceInput,
  fetch: Fetch = globalThis.fetch,
): Promise<
  ApiResult<SmtpSourceDetail> | RefusalOf<"intake_off" | "invalid_fields">
> {
  const reply = await sendJSON(fetch, "POST", "/api/sources/smtp", {
    body: inputJSON(source),
  });
  return read(reply, 201, ["intake_off", "invalid_fields"]);
}

/** Reads one source's page. `id` goes to the server as typed. */
export async function readSmtpSource(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<SmtpSourceDetail> | RefusalOf<"not_found">> {
  return read(await sendJSON(fetch, "GET", sourcePath(id)), 200, ["not_found"]);
}

/**
 * How long an edit waits. Changing `journal_reports` queues each of the
 * source's messages to be read again, and the server takes up to 130 seconds.
 * Giving up earlier would undo the change.
 */
const EDIT_TIMEOUT_MS = 150_000;

/** Changes a source's given fields. The others stay. */
export async function editSmtpSource(
  id: string,
  change: Partial<SmtpSourceInput>,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<SmtpSourceDetail> | RefusalOf<"invalid_fields">> {
  const reply = await sendJSON(fetch, "PATCH", sourcePath(id), {
    body: inputJSON(change),
    timeoutMs: EDIT_TIMEOUT_MS,
  });
  return read(reply, 200, ["invalid_fields"]);
}

/** Gives a source a new address. The old one stops working at once. */
export async function replaceSmtpAddress(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<SmtpSourceDetail>> {
  const path = `${sourcePath(id)}/replace-address`;
  return read(await sendJSON(fetch, "POST", path), 200, []);
}

/** Removes a source and its address. Its messages and history stay. */
export async function removeSmtpSource(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<null>> {
  const reply = await sendJSON(fetch, "DELETE", sourcePath(id));
  if (reply.kind === "session_ended") return reply;
  return reply.kind === "answer" && reply.status === 204
    ? { kind: "ok", value: null }
    : { kind: "unavailable" };
}

function sourcePath(id: string): string {
  return `/api/sources/smtp/${encodeURIComponent(id)}`;
}

/** The request's body. JSON drops the fields that aren't given. */
function inputJSON(input: Partial<SmtpSourceInput>): object {
  return {
    name: input.name,
    networks: input.networks,
    journal_reports: input.journalReports,
  };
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
