import { describe, expect, test } from "vitest";

import { googleAccepts, returnAddress } from "./google";

test("the return address is the page under the address in use", () => {
  expect(returnAddress("https://mail.example.test")).toBe(
    "https://mail.example.test/sources/google",
  );
});

describe("googleAccepts", () => {
  test.each([
    "https://mail.example.test",
    "https://mail.example.test:8443",
    "http://localhost:8080",
    "https://localhost",
    "http://127.0.0.1:8080",
    "http://[::1]:8080",
  ])("%s", (origin) => {
    expect(googleAccepts(origin)).toBe(true);
  });

  test.each([
    "http://mail.example.test",
    "https://mailarkiv",
    "https://192.0.2.10",
    "http://192.0.2.10:8080",
    "https://[2001:db8::1]",
  ])("not %s", (origin) => {
    expect(googleAccepts(origin)).toBe(false);
  });
});
