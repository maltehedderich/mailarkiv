import { afterEach, expect, test, vi } from "vitest";

import { loadMessage } from "./load";

// The sheet stops a read it no longer needs, so the server stops reading for
// it too.

afterEach(() => {
  vi.unstubAllGlobals();
});

/** A server that never answers. Each request's signal is kept. */
function silentServer(): AbortSignal[] {
  const signals: AbortSignal[] = [];
  vi.stubGlobal("fetch", (_input: RequestInfo | URL, init?: RequestInit) => {
    const signal = init?.signal;
    if (signal == null) throw new Error("a request without a signal");
    signals.push(signal);
    return new Promise((_resolve, reject) => {
      if (signal.aborted) reject(signal.reason);
      signal.addEventListener("abort", () => reject(signal.reason));
    });
  });
  return signals;
}

test("a stopped read stops its requests and ends as unavailable", async () => {
  const signals = silentServer();
  const stop = new AbortController();

  const read = loadMessage("17", stop.signal);
  expect(signals).toHaveLength(1);
  expect(signals[0]!.aborted).toBe(false);
  stop.abort();

  expect(await read).toMatchObject({
    kind: "loaded",
    message: { id: "17", content: { kind: "unavailable" }, original: null },
  });
  expect(signals.length).toBeGreaterThan(0);
  for (const signal of signals) expect(signal.aborted).toBe(true);
});
