import { afterEach, expect, test, vi } from "vitest";

import { MARKER, type Fetch } from "./api";
import {
  followOperation,
  forgetOperation,
  problems,
  startOperation,
} from "./problems.svelte";

vi.mock("$app/navigation", () => ({ refreshAll: vi.fn() }));

afterEach(() => {
  forgetOperation();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

test.each(["retry", "delete"] as const)(
  "resumes %s after reload with only a GET for the saved key",
  async (action) => {
    vi.useFakeTimers();
    vi.stubGlobal("BroadcastChannel", undefined);
    const storage = new Map<string, string>();
    vi.stubGlobal("sessionStorage", {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => storage.set(key, value),
      removeItem: (key: string) => storage.delete(key),
    });
    const key = "mailarkiv:problem-operation";
    const fetch = vi.fn<Fetch>(async (_, init) => {
      const starting = init?.method === "POST";
      return Response.json(
        {
          id: storage.get(key),
          action,
          total: 1,
          done: starting ? 0 : 1,
          remaining: 0,
          original: 0,
          worker: 0,
          removed_ids: starting && action === "retry" ? [] : [8],
        },
        { status: starting ? 202 : 200, headers: { [MARKER]: "1" } },
      );
    });
    vi.stubGlobal("fetch", fetch);

    const unload = followOperation(vi.fn());
    await startOperation(action, [8]);
    const id = storage.get(key);
    expect(id).toBeTruthy();
    expect(problems.busy).toBe(true);
    unload();

    const stop = followOperation(vi.fn());
    await vi.advanceTimersByTimeAsync(0);
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(fetch).toHaveBeenNthCalledWith(
      2,
      "/api/operations/" + id,
      expect.objectContaining({ method: "GET" }),
    );
    expect(problems.busy).toBe(false);
    stop();
  },
);
