import { createHash } from "node:crypto";
import { mkdir, rm, writeFile } from "node:fs/promises";
import { dirname } from "node:path";

import { expect, test, type Page } from "@playwright/test";

import {
  encodeSelection,
  LIMIT_REASON,
  LIST_SCOPE,
  SELECTION_KEY,
} from "../../src/lib/selection/rules";
import {
  blobPath,
  EMAIL,
  expectNoSidewaysScroll,
  importFile as importViaApi,
  importMany,
  openImport,
  openMessages,
  PASSWORD,
  signIn,
  tabTo,
} from "./support/app";
import { packTarGz } from "./support/archivefile";
import { runImport, startServer, type TestServer } from "./support/server";
import { addMailServer, answerWithSmtpProblems, deliver } from "./support/smtp";
import {
  historyButton,
  messageSheet,
  openHistory,
  openMessage,
  viewedId,
} from "./support/view";
import { expectAccessible } from "./support/wcag";

// Every screen works by keyboard, at 360 px with no sideways scroll, and
// meets WCAG 2.2 AA in both themes. Data that didn't arrive says so and
// offers Try again, and never looks empty.

const CONTENT = Buffer.from(
  "From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Synthetic\r\n\r\nHello.\r\n",
);
const HASH = createHash("sha256").update(CONTENT).digest("hex");
const LONG_NAME = `${"quarterly-statement-".repeat(8)}final.eml`;
/** Its subject's word finds it alone. */
const REPORT_WORD = "quartalsbericht";
/**
 * Both bodies, an image from the internet so the view offers to load it, and
 * a PDF attachment as part 2.
 */
const REPORT = Buffer.from(
  [
    "From: Anna Schmidt <anna@example.test>",
    "To: admin@example.test",
    "Subject: Quartalsbericht",
    "Date: Mon, 2 Nov 2026 09:14:55 +0100",
    "MIME-Version: 1.0",
    'Content-Type: multipart/mixed; boundary="mix"',
    "",
    "--mix",
    'Content-Type: multipart/alternative; boundary="alt"',
    "",
    "--alt",
    "Content-Type: text/plain; charset=utf-8",
    "",
    "Der Bericht liegt bei.",
    "--alt",
    "Content-Type: text/html; charset=utf-8",
    "",
    '<p>Der Bericht liegt bei.</p><img src="https://images.example.org/chart.png" alt="Chart">',
    "--alt--",
    "--mix",
    "Content-Type: application/pdf",
    'Content-Disposition: attachment; filename="bericht.pdf"',
    "Content-Transfer-Encoding: base64",
    "",
    "JVBERi0xLjQK",
    "--mix--",
    "",
  ].join("\r\n"),
);
/** In the journaled message's body alone, so it finds that message alone. */
const JOURNAL_WORD = "kranbahn";
/** An X.500 name, which has no @ and no place to break a line. */
const X500_NAME = `/o=Beispiel/ou=Exchange/cn=Recipients/cn=${"0123456789abcdef".repeat(4)}`;
/**
 * A journal report with nine envelope recipients, so the list folds. The
 * folded part holds a redirection between two long values, the widest line.
 */
const JOURNAL_REPORT = Buffer.from(
  [
    "From: journaling@example.test",
    "To: archiv@example.test",
    "Subject: Journalbericht",
    "X-MS-Journal-Report:",
    "MIME-Version: 1.0",
    'Content-Type: multipart/mixed; boundary="report"',
    "",
    "--report",
    "Content-Type: text/plain; charset=utf-8",
    "",
    "Sender: buero@example.test",
    "On-Behalf-Of: leitung@example.test",
    "To: nora@example.test",
    "To: tom@example.test, Expanded: vertrieb@example.test",
    "Cc: paul@example.test, Forwarded: empfang@example.test",
    "Bcc: revision@example.test",
    "Recipient: lager@example.test",
    "To: eva@example.test",
    "To: jan@example.test",
    "Bcc: ida@example.test",
    `Recipient: ${X500_NAME}, Expanded: ${"verteiler-".repeat(6)}alle@example.test`,
    "--report",
    "Content-Type: message/rfc822",
    "",
    "From: Greta Sommer <greta@example.test>",
    "To: Nora Weiss <nora@example.test>",
    "Subject: Angebot Werkhalle",
    "Date: Tue, 10 Nov 2026 16:42:00 +0000",
    "Content-Type: text/plain; charset=utf-8",
    "",
    "Die Kranbahn ist im Preis enthalten.",
    "--report--",
    "",
  ].join("\r\n"),
);
/** Its unknown character set puts it on the problem list. */
const UNKNOWN_CHARSET = Buffer.from(
  "Subject: Zeichensatz\r\nMIME-Version: 1.0\r\n" +
    "Content-Type: text/plain; charset=x-unknown\r\n\r\nText.\r\n",
);
/** An entry of an archive file, under a long path with a bell and an override. */
const ARCHIVED = Buffer.from(
  "Subject: Archived elsewhere\r\n\r\nFrom an archive file.\r\n",
);
const ARCHIVED_PATH = `ab/cd/${"quarterly-statement-".repeat(6)}\u0007\u202Efdp.eml`;
/** What a mail server delivers, for a sender too long for one line. */
const DELIVERED = "Subject: Delivered\r\n\r\nFrom a mail server.\r\n";
const LONG_SENDER = `bounces+${"0123456789abcdef".repeat(3)}@lists.example.test`;
const FAILED_LOAD = "This page couldn't be loaded.";
/** The error page's heading when a page's code didn't arrive. */
const PAGE_FAILED = "This page couldn't be loaded";
/** The code SvelteKit fetches for a page the tab hasn't opened yet. */
const PAGE_CODE = "**/_app/immutable/nodes/**";

