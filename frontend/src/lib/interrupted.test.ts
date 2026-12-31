import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { request, type Method } from "./api/http";
import { fetchFile } from "./download/save";
import {
  awaitsAnswer,
  noteInterruption,
  takeInterruption,
} from "./interrupted";

// The page that opens after a sign-in says what the end of the last session
// cut off: what someone asked for, and never a page's own reads.

beforeEach(() => {
  const items = new Map<string, string>();
  vi.stubGlobal("sessionStorage", {
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => void items.set(key, value),
    removeItem: (key: string) => void items.delete(key),
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

const answers = (status: number) => () =>
  Promise.resolve(
    new Response(null, { status, headers: { "MailArkiv-Response": "1" } }),
  );

test("a note is read once", () => {
  expect(takeInterruption()).toBeNull();
  noteInterruption("import");
  expect(takeInterruption()).toBe("import");
  expect(takeInterruption()).toBeNull();
});

test("blocked storage keeps no note and breaks nothing", () => {
  vi.stubGlobal("sessionStorage", undefined);
  noteInterruption("unknown");
  expect(takeInterruption()).toBeNull();
});

describe("a request that finds the session ended", () => {
  test.each<[Method, "unknown" | null]>([
    ["POST", "unknown"],
    ["PATCH", "unknown"],
    ["DELETE", "unknown"],
    ["GET", null],
  ])("%s leaves %s", async (method, note) => {
    await request(answers(401), method, "/api/example");
    expect(takeInterruption()).toBe(note);
  });

  test("a wrong password isn't one", async () => {
    await request(answers(401), "POST", "/api/session", {
      authenticated: false,
    });
    expect(takeInterruption()).toBeNull();
  });

  test("a request that was answered leaves nothing", async () => {
    await request(answers(204), "POST", "/api/example");
    expect(takeInterruption()).toBeNull();
  });

  test("a download is one, though it only reads", async () => {
    await fetchFile("/api/messages/1/original", () => {}, answers(401));
    expect(takeInterruption()).toBe("unknown");
  });
});

test("what someone asked for awaits its answer, and a read doesn't", async () => {
  let answer: (response: Response) => void = () => {};
  const held = () => new Promise<Response>((resolve) => (answer = resolve));
  const response = await answers(204)();

  const read = request(held, "GET", "/api/example");
  expect(awaitsAnswer()).toBe(false);
  answer(response);
  await read;

  const save = request(held, "POST", "/api/example");
  expect(awaitsAnswer()).toBe(true);
  answer(response);
  await save;
  expect(awaitsAnswer()).toBe(false);

  const failing = () => Promise.reject(new TypeError("Failed to fetch"));
  await request(failing, "POST", "/api/example");
  expect(awaitsAnswer()).toBe(false);
});
