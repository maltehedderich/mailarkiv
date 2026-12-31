import type {
  CollectionCategory,
  ImapSourceState,
  SignInKind,
} from "#lib/api.js";

// Records over the closed unions make a new state or category fail type
// checking until it has words. The text has no closing period so screens can
// join or punctuate it.

export const STATE_WORDS: Record<ImapSourceState, string> = {
  waiting: "Waiting",
  syncing: "Syncing",
  retrying: "Retrying",
  limit_reached: "Daily limit reached",
  needs_attention: "Needs attention",
  paused: "Paused",
};

export interface CategoryWords {
  label: string;
  whatHappened: string;
  whatMailArkivDoes: string;
  nextStep: string;
}

export const CATEGORY_WORDS: Record<CollectionCategory, CategoryWords> = {
  server_not_reachable: {
    label: "Server not reachable",
    whatHappened:
      "The server name couldn't be resolved, or the connection was refused or got no route",
    whatMailArkivDoes: "Retries",
    nextStep: "Check the server address and the network",
  },
  secure_connection_failed: {
    label: "Secure connection failed",
    whatHappened:
      "The handshake failed, the certificate isn't trusted, has expired, or names another server, or STARTTLS isn't offered",
    whatMailArkivDoes: "Retries",
    nextStep:
      "Fix the server's certificate, or add its issuer to the host's trusted certificates",
  },
  sign_in_rejected: {
    label: "Sign-in rejected",
    whatHappened: "The mail server refused the user name or password",
    whatMailArkivDoes: "Stops until an administrator acts",
    nextStep: "Save the mailbox's current password",
  },
  password_unreadable: {
    label: "Stored sign-in can't be read",
    whatHappened:
      "The server has no key, or the stored password can't be decrypted with its key",
    whatMailArkivDoes: "Stops until an administrator acts",
    nextStep: "Start the server with the right key, or save the password again",
  },
  timed_out: {
    label: "Timed out",
    whatHappened: "The server sent no data within the time limit",
    whatMailArkivDoes: "Retries",
    nextStep: "If this repeats, check the network and the mail server",
  },
  server_error: {
    label: "Server error",
    whatHappened:
      "The server returned an error or an unexpected reply, or closed the connection",
    whatMailArkivDoes: "Retries",
    nextStep:
      "Read the server's reply on the source. If this repeats, check the mail server",
  },
  folder_unavailable: {
    label: "Folder unavailable",
    whatHappened: "A chosen folder doesn't exist or can't be opened",
    whatMailArkivDoes: "Tries again each sync; other folders continue",
    nextStep: "Add the folder's new name, or remove it",
  },
  storage_full: {
    label: "Storage full",
    whatHappened: "The disk holding the archive ran out of space",
    whatMailArkivDoes: "Retries",
    nextStep: "Free disk space",
  },
  storage_write_failed: {
    label: "Storage write failed",
    whatHappened: "The server could not write to its storage location",
    whatMailArkivDoes: "Retries",
    nextStep: "Fix the storage location, such as its permissions",
  },
  catalog_write_failed: {
    label: "Catalog write failed",
    whatHappened:
      "The message was stored but its catalog entry was not written",
    whatMailArkivDoes: "Retries",
    nextStep: "If this repeats, check the server log",
  },
  message_unavailable: {
    label: "Message unavailable",
    whatHappened: "The server didn't return one message",
    whatMailArkivDoes: "Tries again each sync; later messages continue",
    nextStep:
      "None if it passes. If it repeats, check the message on the mail server",
  },
  message_too_large: {
    label: "Message too large",
    whatHappened: "A message is over 150,000,000 bytes",
    whatMailArkivDoes: "Doesn't retry",
    nextStep: "Keep the message in the mailbox, or save it elsewhere",
  },
  message_removed: {
    label: "Removed before it was archived",
    whatHappened: "A message waiting for retry was removed from the mailbox",
    whatMailArkivDoes: "Doesn't retry",
    nextStep: "None. The archive doesn't have this message",
  },
};

/**
 * The rows that depend on how a mailbox signs in and on where they show. The
 * labels don't, because Status shows them without the sign-in.
 */
