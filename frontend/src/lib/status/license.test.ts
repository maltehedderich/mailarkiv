import { afterEach, describe, expect, test, vi } from "vitest";

import type { LicenseStatus } from "#lib/api.js";

import { licenseWords, type Licensed } from "./license";

const LAST_DAY = "2027-12-31";

const NOTHING: Licensed = { provider: false, accessLog: false };
const PROVIDER: Licensed = { provider: true, accessLog: false };
const ACCESS_LOG: Licensed = { provider: false, accessLog: true };
const BOTH: Licensed = { provider: true, accessLog: true };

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
    for (const licensed of [NOTHING, PROVIDER, ACCESS_LOG, BOTH]) {
      expect(licenseWords(license, licensed)).toMatchObject({ word, tone });
    }
  });

  test.each<LicenseStatus>([
    { state: "none" },
    { state: "valid", expires: LAST_DAY },
  ])("%j asks for nothing", (license) => {
    for (const licensed of [NOTHING, PROVIDER, ACCESS_LOG, BOTH]) {
      expect(licenseWords(license, licensed)).toMatchObject({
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
  ])("%j says how to renew, and what stops", (license) => {
    const connected = licenseWords(license, PROVIDER);
    expect(connected.what).toMatch(/nobody can sign in through the provider/i);
    expect(connected.what).toContain("until their session ends");
    expect(connected.next).toContain("restart the server");

    const recorded = licenseWords(license, ACCESS_LOG);
    expect(recorded.what).toMatch(/^The access log (closes|is closed)/);
    expect(recorded.what).toContain("still records who does what");
    expect(recorded.what).not.toContain("provider");

    expect(licenseWords(license, BOTH).what).toBe(
      `${connected.what} ${recorded.what}`,
    );

    // Nothing else needs the license.
    const alone = licenseWords(license, NOTHING);
    expect(alone.what).toBeNull();
    expect(alone.next).toBe(connected.next);
  });

  test("a rejected file sends to the log for the reason", () => {
    expect(licenseWords({ state: "rejected" }, NOTHING).next).toContain(
      "The server log names the reason.",
    );
  });

  test.each(["America/Los_Angeles", "Pacific/Kiritimati"])(
    "the last day stays the same in %s",
    (zone) => {
      vi.stubEnv("TZ", zone);
      expect(Intl.DateTimeFormat().resolvedOptions().timeZone).toBe(zone);
      expect(
        licenseWords({ state: "valid", expires: LAST_DAY }, NOTHING).word,
      ).toBe("Valid until 31 December 2027");
    },
  );
});
