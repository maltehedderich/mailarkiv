// Searching, Select all on a search's results, and rebuilding the index.

import * as v from "valibot";

import { sendJSON, type ApiResult, type Fetch } from "./http.js";
import {
  messagePageEntries,
  readTooMany,
  SelectedMessageSchema,
  type TooMany,
} from "./messages.js";
import {
  camel,
  count,
  parseValue,
  readError,
  refused,
  time,
  type Refused,
} from "./schema.js";

/** A search as the form holds it. Empty text is no filter. */
export interface SearchQuery {
  words: string;
  from: string;
  to: string;
  subject: string;
  attachment: string;
  /** RFC 3339 instants, or null for no bound. */
  listDateFrom: string | null;
  listDateBefore: string | null;
  /** True keeps only messages with attachments. */
  hasAttachments: boolean;
  page: number;
}

/** The last page a search can ask for. A later one answers page_too_deep. */
export const SEARCH_MAX_PAGE = 2_000;

/** The fields a search request names when it breaks a rule. */
export const SEARCH_FIELDS = [
  "words",
  "from",
  "to",
  "subject",
  "attachment",
  "list_date_from",
  "list_date_before",
  "has_attachments",
  "page",
] as const;

export type SearchField = (typeof SEARCH_FIELDS)[number];

/** Why search can't run: the category of its last failure. */
const SEARCH_CAUSES = [
  "search_process_stopped",
  "search_process_did_not_start",
  "index_write_failed",
  "index_maintenance_failed",
  "index_needs_rebuild",
  "low_disk_space",
  "rebuild_failed",
] as const;

const SearchPageSchema = v.pipe(
  v.object({
    ...messagePageEntries,
    /** Messages the search couldn't look at yet. */
    not_included: count,
    /** The words had nothing to search for, so this is the list's page. */
    full_list: v.boolean(),
    /** Search needs a rebuild and answered anyway. */
    may_be_incomplete: v.boolean(),
  }),
  v.transform(camel),
);

export type SearchPage = v.InferOutput<typeof SearchPageSchema>;

const SearchErrorSchema = v.variant("error", [
  v.object({
    error: v.literal("invalid_fields"),
    fields: v.array(v.picklist(SEARCH_FIELDS)),
  }),
  v.object({ error: v.literal("page_too_deep") }),
  v.object({ error: v.literal("search_took_too_long") }),
  v.object({
    error: v.literal("search_unavailable"),
    cause: v.picklist(SEARCH_CAUSES),
    /** RFC 3339 in UTC, or null while a start is under way. */
    next_start_at: v.nullable(time),
  }),
  v.object({ error: v.literal("deletion_pending") }),
  v.object({ error: v.literal("search_did_not_answer") }),
  v.object({ error: v.literal("access_not_recorded") }),
]);

const SEARCH_ERROR_STATUS = {
  invalid_fields: 400,
  page_too_deep: 400,
  search_took_too_long: 422,
  search_unavailable: 503,
  deletion_pending: 503,
  search_did_not_answer: 503,
  access_not_recorded: 503,
};

export type SearchResult =
  ApiResult<SearchPage> | Refused<v.InferOutput<typeof SearchErrorSchema>>;

/**
 * Searches. The query goes in the body, so search words stay out of
 * addresses, which proxies and browser history record.
 */
export async function searchMessages(
  query: SearchQuery,
  fetch: Fetch = globalThis.fetch,
): Promise<SearchResult> {
  const reply = await sendJSON(fetch, "POST", "/api/search", {
    body: { ...searchJSON(query), page: query.page },
  });
  if (reply.kind === "timed_out") return { kind: "unavailable" };
  if (reply.kind !== "answer") return reply;
  if (reply.status === 200) return parseValue(SearchPageSchema, reply.body);
  const error = readError(
    SearchErrorSchema,
    SEARCH_ERROR_STATUS,
    reply.status,
    reply.body,
  );
  return error === null ? { kind: "unavailable" } : refused(error);
}