let server: TestServer;

test.beforeEach(async () => {
  server = await startServer({ smtp: true });
  await server.createAccount(EMAIL, PASSWORD);
});

test.afterEach(async () => {
  await server.stop();
});

/** Imports a file on the Import view, then returns to the list. */
async function importFile(page: Page, name: string, buffer = CONTENT) {
  await openImport(page);
  await page
    .getByLabel("Choose a file")
    .setInputFiles({ name, mimeType: "message/rfc822", buffer });
  await page.getByRole("button", { name: "Import", exact: true }).click();
  await expect(
    page.getByRole("region", { name: "Notifications" }),
  ).toContainText(/Archived|Already archived/);
  await openMessages(page);
}

function rowLink(page: Page) {
  return page
    .getByRole("list", { name: "Messages" })
    .getByRole("link", { name: /^Open / })
    .first();
}

/** The message sheet's Close, which goes back to the list under it. */
function closeSheet(page: Page) {
  return messageSheet(page).getByRole("button", { name: "Close" });
}

function results(page: Page) {
  return page.getByRole("list", { name: "Search results" });
}

function words(page: Page) {
  return page.getByLabel("Search messages", { exact: true });
}

/** Imports through the API, which the page's session allows. */
async function importQuietly(page: Page, name: string, buffer: Buffer) {
  await importViaApi(page, server, name, buffer);
}

/**
 * Waits until a search for word finds one message and leaves none out, so
 * processing and indexing have reached every message. A new message is
 * searchable within 60 s.
 */
async function waitUntilSearchable(page: Page, word: string) {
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
        const { total, not_included } = (await response.json()) as {
          total: number;
          not_included: number;
        };
        return `${total} found, ${not_included} left out`;
      },
      { timeout: 60_000 },
    )
    .toBe("1 found, 0 left out");
}

function drawer(page: Page) {
  return page.getByRole("dialog", { name: "History" });
}

function navLink(page: Page, name: string) {
  return page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name });
}

// Sign-in to download by keyboard alone.
test("the whole flow works by keyboard", async ({ page }) => {
  await page.goto(server.origin);
  await tabTo(page, page.getByLabel("Email address"));
  await page.keyboard.type(EMAIL);
  await tabTo(page, page.getByLabel("Password"));
  await page.keyboard.type(PASSWORD);
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await tabTo(page, navLink(page, "Import"));
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { name: "Import" })).toBeVisible();

  // Playwright turns on file chooser interception without waiting for it, so
  // a key press sent straight after can beat it and open no chooser. Waiting
  // before tabbing gives interception the Tab round trips to take effect.
  const chooser = page.waitForEvent("filechooser");
  await tabTo(page, page.getByLabel("Choose a file"));
  await page.keyboard.press("Space");
  await (
    await chooser
  ).setFiles({
    name: "keyboard.eml",
    mimeType: "message/rfc822",
    buffer: CONTENT,
  });
  const importButton = page.getByRole("button", {
    name: "Import",
    exact: true,
  });
  await tabTo(page, importButton);
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("region", { name: "Notifications" }),
  ).toContainText("Archived");
  // Focus moved on purpose when the Import button turned off.
  expect(
    await page.evaluate(() => document.activeElement === document.body),
  ).toBe(false);

  await tabTo(page, navLink(page, "Messages"), "Shift+Tab");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await tabTo(page, rowLink(page));
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/\?open=\d+$/);
  await tabTo(page, historyButton(page));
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
  await tabTo(page, closeSheet(page), "Shift+Tab");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(`${server.origin}/`);
  // Focus goes back to the row the sheet showed.
  await expect(rowLink(page)).toBeFocused();

  // The row's second stop is its download.
  await page.keyboard.press("Tab");
  await expect(
    page
      .getByRole("list", { name: "Messages" })
      .getByRole("button", { name: /^Download / }),
  ).toBeFocused();
  const download = page.waitForEvent("download");
  await page.keyboard.press("Enter");
  expect((await download).suggestedFilename()).toBe(`${HASH}.eml`);
});

// Search, a result, a saved attachment, and back to the same results, by
// keyboard alone.
test("search to a saved attachment works by keyboard", async ({ page }) => {
  await signIn(page, server);
  await importQuietly(page, "report.eml", REPORT);
  await waitUntilSearchable(page, REPORT_WORD);
  await page.reload();

  await tabTo(page, words(page));
  await page.keyboard.type(REPORT_WORD);
  await page.keyboard.press("Enter");
  const result = results(page).getByRole("link", {
    name: "Open Quartalsbericht",
  });
  await expect(result).toBeVisible();

  await tabTo(page, result);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/\?open=\d+$/);
  const save = messageSheet(page).getByRole("button", {
    name: "Save bericht.pdf",
  });
  await tabTo(page, save);
  const download = page.waitForEvent("download");
  await page.keyboard.press("Enter");
  expect((await download).suggestedFilename()).toBe("bericht.pdf");

  await tabTo(page, closeSheet(page), "Shift+Tab");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(`${server.origin}/`);
  await expect(messageSheet(page)).toBeHidden();
  await expect(words(page)).toHaveValue(REPORT_WORD);
  await expect(results(page).getByRole("listitem")).toHaveCount(1);
  // Focus goes back to the result the sheet showed.
  await expect(result).toBeFocused();
});

