import type { SmtpSourceInput } from "#lib/api.js";

import { trimSourceField } from "./form.js";

// What connecting Microsoft 365 needs besides the steps' text.

/**
 * The networks that Microsoft lists for port 25, from which Exchange Online
 * delivers. docs/operator/smtp-microsoft-365.md has the same list, and the
 * command that reads the current one.
 */
export const MICROSOFT_365_NETWORKS = [
  "40.92.0.0/15",
  "40.107.0.0/16",
  "52.100.0.0/14",
  "104.47.0.0/17",
  "2a01:111:f400::/48",
  "2a01:111:f403::/48",
];

/** When Microsoft's list was last compared with the one above. */
export const MICROSOFT_365_LISTED_ON = "30 Dec 2026";

/** What the form for a new mail server gets for Microsoft 365. */
export const MICROSOFT_365_SOURCE: SmtpSourceInput = {
  name: "Microsoft 365",
  networks: MICROSOFT_365_NETWORKS,
  journalReports: true,
};

/** Microsoft's networks that a source doesn't list. */
export function missingMicrosoft365Networks(networks: string[]): string[] {
  return MICROSOFT_365_NETWORKS.filter(
    (network) => !networks.includes(network),
  );
}

/** Stands in the steps' values until a domain is entered. */
export const DOMAIN_PLACEHOLDER = "DOMAIN";

/**
 * The domain typed into the steps, or the placeholder until it's a whole one.
 * It goes into commands for a shell, so nothing else may pass.
 */
export function domainOrPlaceholder(typed: string): string {
  const domain = trimSourceField(typed).toLowerCase();
  const label = "[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?";
  return domain.length <= 253 &&
    new RegExp(`^(?:${label}\\.)+(?!\\d+$)${label}$`).test(domain)
    ? domain
    : DOMAIN_PLACEHOLDER;
}
