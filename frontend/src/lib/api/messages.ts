// The message list, Processing problems, a message's history, and the view.
// Search results, imports, and exports reuse the list's row.

import * as v from "valibot";

import {
  getJSON,
  request,
  sendJSON,
  type ApiResult,
  type Fetch,
} from "./http.js";
import {
  camel,
  contentHash,
  count,
  parseOrNull,
  parseValue,
  readError,
  time,
} from "./schema.js";

/** How far processing has read a message, in the server's words. */
const PROCESSING_STATES = [
  "not_processed",
  "processed",
  "processed_with_problems",
  "unreadable",
] as const;

export type Processing = (typeof PROCESSING_STATES)[number];

/** The first From address. Both parts are untrusted text. */
const SenderSchema = v.object({
  /** Null when the sender gave none, or it equals the address. */
  name: v.nullable(v.string()),
  /** Null when From wasn't a list of addresses. The name then holds its text. */
  address: v.nullable(v.string()),
  /** Further From addresses. */
  more: count,
});

export type Sender = v.InferOutput<typeof SenderSchema>;

/** Untrusted text that names part of an archive import, never empty. */
const filledText = v.pipe(v.string(), v.nonEmpty());

/**
 * One history entry: an import, a collection from a mailbox folder, an entry
 * of an archive file imported on the host, or a mail server's delivery. Times
 * are RFC 3339 in UTC.
 */
const ObservationSchema = v.pipe(
  v.variant("source_type", [
    v.object({
      source_type: v.literal("manual_import"),
      observed_at: time,
      account_email: v.string(),
      /** Null when the import supplied no name. */
      file_name: v.nullable(v.string()),
    }),
    v.object({
      source_type: v.literal("imap_collection"),
      /** When collection stored it. */
      observed_at: time,
      /**
       * A removed source keeps its labels. Names and server are untrusted
       * text from the source's settings.
       */
      source: v.pipe(
        v.object({
          id: count,
          name: v.string(),
          host: v.string(),
          user_name: v.string(),
          removed: v.boolean(),
        }),
        v.transform(camel),
      ),
      /** As mail clients show it. Untrusted. */
      folder: v.string(),
      /** The server's INTERNALDATE. Null when it reported none. */
      received_at: v.nullable(time),
    }),
    v.object({
      source_type: v.literal("archive_import"),
      /** When the import stored it. */
      observed_at: time,
      /** What the operator called the source, such as the archiver's name. */
      source_label: filledText,
      /** The archive file's name, without its folder. */
      archive_name: filledText,
      /** The entry's path inside the archive, as the archive gave it. */
      entry_path: filledText,
    }),
    v.object({
      source_type: v.literal("smtp_delivery"),
      /** When the delivery was stored. */
      observed_at: time,
      /** A removed source keeps its name, which is untrusted. */
      source: v.object({ id: count, name: v.string(), removed: v.boolean() }),
      /** Untrusted. Null when the mail server gave none. */
      envelope_sender: v.nullable(v.string()),
    }),
  ]),
  v.transform(camel),
);

export type Observation = v.InferOutput<typeof ObservationSchema>;

/** A message as the list shows it. */
export const MessageSchema = v.pipe(
  v.object({
    id: count,
    content_hash: contentHash,
    size: count,
    processing: v.picklist(PROCESSING_STATES),
    /** The date the list orders by, RFC 3339 in UTC. */
    list_date: time,
    /** The list date is the first archive time, not the Date header's. */
    list_date_is_archive_time: v.boolean(),
    /** Null when the message has no summary or no From header. */
    sender: v.nullable(SenderSchema),
    /** Untrusted. Null when the message has no summary or no Subject header. */
    subject: v.nullable(v.string()),
    /** False when the message has no summary. */
    has_attachments: v.boolean(),
    /** Counts every entry, imports and collections alike. */
    observation_count: count,
    latest: ObservationSchema,
  }),
  v.transform(camel),
);

export type Message = v.InferOutput<typeof MessageSchema>;