/** Fails unless the focused element draws a ring of at least 2 px. */
async function expectFocusShown(page: Page, control: string) {
  const shown = await page.evaluate(() => {
    const element = document.activeElement;
    if (element === null || !element.matches(":focus-visible")) return false;
    // A row's link draws its ring on ::after, around the whole row.
    return [null, "::after"].some((pseudo) => {
      const style = getComputedStyle(element, pseudo);
      return (
        style.outlineStyle !== "none" && parseFloat(style.outlineWidth) >= 2
      );
    });
  });
  expect(shown, `${control} shows focus`).toBe(true);
}

/** The selection bar's line, which screen readers hear as it changes. */
function selectionCount(page: Page) {
  return page.getByRole("status").filter({ hasText: /selected/ });
}

function exportToast(page: Page) {
  return page
    .getByRole("region", { name: "Notifications" })
    .getByRole("listitem");
}

// Rows on two pages, Export, and the outcome's Dismiss, by keyboard alone.
// Each control comes after the last one in Tab order and shows its focus.
test("selection and export work by keyboard", async ({ page }) => {
  await signIn(page, server);
  await importMany(page, server, 51);
  await page.reload();
  const boxes = page
    .getByRole("list", { name: "Messages" })
    .getByRole("checkbox");
  await expect(boxes).toHaveCount(50);
  await expect(selectionCount(page)).toHaveText("No messages selected");

  for (const [index, count] of [
    [0, "1 selected"],
    [1, "2 selected"],
  ] as const) {
    await tabTo(page, boxes.nth(index));
    await expectFocusShown(page, `row ${index + 1}'s box`);
    await page.keyboard.press("Space");
    await expect(boxes.nth(index)).toBeChecked();
    await expect(selectionCount(page)).toContainText(count);
  }

  // The pager sits in the list's header, above the rows.
  const next = page
    .getByRole("navigation", { name: "Pages" })
    .getByRole("link", { name: "Next page" });
  await tabTo(page, next, "Shift+Tab");
  await expectFocusShown(page, "Next page");
  await page.keyboard.press("Enter");
  await expect(boxes).toHaveCount(1);
  await tabTo(page, boxes.first());
  await expectFocusShown(page, "page 2's box");
  await page.keyboard.press("Space");
  await expect(selectionCount(page)).toContainText("3 selected");

  // The bar sits above the rows.
  const exportButton = page.getByRole("button", {
    name: "Export",
    exact: true,
  });
  await tabTo(page, exportButton, "Shift+Tab");
  await expectFocusShown(page, "Export");
  const saved = page.waitForEvent("download");
  await page.keyboard.press("Enter");
  expect(await (await saved).failure()).toBeNull();
  await expect(exportToast(page)).toContainText("Sent");
  await expect(exportToast(page)).toContainText("The file holds 3 messages.");

  const dismiss = exportToast(page).getByRole("button", { name: "Dismiss" });
  await tabTo(page, dismiss);
  await expectFocusShown(page, "the toast's Dismiss");
  await page.keyboard.press("Enter");
  await expect(exportToast(page)).toHaveCount(0);
  expect(
    await page.evaluate(() => document.activeElement === document.body),
  ).toBe(false);
  // Export leaves the selection as it was.
  await expect(selectionCount(page)).toContainText("3 selected");
});

/**
 * Opens every screen in turn and runs check on each: sign-in and its error,
 * the list with an import result, the import box with a choice and with a
 * refusal, the message sheet, the history, the history of an archive import
 * and of a delivery, search results, a result in the sheet with its preview, image notice, and
 * attachments, a journal report's message with its envelope recipients folded
 * and unfolded, the problem list, status with a failure and an unreferenced
 * original, status with every problem of SMTP intake, the failed-download
 * toast, and the failed-load state.
 */
