import { expect, test, type Download, type Page } from "@playwright/test";

import { importRead, largeMail } from "./support/archive";
import {
  MAIL_SIZE,
  mailPastBuffers,
  PAUSE_AT,
  startExportGate,
  waitUntilBlocked,
  type ExportGate,
} from "./support/exportgate";
import { startServer, type TestServer } from "./support/server";

// The export's toast follows it on every screen and after a reload, says
// when it can't reach MailArkiv, and shows only what MailArkiv said.

const EMAIL = "admin@example.test";
const PASSWORD = "correct horse battery";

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
  await page.goto(gate.origin);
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

/** Exports a page, held partway by the gate while MailArkiv is blocked. */
async function startPausedExport(page: Page): Promise<Download> {
  test.setTimeout(120_000);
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

test("the toast stays on another screen and after a reload, and ends Sent", async ({
  page,
}) => {
  const download = await startPausedExport(page);

  await page.getByRole("link", { name: "Status" }).click();
  await expect(page.getByRole("heading", { name: "Status" })).toBeVisible();
  await expect(toast(page)).toContainText("Sending");
  await page.getByRole("link", { name: "Messages" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await expect(toast(page)).toContainText("Sending");

  await page.reload();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await expect(toast(page)).toHaveCount(1);
  await expect(toast(page)).toContainText("Sending");

  gate.resume();
  expect(await download.failure()).toBeNull();
  await expect(toast(page)).toContainText("Sent");
  await expect(toast(page)).toContainText(download.suggestedFilename());
});

test("while MailArkiv can't be reached, the toast says so, then shows Sent", async ({
  page,
}) => {
  const download = await startPausedExport(page);

  gate.failState();
  await expect(toast(page)).toContainText(
    "MailArkiv can't be reached, so the export's progress can't be shown. Trying again.",
  );
  await expect(toast(page)).toContainText("Sending");

  // The file finishes while the page can't hear it, so Sent waits for an
  // answer.
  gate.resume();
  expect(await download.failure()).toBeNull();
  await expect(toast(page)).not.toContainText("Sent");
  gate.passState();
  await expect(toast(page)).toContainText("Sent", { timeout: 15_000 });
  await expect(toast(page)).not.toContainText("can't be reached");
});

test("a not_started answer shows Not started and says the browser didn't start the download", async ({
  page,
}) => {
  await signIn(page);
  await importRead(page, server, [largeMail(1, 4_000)]);
  await page.reload();
  await page.getByRole("checkbox", { name: "Select this page" }).check();

  // MailArkiv says Not started only after 60 seconds, so the answer is
  // replaced with the record it would send then.
  await page.route(
    (url) => /^\/api\/exports\/[^/]+$/.test(url.pathname),
    async (route) => {
      const answer = await route.fetch();
      const { export: record } = (await answer.json()) as {
        export: Record<string, unknown>;
      };
      await route.fulfill({
        response: answer,
        json: {
          export: {
            ...record,
            state: "not_started",
            reason: "browser_did_not_fetch",
            done: 0,
            exported: 0,
            bytes_sent: 0,
          },
        },
      });
    },
  );
  await page.getByRole("button", { name: "Export", exact: true }).click();
  await expect(toast(page)).toContainText("Not started");
  await expect(toast(page)).toContainText(
    "The browser didn't start the download within 60 seconds. Nothing was sent.",
  );
});
