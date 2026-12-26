import { describe, expect, test } from "vitest";

import type { RefusalReason, RefusedDeliveries } from "#lib/api.js";

import { groupRefusals, QUIET_WORDS, REFUSAL_WORDS } from "./smtp";

describe("REFUSAL_WORDS", () => {
  test("gives every reason its own name, a meaning, and a next step", () => {
    const words = Object.values(REFUSAL_WORDS);
    expect(words).toHaveLength(8);
    expect(new Set(words.map(({ name }) => name)).size).toBe(8);
    for (const { name, meaning, nextStep } of words) {
      expect(name).not.toBe("");
      expect(meaning).toMatch(/\.$/);
      expect(nextStep).toMatch(/\.$/);
    }
  });

  test.each<RefusalReason>([
    "storage_full",
    "storage_write_failed",
    "catalog_write_failed",
  ])("says after %s that the sender tries again", (reason) => {
    expect(REFUSAL_WORDS[reason].nextStep).toContain(
      "The mail server tries again by itself.",
    );
  });

  test("names what can make encryption fail, and where the error is", () => {
    const { nextStep } = REFUSAL_WORDS.tls_failed;
    expect(nextStep).toContain("TLS 1.2 or 1.3");
    expect(nextStep).toContain("certificate");
    expect(nextStep).toContain("log has the exact error");
  });

  test("says when an interruption is harmless, and names the limits", () => {
    const { nextStep } = REFUSAL_WORDS.interrupted;
    expect(nextStep).toContain("None if the next try worked.");
    expect(nextStep).toContain("slow or faulty connection");
    expect(nextStep).toContain("5 minutes without data");
    expect(nextStep).toContain("1 hour");
  });
});

test("a quiet source can be normal", () => {
  expect(QUIET_WORDS.meaning).toContain(
    "This can be normal, such as on a weekend.",
  );
});

describe("groupRefusals", () => {
  function refused(
    reason: RefusalReason,
    count: number,
    source: RefusedDeliveries["source"] = null,
  ): RefusedDeliveries {
    return { reason, count, source, lastAt: "2026-12-23T15:04:05.000Z" };
  }

  test("puts a reason's sources together, in the order they came", () => {
    const postfix = { id: 3, name: "Office Postfix" };
    const exchange = { id: 4, name: "Exchange" };
    const first = refused("interrupted", 2, postfix);
    const unknown = refused("unknown_address", 41);
    const second = refused("interrupted", 1, exchange);
    expect(groupRefusals([first, unknown, second])).toEqual([
      { reason: "interrupted", entries: [first, second] },
      { reason: "unknown_address", entries: [unknown] },
    ]);
  });

  test("has no group without a refusal", () => {
    expect(groupRefusals([])).toEqual([]);
  });
});
