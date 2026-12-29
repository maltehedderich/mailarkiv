// Answers the API's tests give in place of the server's. Shared HTTP
// transport failures are tested in http.test.ts with their own fakes.

import { MARKER, type Fetch } from "./http.js";

export const HASH =
  "ea9449bf2f2e4ba3d3c4f3d61a1f6b8e0c3e5f8b0a9d2c7e6f5a4b3c2d1e0f9a";

export interface Call {
  url: string;
  init: RequestInit | undefined;
}

/** A fetch that answers every call with `status` and `body`, keeping the calls. */
export function answer(
  status: number,
  body: unknown,
  { marked = true } = {},
): { fetch: Fetch; calls: Call[] } {
  const calls: Call[] = [];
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
    return new Response(text, { status, headers });
  };
  return { fetch, calls };
}

/** A fetch that fails with `error` before any answer. */
export function failing(error: unknown): Fetch {
  return async () => {
    throw error;
  };
}

/**
 * A fetch answered by a proxy's redirect. With `redirect: "manual"`, a browser
 * gives the page an answer that says nothing but that. Node has no way to make
 * one.
 */
export function redirecting(): { fetch: Fetch; calls: Call[] } {
  const calls: Call[] = [];
  const fetch: Fetch = async (input, init) => {
    calls.push({ url: String(input), init });
    if (init?.redirect !== "manual") throw networkError;
    return Object.defineProperties(new Response(null), {
      type: { value: "opaqueredirect" },
      status: { value: 0 },
      ok: { value: false },
    });
  };
  return { fetch, calls };
}

export const networkError = new TypeError("Failed to fetch");

export const timeout = new DOMException(
  "The operation timed out.",
  "TimeoutError",
);
