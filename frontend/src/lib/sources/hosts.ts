import { trimSourceField } from "./form.js";

// Also the names that people enter in place of the IMAP server's.
const REFUSING_HOSTS = new Map<string, "google" | "microsoft">([
  ["imap.gmail.com", "google"],
  ["imap.googlemail.com", "google"],
  ["gmail.com", "google"],
  ["smtp.gmail.com", "google"],
  ["outlook.office365.com", "microsoft"],
  ["outlook.office.com", "microsoft"],
  ["imap-mail.outlook.com", "microsoft"],
  ["imap.outlook.com", "microsoft"],
  ["smtp.office365.com", "microsoft"],
]);

/** Who runs a mail host that refuses a mailbox's own password. */
export function refusesPasswords(host: string): "google" | "microsoft" | null {
  // A trailing dot only marks a name as complete.
  const name = trimSourceField(host).toLowerCase().replace(/\.$/, "");
  return REFUSING_HOSTS.get(name) ?? null;
}