type Advice = Partial<Pick<CategoryWords, "whatHappened" | "nextStep">>;

/** A Google mailbox has no password to save again. */
const GOOGLE_UNREADABLE: Advice = {
  whatHappened:
    "The server has no key, or the mailbox's stored access or the Google client can't be decrypted with its key",
  nextStep:
    "Start the server with the right key, or enter the Google client under Sources and connect the mailbox again",
};

/** On Sources itself, which has the link to the client. */
const GOOGLE_UNREADABLE_ON_LIST: Advice = {
  ...GOOGLE_UNREADABLE,
  nextStep:
    "Start the server with the right key, or enter the Google client and connect the mailbox again",
};

/** What Google or its mail server refused, which only the reply tells. */
type GoogleRefusal = "client" | "access" | "token";

const GOOGLE_REFUSED: Record<GoogleRefusal, Required<Advice>> = {
  client: {
    whatHappened:
      "Google doesn't accept the Google client. It was deleted or disabled, or its secret is wrong",
    nextStep: "Change the Google client",
  },
  access: {
    whatHappened: "Google no longer accepts the mailbox's stored access",
    nextStep: "Connect the mailbox again",
  },
  token: {
    whatHappened:
      "The mail server refused the access that Google had just given",
    nextStep:
      "For Google Workspace, check that IMAP is on. Then press Sync now",
  },
};

/** What differs while a mailbox is being added, when nothing is stored yet. */
const GOOGLE_ATTEMPT_REFUSED: Record<GoogleRefusal, Advice> = {
  client: {},
  access: {
    whatHappened: "Google refused to finish the sign-in",
    nextStep: "Start the sign-in at Google again",
  },
  token: {
    nextStep:
      "For Google Workspace, check that IMAP is on. Then start the sign-in again",
  },
};

const PASSWORD_ATTEMPT_REFUSED: Advice = {
  nextStep:
    "Check the user name and password, then try again. Some providers want an app password, or have IMAP turned off at first",
};

/** Whether Google's reply says that it doesn't accept the OAuth client. */
export function clientRefused(reply: string | null): boolean {
  return reply !== null && /^(invalid|deleted|disabled)_client\b/.test(reply);
}

/**
 * Google's token service sends an OAuth code such as invalid_grant, with or
 * without a description. Its mail server sends JSON, or a code in brackets.
 */
function googleRefusal(reply: string | null): GoogleRefusal {
  if (clientRefused(reply)) return "client";
  return reply === null || /^[a-z]+(_[a-z]+)+(:|$)/.test(reply)
    ? "access"
    : "token";
}

/**
 * For a stored source. `reply` and `onList`, which means in the list on
 * Sources, change the words only for Google.
 */
export function categoryWords(
  category: CollectionCategory,
  signIn: SignInKind,
  reply: string | null = null,
  onList = false,
): CategoryWords {
  return {
    ...CATEGORY_WORDS[category],
    ...(signIn === "google" ? googleAdvice(category, reply, onList) : {}),
  };
}

function googleAdvice(
  category: CollectionCategory,
  reply: string | null,
  onList: boolean,
): Advice {
  switch (category) {
    case "sign_in_rejected":
      return GOOGLE_REFUSED[googleRefusal(reply)];
    case "password_unreadable":
      return onList ? GOOGLE_UNREADABLE_ON_LIST : GOOGLE_UNREADABLE;
    default:
      return {};
  }
}

/** For an attempt in a form, which has saved nothing. */
export function attemptWords(
  category: CollectionCategory,
  signIn: SignInKind,
  reply: string | null = null,
): CategoryWords {
  return {
    ...categoryWords(category, signIn, reply),
    ...attemptAdvice(category, signIn, reply),
  };
}

function attemptAdvice(
  category: CollectionCategory,
  signIn: SignInKind,
  reply: string | null,
): Advice {
  switch (category) {
    case "sign_in_rejected":
      return signIn === "google"
        ? GOOGLE_ATTEMPT_REFUSED[googleRefusal(reply)]
        : PASSWORD_ATTEMPT_REFUSED;
    case "server_error":
      return {
        nextStep: "Try again. If this repeats, check the mail server",
      };
    default:
      return {};
  }
}
