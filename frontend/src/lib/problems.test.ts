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
import { toastsIn } from "./toasts/store.svelte";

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
  ["stale", 409, { error: "stale_selection", removed_ids: [8] }],
  ["rolled_back", 500, { error: "catalog_write_failed" }],
  ["not_recorded", 503, { error: "access_not_recorded" }],
] as const)(
  "a marked %s refusal says Couldn't delete and ends the operation",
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
    expect(DELETION_REFUSED[kind]).toMatch(/^Couldn't delete\. \S/);
    // The refusal shows where it was asked for. No toast claims anything.
    expect(shownOperation()).toBeUndefined();
    expect(storage.has(KEY)).toBe(false);
    expect(problems.busy).toBe(false);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(fetch).toHaveBeenCalledTimes(1);
    stop();
  },
);

test("a retry that wasn't recorded says that nothing changed", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  const storage = stubStorage();
  const fetch = vi.fn<Fetch>(async () =>
    Response.json({ error: "access_not_recorded" }, marked(503)),
  );
  vi.stubGlobal("fetch", fetch);
  const stop = followOperation(vi.fn());

  expect(await startOperation("retry", [8, 9])).toMatch(
    /access log, so nothing changed\. Try again\./,
  );
  expect(shownOperation()).toBeUndefined();
  expect(storage.has(KEY)).toBe(false);
  await vi.advanceTimersByTimeAsync(10_000);
  expect(fetch).toHaveBeenCalledTimes(1);
  stop();
});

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
  expect(DELETION_REFUSED.occupied).toMatch(/^Couldn't delete\. \S/);
  expect(fetch).toHaveBeenCalledTimes(1);
  stop();
});

/** The tab's operation toast on the page, if one shows. */
function shownOperation() {
  const item = toastsIn("page").find(({ key }) => key === "operation");
  return item?.toast.kind === "operation" ? item.toast : undefined;
}

/** Every text of the operation toast, to check what it claims. */
function operationText(): string {
  const words = shownOperation()?.words;
  return [words?.word, words?.what, words?.next].join(" ");
}

/**
 * Answers the deletion's start and its reads from separate scripts, and
 * records each request. A script throws to stand for a request that failed.
 */
function serve(answers: {
  post: (key: string) => Response;
  get: (key: string) => Response;
}): { method: string; url: string; key: string }[] {
  const requests: { method: string; url: string; key: string }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn<Fetch>(async (input, init) => {
      const method = init?.method ?? "GET";
      const url = String(input);
      const key =
        method === "POST"
          ? (JSON.parse(String(init?.body)) as { request_id: string })
              .request_id
          : decodeURIComponent(url.slice(url.lastIndexOf("/") + 1));
      requests.push({ method, url, key });
      return method === "POST" ? answers.post(key) : answers.get(key);
    }),
  );
  return requests;
}

const networkError = () => {
  throw new TypeError("Failed to fetch");
};
const timeout = () => {
  throw new DOMException("The operation timed out.", "TimeoutError");
};

test("a deletion finished before its answer shows Deleted at once and reads nothing more", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  stubStorage();
  const requests = serve({
    post: (key) => Response.json(snapshot(key, 1), marked(202)),
    get: networkError,
  });
  const stop = followOperation(vi.fn());

  expect(await startDeletion(8)).toEqual({ kind: "accepted" });
  expect(shownOperation()).toMatchObject({
    running: false,
    words: {
      tone: "ok",
      word: "Deleted",
      what: "1 message permanently deleted.",
    },
  });
  expect(problems.busy).toBe(false);
  await vi.advanceTimersByTimeAsync(60_000);
  expect(requests).toHaveLength(1);
  stop();
});

