import { describe, expect, test } from "vitest";

import type { AccessRecord } from "#lib/api.js";

import { actionWords } from "./words";

const record: AccessRecord = {
  id: 3,
  recordedAt: "2026-11-06T15:50:52.123Z",
  actor: "person",
  accountEmail: "admin@example.test",
  action: "message_open",
  outcome: "done",
  messages: 0,
  messageId: null,
  aboutAccountEmail: null,
  source: null,
};

describe("actionWords", () => {
  test.each<[string, Partial<AccessRecord>, ReturnType<typeof actionWords>]>([
    [
      "one message",
      { action: "attachment_download", messages: 1, messageId: 17 },
      {
        verb: "Downloaded an attachment of",
        about: { kind: "message", id: 17 },
      },
    ],
    [
      "many messages",
      { action: "export_download", messages: 1284 },
      { verb: "Exported", about: { kind: "words", text: "1,284 messages" } },
    ],
    [
      "a refusal before the messages were read",
      { action: "message_delete", outcome: "refused" },
      { verb: "Deleted", about: { kind: "words", text: "messages" } },
    ],
    [
      "an account",
      {
        action: "account_disable",
        actor: "host",
        accountEmail: null,
        aboutAccountEmail: "second@example.test",
      },
      {
        verb: "Disabled the account",
        about: { kind: "account", email: "second@example.test" },
      },
    ],
    [
      "a mailbox",
      {
        action: "imap_source_pause",
        source: { type: "imap", id: 4, name: "Anna", removed: false },
      },
      {
        verb: "Paused",
        about: {
          kind: "source",
          what: "the mailbox",
          name: "Anna",
          removed: false,
          href: "/sources/4",
        },
      },
    ],
    [
      "a removed mail server, whose page is gone",
      {
        action: "smtp_source_remove",
        source: { type: "smtp", id: 4, name: "Postfix", removed: true },
      },
      {
        verb: "Removed",
        about: {
          kind: "source",
          what: "the mail server",
          name: "Postfix",
          removed: true,
          href: null,
        },
      },
    ],
    [
      "a mail server that never existed",
      {
        action: "smtp_source_edit",
        outcome: "refused",
        source: { type: "smtp", id: 9, name: null, removed: false },
      },
      {
        verb: "Changed",
        about: {
          kind: "words",
          text: "the mail server 9, which doesn't exist",
        },
      },
    ],
    [
      "nothing",
      { action: "sign_out" },
      { verb: "Signed out", about: { kind: "nothing" } },
    ],
    [
      "an action from a newer version",
      { action: "mail_forward" },
      { verb: "mail_forward", about: { kind: "nothing" } },
    ],
  ])("%s", (_name, change, words) => {
    expect(actionWords({ ...record, ...change })).toEqual(words);
  });
});
