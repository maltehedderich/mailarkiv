import * as v from "valibot";
import { describe, expect, test, vi } from "vitest";

import {
  getJSON,
  isMarked,
  MARKER,
  request,
  requestStatus,
  sendJSON,
  TIMEOUT_MS,
  type Fetch,
} from "./http";
import { redirecting } from "./testing";

interface Call {
  url: string;
  init: RequestInit | undefined;
}

function answer(
  status: number,
  body: unknown,
  { marked = true } = {},
): { fetch: Fetch; calls: Call[]; responses: Response[] } {
  const calls: Call[] = [];
  const responses: Response[] = [];
  const fetch: Fetch = async (input, init) => {
    calls.push({ url: String(input), init });
    const headers = new Headers({ "Content-Type": "application/json" });
    if (marked) headers.set(MARKER, "1");
    const text =
      body === undefined
        ? null
        : typeof body === "string"
          ? body
          : JSON.stringify(body);
    const response = new Response(text, { status, headers });
    responses.push(response);
    return response;
  };
  return { fetch, calls, responses };
}

function failing(error: unknown): Fetch {
  return async () => {
    throw error;
  };
}

function unreadableBody(status: number, marked: boolean): Fetch {
  return async () => {
    const stream = new ReadableStream({
      start(controller) {
        controller.error(new TypeError("stream failed"));
      },
    });
    return new Response(stream, {
      status,
      headers: marked ? { [MARKER]: "1" } : {},
    });
  };
}

const networkError = new TypeError("Failed to fetch");
const timeout = new DOMException("The operation timed out.", "TimeoutError");

describe("isMarked", () => {
  test("requires the MailArkiv-Response header to equal 1", () => {
    expect(isMarked(new Response(null, { headers: { [MARKER]: "1" } }))).toBe(
      true,
    );
    expect(isMarked(new Response(null, { headers: { [MARKER]: "0" } }))).toBe(
      false,
    );
    expect(isMarked(new Response(null))).toBe(false);
  });
});

describe("request", () => {
  test("passes method, JSON body, and configured timeout signal", async () => {
    const spy = vi.spyOn(AbortSignal, "timeout");
    try {
      const { fetch, calls } = answer(200, { ok: true });
      const reply = await request(fetch, "POST", "/api/example", {
        body: { a: 1 },
        timeoutMs: 12_345,
      });
      expect(reply.kind).toBe("response");
      expect(calls[0].url).toBe("/api/example");
      expect(calls[0].init?.method).toBe("POST");
      expect(calls[0].init?.headers).toEqual({
        "Content-Type": "application/json",
      });
      expect(calls[0].init?.body).toBe('{"a":1}');
      expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
      expect(spy).toHaveBeenCalledWith(12_345);
    } finally {
      spy.mockRestore();
    }
  });

  test("uses default timeout and omits Content-Type when there is no body", async () => {
    const spy = vi.spyOn(AbortSignal, "timeout");
    try {
      const { fetch, calls } = answer(200, { ok: true });
      await request(fetch, "GET", "/api/example");
      expect(calls[0].init?.method).toBe("GET");
      expect(calls[0].init?.headers).toBeUndefined();
      expect(calls[0].init?.body).toBeUndefined();
      expect(spy).toHaveBeenCalledWith(TIMEOUT_MS);
    } finally {
      spy.mockRestore();
    }
  });

  test("rejects unmarked responses as unavailable and disposes their bodies", async () => {
    for (const status of [200, 204, 401, 502]) {
      const { fetch, responses } = answer(
        status,
        status === 204 ? undefined : "proxy body",
        { marked: false },
      );
      expect(await request(fetch, "GET", "/api/example")).toEqual({
        kind: "unavailable",
      });
      if (status !== 204) expect(responses[0].bodyUsed).toBe(true);
    }
  });

  test("normalizes marked 401 to session_ended on authenticated calls and disposes the body", async () => {
    const { fetch, responses } = answer(401, { error: "no_session" });
    expect(await request(fetch, "GET", "/api/example")).toEqual({
      kind: "session_ended",
    });
    expect(responses[0].bodyUsed).toBe(true);
  });

  test("preserves marked 401 on unauthenticated calls so sign-in can map it", async () => {
    const { fetch } = answer(401, { error: "invalid_credentials" });
    const reply = await request(fetch, "POST", "/api/session", {
      authenticated: false,
    });
    expect(reply.kind).toBe("response");
    if (reply.kind === "response") {
      expect(reply.response.status).toBe(401);
    }
  });

  test("still reports unmarked 401 as unavailable on unauthenticated calls", async () => {
    const { fetch, responses } = answer(
      401,
      { error: "proxy_auth" },
      { marked: false },
    );
    expect(
      await request(fetch, "POST", "/api/session", { authenticated: false }),
    ).toEqual({ kind: "unavailable" });
    expect(responses[0].bodyUsed).toBe(true);
  });

  test("distinguishes timeout from other network errors", async () => {
    expect(await request(failing(timeout), "GET", "/api/example")).toEqual({
      kind: "timed_out",
    });
    expect(await request(failing(networkError), "GET", "/api/example")).toEqual(
      { kind: "unavailable" },
    );
  });

  test("reports a redirect only to a caller that asks for it", async () => {
    const { fetch, calls } = redirecting();
    expect(
      await request(fetch, "GET", "/api/example", { redirect: "manual" }),
    ).toEqual({ kind: "redirected" });
    expect(await request(fetch, "GET", "/api/example")).toEqual({
      kind: "unavailable",
    });
    expect(calls.map(({ init }) => init?.redirect)).toEqual([
      "manual",
      undefined,
    ]);
  });

  test("ignores errors while disposing unused bodies", async () => {
    expect(
      await request(unreadableBody(502, false), "GET", "/api/example"),
    ).toEqual({ kind: "unavailable" });
    expect(
      await request(unreadableBody(401, true), "GET", "/api/example"),
    ).toEqual({ kind: "session_ended" });
  });
});

