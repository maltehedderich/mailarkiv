import { createHash } from "node:crypto";
import { readdir } from "node:fs/promises";
import { join } from "node:path";

import { expect, test, type Page } from "@playwright/test";

import { startServer, type TestServer } from "./support/server";
import {
  historyButton,
  messageSheet,
  openHistory,
  openMessage,
  settledSheet,
  viewedId,
} from "./support/view";
import { openImport, openMessages } from "./support/views";

// A message's history opens from its sheet, by pointer or keyboard, and over
// the list from its address, which toasts and Status link to. Both survive
// Back and sign-in.

const PASSWORD = "correct horse battery";
const NEW_PASSWORD = "a different horse battery";
const CONTENT = Buffer.from(
  "From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Synthetic\r\n\r\nHello.\r\n",
);
const HASH = createHash("sha256").update(CONTENT).digest("hex");
const FAILED_LOAD = "This page couldn't be loaded.";

let server: TestServer;

test.beforeEach(async () => {
  server = await startServer();
});

test.afterEach(async () => {
  await server.stop();
});

async function submitSignIn(page: Page, email: string, password: string) {
  await page.getByLabel("Email address").fill(email);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

async function signIn(page: Page, createdAs = "admin@example.test") {
  await server.createAccount(createdAs, PASSWORD);
  await page.goto(server.origin);
  await submitSignIn(page, createdAs, PASSWORD);
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

/** Imports one file on the Import view and waits for the import to end. */
async function importFile(page: Page, name: string, buffer = CONTENT) {
  await openImport(page);
  await page.getByLabel("Choose a file").setInputFiles({
    name,
    mimeType: "message/rfc822",
    buffer,
  });
  await page.getByRole("button", { name: "Import" }).click();
  await importEnded(page);
}

/** Signs in and imports one file, so one row is on the list. */
async function signInWithOneMessage(page: Page) {
  await signIn(page);
  await importFile(page, "synthetic.eml");
  await openMessages(page);
  await expect(rowLink(page)).toBeVisible();
}

/**
 * The import has ended once Choose a file works again and Import is off until
 * the next file. Import is off during the upload too, so it can't tell alone,
 * and the box drops a file chosen before the upload ends.
 */
async function importEnded(page: Page) {
  await expect(page.getByLabel("Choose a file")).toBeEnabled();
  await expect(
    page.getByRole("button", { name: "Import", exact: true }),
  ).toBeDisabled();
}

function rowLink(page: Page) {
  return page
    .getByRole("list", { name: "Messages" })
    .getByRole("link", { name: /^Open / });
}

/** The message's ID, read from its sheet, back on the list. */
async function messageId(page: Page): Promise<string> {
  await openMessage(page, rowLink(page));
  const id = viewedId(page);
  await page.goBack();
  await expect(rowLink(page)).toBeVisible();
  return id;
}

function drawer(page: Page) {
  return page.getByRole("dialog", { name: "History" });
}

/** Waits for the drawer's slide-in to end, so measurements see where it settles. */
async function settled(page: Page) {
  await drawer(page).evaluate((dialog) =>
    Promise.all(dialog.getAnimations().map(({ finished }) => finished)).then(
      () => undefined,
    ),
  );
}

test("a repeat import adds history and no copy", async ({ page }) => {
  await signIn(page, "Admin@example.test");
  const messages = page.getByRole("list", { name: "Messages" });

  await importFile(page, "first.eml");
  await importFile(page, "second.eml");
  await importFile(page, "second.eml");
  await openMessages(page);

  await expect(messages.getByRole("listitem")).toHaveCount(1);
  const stored = await readdir(join(server.dataDir, "blobs"), {
    recursive: true,
    withFileTypes: true,
  });
  expect(stored.filter((entry) => entry.isFile())).toHaveLength(1);

  await openHistory(page, rowLink(page));

  // It names the message by the newest entry's name, and counts every
  // entry.
  await expect(
    page.getByRole("dialog", { name: "History of second.eml" }),
  ).toBeVisible();
  await expect(
    drawer(page).getByRole("heading", { name: "Entries 3" }),
  ).toBeVisible();

  // The download is named after the hash, and the footer says so.
  await expect(drawer(page).locator("footer")).toContainText(
    `Saves as ${HASH.slice(0, 8)}…${HASH.slice(-4)}.eml`,
  );

  // The full hash, as 16 groups of 4 in 4 columns.
  const groups = drawer(page).locator("code > span");
  await expect(groups).toHaveCount(16);
  await settled(page);
  expect((await groups.allTextContents()).join("")).toBe(HASH);
  const [first, fifth] = await Promise.all([
    groups.nth(0).boundingBox(),
    groups.nth(4).boundingBox(),
  ]);
  expect(fifth?.x).toBe(first?.x);
  expect(fifth?.y).toBeGreaterThan(first?.y ?? Infinity);

  await expect(drawer(page)).toContainText(`${CONTENT.length} bytes`);

  // Newest first, each with its source, time, account, and file name.
  const imports = drawer(page).getByRole("listitem");
  await expect(imports).toHaveCount(3);
  for (const [index, name] of [
    "second.eml",
    "second.eml",
    "first.eml",
  ].entries()) {
    const entry = imports.nth(index);
    await expect(entry).toContainText(name);
    await expect(entry).toContainText("Manual import");
    await expect(entry).toContainText("admin@example.test");
    await expect(entry.locator("time")).toHaveAttribute(
      "datetime",
      /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}/,
    );
  }
});

test("Copy puts the 64 characters on the clipboard", async ({
  page,
  context,
}) => {
  await page.clock.install();
  await signInWithOneMessage(page);
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await openHistory(page, rowLink(page));

  await drawer(page).getByRole("button", { name: /copy/i }).click();

  await expect(drawer(page).getByText("Hash copied.")).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(HASH);

  // The claim goes after 2 seconds, once the clipboard may have changed.
  await page.clock.fastForward(2_000);
  await expect(drawer(page).getByText("Hash copied.")).toHaveCount(0);
});

// The groups are grid items, so a selection of the hash copied as 16 lines.
// A failed Copy selects the hash, and the person's own copy gives the 64
// characters.
test("a failed Copy selects the hash, and copying it gives the 64 characters", async ({
  page,
  context,
}) => {
  await signInWithOneMessage(page);
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await openHistory(page, rowLink(page));
  await page.evaluate(() => {
    navigator.clipboard.writeText = () => Promise.reject(new Error("denied"));
  });

  const copy = drawer(page).getByRole("button", {
    name: "Copy the content hash",
  });
  await expect(copy).toHaveAccessibleDescription(HASH.slice(0, 8));
  await copy.click();

  await expect(drawer(page).getByRole("status")).toHaveText(
    /^The hash wasn't copied\. It's selected, so press (⌘C|Ctrl\+C)\.$/,
  );
  expect(
    await page.evaluate(() => getSelection()?.toString().replace(/\s/g, "")),
  ).toBe(HASH);
  // Headless Chromium doesn't copy on a key press, so this stands in for one.
  await page.evaluate(() => document.execCommand("copy"));
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(HASH);
});

test("Enter opens the message, then its history, and Escape returns to History", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  await rowLink(page).focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/\?open=\d+$/);
  await historyButton(page).focus();

  // The key is held until the drawer is open, so the press can't reach Close.
  await page.keyboard.down("Enter");
  await expect(drawer(page)).toBeVisible();
  await page.keyboard.up("Enter");
  await expect(drawer(page)).toBeVisible();
  await expect(page).toHaveURL(/\/\?open=(\d+)&message=\1$/);
  await expect(
    drawer(page).getByRole("button", { name: "Close" }),
  ).toBeFocused();

  // Escape closes only the drawer, so the sheet stays under it.
  await page.keyboard.press("Escape");
  await expect(drawer(page)).toBeHidden();
  await expect(page).toHaveURL(/\/\?open=\d+$/);
  await expect(messageSheet(page)).toBeVisible();
  await expect(historyButton(page)).toBeFocused();
});