async function visitEveryScreen(
  page: Page,
  check: (screen: string) => Promise<void>,
) {
  // What a crash leaves, so status has an unreferenced original to list.
  const other = Buffer.from("Subject: Left over\r\n\r\nNo catalog entry.\r\n");
  const blob = blobPath(server, other);
  await mkdir(dirname(blob), { recursive: true });
  await writeFile(blob, other);
  await server.restart();

  await page.goto(`${server.origin}/no/such/page`);
  await expect(
    page.getByRole("heading", { name: "Page not found" }),
  ).toBeVisible();
  await check("the unknown-address page");

  await page.goto(server.origin);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await check("sign-in");
  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password").fill("not the password");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(
    page.getByText("That email address and password don't match."),
  ).toBeVisible();
  await check("sign-in with an error");

  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await importFile(page, "short.eml");
  await importFile(
    page,
    LONG_NAME,
    Buffer.from("Subject: Long\r\n\r\nName.\r\n"),
  );
  await check("the list with an import result");

  await openImport(page);
  await page.getByLabel("Choose a file").setInputFiles({
    name: LONG_NAME,
    mimeType: "message/rfc822",
    buffer: CONTENT,
  });
  await check("the import box with a chosen file");
  await page.getByLabel("Choose a file").setInputFiles({
    name: "empty.eml",
    mimeType: "message/rfc822",
    buffer: Buffer.alloc(0),
  });
  await expect(
    page.getByText("This file is empty. Nothing was uploaded."),
  ).toBeVisible();
  await check("the import box with a refusal");

  await openMessages(page);
  await openMessage(page, rowLink(page));
  await check("the message sheet");
  await historyButton(page).click();
  await expect(drawer(page).getByRole("listitem")).toHaveCount(1);
  await check("the history");
  await drawer(page).getByRole("button", { name: "Close" }).click();
  await expect(drawer(page)).toBeHidden();
  await closeSheet(page).click();
  await expect(page).toHaveURL(`${server.origin}/`);
  await expect(messageSheet(page)).toBeHidden();

  const archive = await packTarGz("export.tar.gz", [
    { path: ARCHIVED_PATH, content: ARCHIVED },
  ]);
  const run = await runImport(server, "MailArchiva", archive.path).finally(
    archive.remove,
  );
  expect(run.code, run.stderr).toBe(0);
  await page.reload();
  // The row names it by its entry until processing reads it.
  await openHistory(
    page,
    page
      .getByRole("list", { name: "Messages" })
      .getByRole("link", { name: /^Open (Archived elsewhere|MailArchiva, )/ }),
  );
  await expect(drawer(page).getByText("Imported from")).toBeVisible();
  await check("the history of an archive import");
  await drawer(page).getByRole("button", { name: "Close" }).click();
  await expect(drawer(page)).toBeHidden();
  await closeSheet(page).click();
  await expect(messageSheet(page)).toBeHidden();

  const { address } = await addMailServer(page, server, "Office Postfix");
  await deliver(server, { address, sender: LONG_SENDER, message: DELIVERED });
  await page.reload();
  // As above, the row names it by its entry until processing reads it.
  await openHistory(
    page,
    page
      .getByRole("list", { name: "Messages" })
      .getByRole("link", { name: /^Open (Delivered|Office Postfix, )/ }),
  );
  await expect(
    drawer(page).getByRole("definition").filter({ hasText: LONG_SENDER }),
  ).toBeVisible();
  await check("the history of a delivery");
  await drawer(page).getByRole("button", { name: "Close" }).click();
  await expect(drawer(page)).toBeHidden();
  await closeSheet(page).click();
  await expect(messageSheet(page)).toBeHidden();

  await importQuietly(page, "unknown-charset.eml", UNKNOWN_CHARSET);
  await importQuietly(page, "report.eml", REPORT);
  await importQuietly(page, "journal-report.eml", JOURNAL_REPORT);
  await waitUntilSearchable(page, REPORT_WORD);
  await words(page).fill(REPORT_WORD);
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(results(page).getByRole("listitem")).toHaveCount(1);
  await check("search results");

  const sheet = await openMessage(
    page,
    results(page).getByRole("link", { name: /^Open / }),
  );
  await expect(
    sheet.getByRole("button", { name: "Save bericht.pdf" }),
  ).toBeVisible();
  await expect(
    sheet
      .frameLocator("iframe")
      .getByText("Der Bericht liegt bei.", { exact: true }),
  ).toBeVisible();
  await check("a result in the sheet with its preview and attachments");
  await closeSheet(page).click();
  await expect(sheet).toBeHidden();
  await expect(results(page).getByRole("listitem")).toHaveCount(1);

  await words(page).fill(JOURNAL_WORD);
  await page.getByRole("button", { name: "Search", exact: true }).click();
  const journaled = results(page).getByRole("link", {
    name: "Open Angebot Werkhalle",
  });
  await expect(journaled).toBeVisible();
  await openMessage(page, journaled);
  await expect(sheet).toContainText("This message came in a journal report.");
  const recipients = sheet.getByRole("definition").getByRole("listitem");
  await expect(recipients).toHaveCount(5);
  await check("a journal report's message with its recipients folded");
  const unfold = sheet.getByRole("button", { name: "Show 4 more" });
  await tabTo(page, unfold);
  await expectFocusShown(page, "Show 4 more");
  await page.keyboard.press("Enter");
  await expect(recipients).toHaveCount(9);
  await expect(recipients.last()).toContainText(X500_NAME);
  await expect(sheet.getByRole("button", { name: "Show fewer" })).toBeFocused();
  await check("a journal report's message with its recipients unfolded");
  await closeSheet(page).click();
  await expect(sheet).toBeHidden();
  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(results(page)).toHaveCount(0);

  // Search left no message out, so processing has read the problem message.
  await page.goto(`${server.origin}/problems`);
  await expect(
    page
      .getByRole("list", { name: "Processing problems" })
      .getByRole("link", { name: /^Open / }),
  ).toHaveCount(1);
  await check("the problem list");
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Messages" })
    .click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();

  // Damage the short file's stored copy, then download it.
  await writeFile(blobPath(server, HASH), "Subject: damaged\r\n\r\n");
  // The row names the file until processing reads it, then the subject.
  await page
    .getByRole("list", { name: "Messages" })
    .getByRole("listitem")
    .filter({
      has: page.getByRole("link", {
        name: /^Open (short\.eml|Synthetic)$/,
      }),
    })
    .getByRole("button", { name: /^Download / })
    .click();
  await expect(
    page
      .getByRole("region", { name: "Notifications" })
      .getByText(/This message wasn't downloaded/),
  ).toBeVisible();
  await check("the failed-download toast");

  // Status's code hasn't loaded yet, so this navigation fails. The toast
  // stays on the error page that replaces the signed-in layout. The error
  // page offers Try again like the failed-load state, and focus moves to the
  // heading when it works.
  await page.route(PAGE_CODE, (route) => route.abort());
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: /^Status/ })
    .click();
  await expect(page.getByRole("heading", { name: PAGE_FAILED })).toBeVisible();
  await expect(page).toHaveTitle(`${PAGE_FAILED} · MailArkiv`);
  await expect(
    page
      .getByRole("region", { name: "Notifications" })
      .getByText(/This message wasn't downloaded/),
  ).toBeVisible();
  await check("the page that didn't load");
  await page.unroute(PAGE_CODE);
  await page.getByRole("button", { name: "Try again" }).press("Enter");
  await expect(
    page.getByRole("heading", { name: "Status", level: 1 }),
  ).toBeFocused();
  await expect(page.getByText("Damaged original")).toBeVisible();
  await expect(
    page
      .getByRole("region", { name: "Problems" })
      .getByRole("listitem")
      .filter({
        has: page.getByRole("heading", {
          name: "Unreferenced original",
          exact: true,
        }),
      })
      .getByRole("listitem"),
  ).toHaveCount(1);
  await check("status");

  await page.route("**/api/status", answerWithSmtpProblems);
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "Certificate not loaded" }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Certificate expired" }),
  ).toBeVisible();
  await expect(page.getByRole("heading", { name: /^Quiet/ })).toBeVisible();
  await check("status with the problems of SMTP intake");
  await page.unroute("**/api/status");

  await page.route("**/api/messages*", (route) => route.abort());
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Messages" })
    .click();
  await expect(page.getByText(FAILED_LOAD)).toBeVisible();
  await check("the failed-load state");
  await page.unroute("**/api/messages*");
}

