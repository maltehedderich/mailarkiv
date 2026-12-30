import { describe, expect, test } from "vitest";

import { deleteMessage, problemOperation } from "./operations";
import { answer, failing, timeout } from "./testing";

test.each(["retry", "delete"] as const)(
  "starts %s on Processing problems with the request key and selection",
  async (action) => {
    const id = "saved-operation-key-" + action;
    const ids = [8, 9];
    const { fetch, calls } = answer(202, {
      id,
      action,
      total: 2,
      done: 0,
      remaining: 0,
      original: 0,
      worker: 0,
      removed_ids: action === "delete" ? ids : [],
    });
    expect(await problemOperation(id, { action, ids }, fetch)).toMatchObject({
      kind: "ok",
      value: { id, action },
    });
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/processing-problems/" + action);
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      request_id: id,
      message_ids: ids,
    });
  },
);

test("operation progress distinguishes remaining problems, failures and stale IDs", async () => {
  const body = {
    id: "job",
    action: "retry",
    total: 4,
    done: 3,
    remaining: 1,
    worker: 1,
    original: 0,
    removed_ids: [8],
  };
  expect(
    await problemOperation("job", undefined, answer(200, body).fetch),
  ).toMatchObject({ kind: "ok", value: { done: 3, removed: [8], worker: 1 } });
  expect(
    await problemOperation(
      "job",
      undefined,
      answer(200, { ...body, done: 5 }).fetch,
    ),
  ).toEqual({ kind: "unavailable" });
  expect(
    await problemOperation(
      "job",
      { action: "delete", ids: [8, 9] },
      answer(409, { error: "stale_selection", removed_ids: [9] }).fetch,
    ),
  ).toEqual({ kind: "stale", removed: [9] });
});

test("a start that wasn't recorded is a refusal", async () => {
  expect(
    await problemOperation(
      "key",
      { action: "retry", ids: [7] },
      answer(503, { error: "access_not_recorded" }).fetch,
    ),
  ).toEqual({ kind: "not_recorded" });
});

describe("deleteMessage", () => {
  const key = "f10c81f5588445cf9519c21c2f948bba";
  const accepted = {
    id: key,
    action: "delete",
    total: 1,
    done: 0,
    remaining: 0,
    original: 0,
    worker: 0,
    removed_ids: [17],
  };

  test("posts only the key to the message's own address", async () => {
    const { fetch, calls } = answer(202, accepted);
    expect(await deleteMessage(key, 17, fetch)).toEqual({
      kind: "ok",
      value: {
        id: key,
        action: "delete",
        total: 1,
        done: 0,
        remaining: 0,
        original: 0,
        worker: 0,
        removed: [17],
      },
    });
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/messages/17/delete");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      request_id: key,
    });
  });

  test("reads a snapshot whose cleanup already finished", async () => {
    const { fetch } = answer(202, { ...accepted, done: 1 });
    expect(await deleteMessage(key, 17, fetch)).toMatchObject({
      kind: "ok",
      value: { done: 1, total: 1, removed: [17] },
    });
  });

  test.each([
    [
      "stale_selection for the target",
      409,
      { error: "stale_selection", removed_ids: [17] },
      "stale",
    ],
    ["selection_busy", 409, { error: "selection_busy" }, "busy"],
    [
      "a proven rollback",
      500,
      { error: "catalog_write_failed" },
      "rolled_back",
    ],
    [
      "refusal without a record",
      503,
      { error: "access_not_recorded" },
      "not_recorded",
    ],
  ] as const)(
    "reads a marked %s as a refusal",
    async (_name, status, body, kind) => {
      expect(await deleteMessage(key, 17, answer(status, body).fetch)).toEqual({
        kind,
      });
    },
  );

  test("reads a marked 401 as an ended session", async () => {
    expect(
      await deleteMessage(key, 17, answer(401, { error: "no_session" }).fetch),
    ).toEqual({ kind: "session_ended" });
  });

  // Anything that doesn't prove the outcome leaves it unknown, so the tab
  // follows the key instead of claiming success or failure.
  test.each([
    [
      "another operation's key",
      answer(202, { ...accepted, id: "other-key-0123456789" }).fetch,
    ],
    ["a retry", answer(202, { ...accepted, action: "retry" }).fetch],
    [
      "two targets",
      answer(202, { ...accepted, total: 2, removed_ids: [17, 18] }).fetch,
    ],
    ["another target", answer(202, { ...accepted, removed_ids: [18] }).fetch],
    ["no removed target", answer(202, { ...accepted, removed_ids: [] }).fetch],
    ["more done than total", answer(202, { ...accepted, done: 2 }).fetch],
    ["a 200 instead of 202", answer(200, accepted).fetch],
    [
      "stale_selection for another message",
      answer(409, { error: "stale_selection", removed_ids: [18] }).fetch,
    ],
    ["an internal error", answer(500, { error: "internal_error" }).fetch],
    ["a timeout", failing(timeout)],
  ])("reads %s as unknown", async (_name, fetch) => {
    expect(await deleteMessage(key, 17, fetch)).toEqual({
      kind: "unavailable",
    });
  });

  test("a one-message problem selection keeps its own address and body", async () => {
    const { fetch, calls } = answer(202, accepted);
    expect(
      await problemOperation(key, { action: "delete", ids: [17] }, fetch),
    ).toMatchObject({ kind: "ok", value: { removed: [17] } });
    expect(calls[0].url).toBe("/api/processing-problems/delete");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      request_id: key,
      message_ids: [17],
    });
  });

  test("progress reads the deletion by its key after the message is gone", async () => {
    const { fetch, calls } = answer(200, { ...accepted, done: 1 });
    expect(await problemOperation(key, undefined, fetch)).toMatchObject({
      kind: "ok",
      value: { id: key, done: 1, removed: [17] },
    });
    expect(calls[0].url).toBe("/api/operations/" + key);
    expect(calls[0].init?.method).toBe("GET");
  });
});

