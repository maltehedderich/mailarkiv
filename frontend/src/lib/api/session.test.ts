import { describe, expect, test, vi } from "vitest";

import { getSession, getSignInState, setUp, signIn, signOut } from "./session";
import { answer, failing, networkError, redirecting, timeout } from "./testing";

const START = "https://archive.example.test/api/oidc/start";

/** What a server with a provider adds to its answer, as JSON. */
const wireOffer = (startUrl: unknown = START) => ({
  passwords: false,
  provider: { name: "Example ID", start_url: startUrl, automatic: true },
});

const offer = {
  passwords: false,
  provider: { name: "Example ID", startUrl: START, automatic: true },
};

describe("getSession", () => {
  test("reads the problem count and the time left", async () => {
    const { fetch, calls } = answer(200, {
      problem_count: 2,
      expires_in: 39599,
    });
    expect(await getSession(fetch)).toEqual({
      kind: "ok",
      value: { problemCount: 2, expiresIn: 39599 },
    });
    expect(calls[0].url).toBe("/api/session");
  });

  test.each([
    [
      "a count as text",
      answer(200, { problem_count: "0", expires_in: 60 }).fetch,
    ],
    ["no count", answer(200, { expires_in: 60 }).fetch],
    ["no time left", answer(200, { problem_count: 0 }).fetch],
    [
      "a negative time left",
      answer(200, { problem_count: 0, expires_in: -1 }).fetch,
    ],
    [
      "a fractional time left",
      answer(200, { problem_count: 0, expires_in: 1.5 }).fetch,
    ],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await getSession(fetch)).toEqual({ kind: "unavailable" });
  });

  test("carries what the sign-in page offers", async () => {
    const { fetch } = answer(200, {
      problem_count: 0,
      expires_in: 60,
      sign_in: wireOffer(),
    });
    expect(await getSession(fetch)).toEqual({
      kind: "ok",
      value: { problemCount: 0, expiresIn: 60, signIn: offer },
    });
  });

  test.each(["open", "closed"])(
    "says that the access log is %s",
    async (state) => {
      const { fetch } = answer(200, {
        problem_count: 0,
        expires_in: 60,
        access_log: state,
      });
      expect(await getSession(fetch)).toEqual({
        kind: "ok",
        value: { problemCount: 0, expiresIn: 60, accessLog: state },
      });
    },
  );
});

describe("getSignInState", () => {
  const session = { problem_count: 0, expires_in: 60 };
  const none = { error: "no_session" };

  test.each([
    ["a session", 200, session, { kind: "session", offer: null }],
    [
      "a session and an offer",
      200,
      { ...session, sign_in: wireOffer() },
      { kind: "session", offer },
    ],
    ["no session", 401, none, { kind: "no_session", offer: null }],
    [
      "no session and an offer",
      401,
      { ...none, sign_in: wireOffer() },
      { kind: "no_session", offer },
    ],
    [
      "a provider that can't be used",
      401,
      { ...none, sign_in: { passwords: true, provider: null } },
      { kind: "no_session", offer: { passwords: true, provider: null } },
    ],
    [
      "an archive without an account",
      401,
      { ...none, setup: "open" },
      { kind: "setup", needsCode: false },
    ],
    [
      "an archive that asks for a setup code, beside an offer",
      401,
      { ...none, sign_in: wireOffer(), setup: "code_required" },
      { kind: "setup", needsCode: true },
    ],
  ])("tells %s", async (_name, status, body, want) => {
    const { fetch, calls } = answer(status, body);
    expect(await getSignInState(fetch)).toEqual(want);
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/session");
    expect(calls[0].init?.method).toBe("GET");
  });

  test("tells a proxy's redirect from a server that can't be reached", async () => {
    const { fetch, calls } = redirecting();
    expect(await getSignInState(fetch)).toEqual({ kind: "redirected" });
    expect(calls).toHaveLength(1);
  });

  // The page then shows the password form alone. A malformed offer mustn't
  // read as a server without a provider, or the page would claim to know.
  test.each([
    ["an unmarked 401", answer(401, none, { marked: false }).fetch],
    ["a marked 500", answer(500, { error: "internal_error" }).fetch],
    ["another error with 401", answer(401, { error: "cross_origin" }).fetch],
    ["a session's body with 401", answer(401, session).fetch],
    ["a 200 without a session", answer(200, none).fetch],
    ["a body that isn't JSON", answer(401, "<html>").fetch],
    ["a network error", failing(networkError)],
    ["a timeout", failing(timeout)],
    [
      "an offer without passwords",
      answer(401, { ...none, sign_in: { provider: null } }).fetch,
    ],
    [
      "an offer without a provider",
      answer(401, { ...none, sign_in: { passwords: true } }).fetch,
    ],
    [
      "an offer without a name",
      answer(401, {
        ...none,
        sign_in: {
          passwords: true,
          provider: { start_url: START, automatic: false },
        },
      }).fetch,
    ],
    ["an unknown setup state", answer(401, { ...none, setup: "x" }).fetch],
    ["an offer that is null", answer(401, { ...none, sign_in: null }).fetch],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await getSignInState(fetch)).toEqual({ kind: "unavailable" });
  });

  // The page links to this address.
  test.each([
    "/api/oidc/start",
    "//archive.example.test/api/oidc/start",
    "javascript:alert(1)",
    "data:text/html,start",
    "",
    7,
  ])("a start address of %j is unavailable", async (startUrl) => {
    const { fetch } = answer(401, { ...none, sign_in: wireOffer(startUrl) });
    expect(await getSignInState(fetch)).toEqual({ kind: "unavailable" });
  });

  test("gives up after 5 seconds", async () => {
    const timeouts = vi.spyOn(AbortSignal, "timeout");
    const { fetch, calls } = answer(401, none);
    await getSignInState(fetch);
    expect(timeouts).toHaveBeenCalledExactlyOnceWith(5_000);
    expect(calls[0].init?.signal).toBe(timeouts.mock.results[0].value);
    timeouts.mockRestore();
  });
});