for (const width of [1280, 360]) {
  test(`every screen meets WCAG 2.2 AA in both themes at ${width} px`, async ({
    page,
  }) => {
    // Each screen is scanned twice.
    test.slow();
    await page.setViewportSize({ width, height: 800 });
    await visitEveryScreen(page, (screen) => expectAccessible(page, screen));
  });
}

/** What the page's reads of an export's state get instead of MailArkiv's answer. */
type StateAnswer =
  | { kind: "record"; changes: Record<string, unknown> }
  | { kind: "unreachable" }
  | { kind: "restarted" };

/**
 * Shows each selection and export screen in turn and runs check on each:
 * the list with a selection and Select all, the bar with the limit's reason,
 * search results with a selection, and the export toast in every state. A
 * real export ends Sent at once, and the other final states need a cut, a
 * damaged original, or 60 seconds, so the page's state reads get MailArkiv's
 * record with its state changed. Each state reaches the live region that
 * screen readers hear.
 */
async function visitExportScreens(
  page: Page,
  check: (screen: string) => Promise<void>,
) {
  await page.clock.install();
  await signIn(page, server);
  await importQuietly(page, "report.eml", REPORT);
  await importQuietly(
    page,
    LONG_NAME,
    Buffer.from("Subject: Long\r\n\r\nName.\r\n"),
  );
  await importQuietly(page, "short.eml", CONTENT);
  await waitUntilSearchable(page, REPORT_WORD);
  await page.reload();
  const boxes = page
    .getByRole("list", { name: "Messages" })
    .getByRole("checkbox");
  // Newest first: short.eml, then the long name, then the report.
  await boxes.nth(0).check();
  await boxes.nth(1).check();
  await expect(selectionCount(page)).toContainText("2 selected");
  await expect(
    page.getByRole("button", { name: "Select all 3 messages" }),
  ).toBeVisible();
  await check("the list with a selection");

  // 10,000 IDs that name no message, in this tab's storage, so one more row
  // is refused.
  const full = encodeSelection({
    scope: LIST_SCOPE,
    sizes: new Map(
      Array.from({ length: 10_000 }, (_, index) => [1_000_000 + index, 100]),
    ),
  });
  await page.evaluate(
    ([key, value]) => sessionStorage.setItem(key, value),
    [SELECTION_KEY, full],
  );
  await page.reload();
  await boxes.first().click();
  await expect(
    page.getByRole("status").filter({ hasText: LIMIT_REASON }),
  ).toHaveText(LIMIT_REASON);
  await check("the bar with the limit's reason");
  await page.getByRole("button", { name: "Clear selection" }).click();
  await expect(selectionCount(page)).toHaveText("No messages selected");

  await words(page).fill(REPORT_WORD);
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await results(page).getByRole("checkbox").first().check();
  await expect(selectionCount(page)).toContainText("1 selected");
  await expect(
    page.getByRole("button", { name: "Select all 1 result" }),
  ).toBeVisible();
  await check("search results with a selection");
  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(results(page)).toHaveCount(0);

  let answer: StateAnswer = {
    kind: "record",
    changes: { state: "sending", done: 1, exported: 1 },
  };
  await page.route(
    (url) => /^\/api\/exports\/[^/]+$/.test(url.pathname),
    async (route) => {
      if (answer.kind === "unreachable") {
        await route.fulfill({ status: 502, body: "Bad gateway" });
        return;
      }
      if (answer.kind === "restarted") {
        await route.fulfill({
          status: 404,
          headers: { "MailArkiv-Response": "1" },
          json: { error: "not_found" },
        });
        return;
      }
      const real = await route.fetch();
      const { export: record } = (await real.json()) as {
        export: Record<string, unknown>;
      };
      await route.fulfill({
        response: real,
        json: { export: { ...record, ...answer.changes } },
      });
    },
  );
  const live = page
    .getByRole("region", { name: "Notifications" })
    .locator("[aria-live=polite]");
  const exportButton = page.getByRole("button", {
    name: "Export",
    exact: true,
  });
  async function dismiss() {
    await exportToast(page).getByRole("button", { name: "Dismiss" }).click();
    await expect(exportToast(page)).toHaveCount(0);
  }

  await boxes.nth(0).check();
  await boxes.nth(1).check();
  await exportButton.click();
  await expect(live).toContainText("Sending");
  await expect(live).toContainText("1 of 2 messages sent.");
  await check("the export toast while sending");

  answer = { kind: "unreachable" };
  await expect(live).toContainText("MailArkiv can't be reached");
  await check("the export toast when MailArkiv can't be reached");

  // The poll backs off to 10 seconds while MailArkiv can't be reached, so
  // the page's clock moves past the wait. A read under way sets the next wait
  // only when it ends, so the clock moves again until the answer shows.
  answer = { kind: "record", changes: { state: "sent" } };
  await expect(async () => {
    await page.clock.fastForward(10_000);
    await expect(live).toContainText("Sent", { timeout: 1_000 });
  }).toPass({ timeout: 15_000 });
  await check("the export toast when sent");
  await dismiss();

  const finals: [string, StateAnswer, string][] = [
    [
      "incomplete",
      {
        kind: "record",
        changes: {
          state: "incomplete",
          done: 2,
          exported: 1,
          left_out: [{ id: 1, reason: "stored_original_damaged" }],
        },
      },
      "Incomplete",
    ],
    [
      "stopped",
      {
        kind: "record",
        changes: { state: "stopped", reason: "transfer_broke" },
      },
      "The transfer broke off.",
    ],
    [
      "not started",
      {
        kind: "record",
        changes: {
          state: "not_started",
          reason: "browser_did_not_fetch",
          done: 0,
          exported: 0,
          bytes_sent: 0,
        },
      },
      "The browser didn't start the download",
    ],
    ["after a restart", { kind: "restarted" }, "MailArkiv restarted."],
  ];
  for (const [state, next, said] of finals) {
    answer = next;
    await exportButton.click();
    await expect(live).toContainText(said);
    await check(`the export toast when ${state}`);
    await dismiss();
  }

  // Another tab deleted the first selected message. It leaves the
  // selection, and the other waits for a new press of Export.
  await page.route("**/api/exports", (route) => {
    const { message_ids: sent } = route.request().postDataJSON() as {
      message_ids: number[];
    };
    return route.fulfill({
      status: 409,
      headers: { "MailArkiv-Response": "1" },
      json: { error: "unknown_message", removed_ids: [sent[0]] },
    });
  });
  await exportButton.click();
  await expect(live).toContainText(
    "1 selected message is no longer in the archive",
  );
  await expect(selectionCount(page)).toContainText("1 selected");
  await check("the export toast when a selected message was deleted");
  await dismiss();
  await page.unroute("**/api/exports");
  await boxes.nth(0).check();
  await boxes.nth(1).check();
  await expect(selectionCount(page)).toContainText("2 selected");

  // short.eml's stored original goes missing, so the check before the
  // download names it and offers the other message.
  await rm(blobPath(server, HASH));
  await exportButton.click();
  await expect(live).toContainText("Missing original");
  await expect(
    exportToast(page).getByRole("button", { name: "Export the other message" }),
  ).toBeVisible();
  await check("the export toast for a missing original");
  await dismiss();
}

