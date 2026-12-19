import { afterEach, expect, test, vi } from "vitest";

import { refreshAll } from "$app/navigation";

import { MARKER, type Fetch } from "./api";
import {
  DELETION_REFUSED,
  followOperation,
  forgetOperation,
  problems,
  startDeletion,
  startOperation,
} from "./problems.svelte";
import { LIST_SCOPE, selection } from "./selection/selection.svelte";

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

const KEY = "mailarkiv:problem-operation";

function stubStorage(): Map<string, string> {
  const storage = new Map<string, string>();
  vi.stubGlobal("sessionStorage", {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
  });
  return storage;
}

function snapshot(id: string | undefined, done: number) {
  return {
    id,
    action: "delete",
    total: 1,
    done,
    remaining: 0,
    original: 0,
    worker: 0,
    removed_ids: [8],
  };
}

const marked = (status: number) => ({ status, headers: { [MARKER]: "1" } });

test("a sheet deletion saves its key first and reconciles the removed message at acceptance", async () => {
  vi.useFakeTimers();
  const posted: unknown[] = [];
  class Channel {
    onmessage = null;
    postMessage(data: unknown) {
      posted.push(data);
    }
    close() {}
  }
  vi.stubGlobal("BroadcastChannel", Channel);
  const storage = stubStorage();
  selection.show(LIST_SCOPE);
  selection.toggle(8, 10);
  expect(selection.has(8)).toBe(true);
  const sent: string[] = [];
  const fetch = vi.fn<Fetch>(async (input, init) => {
    // The key is stored before the request leaves.
    sent.push(storage.get(KEY) ?? "");
    expect(JSON.parse(String(init?.body))).toEqual({
      request_id: storage.get(KEY),
    });
    return Response.json(snapshot(storage.get(KEY), 0), marked(202));
  });
  vi.stubGlobal("fetch", fetch);
  const stop = followOperation(vi.fn());

  expect(await startDeletion(8)).toEqual({ kind: "accepted" });
  expect(fetch).toHaveBeenCalledWith(
    "/api/messages/8/delete",
    expect.objectContaining({ method: "POST" }),
  );
  expect(sent[0]).toMatch(/^[0-9a-f]{32}$/);
  expect(problems.deleted).toEqual([8]);
  expect(problems.busy).toBe(true);
  expect(selection.has(8)).toBe(false);
  expect(refreshAll).toHaveBeenCalled();
  expect(posted).toEqual([{ removed: [8], action: "delete" }]);
  stop();
});

test("an uncertain answer follows the same key without a second deletion", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  const storage = stubStorage();
  const fetch = vi.fn<Fetch>(async (_input, init) =>
    init?.method === "POST"
      ? Response.json({ error: "internal_error" }, marked(500))
      : Response.json(snapshot(storage.get(KEY), 1), marked(200)),
  );
  vi.stubGlobal("fetch", fetch);
  const stop = followOperation(vi.fn());

  expect(await startDeletion(8)).toEqual({ kind: "unknown" });
  const key = storage.get(KEY);
  expect(problems.busy).toBe(true);
  await vi.advanceTimersByTimeAsync(10_000);
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(fetch).toHaveBeenLastCalledWith(
    "/api/operations/" + key,
    expect.objectContaining({ method: "GET" }),
  );
  expect(problems.deleted).toEqual([8]);
  expect(problems.busy).toBe(false);
  stop();
});

test.each([
  ["busy", 409, { error: "selection_busy" }],
  ["rolled_back", 500, { error: "catalog_write_failed" }],
] as const)(
  "a marked %s refusal ends the operation",
  async (kind, status, body) => {
    vi.useFakeTimers();
    vi.stubGlobal("BroadcastChannel", undefined);
    const storage = stubStorage();
    const fetch = vi.fn<Fetch>(async () => Response.json(body, marked(status)));
    vi.stubGlobal("fetch", fetch);
    const stop = followOperation(vi.fn());

    expect(await startDeletion(8)).toEqual({
      kind: "refused",
      reason: DELETION_REFUSED[kind],
    });
    expect(storage.has(KEY)).toBe(false);
    expect(problems.busy).toBe(false);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(fetch).toHaveBeenCalledTimes(1);
    stop();
  },
);

test("a second deletion waits for the tab's running operation", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  const storage = stubStorage();
  const fetch = vi.fn<Fetch>(async () =>
    Response.json(snapshot(storage.get(KEY), 0), marked(202)),
  );
  vi.stubGlobal("fetch", fetch);
  const stop = followOperation(vi.fn());

  await startDeletion(8);
  expect(await startDeletion(9)).toEqual({
    kind: "refused",
    reason: DELETION_REFUSED.occupied,
  });
  expect(fetch).toHaveBeenCalledTimes(1);
  stop();
});
