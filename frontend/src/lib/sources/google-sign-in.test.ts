import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import type { OAuthMailbox } from "#lib/api.js";

import {
  forgetGoogleSignIn,
  forgetMailbox,
  keepMailbox,
  keptMailbox,
  rememberedSource,
  rememberSource,
} from "./google-sign-in";

const NOW = Date.parse("2026-12-31T10:00:00Z");
const MINUTE = 60_000;

const MAILBOX: OAuthMailbox = {
  signInId: "SYNTHETIC-REFERENCE",
  userName: "ben@example.test",
  folders: [
    { name: "INBOX", messages: 2 },
    { name: "[Gmail]/All Mail", messages: null, allMail: true },
    { name: "[Gmail]/Spam", messages: 0, spam: true },
  ],
};

/** This tab's storage, and the one that all tabs share. */
let items: Map<string, string>;
let shared: Map<string, string>;

/** `refuse` names what the browser doesn't let this tab's storage do. */
function useStorage(refuse: "nothing" | "writing" | "everything" = "nothing") {
  const guard = (blocked: boolean) => {
    if (blocked) throw new DOMException("refused", "QuotaExceededError");
  };
  vi.stubGlobal("sessionStorage", {
    getItem: (key: string) => {
      guard(refuse === "everything");
      return items.get(key) ?? null;
    },
    setItem: (key: string, value: string) => {
      guard(refuse !== "nothing");
      items.set(key, value);
    },
    removeItem: (key: string) => {
      guard(refuse === "everything");
      items.delete(key);
    },
  });
}

beforeEach(() => {
  items = new Map();
  shared = new Map();
  useStorage();
  vi.stubGlobal("localStorage", {
    getItem: (key: string) => shared.get(key) ?? null,
    setItem: (key: string, value: string) => shared.set(key, value),
    removeItem: (key: string) => shared.delete(key),
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("the mailbox that a sign-in opened", () => {
  test("is there after a reload, for 15 minutes", () => {
    expect(keepMailbox(MAILBOX, NOW)).toBe(true);
    expect(keptMailbox(NOW)).toEqual(MAILBOX);
    expect(keptMailbox(NOW + 15 * MINUTE - 1)).toEqual(MAILBOX);
  });

  test("goes from the storage when its time is up", () => {
    keepMailbox(MAILBOX, NOW);
    expect(keptMailbox(NOW + 15 * MINUTE)).toBeNull();
    expect(items.size).toBe(0);
  });

  test("doesn't stay longer when the clock is set back", () => {
    keepMailbox(MAILBOX, NOW);
    expect(keptMailbox(NOW - MINUTE)).toBeNull();
    expect(items.size).toBe(0);
  });

  test("is gone once forgotten", () => {
    keepMailbox(MAILBOX, NOW);
    forgetMailbox();
    expect(keptMailbox(NOW)).toBeNull();
    expect(items.size).toBe(0);
  });

  test("replaces the one before, even when it can't be kept", () => {
    keepMailbox(MAILBOX, NOW);
    keepMailbox({ ...MAILBOX, signInId: "SECOND" }, NOW);
    expect(keptMailbox(NOW)?.signInId).toBe("SECOND");

    useStorage("writing");
    expect(keepMailbox({ ...MAILBOX, signInId: "THIRD" }, NOW)).toBe(false);
    expect(keptMailbox(NOW)).toBeNull();
  });

  test("is lost, without an error, where storage is blocked", () => {
    useStorage("everything");
    expect(keepMailbox(MAILBOX, NOW)).toBe(false);
    expect(keptMailbox(NOW)).toBeNull();
    expect(() => forgetMailbox()).not.toThrow();
  });

  const kept = (mailbox: unknown, until: unknown = NOW + MINUTE) =>
    JSON.stringify({ until, session: String(NOW), mailbox });
  test.each([
    ["text that isn't JSON", "{"],
    ["null", "null"],
    ["no time", JSON.stringify({ session: String(NOW), mailbox: MAILBOX })],
    ["no session", JSON.stringify({ until: NOW + MINUTE, mailbox: MAILBOX })],
    ["a time that isn't a number", kept(MAILBOX, "tomorrow")],
    ["a time that is too far off", kept(MAILBOX, NOW + 16 * MINUTE)],
    ["no reference", kept({ ...MAILBOX, signInId: undefined })],
    ["an empty reference", kept({ ...MAILBOX, signInId: "" })],
    ["a user name of the wrong type", kept({ ...MAILBOX, userName: 7 })],
    ["no folders", kept({ ...MAILBOX, folders: undefined })],
    [
      "a folder without a name",
      kept({ ...MAILBOX, folders: [{ messages: 1 }] }),
    ],
    [
      "a count below zero",
      kept({ ...MAILBOX, folders: [{ name: "INBOX", messages: -1 }] }),
    ],
    [
      "a folder listed twice",
      kept({
        ...MAILBOX,
        folders: [MAILBOX.folders[0], MAILBOX.folders[0]],
      }),
    ],
  ])("is dropped when the storage has %s", (_, text) => {
    keepMailbox(MAILBOX, NOW);
    const [key] = items.keys();
    items.set(key, text);
    expect(keptMailbox(NOW)).toBeNull();
    expect(items.size).toBe(0);
  });
});

describe("the source that a sign-in connects again", () => {
  test("is remembered until the next sign-in", () => {
    expect(rememberedSource()).toBeNull();
    rememberSource(5);
    expect(rememberedSource()).toBe(5);
    rememberSource(7);
    expect(rememberedSource()).toBe(7);
    rememberSource(null);
    expect(rememberedSource()).toBeNull();
  });

  test.each(["", "0", "-1", "1.5", "5/../smtp/1", "99999999999999999999"])(
    "isn't taken from the text %j",
    (text) => {
      rememberSource(5);
      const [key] = items.keys();
      items.set(key, text);
      expect(rememberedSource()).toBeNull();
    },
  );

  test("is unknown, without an error, where storage is blocked", () => {
    useStorage("everything");
    expect(() => rememberSource(5)).not.toThrow();
    expect(rememberedSource()).toBeNull();
  });
});

describe("the next session, which may be someone else's", () => {
  test("finds no mailbox, and still knows the source", () => {
    rememberSource(5);
    keepMailbox(MAILBOX, NOW);
    forgetGoogleSignIn();
    expect(JSON.stringify([...items])).not.toContain(MAILBOX.userName);
    expect(shared.size).toBe(0);
    expect(rememberedSource()).toBe(5);
  });

  test("finds no mailbox in a tab that wasn't open when it started", () => {
    keepMailbox(MAILBOX, NOW);
    const closed = items;

    items = new Map();
    forgetGoogleSignIn();

    expect(keepMailbox({ ...MAILBOX, signInId: "NEXT" }, NOW + 1)).toBe(true);
    expect(keptMailbox(NOW + 1)?.signInId).toBe("NEXT");

    items = closed;
    expect(keptMailbox(NOW + 1)).toBeNull();
    expect(items.size).toBe(0);
  });

  test("two tabs of one session each keep their own mailbox", () => {
    keepMailbox(MAILBOX, NOW);
    const first = items;
    items = new Map();
    keepMailbox({ ...MAILBOX, signInId: "SECOND" }, NOW + 1);
    expect(keptMailbox(NOW + 1)?.signInId).toBe("SECOND");
    items = first;
    expect(keptMailbox(NOW + 1)).toEqual(MAILBOX);
  });
});
