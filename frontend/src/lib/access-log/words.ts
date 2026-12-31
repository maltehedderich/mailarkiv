import type { AccessOutcome, AccessRecord } from "#lib/api.js";
import { formatCount } from "#lib/format/count.js";

// The access log's words.

/** Who acted when no person did. */
export const ACTORS: Record<
  Exclude<AccessRecord["actor"], "person">,
  string
> = { host: "Command on the server", server: "MailArkiv" };

interface Action {
  verb: string;
  /**
   * What an action about something is about. The thing's own name replaces it
   * where the record has one. A request that was refused early has none.
   */
  about?: string;
}

/** Every action, in the groups and the order that the filter offers. */
export const ACTION_GROUPS: {
  label: string;
  actions: Record<string, Action>;
}[] = [
  {
    label: "Messages",
    actions: {
      message_open: { verb: "Opened", about: "a message" },
      original_download: { verb: "Downloaded", about: "a message" },
      attachment_download: {
        verb: "Downloaded an attachment of",
        about: "a message",
      },
      export_download: { verb: "Exported", about: "messages" },
      search: { verb: "Searched the archive" },
      message_import: { verb: "Imported", about: "a file" },
      message_delete: { verb: "Deleted", about: "messages" },
      processing_retry: { verb: "Retried processing of", about: "messages" },
    },
  },
  {
    label: "Signing in",
    actions: {
      sign_in_password: { verb: "Signed in with a password" },
      sign_in_provider: { verb: "Signed in through a provider" },
      sign_out: { verb: "Signed out" },
    },
  },
  {
    label: "Accounts",
    actions: {
      account_create: { verb: "Created", about: "an account" },
      account_set_password: {
        verb: "Set the password of",
        about: "an account",
      },
      account_disable: { verb: "Disabled", about: "an account" },
      account_enable: { verb: "Enabled", about: "an account" },
      account_blocked: {
        verb: "10 wrong passwords blocked",
        about: "an account",
      },
    },
  },
  {
    label: "Mailboxes",
    actions: {
      imap_source_add: { verb: "Added", about: "a mailbox" },
      imap_source_edit: { verb: "Changed", about: "a mailbox" },
      imap_source_pause: { verb: "Paused", about: "a mailbox" },
      imap_source_resume: { verb: "Resumed", about: "a mailbox" },
      imap_source_sync: { verb: "Started a sync of", about: "a mailbox" },
      imap_source_remove: { verb: "Removed", about: "a mailbox" },
      imap_source_sign_in: {
        verb: "Signed in at Google for",
        about: "a mailbox",
      },
      oauth_client_save: { verb: "Saved the Google client" },
    },
  },
  {
    label: "Mail servers",
    actions: {
      smtp_source_add: { verb: "Added", about: "a mail server" },
      smtp_source_edit: { verb: "Changed", about: "a mail server" },
      smtp_source_replace_address: {
        verb: "Replaced the address of",
        about: "a mail server",
      },
      smtp_source_remove: { verb: "Removed", about: "a mail server" },
    },
  },
  {
    label: "Access log and upkeep",
    actions: {
      access_log_open: { verb: "Opened the access log" },
      access_log_download: { verb: "Downloaded the access log" },
      recording_on: { verb: "Recording turned on" },
      recording_off: { verb: "Recording turned off" },
      integrity_check_start: { verb: "Started an integrity check" },
      search_rebuild_start: { verb: "Started an index rebuild" },
    },
  },
];

const ACTIONS = new Map(
  ACTION_GROUPS.flatMap(({ actions }) => Object.entries(actions)),
);

/**
 * What an action is called apart from any record, or its name when a newer
 * version recorded it.
 */
export function actionLabel(name: string): string {
  const { verb, about } = ACTIONS.get(name) ?? { verb: name };
  return about === undefined ? verb : `${verb} ${about}`;
}

/** What a record is about, for the screen to set apart from its own words. */
export type About =
  | { kind: "nothing" }
  | { kind: "words"; text: string }
  | { kind: "message"; id: number }
  | { kind: "account"; what: string; email: string }
  | {
      kind: "source";
      what: string;
      name: string;
      removed: boolean;
      href: string | null;
    };

const SOURCES = {
  imap: { what: "the mailbox", href: "/sources/" },
  smtp: { what: "the mail server", href: "/sources/smtp/" },
};

/** An action's words, or its name when a newer version recorded it. */
export function actionWords(record: AccessRecord): {
  verb: string;
  about: About;
} {
  const { verb, about } = ACTIONS.get(record.action) ?? {
    verb: record.action,
  };
  return { verb, about: aboutOf(record, about) };
}

function aboutOf(record: AccessRecord, unnamed: string | undefined): About {
  if (record.messageId !== null)
    return { kind: "message", id: record.messageId };
  if (record.messages > 0)
    return { kind: "words", text: `${formatCount(record.messages)} messages` };
  if (record.aboutAccountEmail !== null)
    return {
      kind: "account",
      what: "the account",
      email: record.aboutAccountEmail,
    };
  if (record.source !== null) {
    const { type, id, name, removed } = record.source;
    const { what, href } = SOURCES[type];
    return name === null
      ? { kind: "words", text: `${what} ${id}, which doesn't exist` }
      : {
          kind: "source",
          what,
          name,
          removed,
          href: removed ? null : `${href}${id}`,
        };
  }
  return unnamed === undefined
    ? { kind: "nothing" }
    : { kind: "words", text: unnamed };
}

export const OUTCOMES: Record<
  AccessOutcome,
  {
    word: string;
    tone: "ok" | "neutral" | "warn" | "bad";
    /** What the word leaves open, for a note under the list. */
    note?: string;
  }
> = {
  done: { word: "Done", tone: "ok" },
  refused: { word: "Refused", tone: "warn" },
  failed: { word: "Failed", tone: "bad" },
  cut: {
    word: "Cut off",
    tone: "warn",
    note: "Cut off: the connection ended before everything had arrived. Part of it may have been seen.",
  },
  unknown: {
    word: "Unknown",
    tone: "neutral",
    note: "Unknown: MailArkiv was still working on it when this page loaded, or stopped before it ended.",
  },
};

/** In place of the list. */
export const CLOSED = {
  what: "The access log is closed, because the license has ended.",
  next: "MailArkiv still records who does what. Renew the license to open the log again.",
};

export const OFF = "This server doesn't keep an access log.";

/** How many records match, over a filtered list. */
export function matchWords(total: number): string {
  if (total === 0) return "No records match.";
  return total === 1
    ? "1 record matches."
    : `${formatCount(total)} records match.`;
}

export const NOT_DOWNLOADED = "The CSV file wasn't downloaded.";