test("a click opens the history, and Close returns to History", async ({
  page,
}) => {
  await signInWithOneMessage(page);

  await openHistory(page, rowLink(page));

  await drawer(page).getByRole("button", { name: "Close" }).click();
  await expect(drawer(page)).toBeHidden();
  await expect(page).toHaveURL(/\/\?open=\d+$/);
  await expect(historyButton(page)).toBeFocused();
});

// Closing takes back the entry History added, so the sheet's Close goes back
// to the list, not to the history or the sheet.
test("after the history closes, the sheet's Close returns to the list", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  await openHistory(page, rowLink(page));
  await page.keyboard.press("Escape");
  await expect(drawer(page)).toBeHidden();

  await messageSheet(page).getByRole("button", { name: "Close" }).click();
  await expect(page).toHaveURL(`${server.origin}/`);
  await expect(messageSheet(page)).toBeHidden();
  await expect(rowLink(page)).toBeVisible();
  await expect(drawer(page)).toBeHidden();
});

// The scrim is the list the drawer covers, so a click there closes it. A press
// that starts in the drawer, such as selecting the hash, doesn't.
test("a click on the scrim closes the history, and a drag out of it doesn't", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  await openHistory(page, rowLink(page));
  await settled(page);

  const hash = (await drawer(page).locator("code").boundingBox())!;
  await page.mouse.move(hash.x + 2, hash.y + 4);
  await page.mouse.down();
  await page.mouse.move(100, 400, { steps: 4 });
  await page.mouse.up();
  await expect(drawer(page)).toBeVisible();

  await page.mouse.click(100, 400);
  await expect(drawer(page)).toBeHidden();
  await expect(page).toHaveURL(/\/\?open=\d+$/);
  await expect(messageSheet(page)).toBeVisible();
  await expect(historyButton(page)).toBeFocused();
});

