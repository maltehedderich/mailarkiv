// The status screen's data: what the server knows since its latest start.

import * as v from "valibot";

import { getJSON, sendJSON, type ApiResult, type Fetch } from "./http.js";
import { RunningRebuildSchema } from "./search.js";
import { camel, contentHash, count, parseValue, time } from "./schema.js";
import { intakeState } from "./smtp-sources.js";
import { SOURCE_PROBLEM_CATEGORIES } from "./sources.js";

/** Failure categories use the server's names. */
const FAILURE_CATEGORIES = [
  "storage_full",
  "storage_write_failed",
  "catalog_write_failed",
  "stored_original_missing",
  "stored_original_damaged",
  "catalog_damaged",
  "temp_file_not_removed",
  "message_too_large",
  "message_removed",
  "search_process_stopped",
  "search_process_did_not_start",
  "search_process_did_not_answer",
  "index_write_failed",
  "index_maintenance_failed",
  "index_needs_rebuild",
  "low_disk_space",
  "rebuild_failed",
] as const;

export type FailureCategory = (typeof FAILURE_CATEGORIES)[number];

/** Events about one message, which always name its source. */
const MESSAGE_CATEGORIES: ReadonlySet<FailureCategory> = new Set([
  "message_too_large",
  "message_removed",
]);

/** The closed reasons a search failure's detail can give. */
const FAILURE_CAUSES = [
  "missing",
  "not_executable",
  "bad_hello",
  "no_space",
  "permission_denied",
  "other",
  "search_process_stopped",
  "index_maintenance_failed",
  "index_damaged",
] as const;

export type FailureCause = (typeof FAILURE_CAUSES)[number];

/** The calls to the search process, as a failure names them. */
const SEARCH_OPERATIONS = [
  "open",
  "index",
  "search",
  "maintain",
  "close",
] as const;

export type SearchOperation = (typeof SEARCH_OPERATIONS)[number];

/**
 * A search failure's IDs and closed words. Which keys are set depends on the
 * category; the contract leaves out the others, which read as null. None
 * carries mail or search text.
 */
const FailureDetailSchema = v.pipe(
  // An object schema whose keys are all optional would accept an array.
  v.custom<object>(
    (value) =>
      typeof value === "object" && value !== null && !Array.isArray(value),
  ),
  v.object({
    exit_status: v.nullish(count, null),
    signal: v.nullish(count, null),
    cause: v.nullish(v.picklist(FAILURE_CAUSES), null),
    operation: v.nullish(v.picklist(SEARCH_OPERATIONS), null),
    generation_id: v.nullish(count, null),
    rebuild_id: v.nullish(count, null),
    first_message_id: v.nullish(count, null),
    last_message_id: v.nullish(count, null),
    free_bytes: v.nullish(count, null),
  }),
  v.transform(camel),
);

export type FailureDetail = v.InferOutput<typeof FailureDetailSchema>;

/**
 * One event since the server started. The contract leaves out
 * `message_id`, `content_hash`, `captured_at`, `size`, `source_id`,
 * `source_name`, and `detail` where they don't apply. Times are RFC 3339 in
 * UTC.
 */
const FailureEventSchema = v.pipe(
  v.object({
    at: time,
    category: v.picklist(FAILURE_CATEGORIES),
    message_id: v.nullish(count, null),
    /** Set when the event names a stored original. */
    content_hash: v.nullish(contentHash, null),
    /** Set, with `size`, when the original is still missing or damaged. */
    captured_at: v.nullish(time, null),
    size: v.nullish(count, null),
    /** The source of a message event. A removed source keeps its name. */
    source_id: v.nullish(count, null),
    source_name: v.nullish(v.string(), null),
    /** An import has already replaced the stored original. */
    restored: v.boolean(),
    /**
     * How many failures the event stands for. The server merges a run of one
     * search failure into one event.
     */
    repeats: v.pipe(count, v.minValue(1)),
    /** The newest failure's time. Equals `at` for one. */
    last_at: time,
    /** Set on search failures only. */
    detail: v.nullish(FailureDetailSchema, null),
  }),
  v.check(
    ({ source_id, source_name }) =>
      (source_id === null) === (source_name === null),
  ),
  v.check(
    ({ category, source_id }) =>
      source_id !== null || !MESSAGE_CATEGORIES.has(category),
  ),
  v.transform(({ source_id, source_name, ...event }) => ({
    ...camel(event),
    source:
      source_id !== null && source_name !== null
        ? { id: source_id, name: source_name }
        : null,
  })),
);

export type FailureEvent = v.InferOutput<typeof FailureEventSchema>;

const SEARCH_STATES = ["available", "unavailable", "needs_rebuild"] as const;

