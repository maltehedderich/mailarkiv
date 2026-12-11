import { expect, test, type Download, type Page } from "@playwright/test";

import { importRead } from "./support/archive";
import {
  MAIL_SIZE,
  mailPastBuffers,
  PAUSE_AT,
  startExportGate,
  waitUntilBlocked,
  type ExportGate,
} from "./support/exportgate";
import { startServer, type TestServer } from "./support/server";

// A transfer that breaks off, for any cause, leaves a download the browser
// marks as failed, and a toast that says Stopped.

const EMAIL = "admin@example.test";
const PASSWORD = "correct horse battery";

const UNUSABLE = "The file is incomplete and can't be used.";

let server: TestServer;
let gate: ExportGate;

test.beforeEach(async () => {
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
  gate = await startExportGate(server.origin);
});

test.afterEach(async () => {
  await gate.close();
  await server.stop();
});

async function signIn(page: Page) {
  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

function toast(page: Page) {
  return page
    .getByRole("region", { name: "Notifications" })
    .getByRole("listitem");
}

/**
 * Exports a page of large messages and returns once the gate holds the file
 * partway and MailArkiv is blocked writing it.
 */
async function startPausedExport(page: Page): Promise<Download> {
  test.setTimeout(120_000);
  await page.goto(gate.origin);
  await signIn(page);
  await importRead(page, server, await mailPastBuffers());
  await page.reload();
  await page.getByRole("checkbox", { name: "Select this page" }).check();

  gate.pauseAt(PAUSE_AT);
  const started = page.waitForResponse(
    (answer) =>
      answer.url().endsWith("/api/exports") &&
      answer.request().method() === "POST",
  );
  const saved = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export", exact: true }).click();
  const { export: record } = (await (await started).json()) as {
    export: { id: string; selected: number };
  };
  const download = await saved;
  await gate.paused();
  await expect(toast(page)).toContainText("Sending");
  await waitUntilBlocked(
    page,
    server.origin,
    record.id,
    record.selected * MAIL_SIZE,
  );
  return download;
}

test("a dropped connection fails the download and stops the export", async ({
  page,
}) => {
  const download = await startPausedExport(page);
  gate.cut();
  expect(await download.failure()).not.toBeNull();
  await expect(toast(page)).toContainText("Stopped");
  await expect(toast(page)).toContainText(
    `The transfer broke off. ${UNUSABLE}`,
  );
});

test("cancelling the download stops the export", async ({ page }) => {
  const download = await startPausedExport(page);
  await download.cancel();
  expect(await download.failure()).toBe("canceled");
  await expect(toast(page)).toContainText("Stopped");
  await expect(toast(page)).toContainText(
    `The transfer broke off. ${UNUSABLE}`,
  );
});

test("a restart fails the download, and the toast says MailArkiv restarted", async ({
  page,
}) => {
  const download = await startPausedExport(page);
  await server.restart();
  // MailArkiv's answer ended at the restart. The gate passes on what it
  // holds, then the break.
  gate.resume();
  expect(await download.failure()).not.toBeNull();
  await expect(toast(page)).toContainText("Stopped", { timeout: 30_000 });
  await expect(toast(page)).toContainText(`MailArkiv restarted. ${UNUSABLE}`);
});

test("signing out in another tab stops the export and opens sign-in", async ({
  page,
}) => {
  const download = await startPausedExport(page);
  const other = await page.context().newPage();
  await other.goto(gate.origin);
  await other.getByRole("button", { name: "Sign out" }).click();
  await expect(other).toHaveURL(`${gate.origin}/sign-in`);

  // The export checks the session before its next message.
  gate.resume();
  expect(await download.failure()).not.toBeNull();
  await expect(page).toHaveURL(/\/sign-in\?/, { timeout: 15_000 });

  // This tab kept the export, so the next sign-in shows how it ended.
  await signIn(page);
  await expect(toast(page)).toContainText("Stopped");
  await expect(toast(page)).toContainText(`The session ended. ${UNUSABLE}`);
});
