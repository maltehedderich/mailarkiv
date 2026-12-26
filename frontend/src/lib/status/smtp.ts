import type { RefusalReason, RefusedDeliveries, SmtpStatus } from "#lib/api.js";

import type { CategoryWords } from "./categories.js";
import type { StateWords } from "./search.js";

export const INTAKE_WORDS: Record<SmtpStatus["intake"], StateWords> = {
  listening: { word: "Listening", tone: "ok" },
  off: { word: "Off", tone: "neutral" },
};

// The sender keeps a refused message, so once the cause is gone nobody has to
// send it again.
const TRIES_AGAIN = "The mail server tries again by itself.";

// A Record over the closed union makes a new reason fail type checking until
// it has a name, explanation, and next step.
export const REFUSAL_WORDS: Record<RefusalReason, CategoryWords> = {
  unknown_address: {
    name: "Unknown address",
    meaning:
      "A mail server delivered to an address that no source has, such as one that was replaced.",
    nextStep:
      "Compare the address in the mail server with the one on the source's page. Copies already queued for an old address are refused until the mail server gives up on them.",
  },
  network_not_allowed: {
    name: "Network not allowed",
    meaning:
      "A mail server used a source's address from a network that this source doesn't allow.",
    nextStep:
      "If the source's own mail server sent it, add the network it connects from to the source.",
  },
  no_encryption: {
    name: "No encryption",
    meaning:
      "A mail server tried to deliver without STARTTLS. MailArkiv takes mail only over an encrypted connection.",
    nextStep:
      "Turn on encryption for deliveries to MailArkiv in the mail server. In Postfix, that is smtp_tls_security_level = may.",
  },
  tls_failed: {
    name: "Encryption failed",
    meaning:
      "A mail server and MailArkiv couldn't agree on an encrypted connection.",
    nextStep:
      "Check that the mail server supports TLS 1.2 or 1.3, and that it accepts MailArkiv's certificate. The server log has the exact error.",
  },
  interrupted: {
    name: "Delivery interrupted",
    meaning:
      "The connection ended before the whole message had arrived, so none of it was stored.",
    nextStep:
      "None if the next try worked. Otherwise look for a slow or faulty connection. MailArkiv ends a connection after 5 minutes without data, and after 1 hour in any case.",
  },
  storage_full: {
    name: "Storage full",
    meaning: "The disk holding the archive ran out of space during a delivery.",
    nextStep: `Free disk space. ${TRIES_AGAIN}`,
  },
  storage_write_failed: {
    name: "Storage write failed",
    meaning:
      "The server couldn't write a delivered message to its storage location, such as through denied permissions.",
    nextStep: `Fix the storage location. ${TRIES_AGAIN}`,
  },
  catalog_write_failed: {
    name: "Catalog write failed",
    meaning: "The server couldn't record a delivered message in its catalog.",
    nextStep: `${TRIES_AGAIN} If this repeats, check the server log.`,
  },
};

/** Shown on Status and with the source itself. */
export const QUIET_WORDS: CategoryWords = {
  name: "Quiet",
  meaning:
    "No delivery for at least 24 hours. This can be normal, such as on a weekend.",
  nextStep:
    "If mail should have arrived, check that SMTP intake is on, and that the mail server runs and sends its copies here.",
};

export const CERTIFICATE_WORDS: CategoryWords = {
  name: "Certificate not loaded",
  meaning:
    "MailArkiv can't use the certificate files as they are now, so new connections still get the earlier certificate.",
  nextStep:
    "Check that both files are there, belong together, and can be read by the server. The server log has the exact error.",
};

export const EXPIRES_SOON_WORDS: CategoryWords = {
  name: "Certificate expires soon",
  meaning:
    "Less than a quarter of its lifetime is left, so its renewal may have failed. Once it expires, mail servers that check it stop delivering.",
  nextStep:
    "Check that the certificate is renewed, and that both new files are copied to where MailArkiv reads them.",
};

export const EXPIRED_WORDS: CategoryWords = {
  name: "Certificate expired",
  meaning:
    "Mail servers that check the certificate don't deliver, and keep their copies only for a limited time.",
  nextStep:
    "Renew the certificate, and copy both new files to where MailArkiv reads them. It uses them without a restart.",
};

export const TURNED_AWAY_NOTE =
  "No source allows the network they came from. Scanners try every open mail port, so these aren't counted as problems. If the latest address is your mail server's, add it to its source.";

/** The refusals that share a reason. */
export interface RefusalGroup {
  reason: RefusalReason;
  /** One for each source, in the server's order. */
  entries: RefusedDeliveries[];
}

/**
 * Groups refusals, so a reason's meaning and next step show once above its
 * sources. Groups keep the order of their first entry.
 */
export function groupRefusals(refused: RefusedDeliveries[]): RefusalGroup[] {
  const groups = new Map<RefusalReason, RefusalGroup>();
  for (const entry of refused) {
    let group = groups.get(entry.reason);
    if (group === undefined) {
      group = { reason: entry.reason, entries: [] };
      groups.set(entry.reason, group);
    }
    group.entries.push(entry);
  }
  return [...groups.values()];
}