test("a stalled deletion stays Deleting, points to Status, and reads only its key at a bounded rate", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  stubStorage();
  const requests = serve({
    post: (key) => Response.json(snapshot(key, 0), marked(202)),
    get: (key) => Response.json(snapshot(key, 0), marked(200)),
  });
  const stop = followOperation(vi.fn());

  expect(await startDeletion(8)).toEqual({ kind: "accepted" });
  expect(shownOperation()).toMatchObject({
    running: true,
    words: { tone: "neutral", word: "Deleting" },
  });
  await vi.advanceTimersByTimeAsync(60_000);

  expect(shownOperation()).toMatchObject({
    running: true,
    words: { word: "Deleting" },
  });
  expect(shownOperation()?.words.next).toMatch(
    /\bStatus\b.*\bsearch or storage\b/,
  );
  const [start, ...reads] = requests;
  expect(start.method).toBe("POST");
  expect(reads.length).toBeGreaterThan(0);
  // One read a second at most, each after the last was answered.
  expect(reads.length).toBeLessThanOrEqual(60);
  expect(reads.every(({ method }) => method === "GET")).toBe(true);
  expect(reads.every(({ url }) => url === "/api/operations/" + start.key)).toBe(
    true,
  );
  expect(problems.busy).toBe(true);
  stop();
});