for (const width of [1280, 360]) {
  test(`selection and every export state meet WCAG 2.2 AA in both themes at ${width} px`, async ({
    page,
  }) => {
    test.setTimeout(120_000);
    await page.setViewportSize({ width, height: 800 });
    await visitExportScreens(page, (screen) => expectAccessible(page, screen));
  });
}

test("the Messages list lays out its rows at each width", async ({ page }) => {
  await signIn(page, server);
  await importFile(page, "statement-29.eml");
  const row = page
    .getByRole("list", { name: "Messages" })
    .getByRole("listitem")
    .first();

  // At 720 px and below a row stacks. Beside the selection box, the sender, or
  // the name before processing, keeps the whole width, and the download sits
  // beside the two lines under it. On a line of its own, the download made each
  // row 97 px tall at 360 px.
  await test.step("at 360 px a stacked row gives its first line the whole width", async () => {
    await page.setViewportSize({ width: 360, height: 800 });
    const boxes = await row.evaluate((item) => {
      const box = (element: Element) => {
        const { left, right, top, bottom } = element.getBoundingClientRect();
        return { left, right, top, bottom };
      };
      return {
        row: item.getBoundingClientRect().height,
        first: box(item.querySelector(".select")!.nextElementSibling!),
        time: box(item.querySelector("time")!),
        download: box(item.querySelector("button")!),
      };
    });
    // The first line runs past the download's left edge.
    expect(boxes.first.right).toBeGreaterThan(boxes.download.left);
    // The download starts below it, no lower than the time, and after it.
    expect(boxes.download.top).toBeGreaterThanOrEqual(boxes.first.bottom);
    expect(boxes.download.top).toBeLessThanOrEqual(boxes.time.top);
    expect(boxes.download.left).toBeGreaterThan(boxes.time.right);
    expect(boxes.row).toBeLessThan(80);
    await expectNoSidewaysScroll(page, "the stacked list at 360 px");
  });

  // Beside the sidebar, rows take two lines up to 1040 px, so the
  // name has room. At 721 px one line used to leave the name no width at all.
  for (const width of [721, 1041]) {
    await test.step(`at ${width} px beside the sidebar, a row shows its whole name`, async () => {
      await page.setViewportSize({ width, height: 800 });
      const boxes = await row.evaluate((item) => {
        const link = item.querySelector("a[aria-label]") as HTMLElement;
        const text = document.createRange();
        text.selectNodeContents(link);
        const box = (rect: DOMRect) => ({
          left: rect.left,
          right: rect.right,
          top: rect.top,
          bottom: rect.bottom,
        });
        return {
          name: box(text.getBoundingClientRect()),
          link: box(link.getBoundingClientRect()),
          time: box(item.querySelector("time")!.getBoundingClientRect()),
        };
      });
      // The whole name is inside its link, and the time is clear of it.
      expect(boxes.name.right - boxes.name.left).toBeGreaterThan(0);
      expect(boxes.name.left).toBeGreaterThanOrEqual(boxes.link.left);
      expect(boxes.name.right).toBeLessThanOrEqual(boxes.link.right);
      const overlap =
        boxes.link.left < boxes.time.right &&
        boxes.time.left < boxes.link.right &&
        boxes.link.top < boxes.time.bottom &&
        boxes.time.top < boxes.link.bottom;
      expect(overlap).toBe(false);
      await expectNoSidewaysScroll(page, `the list at ${width} px`);
    });
  }

  // The Messages view is wider than the others, because its columns need the
  // room: at 880 px a sender had 240 px at 1440. Its title and its header's
  // last arrow still sit on the list's edges.
  await test.step("at 1440 px the Messages list is 1120 px wide and its header lines up", async () => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await expect(rowLink(page)).toBeVisible();
    const edges = await page.evaluate(() => {
      const row = document.querySelector('[aria-label="Messages"] li')!;
      const arrows = document.querySelectorAll("header .arrows svg");
      return {
        title: document.querySelector("h1")!.getBoundingClientRect().left,
        // The row starts with its selection box. Its label reaches past it.
        start: row.querySelector("input")!.getBoundingClientRect().left,
        // The arrow's glyph sits on the edge, and its button reaches past it.
        lastArrow: arrows[arrows.length - 1].getBoundingClientRect().right,
        end: row.querySelector(".download")!.getBoundingClientRect().right,
      };
    });
    expect(edges.title).toBeCloseTo(edges.start, 0);
    expect(edges.lastArrow).toBeCloseTo(edges.end, 0);
    // The column is 1120 px less the body's padding on each side.
    expect(edges.end - edges.start).toBeCloseTo(1120 - 2 * 24, 0);

    // Every other view keeps the narrower column, with its title on its edge.
    await page.goto(`${server.origin}/status`);
    await expect(page.getByRole("heading", { name: "Status" })).toBeVisible();
    const status = await page.evaluate(() => {
      const section = document.querySelector("main section")!;
      return {
        title: document.querySelector("h1")!.getBoundingClientRect().left,
        left: section.getBoundingClientRect().left,
        width: section.getBoundingClientRect().width,
      };
    });
    expect(status.title).toBeCloseTo(status.left, 0);
    expect(status.width).toBeCloseTo(880 - 2 * 24, 0);
  });
});