export type SearchState = (typeof SEARCH_STATES)[number];

const INDEXING_STATES = [
  "up_to_date",
  "catching_up",
  "building",
  "rebuilding",
  "paused",
  "stopped",
] as const;

export type IndexingState = (typeof INDEXING_STATES)[number];

/** What marked the index Needs rebuild. */
const NEEDS_REBUILD_CAUSES = [
  "search_process_stopped",
  "index_maintenance_failed",
  "index_damaged",
] as const;

export type NeedsRebuildCause = (typeof NEEDS_REBUILD_CAUSES)[number];

/** A state word the interface doesn't know makes the whole status unreadable. */
const SearchStatusSchema = v.pipe(
  v.object({
    state: v.picklist(SEARCH_STATES),
    /** Set while Unavailable and waiting to start again. RFC 3339 in UTC. */
    next_start_at: v.nullable(time),
    needs_rebuild: v.nullable(
      v.object({ cause: v.picklist(NEEDS_REBUILD_CAUSES), since: time }),
    ),
    /** Starts after the first since the server started. */
    restarts: count,
    indexing: v.pipe(
      v.object({
        state: v.picklist(INDEXING_STATES),
        /** Processed messages the searched index hasn't saved. */
        waiting: count,
        /** Set while a first build or a rebuild runs, even when paused. */
        done: v.nullable(count),
        to_do: v.nullable(count),
        /** The latest reading where the index lives, null before the first. */
        free_bytes: v.nullable(count),
        pause_below_bytes: count,
        resume_at_bytes: count,
      }),
      v.transform(camel),
    ),
    rebuild: v.nullable(RunningRebuildSchema),
  }),
  v.transform(camel),
);

export type SearchStatus = v.InferOutput<typeof SearchStatusSchema>;

const INTEGRITY_STOP_CAUSES = [
  "permission_denied",
  "storage_unreadable",
  "storage_error",
] as const;

export type IntegrityStopCause = (typeof INTEGRITY_STOP_CAUSES)[number];

/** What is left of the latest finished check's findings. */
const integrityCounts = v.pipe(
  v.object({
    missing_original: count,
    damaged_original: count,
    unreferenced_original: count,
    /** 0 or 1. */
    catalog_damaged: count,
  }),
  v.transform(camel),
);

export type IntegrityCounts = v.InferOutput<typeof integrityCounts>;

/** Each state with the fields the contract sets in it. */
const IntegritySchema = v.pipe(
  v.variant("state", [
    v.object({ state: v.literal("not_run"), counts: integrityCounts }),
    v.object({
      state: v.literal("running"),
      started_at: time,
      checked: count,
      total: count,
      last_finished_at: v.nullable(time),
      counts: integrityCounts,
    }),
    v.object({
      state: v.literal("finished"),
      last_finished_at: time,
      counts: integrityCounts,
    }),
    v.object({
      state: v.literal("stopped"),
      last_finished_at: v.nullable(time),
      stopped_at: time,
      stop_cause: v.picklist(INTEGRITY_STOP_CAUSES),
      counts: integrityCounts,
    }),
  ]),
  v.transform(camel),
);

export type IntegrityCheck = v.InferOutput<typeof IntegritySchema>;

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

/** The deliveries that failed for one reason, by source. */
const RefusedDeliveriesSchema = v.pipe(
  v.object({
    reason: v.picklist(REFUSAL_REASONS),
    /** Null, with `source_name`, when the server can't tell the source. */
    source_id: v.nullable(count),
    source_name: v.nullable(v.string()),
    count: v.pipe(count, v.minValue(1)),
    last_at: time,
  }),
  v.check(
    ({ source_id, source_name }) =>
      (source_id === null) === (source_name === null),
  ),
  v.transform(({ source_id, source_name, ...refused }) => ({
    ...camel(refused),
    source:
      source_id !== null && source_name !== null
        ? { id: source_id, name: source_name }
        : null,
  })),
);

export type RefusedDeliveries = v.InferOutput<typeof RefusedDeliveriesSchema>;