describe("requestStatus", () => {
  test("returns the status of a marked response and disposes its body", async () => {
    const { fetch, responses } = answer(200, { ignored: true });
    expect(await requestStatus(fetch, "DELETE", "/api/session")).toEqual({
      kind: "status",
      status: 200,
    });
    expect(responses[0].bodyUsed).toBe(true);
  });

  test("propagates session_ended, timed_out, and unavailable", async () => {
    expect(
      await requestStatus(
        answer(401, { error: "no_session" }).fetch,
        "DELETE",
        "/api/session",
      ),
    ).toEqual({ kind: "session_ended" });
    expect(
      await requestStatus(failing(timeout), "DELETE", "/api/session"),
    ).toEqual({ kind: "timed_out" });
    expect(
      await requestStatus(failing(networkError), "DELETE", "/api/session"),
    ).toEqual({ kind: "unavailable" });
  });
});

describe("getJSON", () => {
  const schema = v.object({ ok: v.number() });

  test("returns the parsed value for a marked 200 JSON body", async () => {
    const { fetch } = answer(200, { ok: 1 });
    expect(await getJSON(fetch, "/api/example", schema)).toEqual({
      kind: "ok",
      value: { ok: 1 },
    });
  });

  test("disposes the body and returns unavailable for non-200 marked answers", async () => {
    const { fetch, responses } = answer(500, { error: "internal" });
    expect(await getJSON(fetch, "/api/example", schema)).toEqual({
      kind: "unavailable",
    });
    expect(responses[0].bodyUsed).toBe(true);
  });

  test("returns session_ended for a marked 401", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await getJSON(fetch, "/api/example", schema)).toEqual({
      kind: "session_ended",
    });
  });

  test.each([
    ["unmarked 200", answer(200, { ok: 1 }, { marked: false }).fetch],
    ["unmarked 401", answer(401, { error: "no" }, { marked: false }).fetch],
    ["invalid JSON", answer(200, "{").fetch],
    ["rejected by the schema", answer(200, { wrong: true }).fetch],
    ["network error", failing(networkError)],
    ["timeout", failing(timeout)],
  ])("maps %s to unavailable", async (_label, fetch) => {
    expect(await getJSON(fetch, "/api/example", schema)).toEqual({
      kind: "unavailable",
    });
  });
});

describe("sendJSON", () => {
  test("returns parsed JSON for marked non-204 responses", async () => {
    const { fetch } = answer(409, { error: "busy" });
    expect(await sendJSON(fetch, "POST", "/api/example")).toEqual({
      kind: "answer",
      status: 409,
      body: { error: "busy" },
    });
  });

  test("returns null body for marked 204 responses", async () => {
    const { fetch } = answer(204, undefined);
    expect(await sendJSON(fetch, "DELETE", "/api/example")).toEqual({
      kind: "answer",
      status: 204,
      body: null,
    });
  });

  test("maps TimeoutError during body reading to timed_out", async () => {
    const fetch: Fetch = async () => {
      const response = new Response("{}", {
        status: 200,
        headers: { [MARKER]: "1" },
      });
      response.json = async () => {
        throw timeout;
      };
      return response;
    };
    expect(await sendJSON(fetch, "POST", "/api/example")).toEqual({
      kind: "timed_out",
    });
  });

  test("maps invalid JSON body to unavailable", async () => {
    const { fetch } = answer(200, "{");
    expect(await sendJSON(fetch, "POST", "/api/example")).toEqual({
      kind: "unavailable",
    });
  });

  test("propagates session_ended, timed_out, and unavailable", async () => {
    expect(
      await sendJSON(
        answer(401, { error: "no_session" }).fetch,
        "POST",
        "/api/example",
      ),
    ).toEqual({ kind: "session_ended" });
    expect(await sendJSON(failing(timeout), "POST", "/api/example")).toEqual({
      kind: "timed_out",
    });
    expect(
      await sendJSON(failing(networkError), "POST", "/api/example"),
    ).toEqual({ kind: "unavailable" });
    expect(
      await sendJSON(
        answer(200, { ok: true }, { marked: false }).fetch,
        "POST",
        "/api/example",
      ),
    ).toEqual({ kind: "unavailable" });
  });
});
