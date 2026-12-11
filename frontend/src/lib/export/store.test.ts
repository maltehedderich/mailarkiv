import { describe, expect, test } from "vitest";

import type { ExportRecord } from "#lib/api.js";

import { EXPORTS_KEY, Exports } from "./store.svelte";

// The tab keeps its exports so their toasts survive moving between screens
// and reloading, until each is dismissed or the administrator signs out.

function memoryStorage(): Storage {
  const items = new Map<string, string>();
  return {
    get length() {
      return items.size;
    },
    clear: () => items.clear(),
    getItem: (key) => items.get(key) ?? null,
    key: (index) => [...items.keys()][index] ?? null,
    removeItem: (key) => void items.delete(key),
    setItem: (key, value) => void items.set(key, String(value)),
  };
}

/** Storage a browser has blocked, for example in some private windows. */
function blockedStorage(): Storage {
  const refuse = () => {
    throw new DOMException("The operation is insecure.", "SecurityError");
  };
  return {
    length: 0,
    clear: refuse,
    getItem: refuse,
    key: refuse,
    removeItem: refuse,
    setItem: refuse,
  };
}

const FIRST: ExportRecord = {
  id: "5Vq0cXJ3m1o4b2s9n8k7aA",
  fileName: "mailarkiv-export-20261206T140322Z.zip",
  fileAddress: "/api/exports/5Vq0cXJ3m1o4b2s9n8k7aA/file",
  startedAt: "2026-12-06T14:03:22.418Z",
  state: "sending",
  selected: 4,
  done: 1,
  exported: 1,
  leftOut: [],
  bytesSent: 2_000_000,
  reason: null,
};

const SECOND: ExportRecord = {
  ...FIRST,
  id: "Qm9vdHN0cmFwLWV4cG9ydA",
  fileName: "mailarkiv-export-20261206T140501Z.zip",
  fileAddress: "/api/exports/Qm9vdHN0cmFwLWV4cG9ydA/file",
  startedAt: "2026-12-06T14:05:01.002Z",
  state: "waiting",
  done: 0,
  exported: 0,
  bytesSent: 0,
};

describe("Exports", () => {
  test("a reload restores each export's ID, start, file name, and last state, oldest first", () => {
    const storage = memoryStorage();
    const before = new Exports(() => storage);
    before.save(FIRST);
    before.save(SECOND);
    before.save({ ...FIRST, state: "sent", done: 4, exported: 4 });

    const after = new Exports(() => storage);
    expect(after.all).toEqual([
      { record: { ...FIRST, state: "sent", done: 4, exported: 4 }, note: null },
      { record: SECOND, note: null },
    ]);
  });

  test("keeps a restart, so the toast says so after a reload", () => {
    const storage = memoryStorage();
    new Exports(() => storage).save(FIRST, "restarted");
    expect(new Exports(() => storage).all).toEqual([
      { record: FIRST, note: "restarted" },
    ]);
  });

  test("dismissing drops one export", () => {
    const storage = memoryStorage();
    const exports = new Exports(() => storage);
    exports.save(FIRST);
    exports.save(SECOND);
    exports.drop(FIRST.id);
    expect(exports.all).toEqual([{ record: SECOND, note: null }]);
    expect(new Exports(() => storage).all).toEqual([
      { record: SECOND, note: null },
    ]);
  });

  test("sign-out drops every export", () => {
    const storage = memoryStorage();
    const exports = new Exports(() => storage);
    exports.save(FIRST);
    exports.save(SECOND);
    exports.clear();
    expect(exports.all).toEqual([]);
    expect(storage.getItem(EXPORTS_KEY)).toBeNull();
    expect(new Exports(() => storage).all).toEqual([]);
  });

  test.each([
    ["not JSON", "{"],
    ["not a list", JSON.stringify({ record: FIRST, note: null })],
    [
      "a record that doesn't parse",
      JSON.stringify([{ record: { ...FIRST, state: "paused" }, note: null }]),
    ],
    ["an unknown note", JSON.stringify([{ record: FIRST, note: "lost" }])],
  ])("reads %s as no exports", (_name, text) => {
    const storage = memoryStorage();
    storage.setItem(EXPORTS_KEY, text);
    expect(new Exports(() => storage).all).toEqual([]);
  });

  test("works in the page when storage is blocked", () => {
    const exports = new Exports(blockedStorage);
    exports.save(FIRST);
    expect(exports.all).toEqual([{ record: FIRST, note: null }]);
    exports.drop(FIRST.id);
    exports.clear();
    expect(exports.all).toEqual([]);
  });
});
