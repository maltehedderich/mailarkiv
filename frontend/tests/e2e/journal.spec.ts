import { readFile } from "node:fs/promises";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { EMAIL, PASSWORD, signIn } from "./support/app";
import { importRead, readMail, type MailFile } from "./support/archive";
import { startServer, type TestServer } from "./support/server";
import { openMessage } from "./support/view";

// A journal report shows as the message inside it, with the report's envelope
// beside the message's own header. The envelope is the only record of Bcc.
// What downloads is still the report.

const REPORTS = new URL(
  "../../../internal/mailparse/testdata/journal/",
  import.meta.url,
);

let server: TestServer;
let reports: MailFile[];

test.beforeEach(async ({ page }) => {
  reports = [
    await readMail(REPORTS, "exchange.eml"),
    await readMail(REPORTS, "workmail.eml"),
  ];
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
});

test.afterEach(async () => {
  await server.stop();
});

/** The value beside a label in the message's facts. */
function fact(sheet: Locator, label: string): Locator {
  return sheet
    .locator("dl > div")
    .filter({
      has: sheet.page().locator("dt").getByText(label, { exact: true }),
    })
    .getByRole("definition");
}

/** Shows the messages whose recipients match an address, by the To filter. */
async function searchTo(page: Page, address: string) {
  await page
    .getByRole("group", { name: "Filters" })
    .getByRole("button", { name: /^To(:|$)/ })
    .click();
  const editor = page.getByRole("dialog", { name: "To filter" });
  await editor.getByLabel("To", { exact: true }).fill(address);
  await editor.getByRole("button", { name: "Apply" }).click();
}

test("an imported journal report shows, is found, and is named for deletion as the message inside it, and downloads as the report", async ({
  page,
}) => {
  const ids = await importRead(page, server, reports);
  await page.reload();
  const rows = page.getByRole("list", { name: "Messages" });
  await expect(rows.getByRole("listitem")).toHaveCount(2);

  for (const { name, content } of reports) {
    await test.step(name, async () => {
      // Both rows name the same message, so its ID tells them apart.
      const row = rows.getByRole("listitem").filter({
        has: page.locator(`a[href$="open=${ids.get(name)}"]`),
      });
      await expect(row).toContainText("Greta Sommer");
      await expect(row).toContainText("Angebot Werkhalle");
      await expect(row).toContainText("10 Nov 2026");

      const sheet = await openMessage(
        page,
        row.getByRole("link", { name: /^Open / }),
      );
      await expect(
        sheet.getByRole("heading", { name: "Angebot Werkhalle" }),
      ).toBeVisible();
      await expect(sheet).toContainText(
        "Hallo Nora, die Kranbahn ist im Preis enthalten.",
      );
      await expect(
        sheet.getByRole("region", { name: /^Attachments/ }),
      ).toContainText("Grundriss.pdf");

      await expect(
        sheet.getByText(
          "This message came in a journal report. Download original saves the report.",
        ),
      ).toBeVisible();
      await expect(fact(sheet, "From")).toHaveText(
        /^\s*Greta Sommer\s*greta@example\.test\s*$/,
      );
      await expect(fact(sheet, "Envelope sender")).toHaveText(
        "buero@example.test",
      );
      await expect(fact(sheet, "On behalf of")).toHaveText(
        "leitung@example.test",
      );
      await expect(
        fact(sheet, "Envelope recipients").getByRole("listitem"),
      ).toHaveText([
        "To nora@example.test",
        "To tom@example.test expanded from vertrieb@example.test",
        "Cc paul@example.test forwarded from empfang@example.test",
        "Bcc revision@example.test",
        "Type unknown lager@example.test",
      ]);

      const downloading = page.waitForEvent("download");
      await sheet.getByRole("button", { name: "Download original" }).click();
      const saved = await readFile(await (await downloading).path());
      expect(saved.equals(content)).toBe(true);

      await sheet.getByRole("button", { name: "Delete", exact: true }).click();
      const dialog = page.getByRole("dialog", {
        name: "Permanently delete this message?",
      });
      await expect(dialog).toContainText("Angebot Werkhalle");
      await expect(dialog).toContainText("greta@example.test");
      await expect(dialog).toContainText("10 Nov 2026");
      await dialog.getByRole("button", { name: "Cancel" }).click();
      await sheet.getByRole("button", { name: "Close", exact: true }).click();
      await expect(sheet).toBeHidden();
    });
  }

  await test.step("a Bcc address, only in the envelope, finds both", async () => {
    // A new message is searchable within 60 s.
    await searchTo(page, "revision@example.test");
    const results = page.getByRole("list", { name: "Search results" });
    await expect(async () => {
      await page.getByRole("button", { name: "Search", exact: true }).click();
      await expect(results.getByRole("listitem")).toHaveCount(2, {
        timeout: 1_000,
      });
    }).toPass({ timeout: 60_000 });
  });
});
