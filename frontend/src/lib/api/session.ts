// Signing in and out, and the session's own state.

import * as v from "valibot";

import { getJSON, requestStatus, type ApiResult, type Fetch } from "./http.js";
import { camel, count } from "./schema.js";

const SessionSchema = v.pipe(
  v.object({
    problem_count: count,
    /** Whole seconds the session had left when the server answered. */
    expires_in: count,
  }),
  v.transform(camel),
);

export type SessionInfo = v.InferOutput<typeof SessionSchema>;

export type SignInResult =
  | { kind: "ok" }
  | { kind: "invalid" }
  | { kind: "blocked" }
  | { kind: "unavailable" };

type SignOutResult =
  { kind: "ok" } | { kind: "session_ended" } | { kind: "unavailable" };

export async function getSession(
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<SessionInfo>> {
  return getJSON(fetch, "/api/session", SessionSchema);
}

export async function signIn(
  email: string,
  password: string,
  fetch: Fetch = globalThis.fetch,
): Promise<SignInResult> {
  const reply = await requestStatus(fetch, "POST", "/api/session", {
    body: { email, password },
    authenticated: false,
  });
  if (reply.kind !== "status") return { kind: "unavailable" };
  switch (reply.status) {
    case 204:
      return { kind: "ok" };
    case 401:
      return { kind: "invalid" };
    case 429:
      return { kind: "blocked" };
    default:
      return { kind: "unavailable" };
  }
}

/**
 * Ends the session. A marked 401 means it had already ended, so the browser is
 * signed out either way. Anything else that isn't a marked 204 leaves the
 * administrator signed in, and the screen says so.
 */
export async function signOut(
  fetch: Fetch = globalThis.fetch,
): Promise<SignOutResult> {
  const reply = await requestStatus(fetch, "DELETE", "/api/session");
  if (reply.kind === "session_ended") return reply;
  if (reply.kind !== "status") return { kind: "unavailable" };
  return reply.status === 204 ? { kind: "ok" } : { kind: "unavailable" };
}
