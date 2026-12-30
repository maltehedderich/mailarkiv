import { describe, expect, test, vi } from "vitest";

import {
  addSmtpSource,
  editSmtpSource,
  readSmtpSource,
  removeSmtpSource,
  replaceSmtpAddress,
} from "./smtp-sources";
import { answer, failing, networkError, timeout } from "./testing";

const ADDRESS = "k7q2mnopqrstuvwxyzabcdef23";

// The contract's source, with the address that only its own answers hold.
const POSTFIX = {
  type: "smtp",
  id: 3,
  name: "Office Postfix",
  networks: ["192.0.2.10/32", "2001:db8::/64"],
  journal_reports: false,
  created_at: "2026-12-23T09:00:00.000Z",
  archived: 1284,
  last_delivery_at: "2026-12-23T15:04:05.000Z",
  quiet: false,
  address: ADDRESS,
  refused: [],
};

const POSTFIX_PARSED = {
  type: "smtp",
  id: 3,
  name: "Office Postfix",
  networks: ["192.0.2.10/32", "2001:db8::/64"],
  journalReports: false,
  createdAt: "2026-12-23T09:00:00.000Z",
  archived: 1284,
  lastDeliveryAt: "2026-12-23T15:04:05.000Z",
  quiet: false,
  address: ADDRESS,
  refused: [],
};

const NEW = {
  name: "Office Postfix",
  networks: ["192.0.2.10", "2001:db8::/64"],
  journalReports: true,
};

