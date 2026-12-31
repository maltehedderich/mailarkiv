// Signing in and out, creating the first account, and the session's own state.

import * as v from "valibot";

import {
  getJSON,
  readJSON,
  request,
  requestStatus,
  sendJSON,
  type ApiResult,
  type Fetch,
} from "./http.js";
import {
  camel,
  count,
  parseOrNull,
  readError,
  refused,
  type Refused,
} from "./schema.js";

/**
 * How long the sign-in page waits to learn what it may offer. After that it
 * shows the password form, so a slow server doesn't leave an empty page.
 */
const OFFER_TIMEOUT_MS = 5_000;

/** An absolute web address, so a link to it can't run a script. */
const webAddress = v.pipe(
  v.string(),
  v.check((text) => {
    const url = URL.parse(text);
    return url?.protocol === "https:" || url?.protocol === "http:";
  }),
);

/** The ways to sign in that a server with an identity provider offers. */
const SignInOfferSchema = v.object({
  passwords: v.boolean(),
  /** Null while the provider can't be used. */
  provider: v.nullable(
    v.pipe(
      v.object({
        name: v.string(),
        start_url: webAddress,
        automatic: v.boolean(),
      }),
      v.transform(camel),
    ),
  ),
});

export type SignInOffer = v.InferOutput<typeof SignInOfferSchema>;

const SessionSchema = v.pipe(
  v.object({
    problem_count: count,
    /** Whole seconds the session had left when the server answered. */
    expires_in: count,
    /** Left out when no provider is connected. */
    sign_in: v.optional(SignInOfferSchema),
    /** Left out when the server keeps no access log. */
    access_log: v.optional(v.picklist(["open", "closed"])),
  }),
  v.transform(camel),
);

const NoSessionSchema = v.object({
  error: v.literal("no_session"),
  sign_in: v.optional(SignInOfferSchema),
  /** Left out unless the archive still waits for its first account. */
  setup: v.optional(v.picklist(["open", "code_required"])),
});

export type SessionInfo = v.InferOutput<typeof SessionSchema>;

/**
 * What the sign-in page learns from the server: whether there is a session,
 * and the ways to get one. `offer` is null when no provider is connected.
 */
export type SignInState =
  | { kind: "session"; offer: SignInOffer | null }
  | { kind: "no_session"; offer: SignInOffer | null }
  /** Nobody can sign in yet: the first account has to be created. */
  | { kind: "setup"; needsCode: boolean }
  /** A proxy in front of MailArkiv wants a sign-in of its own first. */
  | { kind: "redirected" }
  | { kind: "unavailable" };

export type SignInResult =
  | { kind: "ok" }
  | { kind: "invalid" }
  | { kind: "blocked" }
  /** The server takes no password, whatever the credentials. */
  | { kind: "passwords_off" }
  | { kind: "unavailable" };

const PasswordsOffSchema = v.object({
  error: v.literal("password_sign_in_off"),
});

type SignOutResult =
  { kind: "ok" } | { kind: "session_ended" } | { kind: "unavailable" };

export async function getSession(
  fetch: Fetch = globalThis.fetch,
): Promise<ApiResult<SessionInfo>> {
  return getJSON(fetch, "/api/session", SessionSchema);
}

/** Reads the session for the sign-in page, where having none is no failure. */
export async function getSignInState(
  fetch: Fetch = globalThis.fetch,
): Promise<SignInState> {
  // MailArkiv never redirects this address. Followed, the redirect would lead
  // to the proxy's own site and look like a network error.
  const answered = await request(fetch, "GET", "/api/session", {
    timeoutMs: OFFER_TIMEOUT_MS,
    authenticated: false,
    redirect: "manual",
  });
  if (answered.kind === "redirected") return answered;
  if (answered.kind !== "response") return { kind: "unavailable" };
  const reply = await readJSON(answered.response);
  if (reply.kind !== "answer") return { kind: "unavailable" };
  if (reply.status === 200) {
    const session = parseOrNull(SessionSchema, reply.body);
    if (session !== null) {
      return { kind: "session", offer: session.signIn ?? null };
    }
  }
  if (reply.status === 401) {
    const answer = parseOrNull(NoSessionSchema, reply.body);
    if (answer?.setup !== undefined) {
      return { kind: "setup", needsCode: answer.setup === "code_required" };
    }
    if (answer !== null) {
      return { kind: "no_session", offer: answer.sign_in ?? null };
    }
  }
  return { kind: "unavailable" };
}

export async function signIn(
  email: string,
  password: string,
  fetch: Fetch = globalThis.fetch,
): Promise<SignInResult> {
  const reply = await sendJSON(fetch, "POST", "/api/session", {
    body: { email, password },
    authenticated: false,
  });
  if (reply.kind !== "answer") return { kind: "unavailable" };
  switch (reply.status) {
    case 204:
      return { kind: "ok" };
    case 401:
      return { kind: "invalid" };
    case 403:
      // A request from another origin gets a 403 too.
      return parseOrNull(PasswordsOffSchema, reply.body) === null
        ? { kind: "unavailable" }
        : { kind: "passwords_off" };
    case 429:
      return { kind: "blocked" };
    default:
      return { kind: "unavailable" };
  }
}

const SetupErrorSchema = v.variant("error", [
  v.object({ error: v.literal("invalid_code") }),
  v.object({
    error: v.literal("invalid_fields"),
    fields: v.pipe(v.array(v.picklist(["email", "password"])), v.minLength(1)),
  }),
  v.object({ error: v.literal("setup_blocked") }),
  /** Someone created an account since the page opened. */
  v.object({ error: v.literal("setup_closed") }),
]);

const SETUP_ERROR_STATUS = {
  invalid_code: 401,
  invalid_fields: 400,
  setup_blocked: 429,
  setup_closed: 403,
};

export type SetupResult =
  | { kind: "ok" }
  | Refused<v.InferOutput<typeof SetupErrorSchema>>
  | { kind: "unavailable" };

/** Creates the archive's first account and signs it in. */
export async function setUp(
  { code, email, password }: { code: string; email: string; password: string },
  fetch: Fetch = globalThis.fetch,
): Promise<SetupResult> {
  const reply = await sendJSON(fetch, "POST", "/api/setup", {
    body: { code, email, password },
    authenticated: false,
  });
  if (reply.kind !== "answer") return { kind: "unavailable" };
  if (reply.status === 204) return { kind: "ok" };
  const error = readError(
    SetupErrorSchema,
    SETUP_ERROR_STATUS,
    reply.status,
    reply.body,
  );
  return error === null ? { kind: "unavailable" } : refused(error);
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
