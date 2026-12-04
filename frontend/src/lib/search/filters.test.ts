import { expect, test } from "vitest";

import { dayChip, textChip } from "./filters";

test("a text chip shows its value trimmed, and nothing for blanks", () => {
  expect(textChip("  anna@example.com ")).toBe("anna@example.com");
  expect(textChip("   ")).toBeNull();
  expect(textChip("")).toBeNull();
});

// A value with nothing to search for still shows, so the chip says what the
// form holds even when the search ignores it.
test("a text chip shows a value with no letters or digits", () => {
  expect(textChip("@")).toBe("@");
});

test("the Date chip names both days, both included", () => {
  expect(dayChip({ firstDay: "2026-01-01", lastDay: "2026-03-31" })).toBe(
    "1 Jan 2026 – 31 Mar 2026",
  );
});

test("the Date chip names one day once", () => {
  expect(dayChip({ firstDay: "2026-03-29", lastDay: "2026-03-29" })).toBe(
    "29 Mar 2026",
  );
});

test("the Date chip says which way an open range runs", () => {
  expect(dayChip({ firstDay: "2026-01-01", lastDay: "" })).toBe(
    "1 Jan 2026 or later",
  );
  expect(dayChip({ firstDay: "", lastDay: "2026-03-31" })).toBe(
    "31 Mar 2026 or earlier",
  );
});

test("the Date chip is unset without days", () => {
  expect(dayChip({ firstDay: "", lastDay: "" })).toBeNull();
});
