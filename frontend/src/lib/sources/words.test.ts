import { describe, expect, test } from "vitest";

import { SYNC_CATEGORIES } from "#lib/api.js";

import {
  attemptWords,
  CATEGORY_WORDS,
  categoryWords,
  clientRefused,
  STATE_WORDS,
} from "./words";

// The expected words are written out in full, so a copy change has to be
// made here too.

describe("STATE_WORDS", () => {
  test("names every state", () => {
    expect(STATE_WORDS).toEqual({
      waiting: "Waiting",
      syncing: "Syncing",
      retrying: "Retrying",
      limit_reached: "Daily limit reached",
      needs_attention: "Needs attention",
      paused: "Paused",
    });
  });
});

describe("CATEGORY_WORDS", () => {
  const table: [string, string, string, string, string][] = [
    [
      "server_not_reachable",
      "Server not reachable",
      "The server name couldn't be resolved, or the connection was refused or got no route",
      "Retries",
      "Check the server address and the network",
    ],
    [
      "secure_connection_failed",
      "Secure connection failed",
      "The handshake failed, the certificate isn't trusted, has expired, or names another server, or STARTTLS isn't offered",
      "Retries",
      "Fix the server's certificate, or add its issuer to the host's trusted certificates",
    ],
    [
      "sign_in_rejected",
      "Sign-in rejected",
      "The mail server refused the user name or password",
      "Stops until an administrator acts",
      "Save the mailbox's current password",
    ],
    [
      "password_unreadable",
      "Stored sign-in can't be read",
      "The server has no key, or the stored password can't be decrypted with its key",
      "Stops until an administrator acts",
      "Start the server with the right key, or save the password again",
    ],
    [
      "timed_out",
      "Timed out",
      "The server sent no data within the time limit",
      "Retries",
      "If this repeats, check the network and the mail server",
    ],
    [
      "server_error",
      "Server error",
      "The server returned an error or an unexpected reply, or closed the connection",
      "Retries",
      "Read the server's reply on the source. If this repeats, check the mail server",
    ],
    [
      "folder_unavailable",
      "Folder unavailable",
      "A chosen folder doesn't exist or can't be opened",
      "Tries again each sync; other folders continue",
      "Add the folder's new name, or remove it",
    ],
    [
      "storage_full",
      "Storage full",
      "The disk holding the archive ran out of space",
      "Retries",
      "Free disk space",
    ],
    [
      "storage_write_failed",
      "Storage write failed",
      "The server could not write to its storage location",
      "Retries",
      "Fix the storage location, such as its permissions",
    ],
    [
      "catalog_write_failed",
      "Catalog write failed",
      "The message was stored but its catalog entry was not written",
      "Retries",
      "If this repeats, check the server log",
    ],
    [
      "message_unavailable",
      "Message unavailable",
      "The server didn't return one message",
      "Tries again each sync; later messages continue",
      "None if it passes. If it repeats, check the message on the mail server",
    ],
    [
      "message_too_large",
      "Message too large",
      "A message is over 150,000,000 bytes",
      "Doesn't retry",
      "Keep the message in the mailbox, or save it elsewhere",
    ],
    [
      "message_removed",
      "Removed before it was archived",
      "A message waiting for retry was removed from the mailbox",
      "Doesn't retry",
      "None. The archive doesn't have this message",
    ],
  ];

  test("covers exactly the categories in the table", () => {
    expect(Object.keys(CATEGORY_WORDS).sort()).toEqual(
      table.map(([category]) => category).sort(),
    );
  });

  test.each(table)(
    "%s has the table's words",
    (category, label, whatHappened, whatMailArkivDoes, nextStep) => {
      expect(CATEGORY_WORDS[category as keyof typeof CATEGORY_WORDS]).toEqual({
        label,
        whatHappened,
        whatMailArkivDoes,
        nextStep,
      });
    },
  );
});

// As internal/oauth and internal/collect pass them on. Google's token service
// sends an OAuth code with a description, its mail server sends the rest.
const WRONG_SECRET = "invalid_client: Unauthorized";
const DELETED_CLIENT = "deleted_client: The OAuth client was deleted.";
const DISABLED_CLIENT = "disabled_client: The OAuth client was disabled.";
const ACCESS_ENDED = "invalid_grant: Token has been expired or revoked.";
const BAD_CODE = "invalid_grant: Malformed auth code.";
const TOKEN_REFUSED =
  '{"status":"400","schemes":"Bearer","scope":"https://mail.google.com/"}';
const SIGN_IN_REFUSED = "[AUTHENTICATIONFAILED] Invalid credentials (Failure)";

const CLIENT_WORDS = {
  whatHappened:
    "Google doesn't accept the Google client. It was deleted or disabled, or its secret is wrong",
  nextStep: "Change the Google client",
};

describe("clientRefused", () => {
  test.each([WRONG_SECRET, DELETED_CLIENT, DISABLED_CLIENT, "invalid_client"])(
    "is true for %s",
    (reply) => {
      expect(clientRefused(reply)).toBe(true);
    },
  );

  test.each([
    null,
    "",
    ACCESS_ENDED,
    "unauthorized_client: Unauthorized",
    TOKEN_REFUSED,
    SIGN_IN_REFUSED,
    "[ALERT] invalid_client",
  ])("is false for %s", (reply) => {
    expect(clientRefused(reply)).toBe(false);
  });
});

