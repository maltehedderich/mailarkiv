// Shared HTTP transport for the server's JSON API. Handles timeouts, response
// markers, unused body disposal, authenticated 401 normalization, and network
// errors in one place.

import * as v from "valibot";

import { awaitAnswer, noteInterruption } from "#lib/interrupted.js";

/**
 * Default timeout for API calls other than uploads, views, mail sign-ins, and
 * edits of a mail server.
 */
export const TIMEOUT_MS = 30_000;

/** The server sets this on every answer, so a proxy's answer is told apart. */
export const MARKER = "MailArkiv-Response";

export type Fetch = (
  input: RequestInfo | URL,
  init?: RequestInit,
) => Promise<Response>;

export type Method = "GET" | "POST" | "PATCH" | "DELETE";

export type ApiResult<T> =
  | { kind: "ok"; value: T }
  | { kind: "session_ended" }
  | { kind: "unavailable" };

type TransportFailure =
  { kind: "session_ended" } | { kind: "unavailable" } | { kind: "timed_out" };

type RawReply = { kind: "response"; response: Response } | TransportFailure;

/** A redirect, which only something in front of MailArkiv answers with. */
type Redirected = { kind: "redirected" };

type StatusReply = { kind: "status"; status: number } | TransportFailure;

/** A marked answer with its JSON body, or why there was none to read. */
export type JSONReply =
  { kind: "answer"; status: number; body: unknown } | TransportFailure;

interface RequestOptions {
  body?: object;
  timeoutMs?: number;
  /**
   * When true (default), a marked 401 returns `session_ended` and disposes the
   * body. Sign-in sets this to false because a marked 401 means wrong
   * credentials there, and so does its page, because that 401 says how to sign
   * in.
   */
  authenticated?: boolean;
}

/** Reports a redirect as `redirected`, where fetch would follow it. */
interface UnfollowedOptions extends RequestOptions {
  redirect: "manual";
}

export function isMarked(response: Response): boolean {
  return response.headers.get(MARKER) === "1";
}

/**
 * Reads a body the caller has no use for. A body left unread keeps the
 * request open, and the browser can't reuse its connection.
 */
export async function discard(response: Response): Promise<void> {
  try {
    await response.arrayBuffer();
  } catch {
    // The answer is already decided by the status and the marker.
  }
}

function isTimeout(error: unknown): boolean {
  return error instanceof DOMException && error.name === "TimeoutError";
}

/**
 * Sends one API request with a timeout, rejects unmarked responses after
 * disposing their bodies, and normalizes marked 401s on authenticated calls.
 */
export async function request(
  fetch: Fetch,
  method: Method,
  path: string,
  options: UnfollowedOptions,
): Promise<RawReply | Redirected>;
export async function request(
  fetch: Fetch,
  method: Method,
  path: string,
  options?: RequestOptions,
): Promise<RawReply>;
export async function request(
  fetch: Fetch,
  method: Method,
  path: string,
  {
    body,
    timeoutMs = TIMEOUT_MS,
    authenticated = true,
    redirect,
  }: RequestOptions & Partial<UnfollowedOptions> = {},
): Promise<RawReply | Redirected> {
  // What someone asked for, unlike a read, which the next page repeats.
  const asked = authenticated && method !== "GET";
  let response: Response;
  try {
    const sent = fetch(path, {
      method,
      ...(body === undefined
        ? {}
        : {
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(body),
          }),
      ...(redirect === undefined ? {} : { redirect }),
      signal: AbortSignal.timeout(timeoutMs),
    });
    response = await (asked ? awaitAnswer(sent) : sent);
  } catch (error) {
    return isTimeout(error) ? { kind: "timed_out" } : { kind: "unavailable" };
  }
  // The browser hides everything else about it, the marker included.
  if (response.type === "opaqueredirect") return { kind: "redirected" };
  if (!isMarked(response)) {
    await discard(response);
    return { kind: "unavailable" };
  }
  if (authenticated && response.status === 401) {
    if (asked) noteInterruption("unknown");
    await discard(response);
    return { kind: "session_ended" };
  }
  return { kind: "response", response };
}

/** Sends a request whose caller inspects only the HTTP status, disposing the body. */
export async function requestStatus(
  fetch: Fetch,
  method: Method,
  path: string,
  options: RequestOptions = {},
): Promise<StatusReply> {
  const reply = await request(fetch, method, path, options);
  if (reply.kind !== "response") return reply;
  await discard(reply.response);
  return { kind: "status", status: reply.response.status };
}

/**
 * Sends a request expecting a marked JSON reply (or 204 with a null body).
 * Distinguishes timeouts so long-running mail sign-ins can report them.
 */
export async function sendJSON(
  fetch: Fetch,
  method: Method,
  path: string,
  options: RequestOptions = {},
): Promise<JSONReply> {
  const reply = await request(fetch, method, path, options);
  return reply.kind === "response" ? readJSON(reply.response) : reply;
}

/** Reads a marked answer's JSON body, or null for a 204. */
export async function readJSON(response: Response): Promise<JSONReply> {
  if (response.status === 204) {
    await discard(response);
    return { kind: "answer", status: 204, body: null };
  }
  try {
    return {
      kind: "answer",
      status: response.status,
      body: await response.json(),
    };
  } catch (error) {
    // The timeout while the body arrived, or a body that isn't JSON.
    return isTimeout(error) ? { kind: "timed_out" } : { kind: "unavailable" };
  }
}

/** Sends a GET expecting a marked 200 JSON response that `schema` accepts. */
export async function getJSON<T>(
  fetch: Fetch,
  path: string,
  schema: v.GenericSchema<unknown, T>,
): Promise<ApiResult<T>> {
  const reply = await request(fetch, "GET", path);
  if (reply.kind !== "response") {
    return reply.kind === "session_ended" ? reply : { kind: "unavailable" };
  }
  const { response } = reply;
  if (response.status !== 200) {
    await discard(response);
    return { kind: "unavailable" };
  }
  try {
    const result = v.safeParse(schema, await response.json());
    return result.success
      ? { kind: "ok", value: result.output }
      : { kind: "unavailable" };
  } catch {
    return { kind: "unavailable" };
  }
}
