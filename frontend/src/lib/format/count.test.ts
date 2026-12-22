import { describe, expect, test } from "vitest";

import { formatCount, formatPill } from "./count";

test("formatCount separates thousands", () => {
  expect(formatCount(999)).toBe("999");
  expect(formatCount(1284)).toBe("1,284");
});

// The pill has room for three digits. The exact count goes in hidden text.
describe("formatPill", () => {
  test.each([
    [1, "1"],
    [999, "999"],
    [1000, "999+"],
    [1234567, "999+"],
  ])("%i shows %s", (count, shown) => {
    expect(formatPill(count)).toBe(shown);
  });
});