describe("signIn", () => {
  test("sends the credentials as JSON and succeeds on a marked 204", async () => {
    const { fetch, calls } = answer(204, undefined);
    expect(
      await signIn("admin@example.test", "correct horse battery", fetch),
    ).toEqual({ kind: "ok" });
    expect(calls[0].url).toBe("/api/session");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      email: "admin@example.test",
      password: "correct horse battery",
    });
  });

  test("a marked 401 means wrong credentials", async () => {
    const { fetch } = answer(401, { error: "invalid_credentials" });
    expect(await signIn("a@example.test", "x", fetch)).toEqual({
      kind: "invalid",
    });
  });

  test("a marked 429 means blocked", async () => {
    const { fetch } = answer(429, { error: "sign_in_blocked" });
    expect(await signIn("a@example.test", "x", fetch)).toEqual({
      kind: "blocked",
    });
  });

  test("a marked 403 can mean that passwords are off", async () => {
    const { fetch } = answer(403, { error: "password_sign_in_off" });
    expect(await signIn("a@example.test", "x", fetch)).toEqual({
      kind: "passwords_off",
    });
  });

  // A failure must never show the wrong-password message, or say that passwords
  // are off when a proxy or the origin is the problem.
  test.each([
    ["an unmarked 401", answer(401, "", { marked: false }).fetch],
    [
      "an unmarked 403",
      answer(403, { error: "password_sign_in_off" }, { marked: false }).fetch,
    ],
    ["a refused origin", answer(403, { error: "cross_origin" }).fetch],
    [
      "passwords off with another status",
      answer(500, { error: "password_sign_in_off" }).fetch,
    ],
    ["a marked 500", answer(500, { error: "internal_error" }).fetch],
    ["sign-in overload", answer(503, { error: "sign_in_unavailable" }).fetch],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await signIn("a@example.test", "x", fetch)).toEqual({
      kind: "unavailable",
    });
  });
});

describe("setUp", () => {
  const input = {
    code: "the code",
    email: "admin@example.test",
    password: "correct horse battery",
  };

  test("sends the account as JSON and succeeds on a marked 204", async () => {
    const { fetch, calls } = answer(204, undefined);
    expect(await setUp(input, fetch)).toEqual({ kind: "ok" });
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/setup");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual(input);
  });

  test.each([
    [401, { error: "invalid_code" }, { kind: "invalid_code" }],
    [429, { error: "setup_blocked" }, { kind: "setup_blocked" }],
    [403, { error: "setup_closed" }, { kind: "setup_closed" }],
    [
      400,
      { error: "invalid_fields", fields: ["email", "password"] },
      { kind: "invalid_fields", fields: ["email", "password"] },
    ],
  ])("reads a marked %i with %j", async (status, body, want) => {
    expect(await setUp(input, answer(status, body).fetch)).toEqual(want);
  });

  // None of these says whether the account exists now.
  test.each([
    ["an unmarked 204", answer(204, undefined, { marked: false }).fetch],
    ["a refusal from elsewhere", answer(403, { error: "cross_origin" }).fetch],
    [
      "a code with another status",
      answer(500, { error: "setup_closed" }).fetch,
    ],
    ["no field", answer(400, { error: "invalid_fields", fields: [] }).fetch],
    ["a busy server", answer(503, { error: "setup_unavailable" }).fetch],
    ["a network error", failing(networkError)],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await setUp(input, fetch)).toEqual({ kind: "unavailable" });
  });
});

describe("signOut", () => {
  test("sends DELETE and succeeds on a marked 204", async () => {
    const { fetch, calls } = answer(204, undefined);
    expect(await signOut(fetch)).toEqual({ kind: "ok" });
    expect(calls[0].url).toBe("/api/session");
    expect(calls[0].init?.method).toBe("DELETE");
  });

  // The session had already ended, so the browser is signed out either way.
  test("a marked 401 means the session ended", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await signOut(fetch)).toEqual({ kind: "session_ended" });
  });

  // The administrator is told they're still signed in.
  test.each([
    ["a marked 403", answer(403, { error: "cross_origin" }).fetch],
    ["a marked 500", answer(500, { error: "internal_error" }).fetch],
    ["a timeout", failing(timeout)],
  ])("%s is unavailable", async (_name, fetch) => {
    expect(await signOut(fetch)).toEqual({ kind: "unavailable" });
  });
});