/** One page of the list. A malformed row makes the whole page unavailable. */
export const messagePageEntries = {
  items: v.array(MessageSchema),
  page: count,
  page_size: count,
  total: count,
};

const MessagePageSchema = v.pipe(
  v.object(messagePageEntries),
  v.transform(camel),
);

export type MessagePage = v.InferOutput<typeof MessagePageSchema>;

/** Lists one page. `page` is passed as typed, or left out when null. */
export async function listMessages(
  page: string | null,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<MessagePage>> {
  return getJSON(fetch, `/api/messages${pageQuery(page)}`, MessagePageSchema);
}

/**
 * Lists one page of the messages processed with problems or that couldn't be
 * read, as listMessages lists every message.
 */
export async function listProcessingProblems(
  page: string | null,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<MessagePage>> {
  return getJSON(
    fetch,
    `/api/processing-problems${pageQuery(page)}`,
    MessagePageSchema,
  );
}

function pageQuery(page: string | null): string {
  return page === null ? "" : `?${new URLSearchParams({ page })}`;
}

const HistorySchema = v.pipe(
  v.object({
    id: count,
    content_hash: contentHash,
    size: count,
    /** Every entry, newest first, with no cap. */
    observations: v.array(ObservationSchema),
  }),
  v.transform(camel),
);

export type MessageHistory = v.InferOutput<typeof HistorySchema>;

/**
 * Reads one message's history. `id` goes to the server as typed, so one that
 * names no message comes back as unavailable.
 */
export async function getMessage(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<MessageHistory>> {
  return getJSON(
    fetch,
    `/api/messages/${encodeURIComponent(id)}`,
    HistorySchema,
  );
}

/** What processing found wrong with a part, in the server's words. */
const PROBLEM_KINDS = [
  "unknown_charset",
  "invalid_encoding",
  "malformed_header",
  "malformed_structure",
  "cut_short",
  "too_many_parts",
  "nested_too_deeply",
  "body_cut",
  "took_too_long",
  "malformed_journal_report",
  "unknown_envelope_line",
] as const;

export type ProblemKind = (typeof PROBLEM_KINDS)[number];

/** Why the list date is the first archive time and not the Date header's. */
const DATE_REASONS = ["missing", "unreadable", "ahead"] as const;

export type DateReason = (typeof DATE_REASONS)[number];

const ATTACHMENT_KINDS = ["file", "message", "embedded_image"] as const;

export type AttachmentKind = (typeof ATTACHMENT_KINDS)[number];

const ProblemSchema = v.pipe(
  v.object({
    /** The part number, or null for the whole message. */
    position: v.nullable(v.string()),
    /** Untrusted. */
    declared_type: v.nullable(v.string()),
    kind: v.picklist(PROBLEM_KINDS),
  }),
  v.transform(camel),
);

export type MessageProblem = v.InferOutput<typeof ProblemSchema>;

/** One mailbox in full. Both parts are untrusted text. */
const AddressSchema = v.object({
  name: v.nullable(v.string()),
  /** Null when the header wasn't a list of addresses. The name holds its text. */
  address: v.nullable(v.string()),
});

const AttachmentSchema = v.pipe(
  v.object({
    /** The part number, which names it in its download address. */
    position: v.pipe(v.string(), v.regex(/^[1-9][0-9]*(\.[1-9][0-9]*)*$/)),
    /** Untrusted. */
    name: v.nullable(v.string()),
    /** Untrusted. */
    declared_type: v.nullable(v.string()),
    /** Decoded bytes. */
    size: count,
    damaged: v.boolean(),
    kind: v.picklist(ATTACHMENT_KINDS),
  }),
  v.transform(camel),
);

export type Attachment = v.InferOutput<typeof AttachmentSchema>;

/** An envelope recipient's type. The mail server couldn't tell a `recipient`'s. */
const RECIPIENT_TYPES = ["to", "cc", "bcc", "recipient"] as const;

export type RecipientType = (typeof RECIPIENT_TYPES)[number];

const REDIRECTION_KINDS = ["expanded", "forwarded"] as const;

export type RedirectionKind = (typeof REDIRECTION_KINDS)[number];

/**
 * The envelope of the journal report a message came in. Its values are
 * untrusted text and needn't be email addresses.
 */
const JournalSchema = v.pipe(
  v.object({
    /** Null when the report gives none, as for a system message. */
    sender: v.nullable(v.string()),
    on_behalf_of: v.nullable(v.string()),
    /** In the envelope's order. */
    recipients: v.pipe(
      v.array(
        v.object({
          type: v.picklist(RECIPIENT_TYPES),
          address: v.string(),
          /** The address the sender wrote, when the message went to another. */
          redirection: v.nullable(
            v.object({
              kind: v.picklist(REDIRECTION_KINDS),
              address: v.string(),
            }),
          ),
        }),
      ),
      v.minLength(1),
    ),
  }),
  v.transform(camel),
);

/** The view's fields for every message. */
const contentEntries = {
  id: count,
  content_hash: contentHash,
  size: count,
  /** In part order, with the whole message last. */
  problems: v.array(ProblemSchema),
  list_date: time,
  date_reason: v.nullable(v.picklist(DATE_REASONS)),
  /** Untrusted. The Date header's text. */
  date_header: v.nullable(v.string()),
};

/** What a worker read from the original, in full. Text fields are untrusted. */
const parsedEntries = {
  subject: v.nullable(v.string()),
  from: v.array(AddressSchema),
  to: v.array(AddressSchema),
  cc: v.array(AddressSchema),
  bcc: v.array(AddressSchema),
  encrypted: v.boolean(),
  /** Null when the message has no HTML body. */
  html: v.nullable(
    v.pipe(
      v.object({
        truncated: v.boolean(),
        remote_images: v.boolean(),
        embedded_images_left_out: v.boolean(),
      }),
      v.transform(camel),
    ),
  ),
  /** Null when the message has no text body. */
  text: v.nullable(v.object({ truncated: v.boolean() })),
  /** In part order. */
  attachments: v.array(AttachmentSchema),
  /** Null unless this is the message inside a journal report. */
  journal: v.nullable(JournalSchema),
};

/**
 * A message as the view shows it. Only a message processing has read has
 * parsed fields; for any other the server's values for them go unread and
 * `parsed` is null.
 */
const ContentSchema = v.pipe(
  v.variant("processing", [
    v.object({
      ...contentEntries,
      processing: v.picklist(["processed", "processed_with_problems"]),
      ...parsedEntries,
    }),
    v.object({
      ...contentEntries,
      processing: v.picklist(["not_processed", "unreadable"]),
    }),
  ]),
  v.transform(
    ({
      id,
      content_hash,
      size,
      processing,
      problems,
      list_date,
      date_reason,
      date_header,
      ...parsed
    }) => ({
      id,
      contentHash: content_hash,
      size,
      processing,
      problems,
      listDate: list_date,
      dateReason: date_reason,
      dateHeader: date_header,
      parsed: "encrypted" in parsed ? parsed : null,
    }),
  ),
);

export type MessageContent = v.InferOutput<typeof ContentSchema>;

export type ParsedMessage = NonNullable<MessageContent["parsed"]>;

/** Why the view couldn't read a message, in the server's words. */
const CONTENT_FAILURES = [
  "not_found",
  "stored_original_missing",
  "stored_original_damaged",
  "busy",
  "could_not_read",
] as const;

export type ContentFailure = (typeof CONTENT_FAILURES)[number];

const CONTENT_FAILURE_STATUS: Record<ContentFailure, number> = {
  not_found: 404,
  stored_original_missing: 404,
  stored_original_damaged: 500,
  busy: 503,
  could_not_read: 500,
};

const ContentFailureSchema = v.object({ error: v.picklist(CONTENT_FAILURES) });

export type ContentResult<T> =
  ApiResult<T> | { kind: "failed"; reason: ContentFailure };

/**
 * The view's calls wait up to 30 s for a worker and 60 s for it to read, so
 * they give up later than the rest.
 */
const VIEW_TIMEOUT_MS = 100_000;

/**
 * Reads one message for the view. `id` goes to the server as typed, so one
 * that names no message comes back as not_found.
 */
export async function getMessageContent(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ContentResult<MessageContent>> {
  return getView(
    fetch,
    `/api/messages/${encodeURIComponent(id)}/content`,
    async (response) => parseOrNull(ContentSchema, await response.json()),
  );
}

/** Reads a message's plain text body, as text. */
export async function getMessageText(
  id: number,
  fetch: Fetch = globalThis.fetch,
): Promise<ContentResult<string>> {
  return getView(fetch, `/api/messages/${id}/text`, (response) =>
    response.text(),
  );
}

/** The preview frame's address. Only `images` asks for images from the internet. */
export function previewAddress(id: number, images: boolean): string {
  return `/api/messages/${id}/html${images ? "?images=1" : ""}`;
}

/** The address that sends one attachment's decoded bytes as a file. */
export function attachmentAddress(id: number, position: string): string {
  return `/api/messages/${id}/attachments/${position}`;
}

async function getView<T>(
  fetch: Fetch,
  path: string,
  read: (response: Response) => Promise<T | null>,
): Promise<ContentResult<T>> {
  const reply = await request(fetch, "GET", path, {
    timeoutMs: VIEW_TIMEOUT_MS,
  });
  if (reply.kind !== "response") {
    return reply.kind === "session_ended" ? reply : { kind: "unavailable" };
  }
  const { response } = reply;
  try {
    if (response.status !== 200) {
      const failure = readError(
        ContentFailureSchema,
        CONTENT_FAILURE_STATUS,
        response.status,
        await response.json(),
      );
      return failure === null
        ? { kind: "unavailable" }
        : { kind: "failed", reason: failure.error };
    }
    const value = await read(response);
    return value === null ? { kind: "unavailable" } : { kind: "ok", value };
  } catch {
    // The timeout while the body arrived, or a body that isn't what it says.
    return { kind: "unavailable" };
  }
}

/** A message Select all takes: its ID and size. */
export const SelectedMessageSchema = v.object({ id: count, size: count });

/** Select all found more messages than one export holds. */
export type TooMany = { kind: "too_many"; total: number };

type ListSelection =
  ApiResult<v.InferOutput<typeof SelectedMessageSchema>[]> | TooMany;

const SelectionSchema = v.pipe(
  v.object({ messages: v.array(SelectedMessageSchema) }),
  v.transform(({ messages }) => messages),
);

const TooManySchema = v.object({
  error: v.picklist(["too_many_messages", "too_many_results"]),
  total: count,
});

/** Reads a 409 for too many messages, if its error is one of `errors`. */
export function readTooMany(
  status: number,
  body: unknown,
  errors: readonly v.InferOutput<typeof TooManySchema>["error"][],
): TooMany | null {
  const tooMany = parseOrNull(TooManySchema, body);
  return status === 409 && tooMany !== null && errors.includes(tooMany.error)
    ? { kind: "too_many", total: tooMany.total }
    : null;
}

/** Every message in the list, for Select all. */
export async function selectAllMessages(
  fetch: Fetch = globalThis.fetch,
): Promise<ListSelection> {
  return selectAllFrom("/api/messages/ids", fetch);
}

/** Every message on Processing problems, for Select all. */
export async function selectAllProcessingProblems(
  fetch: Fetch = globalThis.fetch,
): Promise<ListSelection> {
  return selectAllFrom("/api/processing-problems/ids", fetch);
}

async function selectAllFrom(
  path: string,
  fetch: Fetch,
): Promise<ListSelection> {
  const reply = await sendJSON(fetch, "GET", path);
  if (reply.kind === "timed_out") return { kind: "unavailable" };
  if (reply.kind !== "answer") return reply;
  if (reply.status === 200) return parseValue(SelectionSchema, reply.body);
  return (
    readTooMany(reply.status, reply.body, ["too_many_messages"]) ?? {
      kind: "unavailable",
    }
  );
}
