import * as v from "valibot";

import { MessageSchema } from "#lib/api.js";

// Unrecognized responses are Unconfirmed: the file may already be stored, and
// importing it again is safe.

const REFUSED_REASONS = ["empty", "no_mail_header", "too_large"] as const;

export type RefusedReason = (typeof REFUSED_REASONS)[number];

/** Capture failures use the server's names. */
const CAPTURE_FAILURES = [
  "storage_full",
  "storage_write_failed",
  "catalog_write_failed",
] as const;

type CaptureFailure = (typeof CAPTURE_FAILURES)[number];

/**
 * Why the file isn't archived: a capture failure MailArkiv reported, a record
 * the access log couldn't take, a marked 403 from MailArkiv, or a proxy's
 * upload limit.
 */
export type FailedReason =
  CaptureFailure | "access_not_recorded" | "refused_by_server" | "proxy_limit";

/** The body MailArkiv sends with an import's outcome. */
const OutcomeSchema = v.variant("outcome", [
  v.object({
    outcome: v.picklist(["archived", "already_archived", "restored"]),
    message: MessageSchema,
  }),
  v.object({
    outcome: v.literal("refused"),
    reason: v.picklist(REFUSED_REASONS),
  }),
  v.object({
    outcome: v.literal("failed"),
    reason: v.picklist(CAPTURE_FAILURES),
  }),
]);

export type ImportResult =
  | v.InferOutput<typeof OutcomeSchema>
  | {
      outcome: "failed";
      reason: "access_not_recorded" | "refused_by_server" | "proxy_limit";
    }
  | { outcome: "unconfirmed" };

const NotRecordedSchema = v.object({ error: v.literal("access_not_recorded") });

/**
 * A marked 401: the session ended before the upload was accepted. The page
 * opens sign-in with the session-ended message instead of showing an outcome.
 */
export type Classified = ImportResult | { outcome: "session_ended" };

/** What the browser got back for an upload. */
export type ImportResponse =
  | { kind: "response"; status: number; marked: boolean; body: string }
  | { kind: "network_error" }
  | { kind: "aborted" }
  | { kind: "timeout" };

const UNCONFIRMED: ImportResult = { outcome: "unconfirmed" };

// Accept an outcome only with its matching HTTP status.
const STORED = {
  archived: 201,
  already_archived: 200,
  restored: 200,
} as const;

const REFUSED: Record<RefusedReason, number> = {
  empty: 422,
  no_mail_header: 422,
  too_large: 413,
};

const FAILED: Record<CaptureFailure, number> = {
  storage_full: 507,
  storage_write_failed: 500,
  catalog_write_failed: 500,
};

export function classify(response: ImportResponse): Classified {
  if (response.kind !== "response") return UNCONFIRMED;
  if (!response.marked) {
    return response.status === 413
      ? { outcome: "failed", reason: "proxy_limit" }
      : UNCONFIRMED;
  }
  if (response.status === 401) return { outcome: "session_ended" };
  if (response.status === 403) {
    return { outcome: "failed", reason: "refused_by_server" };
  }

  let body: unknown;
  try {
    body = JSON.parse(response.body);
  } catch {
    return UNCONFIRMED;
  }
  if (response.status === 503 && v.is(NotRecordedSchema, body)) {
    return { outcome: "failed", reason: "access_not_recorded" };
  }
  const parsed = v.safeParse(OutcomeSchema, body);
  if (!parsed.success) return UNCONFIRMED;
  const result = parsed.output;
  const status =
    result.outcome === "refused"
      ? REFUSED[result.reason]
      : result.outcome === "failed"
        ? FAILED[result.reason]
        : STORED[result.outcome];
  return status === response.status ? result : UNCONFIRMED;
}
