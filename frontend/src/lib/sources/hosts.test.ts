import { describe, expect, test } from "vitest";

import { refusesPasswords } from "./hosts";

describe("refusesPasswords", () => {
  test.each([
    ["imap.gmail.com", "google"],
    ["imap.googlemail.com", "google"],
    ["outlook.office365.com", "microsoft"],
    ["outlook.office.com", "microsoft"],
    ["imap-mail.outlook.com", "microsoft"],
    ["imap.outlook.com", "microsoft"],
    ["gmail.com", "google"],
    ["smtp.gmail.com", "google"],
    ["smtp.office365.com", "microsoft"],
  ])("%s is run by %s", (host, company) => {
    expect(refusesPasswords(host)).toBe(company);
  });

  test("ignores case and pasted padding, as the server does", () => {
    expect(refusesPasswords(" IMAP.Gmail.com\n")).toBe("google");
    expect(refusesPasswords("\u200BOutlook.Office365.com\u00A0")).toBe(
      "microsoft",
    );
  });

  test("ignores the dot that ends a complete name", () => {
    expect(refusesPasswords("imap.gmail.com.")).toBe("google");
    expect(refusesPasswords("imap.gmail.com..")).toBeNull();
    expect(refusesPasswords(".")).toBeNull();
  });

  test.each([
    "",
    "mail.gmail.com",
    "office365.com",
    "imap.gmail.com.example.test",
    "notimap.gmail.com",
    "imap.gmail.com:993",
    "mail.example.test",
    "constructor",
  ])("says nothing about %j", (host) => {
    expect(refusesPasswords(host)).toBeNull();
  });
});
