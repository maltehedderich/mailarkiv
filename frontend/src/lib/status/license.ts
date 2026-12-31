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
const RECORDING_GOES_ON = "but MailArkiv still records who does what.";

/** What on this server needs the license. */
export interface Licensed {
  /** Whether people can sign in through a provider. */
  provider: boolean;
  accessLog: boolean;
}

/** What the License section says. Only what the server uses can stop. */
export function licenseWords(
  license: LicenseStatus,
  licensed: Licensed,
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
        what: sentences(
          licensed.provider &&
            `After that, nobody can sign in through the provider. ${SESSIONS_GO_ON}`,
          licensed.accessLog &&
            `The access log closes after the last day, ${RECORDING_GOES_ON}`,
        ),
        next: RENEW,
      };
    case "expired":
      return {
        word: `Expired on ${formatDay(license.expires)}`,
        tone: "bad",
        what: stopped(licensed),
        next: RENEW,
      };
    case "rejected":
      return {
        word: "The license file can't be used",
        tone: "bad",
        what: stopped(licensed),
        next: "The server log names the reason. Put a valid license file in its place, then restart the server.",
      };
  }
}

function stopped({ provider, accessLog }: Licensed): string | null {
  return sentences(
    provider && `Nobody can sign in through the provider. ${SESSIONS_GO_ON}`,
    accessLog && `The access log is closed, ${RECORDING_GOES_ON}`,
  );
}

function sentences(...parts: (string | false)[]): string | null {
  return parts.filter((part) => part !== false).join(" ") || null;
}

function formatDay(day: string): string {
  return DAY.format(new Date(day));
}

function expiry(daysLeft: number, expires: string): string {
  if (daysLeft === 0) return "Expires today";
  const days = `${formatCount(daysLeft)} ${daysLeft === 1 ? "day" : "days"}`;
  return `Expires in ${days}, on ${formatDay(expires)}`;
}
