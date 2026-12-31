import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { EMAIL, PASSWORD, signIn, waitUntilIndexed } from "./support/app";
import { importRead, readMail, type MailFile } from "./support/archive";
import { startImap, type ImapServer } from "./support/imap";
import { startServer, type TestServer } from "./support/server";
import { connect, expectState, MAILBOX } from "./support/sources";
import { openMessage } from "./support/view";

// A journal report shows as the message inside it, with the report's envelope
// beside the message's own header. The envelope is the only record of Bcc.
// What downloads is still the report. A report collected from a mailbox shows
// that way only while its source is marked as a journal mailbox.

const REPORTS = new URL(
  "../../../internal/mailparse/testdata/journal/",
  import.meta.url,
);

let server: TestServer;
let imap: ImapServer | undefined;

test.afterEach(async () => {
  await server.stop();
  await imap?.stop();
  imap = undefined;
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
  const reports: MailFile[] = [
    await readMail(REPORTS, "exchange.eml"),
    await readMail(REPORTS, "workmail.eml"),
  ];
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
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
    await waitUntilIndexed(page, server);
    await searchTo(page, "revision@example.test");
    await page.getByRole("button", { name: "Search", exact: true }).click();
    const results = page.getByRole("list", { name: "Search results" });
    await expect(results.getByRole("listitem")).toHaveCount(2);
  });
});

test("a collected journal report shows as the message inside it only while its source is marked as a journal mailbox", async ({
  page,
}) => {
  imap = await startImap({
    ...MAILBOX,
    folders: [{ name: "INBOX", messages: 0 }],
    messages: [
      {
        folder: "INBOX",
        path: fileURLToPath(new URL("exchange.eml", REPORTS)),
      },
    ],
  });
  server = await startServer({ collection: { caFile: imap.caFile } });
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);

  const box = page.getByRole("checkbox", { name: "Journal mailbox" });
  const facts = page.getByRole("region", { name: "Source" });
  const setting = fact(facts, "Journal mailbox");
  const lastSync = fact(facts, "Last successful sync");

  await page.goto(`${server.origin}/sources?add`);
  await connect(page, imap);
  await expect(box).not.toBeChecked();
  await expect(box).toHaveAccessibleDescription(
    "Mark this only if the mailbox receives nothing but journal reports from your own mail server. MailArkiv then shows the message inside each report. In any other mailbox, anyone could send a forged report.",
  );
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page).toHaveURL(/\/sources\/\d+$/);
  const source = page.url();
  // A source also waits before its first sync starts, and the page reloads
  // only during one, so load it once the sync has ended.
  await expect
    .poll(
      async () => {
        const answer = await page.request.get(`${server.origin}/api/sources`);
        const { sources } = (await answer.json()) as {
          sources: { last_success: unknown }[];
        };
        return sources[0].last_success;
      },
      { timeout: 30_000 },
    )
    .not.toBeNull();
  await page.goto(source);
  await expect(lastSync).toContainText("1 new");
  await expect(setting).toHaveText("No");
  const synced = await lastSync.innerText();

  /** Waits until the only row, read again in the background, names the mail. */
  async function expectRow(subject: string, sender: string) {
    const rows = page.getByRole("list", { name: "Messages" });
    await waitUntilIndexed(page, server);
    await page.goto(`${server.origin}/`);
    await expect(rows.getByRole("listitem")).toHaveCount(1);
    await expect(rows).toContainText(subject);
    await expect(rows).toContainText(sender);
  }

  /** Changes the setting on the source's page, which starts no sync. */
  async function setJournalMailbox(marked: boolean) {
    await page.goto(source);
    await page.getByRole("button", { name: "Edit" }).click();
    await expect(box).toBeChecked({ checked: !marked });
    await box.setChecked(marked);
    const saving = page.waitForRequest(
      (request) => request.method() === "PATCH",
    );
    await page.getByRole("button", { name: "Save" }).click();
    expect((await saving).postDataJSON()).toEqual({ journal_mailbox: marked });
    await expect(setting).toHaveText(marked ? "Yes" : "No");
    await expectState(page, "Waiting");
    await expect(lastSync).toHaveText(synced);
  }

  await test.step("from an ordinary mailbox, it shows as received", async () => {
    await expectRow("Journalbericht Exchange", "Journal");
    const sheet = await openMessage(
      page,
      page.getByRole("link", { name: /^Open / }),
    );
    await expect(
      sheet.getByRole("heading", { name: "Journalbericht Exchange" }),
    ).toBeVisible();
    await expect(sheet).not.toContainText("came in a journal report");
    await expect(fact(sheet, "Envelope sender")).toHaveCount(0);
  });

  await test.step("marked, it shows the message inside it", async () => {
    await setJournalMailbox(true);
    await expectRow("Angebot Werkhalle", "Greta Sommer");
    const sheet = await openMessage(
      page,
      page.getByRole("link", { name: /^Open / }),
    );
    await expect(
      sheet.getByRole("heading", { name: "Angebot Werkhalle" }),
    ).toBeVisible();
    await expect(fact(sheet, "Envelope sender")).toHaveText(
      "buero@example.test",
    );
  });

  await test.step("unmarked, it shows as received again", async () => {
    await setJournalMailbox(false);
    await expectRow("Journalbericht Exchange", "Journal");
  });
});
