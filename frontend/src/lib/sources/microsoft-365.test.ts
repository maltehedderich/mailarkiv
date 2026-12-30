import { describe, expect, test } from "vitest";

import {
  domainOrPlaceholder,
  MICROSOFT_365_NETWORKS,
  missingMicrosoft365Networks,
} from "./microsoft-365";

describe("domainOrPlaceholder", () => {
  test.each([
    ["archive.example.test", "archive.example.test"],
    [" Archive.Example.TEST\n", "archive.example.test"],
    ["xn--bro-hoa.example.test", "xn--bro-hoa.example.test"],
    ["365.example.test", "365.example.test"],
  ])("takes %j", (typed, want) => {
    expect(domainOrPlaceholder(typed)).toBe(want);
  });

  // The value goes into commands that an administrator runs.
  test.each([
    "",
    "archive",
    "archive.",
    "archive..test",
    "-archive.example.test",
    "192.0.2.20",
    "me@example.test",
    'example.test"; Remove-JournalRule "x',
    "$(whoami).example.test",
    "example.test\nexample.org",
    `${"a".repeat(64)}.test`,
    `${"a.".repeat(126)}test`,
  ])("keeps the placeholder for %j", (typed) => {
    expect(domainOrPlaceholder(typed)).toBe("DOMAIN");
  });
});

describe("missingMicrosoft365Networks", () => {
  test("names what a source doesn't list", () => {
    expect(missingMicrosoft365Networks(MICROSOFT_365_NETWORKS)).toEqual([]);
    expect(
      missingMicrosoft365Networks([
        "192.0.2.0/24",
        ...MICROSOFT_365_NETWORKS.slice(2),
      ]),
    ).toEqual(["40.92.0.0/15", "40.107.0.0/16"]);
  });
});
