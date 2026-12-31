import { describe, expect, test } from "vitest";

import { accessLogFileAddress, listAccessRecords } from "./access-log";
import { answer, failing, networkError } from "./testing";

const record = {
  id: 3,
  recorded_at: "2026-11-06T15:50:52.123Z",
  actor: "person",
  account_email: "admin@example.test",
  action: "message_open",
  outcome: "done",
  messages: 1,
  message_id: 17,
  about_account_email: null,
  source: null,
};
const accounts = [{ id: 1, email: "admin@example.test" }];
const page = { items: [record], page: 2, page_size: 50, total: 51, accounts };

describe("listAccessRecords", () => {
  test("reads a page, whoever acted and whatever it was about", async () => {
    const byServer = {
      ...record,
      actor: "server",
      account_email: null,
      action: "a_newer_action",
      messages: 0,
      message_id: null,
      about_account_email: "second@example.test",
    };
    const source = { type: "smtp", id: 4, name: "Postfix", removed: true };
    const { fetch, calls } = answer(200, {
      ...page,
      items: [record, byServer, { ...byServer, actor: "host", source }],
    });
    expect(await listAccessRecords("2", { message_id: "17" }, fetch)).toEqual({
      kind: "ok",
      value: {
        items: [
          {
            id: 3,
            recordedAt: "2026-11-06T15:50:52.123Z",
            actor: "person",
            accountEmail: "admin@example.test",
            action: "message_open",
            outcome: "done",
            messages: 1,
            messageId: 17,
            aboutAccountEmail: null,
            source: null,
          },
          {
            id: 3,
            recordedAt: "2026-11-06T15:50:52.123Z",
            actor: "server",
            accountEmail: null,
            action: "a_newer_action",
            outcome: "done",
            messages: 0,
            messageId: null,
            aboutAccountEmail: "second@example.test",
            source: null,
          },
          expect.objectContaining({ actor: "host", source }),
        ],
        page: 2,
        pageSize: 50,
        total: 51,
        accounts,
      },
    });
    expect(calls[0].url).toBe("/api/access-log?message_id=17&page=2");
  });

  test("asks for every record when nothing narrows them", async () => {
    const { fetch, calls } = answer(200, page);
    await listAccessRecords(null, {}, fetch);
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
      "an unknown actor",
      200,
      { ...page, items: [{ ...record, actor: "robot" }] },
      "unavailable",
    ],
    [
      "a time that isn't one",
      200,
      { ...page, items: [{ ...record, recorded_at: "now" }] },
      "unavailable",
    ],
  ])("%s", async (_name, status, body, kind) => {
    expect(
      await listAccessRecords(null, {}, answer(status, body).fetch),
    ).toEqual({
      kind,
    });
  });

  test("a proxy's 404 doesn't say that there is no access log", async () => {
    const { fetch } = answer(404, { error: "not_found" }, { marked: false });
    expect(await listAccessRecords(null, {}, fetch)).toEqual({
      kind: "unavailable",
    });
  });

  test("no answer", async () => {
    expect(await listAccessRecords(null, {}, failing(networkError))).toEqual({
      kind: "unavailable",
    });
  });
});

test("the file's address holds the same filter", () => {
  expect(accessLogFileAddress({})).toBe("/api/access-log/csv");
  expect(
    accessLogFileAddress({
      account_id: "1",
      from: "2026-11-06T00:00:00.000+01:00",
    }),
  ).toBe(
    "/api/access-log/csv?account_id=1&from=2026-11-06T00%3A00%3A00.000%2B01%3A00",
  );
});