// Each of these leaves the deletion's fate unknown, so the tab claims
// neither outcome and reads the key it saved before sending.
test.each([
  ["a network error", networkError],
  ["a timeout", timeout],
  ["a proxy error", () => new Response("Bad gateway", { status: 502 })],
  [
    "an acceptance without the marker",
    (key: string) => Response.json(snapshot(key, 0), { status: 202 }),
  ],
  [
    "a malformed snapshot",
    (key: string) => Response.json(snapshot(key, 2), marked(202)),
  ],
  [
    "an ambiguous server error",
    () => Response.json({ error: "internal_error" }, marked(500)),
  ],
  [
    "a rollback without the marker",
    () => Response.json({ error: "catalog_write_failed" }, { status: 500 }),
  ],
])(
  "%s in answer to the start follows the same key without a second deletion",
  async (_name, post) => {
    vi.useFakeTimers();
    vi.stubGlobal("BroadcastChannel", undefined);
    stubStorage();
    let reads = 0;
    const requests = serve({
      post,
      get: (key) =>
        Response.json(snapshot(key, reads++ < 1 ? 0 : 1), marked(200)),
    });
    const stop = followOperation(vi.fn());

    expect(await startDeletion(8)).toEqual({ kind: "unknown" });
    expect(shownOperation()?.running).toBe(true);
    expect(shownOperation()?.words.tone).toBe("warn");
    expect(operationText()).not.toMatch(/Delet|Couldn't/);
    expect(problems.busy).toBe(true);

    await vi.advanceTimersByTimeAsync(1_000);
    expect(shownOperation()?.words.word).toBe("Deleting");
    expect(problems.deleted).toEqual([8]);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(shownOperation()).toMatchObject({
      running: false,
      words: { word: "Deleted" },
    });

    const [start, ...rest] = requests;
    expect(start.method).toBe("POST");
    expect(rest).toEqual([
      {
        method: "GET",
        url: "/api/operations/" + start.key,
        key: start.key,
      },
      {
        method: "GET",
        url: "/api/operations/" + start.key,
        key: start.key,
      },
    ]);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(requests).toHaveLength(3);
    stop();
  },
);

// Acceptance is proven, so the toast keeps saying Deleting, and never
// Deleted, until a read proves the cleanup finished.
test.each([
  ["a network error", networkError],
  ["a timeout", timeout],
  ["a proxy error", () => new Response("Bad gateway", { status: 502 })],
  [
    "a 404 from a proxy",
    () => Response.json({ error: "unknown_operation" }, { status: 404 }),
  ],
  [
    "a snapshot without the marker",
    (key: string) => Response.json(snapshot(key, 1), { status: 200 }),
  ],
  [
    "a malformed snapshot",
    (key: string) => Response.json(snapshot(key, 2), marked(200)),
  ],
  [
    "a server error",
    () => Response.json({ error: "internal_error" }, marked(500)),
  ],
])(
  "%s while reading progress keeps Deleting and reads the same key again",
  async (_name, failure) => {
    vi.useFakeTimers();
    vi.stubGlobal("BroadcastChannel", undefined);
    stubStorage();
    let reads = 0;
    const requests = serve({
      post: (key) => Response.json(snapshot(key, 0), marked(202)),
      get: (key) =>
        reads++ < 3
          ? failure(key)
          : Response.json(snapshot(key, 1), marked(200)),
    });
    const stop = followOperation(vi.fn());

    expect(await startDeletion(8)).toEqual({ kind: "accepted" });
    await vi.advanceTimersByTimeAsync(1_000);
    expect(shownOperation()).toMatchObject({
      running: true,
      words: { word: "Deleting" },
    });
    expect(shownOperation()?.words.what).toMatch(/can't be reached/);
    expect(operationText()).not.toMatch(/Deleted|Couldn't/);

    await vi.advanceTimersByTimeAsync(30_000);
    expect(shownOperation()).toMatchObject({
      running: false,
      words: { word: "Deleted" },
    });
    const [start, ...rest] = requests;
    expect(rest).toHaveLength(4);
    expect(
      rest.every(({ method, key }) => method === "GET" && key === start.key),
    ).toBe(true);
    stop();
  },
);

test("an operation MailArkiv doesn't know asks for a refresh and review, and sends nothing more", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  const storage = stubStorage();
  selection.show(LIST_SCOPE);
  selection.clear();
  selection.toggle(8, 10);
  const requests = serve({
    post: networkError,
    get: () => Response.json({ error: "unknown_operation" }, marked(404)),
  });
  const stop = followOperation(vi.fn());

  expect(await startDeletion(8, "Erase me")).toEqual({ kind: "unknown" });
  await vi.advanceTimersByTimeAsync(60_000);

  expect(shownOperation()).toMatchObject({
    running: false,
    words: {
      tone: "warn",
      word: "Deletion not found",
      subject: "Erase me",
      what: "MailArkiv has no record of this deletion. The message may still be in the archive.",
      next: "Refresh the page and review the message before trying again.",
    },
  });
  expect(operationText()).not.toMatch(/Deleting|Deleted|Couldn't/);
  expect(requests.map(({ method }) => method)).toEqual(["POST", "GET"]);
  expect(storage.has(KEY)).toBe(false);
  expect(problems.busy).toBe(false);
  expect(selection.has(8)).toBe(true);
  stop();
});

test("an unknown operation from Processing problems keeps the wording for any operation", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  stubStorage();
  serve({
    post: networkError,
    get: () => Response.json({ error: "unknown_operation" }, marked(404)),
  });
  const stop = followOperation(vi.fn());

  await startOperation("delete", [8, 9]);
  await vi.advanceTimersByTimeAsync(60_000);

  expect(shownOperation()?.words).toEqual({
    tone: "warn",
    word: "Operation not found",
    what: "MailArkiv has no record of the last deletion or retry from this tab.",
    next: "Refresh the page and review the messages before trying again.",
  });
  stop();
});

test.each([
  ["a sheet deletion", () => startDeletion(8), "deletion"],
  [
    "a deletion of a selection",
    () => startOperation("delete", [8]),
    "deletion",
  ],
  ["a retry", () => startOperation("retry", [8]), "retry"],
] as const)(
  "an unconfirmed start of %s says what the tab started",
  async (_name, begin, noun) => {
    vi.useFakeTimers();
    vi.stubGlobal("BroadcastChannel", undefined);
    stubStorage();
    serve({ post: networkError, get: networkError });
    const stop = followOperation(vi.fn());

    await begin();
    expect(shownOperation()?.words).toEqual({
      tone: "warn",
      word: "Unconfirmed",
      what: `MailArkiv hasn't confirmed whether the ${noun} started. Checking again.`,
    });
    stop();
  },
);

test("after a reload, an unconfirmed operation could be either kind", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  const storage = stubStorage();
  storage.set(KEY, "0123456789abcdef0123456789abcdef");
  serve({ post: networkError, get: networkError });

  const stop = followOperation(vi.fn());
  await vi.advanceTimersByTimeAsync(0);
  expect(shownOperation()?.words.what).toBe(
    "MailArkiv hasn't confirmed whether the deletion or retry started. Checking again.",
  );
  stop();
});

test("a sheet deletion names its message while the tab holds the name, and never stores it", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  const storage = stubStorage();
  let reads = 0;
  serve({
    post: (key) => Response.json(snapshot(key, 0), marked(202)),
    get: (key) =>
      Response.json(snapshot(key, reads++ < 1 ? 0 : 1), marked(200)),
  });
  let stop = followOperation(vi.fn());

  // One message has no count of done and no bar.
  expect(await startDeletion(8, "Erase me")).toEqual({ kind: "accepted" });
  expect(shownOperation()?.words).toEqual({
    tone: "neutral",
    word: "Deleting",
    subject: "Erase me",
    next: "If this stops, check Status for search or storage failures.",
  });
  expect([...storage.values()].join(" ")).not.toContain("Erase me");

  // A reload keeps only the key, so the toast counts the message instead.
  stop();
  stop = followOperation(vi.fn());
  await vi.advanceTimersByTimeAsync(0);
  expect(shownOperation()?.words).toEqual({
    tone: "neutral",
    word: "Deleting",
    what: "1 message is being deleted.",
    next: "If this stops, check Status for search or storage failures.",
  });
  await vi.advanceTimersByTimeAsync(1_000);
  expect(shownOperation()?.words).toEqual({
    tone: "ok",
    word: "Deleted",
    what: "1 message permanently deleted.",
  });
  stop();
});

