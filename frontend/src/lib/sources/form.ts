import type {
  ImapSource,
  OAuthResult,
  Security,
  ServerFolder,
  SmtpSourceField,
  SmtpSourceInput,
  ImapSourceChange,
  ImapSourceField,
  SyncFailure,
} from "#lib/api.js";
import { formatCount } from "#lib/format/count.js";
import { displayText } from "#lib/format/untrusted.js";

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
 * A new source's choice: the server's folders in its order, all checked except
 * Trash, Spam, and those that others share with the mailbox. The mailbox's own
 * folder with all mail is checked alone, because it has its other folders'
 * messages. If nothing else is left, nothing is checked, so nobody collects
 * Trash, Spam, or other people's mail without deciding to.
 */
export function firstChoice(folders: ServerFolder[]): FolderOption[] {
  const all = ownAllMail(folders);
  return folders.map((folder) => ({
    name: folder.name,
    messages: folder.messages,
    chosen:
      all === undefined
        ? !folder.trash && !folder.spam && !folder.shared
        : folder === all,
  }));
}

/** The folder with all of the mailbox's own mail, if the server marks one. */
export function ownAllMail(folders: ServerFolder[]): ServerFolder | undefined {
  return folders.find(({ allMail, shared }) => allMail && !shared);
}

/**
 * The names of the folders that firstChoice leaves out where no folder has all
 * mail. A shared one is only that, even if it holds someone's trash. A folder
 * below another one in the same list goes without saying.
 */
