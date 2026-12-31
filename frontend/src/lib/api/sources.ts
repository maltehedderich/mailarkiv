// The list of mail sources, and those that are IMAP mailboxes MailArkiv
// collects from: their state, and the calls that add, change, sync, and remove
// them. smtp-sources.ts has the mail servers.

import * as v from "valibot";

import {
  getJSON,
  sendJSON,
  TIMEOUT_MS,
  type ApiResult,
  type Fetch,
  type JSONReply,
  type Method,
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
import { intakeState, smtpSourceEntries } from "./smtp-sources.js";

/** The states of a mailbox, with the server's names. */
export const IMAP_SOURCE_STATES = [
  "waiting",
  "syncing",
  "retrying",
  "limit_reached",
  "needs_attention",
  "paused",
] as const;

export type ImapSourceState = (typeof IMAP_SOURCE_STATES)[number];

/** The categories a sync can fail with. */
export const SYNC_CATEGORIES = [
  "server_not_reachable",
  "secure_connection_failed",
  "sign_in_rejected",
  "password_unreadable",
  "timed_out",
  "server_error",
  "storage_full",
  "storage_write_failed",
  "catalog_write_failed",
] as const;

export type SyncCategory = (typeof SYNC_CATEGORIES)[number];

/** The categories of one message that wasn't archived. */
const MESSAGE_PROBLEM_CATEGORIES = [
  "message_unavailable",
  "message_too_large",
  "message_removed",
] as const;

export type MessageProblemCategory =
  (typeof MESSAGE_PROBLEM_CATEGORIES)[number];

/** Every collection failure category, with the server's names. */
export type CollectionCategory =
  SyncCategory | "folder_unavailable" | MessageProblemCategory;

/** What the status screen can list a source for. */
export const SOURCE_PROBLEM_CATEGORIES = [
  ...SYNC_CATEGORIES,
  "folder_unavailable",
  "message_unavailable",
] as const;

export type SourceProblemCategory = (typeof SOURCE_PROBLEM_CATEGORIES)[number];

const SECURITY = ["tls", "starttls"] as const;

export type Security = (typeof SECURITY)[number];

/**
 * How MailArkiv signs in to a mailbox: with its password, or with the access
 * its owner gave at Google.
 */
const SIGN_IN_KINDS = ["password", "google"] as const;

export type SignInKind = (typeof SIGN_IN_KINDS)[number];

/** The run of failed syncs a source is in, or its unreadable password. */
const SyncFailureSchema = v.pipe(
  v.object({
    category: v.picklist(SYNC_CATEGORIES),
    /** The run's first failure, or when the password was found unreadable. */
    since: time,
    /** Null for an unreadable password, which no sign-in tried. */
    failed_attempts: v.nullable(count),
    last_at: v.nullable(time),
    /** The server's NO or BAD text, if it sent one. Untrusted. */
    reply: v.nullable(v.string()),
  }),
  v.transform(camel),
);

export type SyncFailure = v.InferOutput<typeof SyncFailureSchema>;

const ProblemCountsSchema = v.pipe(
  v.object({
    unavailable_folders: count,
    waiting_for_retry: count,
    not_archived: count,
  }),
  v.transform(camel),
);

export type ProblemCounts = v.InferOutput<typeof ProblemCountsSchema>;

/**
 * What a mailbox's list entry and page share: all but `folders`. A source's
 * name, server, user name, and folders are untrusted. Times are RFC 3339 in
 * UTC.
 */
const imapSourceEntries = {
  type: v.literal("imap"),
  id: count,
  name: v.string(),
  host: v.string(),
  port: v.pipe(count, v.minValue(1), v.maxValue(65535)),
  security: v.picklist(SECURITY),
  user_name: v.string(),
  sign_in: v.picklist(SIGN_IN_KINDS),
  state: v.picklist(IMAP_SOURCE_STATES),
  /** Marked as receiving nothing but journal reports. */
  journal_mailbox: v.boolean(),
  /** Set while syncing. `archived` counts only stored messages. */
  progress: v.nullable(v.object({ archived: count, found: count })),
  /** Null before the first successful sync. */
  last_success: v.nullable(v.object({ at: time, archived: count })),
  /** Distinct messages with an entry from this source. */
  collected: count,
  /** Null while paused, syncing, or in Needs attention. */
  next_sync_at: v.nullable(time),
  paused_at: v.nullable(time),
  /**
   * Set while retrying or in Needs attention, and while syncing after a failed
   * sync, until one succeeds.
   */
  failure: v.nullable(SyncFailureSchema),
  problems: ProblemCountsSchema,
};

/** A mailbox as the list has it, with its folders as names in sync order. */
const imapSourceItem = v.object({
  ...imapSourceEntries,
  folders: v.array(v.string()),
});

const ImapSourceSchema = v.pipe(imapSourceItem, v.transform(camel));

export type ImapSource = v.InferOutput<typeof ImapSourceSchema>;

/** One of either kind. Its ID is unique only together with its `type`. */
const ListedSourceSchema = v.pipe(
  v.variant("type", [imapSourceItem, v.object(smtpSourceEntries)]),
  v.transform(camel),
);

type ListedSource = v.InferOutput<typeof ListedSourceSchema>;

/** A mail server as the list has it, without its address. */
export type SmtpSource = Extract<ListedSource, { type: "smtp" }>;

const SourceListSchema = v.object({
  /** `no_key` when the server started without its key file. */
  collection: v.picklist(["available", "no_key"]),
  intake: intakeState,
  /** By name, then type, then ID. */
  sources: v.array(ListedSourceSchema),
});

/** A message waiting for retry or not archived. It holds no mail content. */
const ProblemMessageSchema = v.pipe(
  v.object({
    /** Untrusted. */
    folder: v.string(),
    /** Null when the server didn't report it. */
    size: v.nullable(count),
    /** The server's INTERNALDATE, or null when it reported none. */
    received_at: v.nullable(time),
    recorded_at: time,
    category: v.picklist(MESSAGE_PROBLEM_CATEGORIES),
  }),
  v.transform(camel),
);

const ProblemListSchema = v.object({
  /** Counts every message, though `items` holds at most the newest 100. */
  total: count,
  /** Newest first. */
  items: v.array(ProblemMessageSchema),
});

export type ProblemList = v.InferOutput<typeof ProblemListSchema>;

/** A mailbox as its own page shows it. */
const ImapSourceDetailSchema = v.pipe(
  v.object({
    ...imapSourceEntries,
    folders: v.array(
      v.pipe(
        v.object({
          /** As mail clients show it. Untrusted. */
          name: v.string(),
          unavailable_since: v.nullable(time),
          renumbered_at: v.nullable(time),
        }),
        v.transform(camel),
      ),
    ),
    messages: v.pipe(
      v.object({
        waiting_for_retry: ProblemListSchema,
        not_archived: ProblemListSchema,
      }),
      v.transform(camel),
    ),
  }),
  v.transform(camel),
);

export type ImapSourceDetail = v.InferOutput<typeof ImapSourceDetailSchema>;

const ServerFolderSchema = v.pipe(
  v.object({
    /** Untrusted. */
    name: v.string(),
    /** Null when the server didn't report a count. */
    messages: v.nullable(count),
    /** The server says this folder holds all of the mailbox's mail. */
    all_mail: v.optional(v.boolean()),
    /** It holds deleted mail, or is below the folder that does. */
    trash: v.optional(v.boolean()),
    /** It holds junk mail, or is below the folder that does. */
    spam: v.optional(v.boolean()),
    /** Others share it with the mailbox. It can also be trash or spam. */
    shared: v.optional(v.boolean()),
  }),
  v.transform(camel),
);

export type ServerFolder = v.InferOutput<typeof ServerFolderSchema>;

/** The folders a sign-in check found, in the server's order. */
const ServerFoldersSchema = v.pipe(
  v.object({ folders: v.array(ServerFolderSchema) }),
  v.transform(({ folders }) => folders),
);

/** The OAuth client saved for Google, or null when there is none to use. */
const OAuthClientSchema = v.pipe(
  v.object({ client_id: v.nullable(v.string()) }),
  v.transform(({ client_id }) => client_id),
);

/** The page at Google where the mailbox's owner signs in. */
const OAuthPageSchema = v.pipe(
  v.object({ url: v.pipe(v.string(), v.url()) }),
  v.transform(({ url }) => url),
);

/** A mailbox that its owner has just opened at Google. Not saved yet. */
const OAuthMailboxSchema = v.pipe(
  v.object({
    sign_in_id: v.string(),
    /** Untrusted. */
    user_name: v.string(),
    folders: v.array(ServerFolderSchema),
  }),
  v.transform(camel),
);

export type OAuthMailbox = v.InferOutput<typeof OAuthMailboxSchema>;

/** Exactly one is set: a source connected again, or a new mailbox. */
const FinishedOAuthSchema = v.union([
  v.object({ reconnected: ImapSourceSchema, mailbox: v.null() }),
  v.object({ reconnected: v.null(), mailbox: OAuthMailboxSchema }),
]);

type FinishedOAuth = v.InferOutput<typeof FinishedOAuthSchema>;

/**
 * A call that signs in to the mail server waits this long. The server has 120
 * seconds and raises its write deadline to 130.
 */
export const SIGN_IN_TIMEOUT_MS = 150_000;

/** The categories a sign-in check can fail with. */
const CHECK_CATEGORIES = [
  "server_not_reachable",
  "secure_connection_failed",
  "sign_in_rejected",
  "timed_out",
  "server_error",
] as const;

/**
 * The fields a source's requests have that a form can fill in wrong, with
 * the server's names. A checkbox can only send a boolean, so
 * `journal_mailbox` isn't one.
 */
const IMAP_SOURCE_FIELDS = [
  "name",
  "host",
  "port",
  "security",
  "user_name",
  "password",
  "folders",
  "client_id",
  "client_secret",
] as const;

export type ImapSourceField = (typeof IMAP_SOURCE_FIELDS)[number];

/** How to reach and sign in to a mailbox. */
export interface Connection {
  host: string;
  /** Null when the field holds no number, which the server refuses. */
  port: number | null;
  security: Security;
  userName: string;
  password: string;
}

interface NewImapSource extends Connection {
  name: string;
  /** In sync order. */
  folders: string[];
  journalMailbox: boolean;
}

/** An OAuth client as the administrator got it from Google. */
interface NewOAuthClient {
  clientId: string;
  clientSecret: string;
}

interface NewOAuthSource {
  /** The `OAuthMailbox`'s. */
  signInId: string;
  name: string;
  /** In sync order. */
  folders: string[];
  journalMailbox: boolean;
}

/** What a check while editing changes. Missing fields use the stored ones. */
export interface ConnectionChange {
  port?: number | null;
  security?: Security;
  password?: string;
}

/** The fields an edit sends. A missing password keeps the stored one. */
export interface ImapSourceChange extends ConnectionChange {
  name?: string;
  folders?: string[];
  journalMailbox?: boolean;
}

/** Why the server refused to change a source, as it answered. */
const ImapSourceErrorSchema = v.variant("error", [
  v.object({
    error: v.literal("check_failed"),
    category: v.picklist(CHECK_CATEGORIES),
    /** The mail server's text, when it sent one. Untrusted. */
    reply: v.nullish(v.string(), null),
  }),
  v.object({ error: v.literal("source_exists"), source_id: count }),
  v.object({ error: v.literal("no_key") }),
  v.object({
    error: v.literal("invalid_fields"),
    fields: v.array(v.picklist(IMAP_SOURCE_FIELDS)),
  }),
  v.object({ error: v.literal("already_syncing") }),
  v.object({ error: v.literal("paused") }),
  v.object({ error: v.literal("no_oauth_client") }),
  /** It took too long, was finished already, or belongs to another session. */
  v.object({ error: v.literal("sign_in_over") }),
  v.object({ error: v.literal("no_mail_access") }),
  v.object({
    error: v.literal("other_account"),
    /** The account that signed in, which isn't the source's. Untrusted. */
    user_name: v.string(),
  }),
]);

const IMAP_SOURCE_ERROR_STATUS = {
  check_failed: 422,
  source_exists: 409,
  no_key: 409,
  invalid_fields: 400,
  already_syncing: 409,
  paused: 409,
  no_oauth_client: 409,
  sign_in_over: 409,
  no_mail_access: 422,
  other_account: 422,
};

type Refusal = Refused<v.InferOutput<typeof ImapSourceErrorSchema>>;

type RefusalOf<K extends Refusal["kind"]> = Extract<Refusal, { kind: K }>;

/** The client gave up on a call that signs in. */
type TimedOut = { kind: "timed_out" };

/** What a new source's check or save ends in. */
export type NewImapSourceResult<T> =
  | ApiResult<T>
  | RefusalOf<"check_failed" | "source_exists" | "no_key" | "invalid_fields">
  | TimedOut;

/** What a sign-in at Google, or saving its mailbox, ends in. */
export type OAuthResult<T> =
  | NewImapSourceResult<T>
  | RefusalOf<
      "no_oauth_client" | "sign_in_over" | "no_mail_access" | "other_account"
    >;

/** What an edit, or a check while editing, ends in. */
type ChangeResult<T> =
  | ApiResult<T>
  | RefusalOf<"check_failed" | "no_key" | "invalid_fields">
  | TimedOut;

type SyncResult =
  ApiResult<ImapSource> | RefusalOf<"already_syncing" | "paused" | "no_key">;

/** Lists the mail sources of both kinds, unpaged. */
export async function listSources(
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<v.InferOutput<typeof SourceListSchema>>> {
  return getJSON(fetch, "/api/sources", SourceListSchema);
}

/**
 * Reads one source's page. `id` goes to the server as typed, so one that
 * names no source comes back as unavailable.
 */
export async function readImapSource(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<ImapSourceDetail>> {
  return getJSON(fetch, sourcePath(id), ImapSourceDetailSchema);
}

/** Signs in to the mailbox and lists its folders, saving nothing. */
export async function checkNewImapSource(
  connection: Connection,
  fetch: Fetch = globalThis.fetch,
): Promise<NewImapSourceResult<ServerFolder[]>> {
  const reply = await send(fetch, "POST", "/api/sources/check", {
    body: connectionJSON(connection),
    signsIn: true,
  });
  return read(reply, 200, ServerFoldersSchema, [
    "check_failed",
    "source_exists",
    "no_key",
    "invalid_fields",
  ]);
}

/** Saves a source, which signs in again first. Its first sync starts. */
export async function addImapSource(
  source: NewImapSource,
  fetch: Fetch = globalThis.fetch,
): Promise<NewImapSourceResult<ImapSource>> {
  const reply = await send(fetch, "POST", "/api/sources", {
    body: {
      ...connectionJSON(source),
      name: source.name,
      folders: source.folders,
      journal_mailbox: source.journalMailbox,
    },
    signsIn: true,
  });
  return read(reply, 201, ImapSourceSchema, [
    "check_failed",
    "source_exists",
    "no_key",
    "invalid_fields",
  ]);
}

/** Reads the ID of the OAuth client saved for Google. */
export async function readOAuthClient(
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<string | null>> {
  return getJSON(fetch, "/api/sources/google", OAuthClientSchema);
}

/** Replaces the OAuth client that every Google mailbox signs in with. */
export async function saveOAuthClient(
  client: NewOAuthClient,
  fetch: Fetch = globalThis.fetch,
): Promise<OAuthResult<string | null>> {
  const reply = await send(fetch, "POST", "/api/sources/google/client", {
    body: { client_id: client.clientId, client_secret: client.clientSecret },
  });
  return withoutTimedOut(
    read(reply, 200, OAuthClientSchema, ["no_key", "invalid_fields"]),
  );
}

/**
 * Starts a sign-in at Google and returns the page to open there, for the
 * source to connect again, or null for a new mailbox.
 */
export async function startOAuthSignIn(
  sourceId: number | null,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<string> | RefusalOf<"no_oauth_client" | "no_key">> {
  const reply = await send(fetch, "POST", "/api/sources/google/sign-in", {
    body: sourceId === null ? {} : { source_id: sourceId },
  });
  return withoutTimedOut(
    read(reply, 200, OAuthPageSchema, ["no_oauth_client", "no_key"]),
  );
}

/** Finishes a sign-in with what Google added to the return address. */
export async function finishOAuthSignIn(
  state: string,
  code: string,
  fetch: Fetch = globalThis.fetch,
): Promise<OAuthResult<FinishedOAuth>> {
  const reply = await send(fetch, "POST", "/api/sources/google/finish", {
    body: { state, code },
    signsIn: true,
  });
  return read(reply, 200, FinishedOAuthSchema, [
    "check_failed",
    "source_exists",
    "no_key",
    "invalid_fields",
    "sign_in_over",
    "no_mail_access",
    "other_account",
  ]);
}

/** Saves the mailbox of a finished sign-in. Its first sync starts. */
export async function addOAuthSource(
  source: NewOAuthSource,
  fetch: Fetch = globalThis.fetch,
): Promise<OAuthResult<ImapSource>> {
  const reply = await send(fetch, "POST", "/api/sources/google", {
    body: {
      sign_in_id: source.signInId,
      name: source.name,
      folders: source.folders,
      journal_mailbox: source.journalMailbox,
    },
  });
  return withoutTimedOut(
    read(reply, 201, ImapSourceSchema, [
      "source_exists",
      "no_key",
      "invalid_fields",
      "sign_in_over",
    ]),
  );
}

/**
 * Changes a source. A new port, security, or password signs in first, so
 * the call waits as long as a sign-in.
 */
export async function editImapSource(
  id: string,
  change: ImapSourceChange,
  fetch: Fetch = globalThis.fetch,
): Promise<ChangeResult<ImapSourceDetail>> {
  const reply = await send(fetch, "PATCH", sourcePath(id), {
    body: changeJSON(change),
    signsIn: true,
  });
  return read(reply, 200, ImapSourceDetailSchema, [
    "check_failed",
    "no_key",
    "invalid_fields",
  ]);
}

/** Lists a saved source's folders, signing in with the changed details. */
export async function checkImapSource(
  id: string,
  change: ConnectionChange,
  fetch: Fetch = globalThis.fetch,
): Promise<ChangeResult<ServerFolder[]>> {
  const reply = await send(fetch, "POST", `${sourcePath(id)}/check`, {
    body: changeJSON(change),
    signsIn: true,
  });
  return read(reply, 200, ServerFoldersSchema, [
    "check_failed",
    "no_key",
    "invalid_fields",
  ]);
}

/** Stops a running sync, and any sync until the source is resumed. */
export async function pauseImapSource(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<ImapSource>> {
  const reply = await send(fetch, "POST", `${sourcePath(id)}/pause`);
  return withoutTimedOut(read(reply, 200, ImapSourceSchema, []));
}

/** Resuming a paused source starts a sync at once. */
export async function resumeImapSource(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<ImapSource>> {
  const reply = await send(fetch, "POST", `${sourcePath(id)}/resume`);
  return withoutTimedOut(read(reply, 200, ImapSourceSchema, []));
}

export async function syncImapSource(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<SyncResult> {
  const reply = await send(fetch, "POST", `${sourcePath(id)}/sync`);
  return withoutTimedOut(
    read(reply, 200, ImapSourceSchema, ["already_syncing", "paused", "no_key"]),
  );
}

/** Removes a source and its stored sign-in. Its messages and history stay. */
export async function removeImapSource(
  id: string,
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<null>> {
  const reply = await send(fetch, "DELETE", sourcePath(id));
  if (reply.kind !== "answer") {
    return reply.kind === "timed_out" ? { kind: "unavailable" } : reply;
  }
  return reply.status === 204
    ? { kind: "ok", value: null }
    : { kind: "unavailable" };
}

/**
 * Sends a request. A timeout is told apart, because after a sign-in's 150
 * seconds the screen says so. A 204's body is null.
 */
function send(
  fetch: Fetch,
  method: Method,
  path: string,
  { body, signsIn = false }: { body?: object; signsIn?: boolean } = {},
): Promise<JSONReply> {
  return sendJSON(fetch, method, path, {
    body,
    timeoutMs: signsIn ? SIGN_IN_TIMEOUT_MS : TIMEOUT_MS,
  });
}

/**
 * Reads a reply as the expected status with a value, or as one of the
 * refusals the call can meet. Anything else is unavailable.
 */
function read<T, K extends Refusal["kind"]>(
  reply: JSONReply,
  status: number,
  schema: v.GenericSchema<unknown, T>,
  refusals: readonly K[],
): ApiResult<T> | RefusalOf<K> | TimedOut {
  if (reply.kind !== "answer") return reply;
  if (reply.status === status) return parseValue(schema, reply.body);
  const error = readError(
    ImapSourceErrorSchema,
    IMAP_SOURCE_ERROR_STATUS,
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

/** Only a call that signs in waits long enough to say it timed out. */
function withoutTimedOut<T extends { kind: string }>(
  result: T | TimedOut,
): T | { kind: "unavailable" } {
  return isTimedOut(result) ? { kind: "unavailable" } : result;
}

function isTimedOut(result: { kind: string }): result is TimedOut {
  return result.kind === "timed_out";
}

function sourcePath(id: string): string {
  return `/api/sources/${encodeURIComponent(id)}`;
}

function connectionJSON(connection: Connection) {
  return {
    host: connection.host,
    port: connection.port,
    security: connection.security,
    user_name: connection.userName,
    password: connection.password,
  };
}

/** Only the fields given, so the server keeps the rest. */
function changeJSON(change: ImapSourceChange) {
  const { name, port, security, password, folders, journalMailbox } = change;
  return Object.fromEntries(
    Object.entries({
      name,
      port,
      security,
      password,
      folders,
      journal_mailbox: journalMailbox,
    }).filter(([, value]) => value !== undefined),
  );
}
