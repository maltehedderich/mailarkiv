import { createHash } from "node:crypto";
import { join } from "node:path";

import { expect, type Locator, type Page } from "@playwright/test";

import type { TestServer } from "./server";

// Shared E2E helpers across MailArkiv browser specs: default administrator
// credentials, sign-in, main navigation, API imports, keyboard/layout checks,
// request holding, and stored original paths.

export const EMAIL = "admin@example.test";
export const PASSWORD = "correct horse battery";

function originOf(target: TestServer | string): string {
  return typeof target === "string" ? target : target.origin;
}

/** Signs in through the sign-in screen and waits for Messages to show. */
export async function signIn(
  page: Page,
  target: TestServer | string,
  {
    email = EMAIL,
    password = PASSWORD,
  }: { email?: string; password?: string } = {},
): Promise<void> {
  await page.goto(originOf(target));
  await page.getByLabel("Email address").fill(email);
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

/** Opens the Import view through the main navigation. */
export async function openImport(page: Page): Promise<void> {
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Import" })
    .click();
  await expect(page.getByRole("heading", { name: "Import" })).toBeVisible();
}

/** Opens the message list through the main navigation. */
export async function openMessages(page: Page): Promise<void> {
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Messages" })
    .click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

/** Imports one message through the API using the page's session cookie. */
export async function importFile(
  page: Page,
  target: TestServer | string,
  name: string,
  data: Buffer,
): Promise<void> {
  const response = await page.request.post(`${originOf(target)}/api/imports`, {
    headers: { "MailArkiv-File-Name": encodeURIComponent(name) },
    data,
  });
  expect(response.status(), name).toBe(201);
}

/** Imports `count` distinct synthetic messages through the API. */
export async function importMany(
  page: Page,
  target: TestServer | string,
  count: number,
  make?: (index: number) => { name?: string; content: Buffer },
): Promise<void> {
  for (let index = 1; index <= count; index++) {
    const built = make?.(index);
    const name = built?.name ?? `message-${String(index).padStart(2, "0")}.eml`;
    const content =
      built?.content ??
      Buffer.from(`Subject: Message ${index}\r\n\r\nBody ${index}.\r\n`);
    await importFile(page, target, name, content);
  }
}

/** Presses Tab (or Shift+Tab) until `target` holds focus. */
export async function tabTo(
  page: Page,
  target: Locator,
  key: "Tab" | "Shift+Tab" = "Tab",
): Promise<void> {
  for (let presses = 0; presses < 60; presses++) {
    if (
      await target.evaluate((element) => element === document.activeElement)
    ) {
      return;
    }
    await page.keyboard.press(key);
  }
  throw new Error(`${key} never reached ${target}`);
}

export async function expectNoSidewaysScroll(
  page: Page,
  screen: string,
): Promise<void> {
  const widths = await page.evaluate(() => ({
    scroll: document.documentElement.scrollWidth,
    viewport: window.innerWidth,
  }));
  expect(widths.scroll, screen).toBeLessThanOrEqual(widths.viewport);
}

/**
 * Holds matching requests until `release()` is called, then continues them.
 * Silently ignores routes the page already abandoned.
 */
export async function hold(
  page: Page,
  url: string | RegExp,
  options?: { times?: number },
): Promise<{ release: () => void }> {
  let release = () => {};
  const released = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route(
    url,
    async (route) => {
      await released;
      await route.continue().catch(() => {});
    },
    options,
  );
  return { release };
}

/** Where the server stores an original given its SHA-256 hex hash or bytes. */
export function blobPath(
  server: TestServer,
  hashOrContent: string | Buffer,
): string {
  const hash =
    typeof hashOrContent === "string"
      ? hashOrContent
      : createHash("sha256").update(hashOrContent).digest("hex");
  return join(
    server.dataDir,
    "blobs",
    hash.slice(0, 2),
    hash.slice(2, 4),
    hash,
  );
}