describe("addSmtpSource", () => {
  test("sends the contract's body and reads the new source", async () => {
    const { fetch, calls } = answer(201, {
      ...POSTFIX,
      journal_reports: true,
      archived: 0,
      last_delivery_at: null,
    });
    expect(await addSmtpSource(NEW, fetch)).toEqual({
      kind: "ok",
      value: {
        ...POSTFIX_PARSED,
        journalReports: true,
        archived: 0,
        lastDeliveryAt: null,
      },
    });
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/sources/smtp");
    expect(calls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({
      name: "Office Postfix",
      networks: ["192.0.2.10", "2001:db8::/64"],
      journal_reports: true,
    });
    expect(calls[0].init?.signal).toBeInstanceOf(AbortSignal);
  });

  test.each([
    [
      "refused fields",
      400,
      { error: "invalid_fields", fields: ["name", "networks"] },
      { kind: "invalid_fields", fields: ["name", "networks"] },
    ],
    ["intake off", 409, { error: "intake_off" }, { kind: "intake_off" }],
    [
      "an ended session",
      401,
      { error: "no_session" },
      { kind: "session_ended" },
    ],
  ])("reads %s", async (_name, status, body, want) => {
    const { fetch } = answer(status, body);
    expect(await addSmtpSource(NEW, fetch)).toEqual(want);
  });

  test.each([
    [
      "refused fields that name none",
      400,
      { error: "invalid_fields", fields: [] },
    ],
    [
      "a refused field the form doesn't have",
      400,
      { error: "invalid_fields", fields: ["host"] },
    ],
    ["intake off with another status", 400, { error: "intake_off" }],
    ["a refusal that adding can't meet", 404, { error: "not_found" }],
    ["a server error", 500, { error: "internal" }],
    ["a source with another success status", 200, POSTFIX],
    ["a source with no address", 201, { ...POSTFIX, address: undefined }],
  ])("reads %s as unavailable", async (_name, status, body) => {
    const { fetch } = answer(status, body);
    expect(await addSmtpSource(NEW, fetch)).toEqual({ kind: "unavailable" });
  });

  test.each([
    ["a timeout", timeout],
    ["a lost connection", networkError],
  ])("reads %s as unavailable", async (_name, error) => {
    expect(await addSmtpSource(NEW, failing(error))).toEqual({
      kind: "unavailable",
    });
  });
});

describe("readSmtpSource", () => {
  test("reads the contract's source", async () => {
    const { fetch, calls } = answer(200, POSTFIX);
    expect(await readSmtpSource("3", fetch)).toEqual({
      kind: "ok",
      value: POSTFIX_PARSED,
    });
    expect(calls[0].url).toBe("/api/sources/smtp/3");
    expect(calls[0].init?.method).toBe("GET");
  });

  test("reads what was refused while the source waits", async () => {
    const { fetch } = answer(200, {
      ...POSTFIX,
      last_delivery_at: null,
      refused: [
        { reason: "unknown_address", last_at: "2026-12-23T09:01:00.000Z" },
      ],
    });
    expect(await readSmtpSource("3", fetch)).toEqual({
      kind: "ok",
      value: {
        ...POSTFIX_PARSED,
        lastDeliveryAt: null,
        refused: [
          { reason: "unknown_address", lastAt: "2026-12-23T09:01:00.000Z" },
        ],
      },
    });
  });

  test("sends an ID as typed, without leaving its path", async () => {
    const { fetch, calls } = answer(404, { error: "not_found" });
    expect(await readSmtpSource("../3?x", fetch)).toEqual({
      kind: "not_found",
    });
    expect(calls[0].url).toBe("/api/sources/smtp/..%2F3%3Fx");
  });

  test.each([
    ["a mailbox", 200, { ...POSTFIX, type: "imap" }],
    ["an address of another length", 200, { ...POSTFIX, address: "k7q2" }],
    [
      "a refusal for an unknown reason",
      200,
      {
        ...POSTFIX,
        refused: [{ reason: "greylisted", last_at: POSTFIX.created_at }],
      },
    ],
    [
      "an address with a domain",
      200,
      { ...POSTFIX, address: `${ADDRESS}@example.test` },
    ],
    ["a refusal that reading can't meet", 409, { error: "intake_off" }],
    ["a missing page from something else", 404, { error: "gone" }],
  ])("reads %s as unavailable", async (_name, status, body) => {
    const { fetch } = answer(status, body);
    expect(await readSmtpSource("3", fetch)).toEqual({ kind: "unavailable" });
  });

  test("reads an ended session", async () => {
    const { fetch } = answer(401, { error: "no_session" });
    expect(await readSmtpSource("3", fetch)).toEqual({ kind: "session_ended" });
  });
});

describe("editSmtpSource", () => {
  test.each([
    [{ name: "Office" }, { name: "Office" }],
    [{ networks: ["192.0.2.1"] }, { networks: ["192.0.2.1"] }],
    [{ journalReports: false }, { journal_reports: false }],
    [
      NEW,
      {
        name: "Office Postfix",
        networks: ["192.0.2.10", "2001:db8::/64"],
        journal_reports: true,
      },
    ],
    [{}, {}],
  ])("sends only the given fields of %j", async (change, body) => {
    const { fetch, calls } = answer(200, POSTFIX);
    expect(await editSmtpSource("3", change, fetch)).toEqual({
      kind: "ok",
      value: POSTFIX_PARSED,
    });
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/sources/smtp/3");
    expect(calls[0].init?.method).toBe("PATCH");
    expect(JSON.parse(String(calls[0].init?.body))).toEqual(body);
  });

  // The server may take 130 seconds on a source with millions of messages. The
  // browser has to wait longer, because giving up undoes the change.
  test("waits 150 seconds", async () => {
    const spy = vi.spyOn(AbortSignal, "timeout");
    try {
      const { fetch } = answer(200, POSTFIX);
      await editSmtpSource("3", { journalReports: true }, fetch);
      expect(spy).toHaveBeenCalledExactlyOnceWith(150_000);
    } finally {
      spy.mockRestore();
    }
  });

  test.each([
    [
      "refused fields",
      400,
      { error: "invalid_fields", fields: ["networks"] },
      { kind: "invalid_fields", fields: ["networks"] },
    ],
    ["an ended session", 401, { error: "x" }, { kind: "session_ended" }],
    ["a removed source", 404, { error: "not_found" }, { kind: "unavailable" }],
    // An edit works while intake is off.
    [
      "a refusal that editing can't meet",
      409,
      { error: "intake_off" },
      { kind: "unavailable" },
    ],
    [
      "a source with another success status",
      201,
      POSTFIX,
      { kind: "unavailable" },
    ],
  ])("reads %s", async (_name, status, body, want) => {
    const { fetch } = answer(status, body);
    expect(await editSmtpSource("3", { name: "Office" }, fetch)).toEqual(want);
  });
});

describe("replaceSmtpAddress", () => {
  test("posts without a body and reads the new address", async () => {
    const address = "abcdefghijklmnopqrstuvwx23";
    const { fetch, calls } = answer(200, { ...POSTFIX, address });
    expect(await replaceSmtpAddress("3", fetch)).toEqual({
      kind: "ok",
      value: { ...POSTFIX_PARSED, address },
    });
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/sources/smtp/3/replace-address");
    expect(calls[0].init?.method).toBe("POST");
    expect(calls[0].init?.body).toBeUndefined();
  });

  test.each([
    ["an ended session", 401, { error: "x" }, { kind: "session_ended" }],
    ["a removed source", 404, { error: "not_found" }, { kind: "unavailable" }],
    ["a server error", 500, { error: "internal" }, { kind: "unavailable" }],
  ])("reads %s", async (_name, status, body, want) => {
    const { fetch } = answer(status, body);
    expect(await replaceSmtpAddress("3", fetch)).toEqual(want);
  });
});

describe("removeSmtpSource", () => {
  test("reads the empty answer as done", async () => {
    const { fetch, calls } = answer(204, undefined);
    expect(await removeSmtpSource("3", fetch)).toEqual({
      kind: "ok",
      value: null,
    });
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/sources/smtp/3");
    expect(calls[0].init?.method).toBe("DELETE");
  });

  test.each([
    ["an ended session", 401, { error: "x" }, { kind: "session_ended" }],
    ["a removed source", 404, { error: "not_found" }, { kind: "unavailable" }],
    ["another success status", 200, POSTFIX, { kind: "unavailable" }],
  ])("reads %s", async (_name, status, body, want) => {
    const { fetch } = answer(status, body);
    expect(await removeSmtpSource("3", fetch)).toEqual(want);
  });
});
