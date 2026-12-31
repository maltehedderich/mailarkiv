import { describe, expect, test } from "vitest";

import { listAccessRecords } from "./access-log";
import { answer, failing, networkError } from "./testing";

const record = {
  id: 3,
  recorded_at: "2026-11-06T15:50:52.123Z",
  account_email: "admin@example.test",
  action: "message_open",
  outcome: "done",
  message_id: 17,
};
const page = { items: [record], page: 2, page_size: 50, total: 51 };

describe("listAccessRecords", () => {
  test("reads a page, and records by nobody about nothing", async () => {
    const byServer = {
      ...record,
      account_email: null,
      action: "a_newer_action",
      message_id: null,
    };
    const { fetch, calls } = answer(200, {
      ...page,
      items: [record, byServer],
    });
    expect(await listAccessRecords("2", fetch)).toEqual({
      kind: "ok",
      value: {
        items: [
          {
            id: 3,
            recordedAt: "2026-11-06T15:50:52.123Z",
            accountEmail: "admin@example.test",
            action: "message_open",
            outcome: "done",
            messageId: 17,
          },
          {
            id: 3,
            recordedAt: "2026-11-06T15:50:52.123Z",
            accountEmail: null,
            action: "a_newer_action",
            outcome: "done",
            messageId: null,
          },
        ],
        page: 2,
        pageSize: 50,
        total: 51,
      },
    });
    expect(calls[0].url).toBe("/api/access-log?page=2");
  });

  test("asks for no page when none is given", async () => {
    const { fetch, calls } = answer(200, page);
    await listAccessRecords(null, fetch);
    expect(calls[0].url).toBe("/api/access-log");
  });

  test.each([
    ["closed", 403, { error: "access_log_closed" }, "closed"],
    ["no access log", 404, { error: "not_found" }, "off"],
    [
      "closed with another status",
      404,
      { error: "access_log_closed" },
      "unavailable",
    ],
    [
      "a request from another site",
      403,
      { error: "cross_origin" },
      "unavailable",
    ],
    ["not recorded", 503, { error: "access_not_recorded" }, "unavailable"],
    ["an ended session", 401, { error: "no_session" }, "session_ended"],
    [
      "an unknown outcome",
      200,
      { ...page, items: [{ ...record, outcome: "fine" }] },
      "unavailable",
    ],
    [
      "a time that isn't one",
      200,
      { ...page, items: [{ ...record, recorded_at: "now" }] },
      "unavailable",
    ],
  ])("%s", async (_name, status, body, kind) => {
    expect(await listAccessRecords(null, answer(status, body).fetch)).toEqual({
      kind,
    });
  });

  test("a proxy's 404 doesn't say that there is no access log", async () => {
    const { fetch } = answer(404, { error: "not_found" }, { marked: false });
    expect(await listAccessRecords(null, fetch)).toEqual({
      kind: "unavailable",
    });
  });

  test("no answer", async () => {
    expect(await listAccessRecords(null, failing(networkError))).toEqual({
      kind: "unavailable",
    });
  });
});