// A slow Try again says so and keeps focus, a second press sends
// nothing, and a failed one says when it tried. The list streams, so it
// arrives after the load settles, and the press waits for the list.
test("Try again sends one request, then says when it tried", async ({
  page,
}) => {
  await page.clock.install();
  await signIn(page, server);
  await page.route("**/api/messages*", (route) => route.abort());
  await page.reload();
  const tried = page.getByRole("status").filter({ hasText: "Last tried" });
  await expect(tried).toBeVisible();
  const before = await tried.textContent();

  await page.unroute("**/api/messages*");
  let requests = 0;
  let fail = () => {};
  const held = new Promise<void>((resolve) => (fail = resolve));
  await page.route("**/api/messages*", async (route) => {
    requests += 1;
    await held;
    await route.abort();
  });
  await page.getByRole("button", { name: "Try again" }).press("Enter");
  const trying = page.getByRole("button", { name: "Trying again…" });
  await expect(trying).toBeFocused();
  await trying.press("Enter");

  // The try fails 2 seconds later by the page's clock, so the time has moved.
  await page.clock.fastForward(2_000);
  fail();
  await expect(page.getByRole("button", { name: "Try again" })).toBeFocused();
  expect(requests).toBe(1);
  await expect(tried).not.toHaveText(before ?? "");
  await expect(page.getByText(FAILED_LOAD)).toBeVisible();
});

