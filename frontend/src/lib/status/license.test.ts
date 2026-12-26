import { afterEach, describe, expect, test, vi } from "vitest";

import type { LicenseStatus } from "#lib/api.js";

import { licenseWords } from "./license";

const LAST_DAY = "2027-12-31";

function expiring(daysLeft: number): LicenseStatus {
  return { state: "expiring", expires: LAST_DAY, daysLeft };
}

afterEach(() => vi.unstubAllEnvs());

describe("licenseWords", () => {
  test.each<[LicenseStatus, string, string]>([
    [{ state: "none" }, "No license file", "neutral"],
    [
      { state: "valid", expires: LAST_DAY },
      "Valid until 31 December 2027",
      "ok",
    ],
    [expiring(18), "Expires in 18 days, on 31 December 2027", "warn"],
    [expiring(1), "Expires in 1 day, on 31 December 2027", "warn"],
    [expiring(0), "Expires today", "warn"],
    [
      { state: "expired", expires: LAST_DAY },
      "Expired on 31 December 2027",
      "bad",
    ],
    [{ state: "rejected" }, "The license file can't be used", "bad"],
  ])("%j reads %s", (license, word, tone) => {
    for (const connected of [true, false]) {
      expect(licenseWords(license, connected)).toMatchObject({ word, tone });
    }
  });

  test.each<LicenseStatus>([
    { state: "none" },
    { state: "valid", expires: LAST_DAY },
  ])("%j asks for nothing", (license) => {
    for (const connected of [true, false]) {
      expect(licenseWords(license, connected)).toMatchObject({
        what: null,
        next: null,
      });
    }
  });

  test.each<LicenseStatus>([
    expiring(18),
    expiring(0),
    { state: "expired", expires: LAST_DAY },
    { state: "rejected" },
  ])("%j says how to renew, and what stops with a provider", (license) => {
    const connected = licenseWords(license, true);
    expect(connected.what).toMatch(/nobody can sign in through the provider/i);
    expect(connected.what).toContain("until their session ends");
    expect(connected.next).toContain("restart the server");

    // Nothing else needs the license.
    const alone = licenseWords(license, false);
    expect(alone.what).toBeNull();
    expect(alone.next).toBe(connected.next);
  });

  test("a rejected file sends to the log for the reason", () => {
    expect(licenseWords({ state: "rejected" }, false).next).toContain(
      "The server log names the reason.",
    );
  });

  test.each(["America/Los_Angeles", "Pacific/Kiritimati"])(
    "the last day stays the same in %s",
    (zone) => {
      vi.stubEnv("TZ", zone);
      expect(Intl.DateTimeFormat().resolvedOptions().timeZone).toBe(zone);
      expect(
        licenseWords({ state: "valid", expires: LAST_DAY }, false).word,
      ).toBe("Valid until 31 December 2027");
    },
  );
});