describe("categoryWords", () => {
  test("are the table's for a mailbox with a password, whatever the reply", () => {
    for (const reply of [null, SIGN_IN_REFUSED, WRONG_SECRET]) {
      expect(categoryWords("sign_in_rejected", "password", reply)).toEqual(
        CATEGORY_WORDS.sign_in_rejected,
      );
    }
  });

  test("are the table's for a Google mailbox where nothing differs", () => {
    expect(categoryWords("timed_out", "google")).toEqual(
      CATEGORY_WORDS.timed_out,
    );
    expect(
      categoryWords(
        "server_error",
        "google",
        "[ALERT] Your account is not enabled for IMAP use.",
      ),
    ).toEqual(CATEGORY_WORDS.server_error);
  });

  test.each([WRONG_SECRET, DELETED_CLIENT, DISABLED_CLIENT])(
    "blame the client for %s",
    (reply) => {
      expect(categoryWords("sign_in_rejected", "google", reply)).toEqual({
        label: "Sign-in rejected",
        whatMailArkivDoes: "Stops until an administrator acts",
        ...CLIENT_WORDS,
      });
    },
  );

  test.each([
    ACCESS_ENDED,
    "invalid_grant",
    "unauthorized_client: Unauthorized",
    null,
  ])("ask to connect a Google mailbox again for %s", (reply) => {
    expect(categoryWords("sign_in_rejected", "google", reply)).toEqual({
      label: "Sign-in rejected",
      whatHappened: "Google no longer accepts the mailbox's stored access",
      whatMailArkivDoes: "Stops until an administrator acts",
      nextStep: "Connect the mailbox again",
    });
  });

  test.each([TOKEN_REFUSED, SIGN_IN_REFUSED])(
    "name the mail server for %s",
    (reply) => {
      expect(categoryWords("sign_in_rejected", "google", reply)).toEqual({
        label: "Sign-in rejected",
        whatHappened:
          "The mail server refused the access that Google had just given",
        whatMailArkivDoes: "Stops until an administrator acts",
        nextStep:
          "For Google Workspace, check that IMAP is on. Then press Sync now",
      });
    },
  );

  test("never ask for a password in a Google mailbox, and keep the labels", () => {
    expect(categoryWords("password_unreadable", "google")).toEqual({
      label: "Stored sign-in can't be read",
      whatHappened:
        "The server has no key, or the mailbox's stored access or the Google client can't be decrypted with its key",
      whatMailArkivDoes: "Stops until an administrator acts",
      nextStep:
        "Start the server with the right key, or enter the Google client under Sources and connect the mailbox again",
    });
  });

  test("don't send anyone to Sources who is there", () => {
    expect(
      categoryWords("password_unreadable", "google", null, true).nextStep,
    ).toBe(
      "Start the server with the right key, or enter the Google client and connect the mailbox again",
    );
    for (const signIn of ["password", "google"] as const) {
      for (const category of SYNC_CATEGORIES) {
        const { nextStep } = categoryWords(category, signIn, null, true);
        expect(nextStep).not.toContain("under Sources");
      }
    }
  });
});

describe("attemptWords", () => {
  test("never ask to save a password that was refused before saving", () => {
    expect(
      attemptWords("sign_in_rejected", "password", SIGN_IN_REFUSED),
    ).toMatchObject({
      label: "Sign-in rejected",
      whatHappened: "The mail server refused the user name or password",
      nextStep:
        "Check the user name and password, then try again. Some providers want an app password, or have IMAP turned off at first",
    });
  });

  test.each(["password", "google"] as const)(
    "don't send anyone to a source's page after a server error with %s",
    (signIn) => {
      expect(
        attemptWords("server_error", signIn, "[UNAVAILABLE] Try again later"),
      ).toMatchObject({
        label: "Server error",
        whatHappened: CATEGORY_WORDS.server_error.whatHappened,
        nextStep: "Try again. If this repeats, check the mail server",
      });
    },
  );

  test.each([WRONG_SECRET, DELETED_CLIENT, DISABLED_CLIENT])(
    "blame the client for %s",
    (reply) => {
      expect(attemptWords("sign_in_rejected", "google", reply)).toMatchObject(
        CLIENT_WORDS,
      );
    },
  );

  test.each([BAD_CODE, "invalid_grant", null])(
    "ask for a new sign-in at Google for %s",
    (reply) => {
      expect(attemptWords("sign_in_rejected", "google", reply)).toMatchObject({
        whatHappened: "Google refused to finish the sign-in",
        nextStep: "Start the sign-in at Google again",
      });
    },
  );

  test.each([TOKEN_REFUSED, SIGN_IN_REFUSED])(
    "name the mail server for %s",
    (reply) => {
      expect(attemptWords("sign_in_rejected", "google", reply)).toMatchObject({
        whatHappened:
          "The mail server refused the access that Google had just given",
        nextStep:
          "For Google Workspace, check that IMAP is on. Then start the sign-in again",
      });
    },
  );

  test("are a stored source's words in every other case", () => {
    for (const signIn of ["password", "google"] as const) {
      expect(attemptWords("timed_out", signIn)).toEqual(
        categoryWords("timed_out", signIn),
      );
      expect(attemptWords("password_unreadable", signIn)).toEqual(
        categoryWords("password_unreadable", signIn),
      );
    }
  });
});