const FoundSchema = v.pipe(
  v.object({
    /** In list order. */
    messages: v.array(SelectedMessageSchema),
    /** Messages the search couldn't look at yet, so none of them is here. */
    not_included: count,
    /** The words had nothing to search for, so these are the list's. */
    full_list: v.boolean(),
  }),
  v.transform(camel),
);

export type SearchSelection =
  | ApiResult<v.InferOutput<typeof FoundSchema>>
  | TooMany
  | Exclude<
      SearchResult,
      { kind: "ok" | "session_ended" | "unavailable" | "page_too_deep" }
    >;

/** Every message a search finds, for Select all. The page isn't sent. */
export async function selectAllResults(
  query: Omit<SearchQuery, "page">,
  fetch: Fetch = globalThis.fetch,
): Promise<SearchSelection> {
  const reply = await sendJSON(fetch, "POST", "/api/search/ids", {
    body: searchJSON(query),
  });
  if (reply.kind === "timed_out") return { kind: "unavailable" };
  if (reply.kind !== "answer") return reply;
  if (reply.status === 200) return parseValue(FoundSchema, reply.body);
  if (reply.status === 409) {
    // A search with nothing to search for answers as the list does.
    return (
      readTooMany(reply.status, reply.body, [
        "too_many_results",
        "too_many_messages",
      ]) ?? { kind: "unavailable" }
    );
  }
  const error = readError(
    SearchErrorSchema,
    SEARCH_ERROR_STATUS,
    reply.status,
    reply.body,
  );
  return error === null || error.error === "page_too_deep"
    ? { kind: "unavailable" }
    : refused(error);
}

function searchJSON(query: Omit<SearchQuery, "page">) {
  return {
    words: query.words,
    from: query.from,
    to: query.to,
    subject: query.subject,
    attachment: query.attachment,
    list_date_from: query.listDateFrom,
    list_date_before: query.listDateBefore,
    has_attachments: query.hasAttachments,
  };
}

/** The rebuild an administrator started, while it runs. */
export const RunningRebuildSchema = v.pipe(
  v.object({
    id: count,
    /** RFC 3339 in UTC. */
    started_at: time,
    /** The account that started it. */
    started_by: v.string(),
  }),
  v.transform(camel),
);

const RebuildStartedSchema = v.pipe(
  v.object({ rebuild: RunningRebuildSchema }),
  v.transform(({ rebuild }) => rebuild),
);

const RebuildErrorSchema = v.variant("error", [
  v.object({ error: v.literal("rebuild_running") }),
  v.object({
    error: v.literal("not_enough_space"),
    needed_bytes: count,
    free_bytes: count,
  }),
  v.object({ error: v.literal("no_index") }),
  v.object({ error: v.literal("search_unavailable") }),
]);

const REBUILD_ERROR_STATUS = {
  rebuild_running: 409,
  not_enough_space: 409,
  no_index: 409,
  search_unavailable: 503,
};

/** A started rebuild, or why it didn't start. */
export type RebuildResult =
  | ApiResult<v.InferOutput<typeof RunningRebuildSchema>>
  | Refused<v.InferOutput<typeof RebuildErrorSchema>>;

/** Starts a rebuild of the search index. The request has no body. */
export async function startRebuild(
  fetch: Fetch = globalThis.fetch,
): Promise<RebuildResult> {
  const reply = await sendJSON(fetch, "POST", "/api/search/rebuild");
  if (reply.kind !== "answer") {
    return reply.kind === "timed_out" ? { kind: "unavailable" } : reply;
  }
  if (reply.status === 202) return parseValue(RebuildStartedSchema, reply.body);
  const error = readError(
    RebuildErrorSchema,
    REBUILD_ERROR_STATUS,
    reply.status,
    reply.body,
  );
  return error === null ? { kind: "unavailable" } : refused(error);
}