test("a finished sheet deletion names its message beside Deleted", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  stubStorage();
  serve({
    post: (key) => Response.json(snapshot(key, 1), marked(202)),
    get: networkError,
  });
  const stop = followOperation(vi.fn());

  expect(await startDeletion(8, "Erase me")).toEqual({ kind: "accepted" });
  expect(shownOperation()?.words).toEqual({
    tone: "ok",
    word: "Deleted",
    subject: "Erase me",
    what: "1 message permanently deleted.",
  });
  stop();
});

test("a selection's deletion keeps its count of done and its bar", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  stubStorage();
  serve({
    post: (key) =>
      Response.json(
        { ...snapshot(key, 1), total: 4, removed_ids: [8, 9, 10, 11] },
        marked(202),
      ),
    get: networkError,
  });
  const stop = followOperation(vi.fn());

  await startOperation("delete", [8, 9, 10, 11]);
  expect(shownOperation()?.words).toEqual({
    tone: "neutral",
    word: "Deleting",
    what: "1 of 4 complete.",
    next: "If this stops, check Status for search or storage failures.",
    fraction: 0.25,
  });
  stop();
});

test("an ended session hands over to sign-in at the start and while reading, and keeps the key", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  const storage = stubStorage();
  const noSession = () => Response.json({ error: "no_session" }, marked(401));
  let requests = serve({ post: noSession, get: noSession });
  const ended = vi.fn();
  let stop = followOperation(ended);

  expect(await startDeletion(8)).toEqual({ kind: "ended" });
  expect(ended).toHaveBeenCalledTimes(1);
  await vi.advanceTimersByTimeAsync(60_000);
  expect(requests).toHaveLength(1);
  stop();
  forgetOperation();

  requests = serve({
    post: (key) => Response.json(snapshot(key, 0), marked(202)),
    get: noSession,
  });
  stop = followOperation(ended);
  expect(await startDeletion(8)).toEqual({ kind: "accepted" });
  await vi.advanceTimersByTimeAsync(60_000);
  expect(ended).toHaveBeenCalledTimes(2);
  expect(requests.map(({ method }) => method)).toEqual(["POST", "GET"]);
  // The next sign-in reads the same key again.
  expect(storage.get(KEY)).toBe(requests[0].key);
  stop();
});

test("blocked storage still follows the deletion live by its key", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("BroadcastChannel", undefined);
  const blocked = () => {
    throw new DOMException("The operation is insecure.", "SecurityError");
  };
  vi.stubGlobal("sessionStorage", {
    getItem: blocked,
    setItem: blocked,
    removeItem: blocked,
  });
  let reads = 0;
  const requests = serve({
    post: networkError,
    get: (key) =>
      Response.json(snapshot(key, reads++ < 1 ? 0 : 1), marked(200)),
  });
  const stop = followOperation(vi.fn());

  expect(await startDeletion(8)).toEqual({ kind: "unknown" });
  await vi.advanceTimersByTimeAsync(1_000);
  expect(shownOperation()?.words.word).toBe("Deleting");
  await vi.advanceTimersByTimeAsync(1_000);
  expect(shownOperation()?.words.word).toBe("Deleted");
  const [start, ...rest] = requests;
  expect(start.key).toMatch(/^[0-9a-f]{32}$/);
  expect(rest.map(({ key }) => key)).toEqual([start.key, start.key]);
  stop();
});
