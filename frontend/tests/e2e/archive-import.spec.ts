import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { packTarGz, type ArchiveFile } from "./support/archivefile";
import { runImport, startServer, type TestServer } from "./support/server";
import { messageSheet, openHistory, openMessage } from "./support/view";

// An operator imports a .tar.gz of .eml files with `mailarkiv import` while
// the server runs. Without a restart, the server lists and processes what the
// command stored, and search finds it. The history names the label, the
// archive file, and the entry's path, with codes in place of characters that
// could reorder or hide the text around them.

const PASSWORD = "correct horse battery";
const LABEL = "MailArchiva";
const ARCHIVE_NAME = "export.tar.gz";
/** Only the first message holds it. */
const WORD = "zitronenfalter";
/** The poll that finds another process's captures runs every 5 seconds. */
const PROCESSED_WITHIN_MS = 30_000;
const SEARCHABLE_WITHIN_MS = 60_000;

function mail(subject: string, body: string): Buffer {
  return Buffer.from(
    `From: Anna Schmidt <anna@example.test>\r\nTo: admin@example.test\r\nSubject: ${subject}\r\nDate: Mon, 2 Nov 2026 09:14:55 +0100\r\n\r\n${body}\r\n`,
  );
}

function sha256(content: Buffer): string {
  return createHash("sha256").update(content).digest("hex");
}

const FIGURES = mail("Quarterly figures", `The ${WORD} figures are in.`);
const HOSTILE = mail("Hostile entry name", "The name reads as a PDF.");
/** The xx/yy/<hash>.eml layout of a MailArchiva export. */
const FIGURES_PATH = `${sha256(FIGURES).slice(0, 2)}/${sha256(FIGURES).slice(2, 4)}/${sha256(FIGURES)}.eml`;
/** A bell, and an override that would show "fdp.eml" as "lme.pdf". */
const HOSTILE_PATH = "ef/01/invoice\u0007\u202Efdp.eml";

let server: TestServer;
let archive: ArchiveFile;

test.beforeEach(async () => {
  server = await startServer();
  archive = await packTarGz(ARCHIVE_NAME, [
    { path: FIGURES_PATH, content: FIGURES },
    { path: HOSTILE_PATH, content: HOSTILE },
  ]);
});

test.afterEach(async () => {
  await server.stop();
  await archive.remove();
});

async function signIn(page: Page) {
  await server.createAccount("admin@example.test", PASSWORD);
  await page.goto(server.origin);
  await page.getByLabel("Email address").fill("admin@example.test");
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

function rowLink(list: Locator, subject: string) {
  return list.getByRole("link", { name: `Open ${subject}`, exact: true });
}

/** Saves the open message's original from the sheet and checks its bytes. */
async function expectDownloadOf(page: Page, content: Buffer) {
  const saved = page.waitForEvent("download");
  await messageSheet(page)
    .getByRole("button", { name: "Download original" })
    .click();
  const download = await saved;
  expect(download.suggestedFilename()).toBe(`${sha256(content)}.eml`);
  expect(await readFile((await download.path())!)).toEqual(content);
}

test("an archive imported beside the running server is listed, read, found, and downloaded whole", async ({
  page,
}) => {
  // Processing and search each get their own bound, which together pass the
  // default 30 s, so the test gets both plus 30 s for everything else.
  test.setTimeout(PROCESSED_WITHIN_MS + SEARCHABLE_WITHIN_MS + 30_000);
  await signIn(page);

  const run = await runImport(server, LABEL, archive.path);
  expect(run.code, run.stderr).toBe(0);
  expect(run.stdout).toBe(
    "Imported:   2\nDuplicates: 0\nRejected:   0\nIgnored:    0\n",
  );

  // Rows show their subjects once processing has read them.
  const messages = page.getByRole("list", { name: "Messages" });
  await expect(async () => {
    await page.reload();
    for (const subject of ["Quarterly figures", "Hostile entry name"]) {
      await expect(rowLink(messages, subject)).toBeVisible({ timeout: 1_000 });
    }
  }).toPass({ timeout: PROCESSED_WITHIN_MS });

  const drawer = await openHistory(
    page,
    rowLink(messages, "Hostile entry name"),
  );
  const entry = drawer.getByRole("listitem");
  await expect(entry).toHaveCount(1);
  await expect(entry.locator(".name")).toHaveText(
    "ef/01/invoiceU+0007U+202Efdp.eml",
  );
  await expect(entry.locator(".name .code")).toHaveText(["U+0007", "U+202E"]);
  await expect(entry.locator("dt")).toHaveText(["Imported from", "Archive"]);
  await expect(entry.locator("dd")).toHaveText([LABEL, ARCHIVE_NAME]);
  // The characters themselves reach neither the title nor the entry.
  const shown = await drawer.textContent();
  expect(shown).not.toContain("\u0007");
  expect(shown).not.toContain("\u202E");
  await drawer.getByRole("button", { name: "Close" }).click();
  await expect(drawer).toBeHidden();

  await expectDownloadOf(page, HOSTILE);
  await messageSheet(page).getByRole("button", { name: "Close" }).click();
  await expect(messageSheet(page)).toBeHidden();

  // Searching until nothing is left out means indexing has reached both.
  await page.getByLabel("Search messages", { exact: true }).fill(WORD);
  await expect(async () => {
    await page.getByRole("button", { name: "Search", exact: true }).click();
    await expect(
      page.getByText("1 message matches.", { exact: true }),
    ).toBeVisible({
      timeout: 1_000,
    });
    await expect(page.getByText(/searched yet/)).toHaveCount(0);
  }).toPass({ timeout: SEARCHABLE_WITHIN_MS });
  const results = page.getByRole("list", { name: "Search results" });
  await expect(results.getByRole("listitem")).toHaveCount(1);
  await openMessage(page, rowLink(results, "Quarterly figures"));
  await expectDownloadOf(page, FIGURES);
});
