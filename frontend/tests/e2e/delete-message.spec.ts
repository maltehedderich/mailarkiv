import { createHash } from "node:crypto";
import { rm, writeFile } from "node:fs/promises";
import { join } from "node:path";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { importRead } from "./support/archive";
import { startServer, type TestServer } from "./support/server";
import { EMAIL, PASSWORD, signIn } from "./support/sources";
import { messageSheet, settledSheet } from "./support/view";

// The message sheet deletes the one message it shows, whatever its state,
// after a confirmation that names it. Acceptance closes the sheet, returns
// focus to the list, and drops the message from the selection, while the
// rest of the selection stays.

const ERASE = Buffer.from(
  "From: Anna Schmidt <anna@example.test>\r\nTo: archive@example.test\r\n" +
    "Subject: Erase me\r\nDate: Tue, 10 Nov 2026 09:00:00 +0000\r\n\r\n" +
    "quickerase1z quickboth1z\r\n",
);
const KEEP = Buffer.from(
  "From: ben@example.test\r\nTo: archive@example.test\r\nSubject: Keep me\r\n" +
    "Date: Tue, 10 Nov 2026 08:00:00 +0000\r\n\r\nquickkeep1z quickboth1z\r\n",
);

let server: TestServer;

test.beforeEach(async () => {
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
});

test.afterEach(async () => {
  await server.stop();
});

function list(page: Page): Locator {
  return page.getByRole("list", { name: "Messages" });
}

function selectionCount(page: Page): Locator {
  return page.getByRole("status").filter({ hasText: /selected/ });
}

function confirmation(page: Page): Locator {
  return page.getByRole("dialog", { name: "Permanently delete this message?" });
}

/** Counts deletion requests, so a test can prove only one was sent. */
function countDeletions(page: Page): { sent: number } {
  const count = { sent: 0 };
  page.on("request", (request) => {
    if (
      request.method() === "POST" &&
      /\/api\/messages\/\d+\/delete$/.test(new URL(request.url()).pathname)
    ) {
      count.sent++;
    }
  });
  return count;
}

async function waitUntilFound(page: Page, word: string, found: number) {
  await expect
    .poll(
      async () => {
        const response = await page.request.post(
          `${server.origin}/api/search`,
          {
            data: {
              words: word,
              from: "",
              to: "",
              subject: "",
              attachment: "",
              list_date_from: null,
              list_date_before: null,
              has_attachments: false,
              page: 1,
            },
          },
        );
        if (!response.ok()) return response.status();
        return ((await response.json()) as { total: number }).total;
      },
      { timeout: 60_000 },
    )
    .toBe(found);
}

test("deletes a processed search hit from its sheet and keeps the rest of the selection", async ({
  page,
}) => {
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "erase.eml", content: ERASE },
    { name: "keep.eml", content: KEEP },
  ]);
  await waitUntilFound(page, "quickboth1z", 2);
  await page.reload();

  // The list has no Delete of its own, for rows or a selection.
  await list(page).getByRole("checkbox").nth(0).check();
  await expect(selectionCount(page)).toContainText("1 selected");
  await expect(page.getByRole("button", { name: "Delete" })).toHaveCount(0);

  await page.getByLabel("Search messages", { exact: true }).fill("quickboth1z");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  const hits = page.getByRole("list", { name: "Search results" });
  await expect(hits.getByRole("listitem")).toHaveCount(2);
  await hits.getByRole("checkbox").nth(0).check();
  await hits.getByRole("checkbox").nth(1).check();
  await expect(selectionCount(page)).toContainText("2 selected");
  await expect(page.getByRole("button", { name: "Delete" })).toHaveCount(0);
  await hits.getByRole("link", { name: /Erase me/ }).click();
  const sheet = messageSheet(page);
  await expect(sheet).toBeVisible();
  await settledSheet(sheet);

  const remove = sheet.getByRole("button", { name: "Delete", exact: true });
  await remove.click();
  const dialog = confirmation(page);
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
  await expect(dialog).toContainText("Erase me");
  await expect(dialog).toContainText("Anna Schmidt");
  await expect(dialog).toContainText("anna@example.test");
  await expect(dialog).toContainText("10 Nov 2026");
  await expect(dialog).toContainText(`${ERASE.length} B`);
  await expect(dialog).toContainText("This cannot be undone.");
  await expect(dialog).toContainText("Earlier backups keep a copy");
  await expect(dialog).toContainText("archives it again");

  // Escape and Cancel change nothing, and focus goes back to Delete.
  const deletions = countDeletions(page);
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(sheet).toBeVisible();
  await expect(remove).toBeFocused();
  await remove.click();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  await expect(remove).toBeFocused();
  expect(deletions.sent).toBe(0);
  await expect(selectionCount(page)).toContainText("2 selected");

  // A second press while the first waits sends nothing more.
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route("**/api/messages/*/delete", async (route) => {
    await held;
    await route.continue();
  });
  await remove.click();
  const confirm = dialog.getByRole("button", {
    name: /^(Permanently delete|Deleting…)$/,
  });
  await confirm.click();
  await expect(confirm).toHaveText(/Deleting…/);
  // Off but focusable while it waits, so only a forced press reaches it.
  await confirm.click({ force: true });
  await page.keyboard.press("Escape");
  await expect(dialog).toBeVisible();
  release();

  await expect(sheet).toBeHidden();
  await expect(dialog).toBeHidden();
  expect(deletions.sent).toBe(1);
  await expect(
    page.getByRole("heading", { level: 1, name: "Messages" }),
  ).toBeFocused();
  await expect(
    page.getByText(/1 message permanently deleted\./).first(),
  ).toBeVisible();
  await expect(page).not.toHaveURL(/[?&]open=/);

  // The results refresh without it, and the other hit stays selected.
  await expect(hits.getByRole("listitem")).toHaveCount(1);
  await expect(hits).toContainText("Keep me");
  await expect(selectionCount(page)).toContainText("1 selected");
  await expect(hits.getByRole("checkbox")).toBeChecked();
  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(list(page).getByRole("listitem")).toHaveCount(1);
  await expect(list(page)).toContainText("Keep me");

  // The old address finds nothing.
  await page.goto(`${server.origin}/?open=${ids.get("erase.eml")}`);
  await expect(messageSheet(page)).toBeVisible();
  await expect(
    messageSheet(page).getByRole("button", { name: "Delete", exact: true }),
  ).toBeDisabled();
});

