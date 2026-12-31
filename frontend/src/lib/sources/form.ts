import type {
  OAuthResult,
  Security,
  ServerFolder,
  SmtpSourceField,
  SmtpSourceInput,
  ImapSourceChange,
  ImapSourceField,
  SyncFailure,
} from "#lib/api.js";

// The add and edit forms' rules for the port, the folder choice, a mail
// server's networks, and what an edit sends.

export const DEFAULT_PORTS: Record<Security, number> = {
  tls: 993,
  starttls: 143,
};

/** Trim pasted padding from source text fields, never passwords or folder names. */
export function trimSourceField(value: string): string {
  return value.replace(
    /^[\p{White_Space}\u200B\uFEFF]+|[\p{White_Space}\u200B\uFEFF]+$/gu,
    "",
  );
}

/**
 * Keeps password managers out of a source form field that isn't a sign-in,
 * such as the server, or the edit form's password, which has no user name
 * beside it. Some managers ignore autocomplete="off" and take any field
 * before a password for the user name. There is no standard opt-out, so each
 * manager gets its own attribute.
 */
export const NO_PASSWORD_MANAGER = {
  autocomplete: "off",
  "data-1p-ignore": "",
  "data-bwignore": "",
  "data-lpignore": "true",
  "data-protonpass-ignore": "true",
} as const;

/**
 * The port field's text after the connection security switches. An empty
 * field or the old mode's default follows the switch. A port the
 * administrator typed stays.
 */
export function portAfterSwitch(
  port: string,
  from: Security,
  to: Security,
): string {
  const typed = trimSourceField(port);
  if (typed === "" || typed === String(DEFAULT_PORTS[from])) {
    return String(DEFAULT_PORTS[to]);
  }
  return port;
}

/**
 * Reads the port field as digits only. Anything else is null, which the
 * server refuses with the port named, as it does a number out of range.
 */
export function parsePort(text: string): number | null {
  const typed = trimSourceField(text);
  if (!/^\d+$/.test(typed)) return null;
  const port = Number(typed);
  return Number.isSafeInteger(port) ? port : null;
}

/** One folder in a form's checklist. Its name is untrusted. */
export interface FolderOption {
  name: string;
  /** Null when the server didn't report a count, or wasn't asked yet. */
  messages: number | null;
  chosen: boolean;
}

/**
 * A new source's choice: the server's folders in its order, with the one that
 * holds all mail checked, or INBOX where the server names none.
 */
export function firstChoice(folders: ServerFolder[]): FolderOption[] {
  const first = folders.find(({ allMail }) => allMail)?.name ?? "INBOX";
  return folders.map(({ name, messages }) => ({
    name,
    messages,
    chosen: name === first,
  }));
}

/** An edit's choice before the server is asked: the source's folders. */
export function currentChoice(names: string[]): FolderOption[] {
  return names.map((name) => ({ name, messages: null, chosen: true }));
}

/**
 * Adds the server's folders to an edit's choice. Each folder keeps its
 * choice, so one gone from the server stays until it's unchecked, and the
 * server's others follow, unchecked.
 */
export function widenChoice(
  current: FolderOption[],
  server: ServerFolder[],
): FolderOption[] {
  const counts = new Map(server.map(({ name, messages }) => [name, messages]));
  const listed = new Set(current.map(({ name }) => name));
  return [
    ...current.map((option) => ({
      ...option,
      messages: counts.get(option.name) ?? option.messages,
    })),
    ...server
      .filter(({ name }) => !listed.has(name))
      .map(({ name, messages }) => ({ name, messages, chosen: false })),
  ];
}

/**
 * Whether the edit form lists the server's folders as it opens, with the
 * stored details. Not after a rejected sign-in, where another attempt can
 * lock the account, so another attempt needs an administrator's action.
 * An unreadable password or access is skipped because it would fail the same
 * way.
 */
export function listsFoldersOnOpen(failure: SyncFailure | null): boolean {
  return (
    failure === null ||
    (failure.category !== "sign_in_rejected" &&
      failure.category !== "password_unreadable")
  );
}

export function chosenNames(options: FolderOption[]): string[] {
  return options.filter(({ chosen }) => chosen).map(({ name }) => name);
}

/**
 * The journal mailbox setting as an edit sends it: only when it differs. An
 * edit of anything else then can't undo a change made since the form opened.
 */
export function journalMailboxChange(
  before: boolean,
  now: boolean,
): Pick<ImapSourceChange, "journalMailbox"> {
  return now === before ? {} : { journalMailbox: now };
}

/** The line under a field the server refused, from its input rules. */
export const IMAP_FIELD_PROBLEMS: Record<ImapSourceField, string> = {
  name: "Enter a name of 1 to 100 characters.",
  host: "Enter the server's name or address.",
  port: "Enter a port from 1 to 65535.",
  security: "Choose TLS or STARTTLS.",
  user_name: "Enter the user name, with no control characters.",
  password: "Enter the mailbox's password, up to 1,024 bytes.",
  folders: "Choose at least one folder.",
  client_id:
    "Enter the client ID from Google, which ends in .apps.googleusercontent.com.",
  client_secret: "Enter the client secret from Google.",
};

/** The line under a mail server's field that was refused. */
export const SMTP_FIELD_PROBLEMS: Record<SmtpSourceField, string> = {
  name: IMAP_FIELD_PROBLEMS.name,
  networks:
    "Enter 1 to 100 IP addresses or ranges, each only once. A range can't cover every address.",
};

/**
 * The networks typed into the field, one per line. Neither an address nor a
 * range holds a space or a comma, so a pasted list may use those too.
 */
export function splitNetworks(text: string): string[] {
  return text.split(/[\s,]+/).filter((entry) => entry !== "");
}

/**
 * What an edit of a mail server sends: only the fields that differ. An edit of
 * one then can't undo a change made to another since the form opened.
 */
export function mailServerChange(
  before: SmtpSourceInput,
  now: SmtpSourceInput,
): Partial<SmtpSourceInput> {
  const change: Partial<SmtpSourceInput> = {};
  if (now.name !== before.name) change.name = now.name;
  if (now.networks.join("\n") !== before.networks.join("\n")) {
    change.networks = now.networks;
  }
  if (now.journalReports !== before.journalReports) {
    change.journalReports = now.journalReports;
  }
  return change;
}

/**
 * Whether a name keeps the server's rule: 1 to 100 code points after
 * trimming. Checked before saving.
 */
export function isValidName(name: string): boolean {
  const length = [...trimSourceField(name)].length;
  return length >= 1 && length <= 100;
}

/** What a form shows below its button after an attempt that didn't succeed. */
export type FormOutcome =
  | Exclude<
      OAuthResult<never>,
      { kind: "ok" | "session_ended" | "invalid_fields" }
    >
  /** Google sent the browser back without a code. */
  | { kind: "access_denied" };