describe("reading an operation's progress", () => {
  const key = "f10c81f5588445cf9519c21c2f948bba";
  const deleting = {
    id: key,
    action: "delete",
    total: 1,
    done: 0,
    remaining: 0,
    original: 0,
    worker: 0,
    removed_ids: [17],
  };

  test("reads a pending and a finished deletion by the original key", async () => {
    for (const done of [0, 1]) {
      const { fetch, calls } = answer(200, { ...deleting, done });
      expect(await problemOperation(key, undefined, fetch)).toEqual({
        kind: "ok",
        value: {
          id: key,
          action: "delete",
          total: 1,
          done,
          remaining: 0,
          original: 0,
          worker: 0,
          removed: [17],
        },
      });
      expect(calls).toHaveLength(1);
      expect(calls[0].url).toBe("/api/operations/" + key);
      expect(calls[0].init?.method).toBe("GET");
      expect(calls[0].init?.body).toBeUndefined();
      expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
    }
  });

  test("only a marked unknown_operation means MailArkiv has no such operation", async () => {
    expect(
      await problemOperation(
        key,
        undefined,
        answer(404, { error: "unknown_operation" }).fetch,
      ),
    ).toEqual({ kind: "missing" });
  });

  test("a marked 401 means the session ended", async () => {
    expect(
      await problemOperation(
        key,
        undefined,
        answer(401, { error: "no_session" }).fetch,
      ),
    ).toEqual({ kind: "session_ended" });
  });

  // None of these proves the operation's state, so the tab keeps reading the
  // same key instead of claiming an outcome.
  test.each([
    [
      "a marked 404 for another reason",
      answer(404, { error: "not_found" }).fetch,
    ],
    ["a marked 500", answer(500, { error: "internal_error" }).fetch],
    ["a 202 instead of 200", answer(202, deleting).fetch],
    [
      "another key",
      answer(200, { ...deleting, id: "other-key-0123456789" }).fetch,
    ],
    ["more done than total", answer(200, { ...deleting, done: 2 }).fetch],
    ["no removed list", answer(200, { ...deleting, removed_ids: null }).fetch],
    [
      "a deletion that left a message in the catalog",
      answer(200, { ...deleting, removed_ids: [] }).fetch,
    ],
    [
      "a deletion with remaining problems",
      answer(200, { ...deleting, remaining: 1, removed_ids: [] }).fetch,
    ],
    [
      "a deletion with a missing original",
      answer(200, { ...deleting, original: 1, removed_ids: [] }).fetch,
    ],
    [
      "a deletion with a stopped worker",
      answer(200, { ...deleting, worker: 1, removed_ids: [] }).fetch,
    ],
    ["an unknown action", answer(200, { ...deleting, action: "erase" }).fetch],
    ["a timeout", failing(timeout)],
  ])("reads %s as unavailable", async (_name, fetch) => {
    expect(await problemOperation(key, undefined, fetch)).toEqual({
      kind: "unavailable",
    });
  });
});