export function leftOut(folders: ServerFolder[]): {
  shared: string[];
  trashOrSpam: string[];
} {
  // The server doesn't pass its delimiter on. A slash or backslash in any name
  // is one, and only without them a dot, which people also use in names.
  const delimiter =
    ["/", "\\"].find((mark) =>
      folders.some(({ name }) => name.includes(mark)),
    ) ?? ".";
  const outermost = (some: ServerFolder[]) => {
    const names = some.map(({ name }) => name);
    return names.filter(
      (name) => !names.some((other) => name.startsWith(other + delimiter)),
    );
  };
  return {
    shared: outermost(folders.filter(({ shared }) => shared)),
    trashOrSpam: outermost(
      folders.filter(({ trash, spam, shared }) => !shared && (trash || spam)),
    ),
  };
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

/**
 * Whether a mailbox goes on once someone saves its password again. Without the
 * server's key, no password can be read or saved, so the key comes first.
 */
export function needsNewPassword(
  source: Pick<ImapSource, "signIn" | "state" | "failure">,
  hasKey: boolean,
): boolean {
  return (
    source.signIn === "password" &&
    source.state === "needs_attention" &&
    hasKey &&
    !listsFoldersOnOpen(source.failure)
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
  user_name: "Enter the user name.",
  password: "Enter the mailbox's password.",
  folders: "Choose at least one folder, and at most 1,000.",
  client_id:
    "Enter the client ID from Google, which ends in .apps.googleusercontent.com.",
  client_secret: "Enter the client secret from Google.",
};

/** The most bytes that the server takes in a user name or a password. */
const MAX_SIGN_IN_BYTES = 1024;

/**
 * The line under a refused field of a mailbox. A user name or password that has
 * a rarer problem than being empty gets a line about that. `typed` is what was
 * sent.
 */
export function imapFieldProblem(
  field: ImapSourceField,
  typed: { userName?: string; password?: string },
): string {
  if (field === "user_name" && /\p{Cc}/u.test(typed.userName ?? "")) {
    return "The user name has a hidden character in it, such as a tab. Type it instead of pasting it.";
  }
  const value = { user_name: typed.userName, password: typed.password };
  if (field === "user_name" || field === "password") {
    const { length } = new TextEncoder().encode(value[field]);
    if (length > MAX_SIGN_IN_BYTES) {
      return `Too long. MailArkiv takes at most ${formatCount(MAX_SIGN_IN_BYTES)} bytes, and this has ${formatCount(length)}.`;
    }
  }
  return IMAP_FIELD_PROBLEMS[field];
}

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

/** The most entries a source takes, and the most that a refusal names. */
const MAX_NETWORKS = 100;
const NETWORKS_NAMED = 3;

/**
 * The line under a mail server's networks after the server refused them, which
 * names only the field. It names the entries that must change where that's
 * certain. The rest, such as one network in two spellings, gets the general
 * line. Only the server decides, so don't call this before it has refused.
 */
export function networksProblem(entries: string[]): string {
  if (entries.length > MAX_NETWORKS) {
    return `Enter at most ${MAX_NETWORKS} addresses and ranges. This is ${formatCount(entries.length)}.`;
  }
  const texts = entries.map((entry) => trimSourceField(entry) || entry);
  const bits = texts.map(networkBits);
  const unreadable = texts.filter((_, index) => bits[index] === null);
  if (unreadable.length > 0) {
    return `Not an IP address or range: ${named(unreadable)}.`;
  }
  const everyAddress = texts.filter((_, index) => bits[index] === 0);
  if (everyAddress.length > 0) {
    return `Change ${named(everyAddress)}. A range can't cover every address.`;
  }
  const repeated = texts.filter((text, index) => texts.indexOf(text) < index);
  if (repeated.length > 0) return `Listed twice: ${named(repeated)}.`;
  return SMTP_FIELD_PROBLEMS.networks;
}

function named(entries: string[]): string {
  const different = [...new Set(entries)];
  const shown = different.slice(0, NETWORKS_NAMED).map(visible).join(", ");
  const more = different.length - NETWORKS_NAMED;
  return more > 0 ? `${shown} and ${formatCount(more)} more` : shown;
}

/**
 * An entry with a code for each character that has no shape, such as a pasted
 * zero-width space. Without it, a refused address could look like a good one.
 */
function visible(entry: string): string {
  const coded = entry.replace(
    /\p{Default_Ignorable_Code_Point}/gu,
    (character) =>
      `U+${character.codePointAt(0)?.toString(16).toUpperCase().padStart(4, "0")}`,
  );
  return displayText(coded).text;
}

/** An address's or range's prefix length, or null when it's neither. */
function networkBits(entry: string): number | null {
  const slash = entry.lastIndexOf("/");
  const address = slash === -1 ? entry : entry.slice(0, slash);
  const longest = addressBits(address);
  if (longest === null || slash === -1) return longest;
  const prefix = entry.slice(slash + 1);
  if (!/^(0|[1-9]\d{0,2})$/.test(prefix)) return null;
  return Number(prefix) <= longest ? Number(prefix) : null;
}

/** What the server makes of entries such as 10.0.0.5/24, for the form to say. */
export interface WidenedNetworks {
  /** A line each, for a few of them. */
  lines: string[];
  /** How to allow a single address instead. */
  nextStep: string;
}

/**
 * The ranges that were typed as one address in them. The server saves the whole
 * range, so more machines may deliver than the entry seems to name. Null when
 * there are none. Entries that the server refuses don't count.
 */
export function widenedNetworks(entries: string[]): WidenedNetworks | null {
  const widened = entries.flatMap((entry) => widenedNetwork(entry) ?? []);
  if (widened.length === 0) return null;
  const lines = widened
    .slice(0, NETWORKS_NAMED)
    .map(
      ({ entry, network, addresses }) =>
        `${entry} is saved as ${network}, a range of ${addresses} addresses.`,
    );
  const more = widened.length - lines.length;
  if (more > 0) {
    lines.push(
      `${formatCount(more)} more ${more === 1 ? "entry is" : "entries are"} saved as a whole range too.`,
    );
  }
  const [{ entry }] = widened;
  const slash = entry.lastIndexOf("/");
  return {
    lines,
    nextStep:
      widened.length === 1
        ? `To allow only ${entry.slice(0, slash)}, leave out ${entry.slice(slash)}.`
        : "To allow only one address, leave out its slash and the number after it.",
  };
}

function widenedNetwork(
  untrimmed: string,
): { entry: string; network: string; addresses: string } | null {
  const entry = trimSourceField(untrimmed);
  const bits = networkBits(entry);
  if (bits === null || !entry.includes("/")) return null;
  const address = entry.slice(0, entry.lastIndexOf("/"));
  const typed = addressValue(address);
  // As the server does, a range of IPv4 addresses in IPv6 form is one of IPv4.
  const mapped = typed.size === 128 && typed.value >> 32n === 0xffffn;
  const isIPv4 = typed.size === 32 || (mapped && bits >= 96);
  const free = BigInt(typed.size - bits);
  const prefix = (isIPv4 ? 32 : 128) - Number(free);
  const first = (typed.value >> free) << free;
  // The server refuses a range of every address.
  if (prefix === 0 || first === typed.value) return null;
  return {
    entry,
    network: `${isIPv4 ? ipv4Text(first) : ipv6Text(first)}/${prefix}`,
    addresses:
      free <= 32n ? formatCount(2 ** Number(free)) : "more than 4 billion",
  };
}

/** Reads an address that addressBits accepts. */
function addressValue(address: string): { value: bigint; size: 32 | 128 } {
  if (!address.includes(":")) {
    const value = address
      .split(".")
      .reduce((sum, part) => (sum << 8n) | BigInt(part), 0n);
    return { value, size: 32 };
  }
  // The URL has every group in hex, and at most one gap.
  const [head, tail] = ipv6Host(address).split("::");
  const groups = (part: string | undefined) =>
    part === undefined || part === "" ? [] : part.split(":");
  const gap = 8 - groups(head).length - groups(tail).length;
  const all = [
    ...groups(head),
    ...Array.from({ length: gap }, () => "0"),
    ...groups(tail),
  ];
  const value = all.reduce(
    (sum, group) => (sum << 16n) | BigInt(`0x${group}`),
    0n,
  );
  return { value, size: 128 };
}

function ipv4Text(value: bigint): string {
  return [24n, 16n, 8n, 0n].map((shift) => (value >> shift) & 0xffn).join(".");
}

function ipv6Text(value: bigint): string {
  const groups = Array.from({ length: 8 }, (_, index) =>
    ((value >> BigInt(16 * (7 - index))) & 0xffffn).toString(16),
  );
  return ipv6Host(groups.join(":"));
}

/** An IPv6 address in its short form, which the server also uses. */
function ipv6Host(address: string): string {
  return new URL(`http://[${address}]/`).hostname.slice(1, -1);
}

/** 32 for an IPv4 address and 128 for an IPv6 one. */
function addressBits(address: string): 32 | 128 | null {
  if (/^(0|[1-9]\d{0,2})(\.(0|[1-9]\d{0,2})){3}$/.test(address)) {
    return address.split(".").every((part) => Number(part) <= 255) ? 32 : null;
  }
  // The characters are checked first, so nothing can close the brackets.
  return /^[\da-f:.]*:[\da-f:.]*$/i.test(address) &&
    URL.canParse(`http://[${address}]/`)
    ? 128
    : null;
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