test("deletes messages whose preview fails, named from their capture", async ({
  page,
}) => {
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "missing.eml", content: ERASE },
    { name: "damaged.eml", content: KEEP },
  ]);
  const blob = (content: Buffer) => {
    const hash = createHashOf(content);
    return join(
      server.dataDir,
      "blobs",
      hash.slice(0, 2),
      hash.slice(2, 4),
      hash,
    );
  };
  await rm(blob(ERASE));
  await rm(blob(KEEP));
  await writeFile(blob(KEEP), Buffer.from("not the archived bytes\r\n"));

  // A direct link over Processing problems, where neither has a row.
  for (const [name, content] of [
    ["missing.eml", ERASE],
    ["damaged.eml", KEEP],
  ] as const) {
    await page.goto(`${server.origin}/problems?open=${ids.get(name)}`);
    const sheet = messageSheet(page);
    await expect(sheet).toBeVisible();
    await settledSheet(sheet);
    const remove = sheet.getByRole("button", { name: "Delete", exact: true });
    await expect(remove).toBeEnabled();
    await remove.click();
    const dialog = confirmation(page);
    await expect(dialog).toContainText(name);
    await expect(dialog).toContainText("Archived");
    await expect(dialog).toContainText(`${content.length} B`);
    await dialog.getByRole("button", { name: /Permanently delete/ }).click();
    await expect(sheet).toBeHidden();
    await expect(
      page.getByRole("heading", { level: 1, name: "Processing problems" }),
    ).toBeFocused();
    expect(
      (
        await page.request.get(`${server.origin}/api/messages/${ids.get(name)}`)
      ).status(),
    ).toBe(404);
  }
});

test("the confirmation stays with the message it names", async ({ page }) => {
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "erase.eml", content: ERASE },
    { name: "keep.eml", content: KEEP },
  ]);
  await page.reload();
  await list(page)
    .getByRole("link", { name: /Erase me/ })
    .click();
  const sheet = messageSheet(page);
  await settledSheet(sheet);
  const remove = sheet.getByRole("button", { name: "Delete", exact: true });

  // The next message's reply is held, so Delete waits for it to arrive.
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(
    `**/api/messages/${ids.get("keep.eml")}/content`,
    async (route) => {
      await held;
      await route.continue();
    },
  );
  await sheet.getByRole("button", { name: "Next message" }).click();
  await expect(remove).toBeDisabled();
  release();
  await settledSheet(sheet);
  await expect(remove).toBeEnabled();
  await remove.click();
  await expect(confirmation(page)).toContainText("Keep me");

  // Back closes the sheet and the confirmation with it. Nothing is sent.
  const deletions = countDeletions(page);
  await page.goBack();
  await expect(confirmation(page)).toBeHidden();
  await expect(sheet).toBeHidden();
  expect(deletions.sent).toBe(0);
  await expect(list(page).getByRole("listitem")).toHaveCount(2);
});

function createHashOf(content: Buffer): string {
  return createHash("sha256").update(content).digest("hex");
}