/** What mail servers deliver over SMTP, and what kept them from it. */
const SmtpStatusSchema = v.pipe(
  v.object({
    intake: intakeState,
    /** By name, then ID. */
    quiet: v.array(
      v.pipe(
        v.object({
          id: count,
          /** Untrusted. */
          name: v.string(),
          /** Null before the first delivery. */
          last_delivery_at: v.nullable(time),
          /** Its last delivery, or when it was added. */
          since: time,
        }),
        v.transform(camel),
      ),
    ),
    /** One entry for each reason and source, since the server started. */
    refused: v.array(RefusedDeliveriesSchema),
    /** Connections from networks that no source allows. */
    turned_away: v.nullable(
      v.pipe(
        v.object({
          count: v.pipe(count, v.minValue(1)),
          last_at: time,
          /** The network address of the latest one. */
          last_address: v.string(),
        }),
        v.transform(camel),
      ),
    ),
    /** Set while the certificate files can't be used. */
    certificate_problem: v.nullable(v.object({ since: time })),
    /** Set once the renewal of the certificate in use is overdue. */
    certificate_expiry: v.nullable(
      v.pipe(
        v.object({ expires_at: time, expired: v.boolean() }),
        v.transform(camel),
      ),
    ),
  }),
  v.transform(camel),
);

export type SmtpStatus = v.InferOutput<typeof SmtpStatusSchema>;

/** A calendar day in UTC, such as 2027-12-31. */
const day = v.pipe(v.string(), v.isoDate());

/** Each state with the fields the contract sets in it. */
const LicenseSchema = v.pipe(
  v.variant("state", [
    /** No license file is set. */
    v.object({ state: v.literal("none") }),
    /** The file is missing, or isn't a license this program accepts. */
    v.object({ state: v.literal("rejected") }),
    /** `expires` is the last day the license is valid. */
    v.object({ state: v.literal("valid"), expires: day }),
    v.object({
      state: v.literal("expiring"),
      expires: day,
      /** 0 on the last day. */
      days_left: count,
    }),
    v.object({ state: v.literal("expired"), expires: day }),
  ]),
  v.transform(camel),
);

export type LicenseStatus = v.InferOutput<typeof LicenseSchema>;

const StatusSchema = v.pipe(
  v.object({
    /** RFC 3339 in UTC. */
    started_at: time,
    /** Null in a program that needs no license. */
    license: v.nullable(LicenseSchema),
    archive: v.object({
      /** Messages in the archive, without pending deletions. */
      captured: count,
      /** Messages search can find, or null while search can't tell. */
      indexed: v.nullable(count),
      /** Messages processing couldn't read. */
      unreadable: count,
    }),
    /** Messages by how processing went. The first two are left out at 0. */
    processing: v.pipe(
      v.object({
        pending_deletions: v.optional(count),
        cleanup_failures: v.optional(count),
        not_processed: count,
        /** Waiting to be read again. Each also counts by its last result. */
        rereads: count,
        processed_with_problems: count,
      }),
      v.transform(camel),
    ),
    search: SearchStatusSchema,
    integrity: IntegritySchema,
    recovery: v.pipe(
      v.object({
        /** RFC 3339 in UTC. */
        finished_at: time,
        temp_files_removed: count,
        temp_files_not_removed: count,
        unreferenced_found: count,
      }),
      v.transform(camel),
    ),
    /**
     * Exact counts. The lists hold at most 100 missing, damaged, and
     * unreferenced originals together.
     */
    unreferenced_total: count,
    missing_original_total: count,
    damaged_original_total: count,
    /** Stored originals with no catalog entry. */
    unreferenced: v.array(
      v.pipe(
        v.object({ content_hash: contentHash, size: count }),
        v.transform(camel),
      ),
    ),
    /** In the order they happened. */
    failures: v.array(FailureEventSchema),
    smtp: SmtpStatusSchema,
    /** Mailboxes with a problem, by name, then ID. Each appears once. */
    sources: v.array(
      v.pipe(
        v.object({
          id: count,
          /** Untrusted. */
          name: v.string(),
          category: v.picklist(SOURCE_PROBLEM_CATEGORIES),
          /** When the problem began, RFC 3339 in UTC. */
          since: time,
          /** Set for a sync failure only. */
          failed_attempts: v.nullable(count),
        }),
        v.transform(camel),
      ),
    ),
  }),
  v.transform(camel),
);

/** Reads the status screen's data. */
export async function getStatus(
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<v.InferOutput<typeof StatusSchema>>> {
  return getJSON(fetch, "/api/status", StatusSchema);
}

const IntegrityStartedSchema = v.pipe(
  v.object({ integrity: IntegritySchema }),
  v.transform(({ integrity }) => integrity),
);

/**
 * Starts an integrity check, or reads the one that already runs. The request
 * has no body.
 */
export async function startIntegrityCheck(
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<IntegrityCheck>> {
  const reply = await sendJSON(fetch, "POST", "/api/integrity/check");
  if (reply.kind !== "answer") {
    return reply.kind === "timed_out" ? { kind: "unavailable" } : reply;
  }
  return reply.status === 202 || reply.status === 200
    ? parseValue(IntegrityStartedSchema, reply.body)
    : { kind: "unavailable" };
}
