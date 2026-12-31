import { describe, expect, test } from "vitest";

import {
  accessQuery,
  filterHref,
  isFiltered,
  messageRecordsHref,
  readFilter,
  readMessageNumber,
  type AccessFilter,
} from "./filter";

const none: AccessFilter = {
  accountId: "",
  messageId: "",
  action: "",
  firstDay: "",
  lastDay: "",
};

const LOG = "https://mail.example.test/access-log";

describe("the filter in the address", () => {
  test("reads each part, and nothing from an address without one", () => {
    const url = new URL(
      `${LOG}?page=3&account_id=2&message_id=17&action=search&first_day=2026-03-28&last_day=2026-03-29`,
    );
    const filter = {
      accountId: "2",
      messageId: "17",
      action: "search",
      firstDay: "2026-03-28",
      lastDay: "2026-03-29",
    };
    expect(readFilter(url)).toEqual(filter);
    expect(isFiltered(filter)).toBe(true);
    expect(readFilter(new URL(`${LOG}?page=3`))).toEqual(none);
    expect(isFiltered(none)).toBe(false);
  });

  test.each<[string, string, Partial<AccessFilter>, string]>([
    [
      "sets one and keeps the others, from the first page",
      "?page=3&account_id=2",
      { action: "search" },
      "?account_id=2&action=search",
    ],
    ["changes one", "?account_id=2", { accountId: "1" }, "?account_id=1"],
    ["removes the last one", "?account_id=2", { accountId: "" }, ""],
    [
      "sets both days",
      "",
      { firstDay: "2026-03-28", lastDay: "2026-03-29" },
      "?first_day=2026-03-28&last_day=2026-03-29",
    ],
  ])("%s", (_name, before, changes, after) => {
    expect(filterHref({ href: LOG + before }, changes)).toBe(
      `/access-log${after}`,
    );
  });

  test("a message's own address sets its filter", () => {
    const url = new URL(messageRecordsHref(17), LOG);
    expect(readFilter(url)).toEqual({ ...none, messageId: "17" });
  });
});

// The tests run in Berlin, whose clocks went forward on 29 March 2026.
describe("accessQuery", () => {
  test("asks for nothing without a filter", () => {
    expect(accessQuery(none)).toEqual({});
  });

  test("covers both days in full", () => {
    expect(
      accessQuery({
        ...none,
        accountId: "2",
        firstDay: "2026-03-29",
        lastDay: "2026-03-29",
      }),
    ).toEqual({
      account_id: "2",
      from: "2026-03-29T00:00:00.000+01:00",
      before: "2026-03-30T00:00:00.000+02:00",
    });
  });

  test("leaves a day that isn't one for the server to refuse", () => {
    expect(accessQuery({ ...none, firstDay: "soon" })).toEqual({
      from: "soon",
    });
  });
});

test.each([
  ["17", "17"],
  [" 17 ", "17"],
  ["", ""],
  ["0", null],
  ["-1", null],
  ["1.5", null],
  ["message 17", null],
  ["1234567890123456", null],
])("the message number %j", (typed, number) => {
  expect(readMessageNumber(typed)).toBe(number);
});
