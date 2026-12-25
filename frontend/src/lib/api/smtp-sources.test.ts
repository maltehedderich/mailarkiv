import { describe, expect, test } from "vitest";

import { addSmtpSource, readSmtpSource } from "./smtp-sources";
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
  address: ADDRESS,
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
  address: ADDRESS,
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
