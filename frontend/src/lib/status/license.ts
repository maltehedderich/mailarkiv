import type { LicenseStatus } from "#lib/api.js";
import { formatCount } from "#lib/format/count.js";

import type { StateWords } from "./search.js";

export interface LicenseWords extends StateWords {
  /** What stops, or has stopped, or null when there is nothing to say. */
  what: string | null;
  /** How to renew the license, or null when it needs nothing. */
  next: string | null;
}

// The last day is a day in UTC. Shown in the viewer's time zone, it would be a
// day early west of there.
const DAY = new Intl.DateTimeFormat("en-GB", {
  dateStyle: "long",
  timeZone: "UTC",
});

const RENEW =
  "Put the new license file in place of the old one, then restart the server.";

const SESSIONS_GO_ON = "Anyone signed in stays so until their session ends.";
const STOPPED = `Nobody can sign in through the provider. ${SESSIONS_GO_ON}`;

/**
 * What the License section says. Only signing in through a provider needs a
 * license, so without one connected nothing stops.
 */
export function licenseWords(
  license: LicenseStatus,
  providerConnected: boolean,
): LicenseWords {
  switch (license.state) {
    case "none":
      return {
        word: "No license file",
        tone: "neutral",
        what: null,
        next: null,
      };
    case "valid":
      return {
        word: `Valid until ${formatDay(license.expires)}`,
        tone: "ok",
        what: null,
        next: null,
      };
    case "expiring":
      return {
        word: expiry(license.daysLeft, license.expires),
        tone: "warn",
        what: providerConnected
          ? `After that, nobody can sign in through the provider. ${SESSIONS_GO_ON}`
          : null,
        next: RENEW,
      };
    case "expired":
      return {
        word: `Expired on ${formatDay(license.expires)}`,
        tone: "bad",
        what: providerConnected ? STOPPED : null,
        next: RENEW,
      };
    case "rejected":
      return {
        word: "The license file can't be used",
        tone: "bad",
        what: providerConnected ? STOPPED : null,
        next: "The server log names the reason. Put a valid license file in its place, then restart the server.",
      };
  }
}

function formatDay(day: string): string {
  return DAY.format(new Date(day));
}

function expiry(daysLeft: number, expires: string): string {
  if (daysLeft === 0) return "Expires today";
  const days = `${formatCount(daysLeft)} ${daysLeft === 1 ? "day" : "days"}`;
  return `Expires in ${days}, on ${formatDay(expires)}`;
}