// The drawer keeps its history while it slides out, and each opening starts
// afresh, so a copy result doesn't come back with it.
test("a reopened history starts afresh", async ({ page, context }) => {
  await signInWithOneMessage(page);
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await openHistory(page, rowLink(page));
  await drawer(page).getByRole("button", { name: /copy/i }).click();
  await expect(drawer(page).getByText("Hash copied.")).toBeVisible();

  await page.keyboard.press("Escape");
  await expect(drawer(page)).toBeHidden();
  await historyButton(page).click();
  await expect(drawer(page)).toBeVisible();
  await expect(drawer(page).getByText("Hash copied.")).toHaveCount(0);
});

// Exact, as evidence, and rounded, as the row shows it.
test("the size shows in bytes and as its row shows it", async ({ page }) => {
  await signIn(page);
  const bytes = Buffer.concat([
    CONTENT,
    Buffer.alloc(2048 - CONTENT.length, "x"),
  ]);
  await importFile(page, "two.eml", bytes);
  await openMessages(page);
  await openHistory(page, rowLink(page));

  await expect(drawer(page)).toContainText("2,048 bytes (2 KB)");
});

function rowFill(page: Page) {
  return page
    .getByRole("list", { name: "Messages" })
    .getByRole("listitem")
    .evaluate((item) => getComputedStyle(item).backgroundColor);
}

// The sheet opens at once, before its content arrives, and the row shows the
// click from then until the sheet closes.
test("the row stays marked from the click until its sheet closes", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  await page.mouse.move(0, 0);
  const rest = await rowFill(page);

  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(/\/api\/messages\/\d+\/content$/, async (route) => {
    await held;
    await route.fallback();
  });
  await rowLink(page).click();
  await page.mouse.move(0, 0);
  await expect.poll(() => rowFill(page)).not.toBe(rest);
  const marked = await rowFill(page);
  await expect(page).toHaveURL(/\/\?open=\d+$/);
  const sheet = messageSheet(page);
  await expect(sheet).toBeVisible();
  await expect(sheet.locator("[aria-busy]")).toHaveAttribute(
    "aria-busy",
    "true",
  );

  release();
  await settledSheet(sheet);
  await expect(sheet.getByRole("heading", { name: "Synthetic" })).toBeVisible();
  expect(await rowFill(page)).toBe(marked);

  await sheet.getByRole("button", { name: "Close" }).click();
  await expect(sheet).toBeHidden();
  await expect.poll(() => rowFill(page)).toBe(rest);
});

// Beside a history opened over the list, the row it's about stays marked.
test("a history over the list marks its row until it closes", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  const id = await messageId(page);
  await page.mouse.move(0, 0);
  const rest = await rowFill(page);

  await page.goto(`${server.origin}/?message=${id}`);
  await expect(drawer(page)).toBeVisible();
  await expect.poll(() => rowFill(page)).not.toBe(rest);
  const marked = await rowFill(page);

  await drawer(page).getByRole("button", { name: "Close" }).click();
  await expect(drawer(page)).toBeHidden();
  await expect.poll(() => rowFill(page)).not.toBe(marked);
});

test("the row's download button saves the file and opens nothing", async ({
  page,
}) => {
  await signInWithOneMessage(page);

  const saved = page.waitForEvent("download");
  await page.getByRole("button", { name: /download/i }).click();
  await saved;

  await expect(drawer(page)).toBeHidden();
  await expect(page).toHaveURL(`${server.origin}/`);
});

test("the drawer's Download saves the file and stays open", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  await openHistory(page, rowLink(page));

  const saved = page.waitForEvent("download");
  await drawer(page).getByRole("button", { name: "Download" }).click();

  expect((await saved).suggestedFilename()).toBe(`${HASH}.eml`);
  await expect(drawer(page)).toBeVisible();
});