// Data that didn't arrive shows the failed-load state, never an empty list or
// screen, and Try again loads it once the failure is gone. The API reads a
// server error and a network error alike for every call, as its unit tests
// show, so each screen here meets one of the two.

/** A server error, marked as MailArkiv's own answer. */
const SERVER_ERROR = {
  status: 500,
  headers: { "MailArkiv-Response": "1" },
  contentType: "application/json",
  body: '{"error":"internal_error"}',
};

test.describe("after a server error", () => {
  async function fail(page: Page, pattern: string) {
    await page.route(pattern, (route) => route.fulfill(SERVER_ERROR));
  }

  test("the list shows the failed-load state and loads again", async ({
    page,
  }) => {
    await signIn(page, server);
    await fail(page, "**/api/messages*");

    await page.reload();
    await expect(page.getByText(FAILED_LOAD)).toBeVisible();
    await expect(page.getByText("No mail yet")).toHaveCount(0);
    await expect(page.getByRole("list", { name: "Messages" })).toHaveCount(0);

    await page.unroute("**/api/messages*");
    await page.getByRole("button", { name: "Try again" }).click();
    await expect(page.getByText("No mail yet")).toBeVisible();
    await expect(page.getByText(FAILED_LOAD)).toHaveCount(0);
  });

  test("the message sheet shows the failed-load state and loads again", async ({
    page,
  }) => {
    await signIn(page, server);
    await importFile(page, "synthetic.eml");
    await openMessage(page, rowLink(page));
    const content = `**/api/messages/${viewedId(page)}/content`;
    await fail(page, content);

    await page.reload();
    const sheet = messageSheet(page);
    await expect(sheet.getByText(FAILED_LOAD)).toBeVisible();
    await expect(historyButton(page)).toBeVisible();

    await page.unroute(content);
    await sheet.getByRole("button", { name: "Try again" }).click();
    await expect(sheet.getByText(FAILED_LOAD)).toHaveCount(0);
    // Try again went away, so focus moved to the subject on purpose.
    await expect(
      sheet.getByRole("heading", { name: "Synthetic" }),
    ).toBeFocused();
  });

  test("sign-in says it didn't finish, and not that the password is wrong", async ({
    page,
  }) => {
    await page.goto(server.origin);
    await fail(page, "**/api/session");

    await page.getByLabel("Email address").fill(EMAIL);
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: "Sign in" }).click();

    await expect(
      page.getByText(
        "Sign-in didn't finish. Try again. If this repeats, check the server log.",
      ),
    ).toBeVisible();
    await expect(
      page.getByText("That email address and password don't match."),
    ).toHaveCount(0);
    await expect(page).toHaveURL(`${server.origin}/sign-in`);
  });
});

test.describe("after a network error", () => {
  async function fail(page: Page, pattern: string) {
    await page.route(pattern, (route) => route.abort());
  }

  test("status shows the failed-load state and loads again", async ({
    page,
  }) => {
    await signIn(page, server);
    await fail(page, "**/api/status");

    await page.goto(`${server.origin}/status`);
    await expect(page.getByText(FAILED_LOAD)).toBeVisible();
    await expect(page.getByRole("main").getByRole("region")).toHaveCount(0);

    await page.unroute("**/api/status");
    await page.getByRole("button", { name: "Try again" }).click();
    await expect(page.getByRole("region", { name: "Problems" })).toBeVisible();
    await expect(page.getByText(FAILED_LOAD)).toHaveCount(0);
    // Try again went away, so focus moved to the heading on purpose.
    await expect(
      page.getByRole("heading", { name: "Status", level: 1 }),
    ).toBeFocused();
  });

  test("the history shows the failed-load state and loads again", async ({
    page,
  }) => {
    await signIn(page, server);
    await importFile(page, "synthetic.eml");
    await openHistory(page, rowLink(page));
    const id = viewedId(page);
    await fail(page, `**/api/messages/${id}`);

    await page.reload();
    await expect(drawer(page).getByText(FAILED_LOAD)).toBeVisible();
    await expect(drawer(page).getByRole("listitem")).toHaveCount(0);

    await page.unroute(`**/api/messages/${id}`);
    await drawer(page).getByRole("button", { name: "Try again" }).click();
    await expect(drawer(page).getByRole("listitem")).toHaveCount(1);
    await expect(drawer(page).getByText(FAILED_LOAD)).toHaveCount(0);
    // Try again went away, so focus moved to Close and stays in the drawer.
    await expect(
      drawer(page).getByRole("button", { name: "Close" }),
    ).toBeFocused();
  });

  test("sign-out says it didn't finish, and stays signed in", async ({
    page,
  }) => {
    await signIn(page, server);
    await page.route("**/api/session", (route) =>
      route.request().method() === "DELETE" ? route.abort() : route.fallback(),
    );

    await page.getByRole("button", { name: "Sign out" }).click();

    await expect(
      page.getByText(
        "Sign-out didn't finish, so you're still signed in. Try again.",
      ),
    ).toBeVisible();
    await expect(page).toHaveURL(`${server.origin}/`);
    await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  });
});