test("Back closes the history, and Forward opens it again", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  await openHistory(page, rowLink(page));

  await page.goBack();
  await expect(drawer(page)).toBeHidden();
  await expect(page).toHaveURL(/\/\?open=\d+$/);
  await expect(messageSheet(page)).toBeVisible();

  await page.goForward();
  await expect(drawer(page)).toBeVisible();
  await expect(page).toHaveURL(/\/\?open=(\d+)&message=\1$/);
});

test("an address with the message opens its history, and closing keeps the page", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  const id = await messageId(page);

  await page.goto(`${server.origin}/?page=1&message=${id}`);
  await expect(drawer(page)).toBeVisible();

  await page.keyboard.press("Escape");
  await expect(drawer(page)).toBeHidden();
  await expect(page).toHaveURL(`${server.origin}/?page=1`);
  await expect(rowLink(page)).toBeFocused();
});

// A direct address waits for the history and streams the list, so the drawer
// can close before its row has arrived. Focus goes to the row when it does.
test("closing before the list arrives still returns focus to the row", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  const id = await messageId(page);

  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(/\/api\/messages(\?.*)?$/, async (route) => {
    await held;
    await route.fallback();
  });
  await page.goto(`${server.origin}/?message=${id}`);
  await expect(drawer(page)).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(drawer(page)).toBeHidden();
  await expect(rowLink(page)).toHaveCount(0);

  release();
  await expect(rowLink(page)).toBeFocused();
});

test("the history reopens after a session ends and sign-in", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  await openHistory(page, rowLink(page));
  const address = page.url();

  await server.setPassword("admin@example.test", NEW_PASSWORD);
  await page.reload();
  await expect(page).toHaveURL(/\/sign-in\?/);

  await submitSignIn(page, "admin@example.test", NEW_PASSWORD);
  await expect(page).toHaveURL(address);
  await expect(drawer(page)).toBeVisible();
});

// The drawer's data didn't arrive, so it says so, and Close still works.
for (const id of ["999", "abc"]) {
  test(`message ${id} shows the failed-load state in the drawer`, async ({
    page,
  }) => {
    await signInWithOneMessage(page);

    await page.goto(`${server.origin}/?message=${id}`);

    await expect(drawer(page).getByText(FAILED_LOAD)).toBeVisible();
    await expect(
      drawer(page).getByRole("button", { name: "Try again" }),
    ).toBeVisible();
    await expect(drawer(page).getByRole("link")).toHaveCount(0);

    await drawer(page).getByRole("button", { name: "Close" }).click();
    await expect(drawer(page)).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/`);
  });
}

// Try again goes when the data arrives, so focus moves to Close and stays in
// the drawer.
test("Try again loads the history and keeps focus in the drawer", async ({
  page,
}) => {
  await signInWithOneMessage(page);
  await openHistory(page, rowLink(page));
  const pathname = `/api/messages/${viewedId(page)}`;

  await page.route(`**${pathname}`, (route) => route.abort());
  await page.reload();
  await expect(drawer(page).getByText(FAILED_LOAD)).toBeVisible();

  await page.unroute(`**${pathname}`);
  await drawer(page).getByRole("button", { name: "Try again" }).click();

  await expect(drawer(page).getByRole("listitem")).toHaveCount(1);
  await expect(
    drawer(page).getByRole("button", { name: "Close" }),
  ).toBeFocused();
});

// History shows long names in full. At 360 px nothing scrolls sideways.
// The pinned footer keeps Download in view on a long history.
test("at 360 px a long name fits, and Download stays in view", async ({
  page,
}) => {
  const longName = `${"quarterly-statement-".repeat(8)}final.eml`;
  await signIn(page);
  for (let count = 1; count <= 6; count++) {
    await importFile(page, longName);
  }

  await openMessages(page);
  await openHistory(page, rowLink(page));
  await expect(
    drawer(page).getByRole("heading", { name: "Entries 6" }),
  ).toBeVisible();
  await page.setViewportSize({ width: 360, height: 480 });

  await expect(drawer(page).getByRole("listitem").first()).toContainText(
    longName,
  );
  await settled(page);
  const widths = await drawer(page).evaluate((dialog) => ({
    dialog: dialog.getBoundingClientRect().width,
    content: Math.max(
      ...[dialog, ...dialog.querySelectorAll("*")].map(
        (element) => element.getBoundingClientRect().right,
      ),
    ),
  }));
  expect(widths.dialog).toBe(360);
  expect(widths.content).toBeLessThanOrEqual(360);

  await drawer(page).getByRole("listitem").last().scrollIntoViewIfNeeded();
  await expect(drawer(page).getByRole("listitem").last()).toBeInViewport();
  await expect(
    drawer(page).getByRole("button", { name: "Download" }),
  ).toBeInViewport();
});
