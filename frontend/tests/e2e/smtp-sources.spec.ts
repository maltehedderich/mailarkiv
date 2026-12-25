import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";

import { expect, test, type Page } from "@playwright/test";

import { EMAIL, openMessages, PASSWORD, signIn, tabTo } from "./support/app";
import { startServer, type TestServer } from "./support/server";
import { addMailServer, deliver } from "./support/smtp";
import { historyButton, messageSheet, openHistory } from "./support/view";

// An administrator adds a mail server, and what it delivers shows with where
// it came from. None of it needs the key file for IMAP passwords.

const MESSAGE =
  "From: Anna <anna@example.test>\r\nTo: ben@example.test\r\n" +
  "Subject: Lieferschein\r\n\r\nHallo Ben,\r\n.\r\nbis morgen.\r\n";

let server: TestServer;

test.beforeEach(async ({ page }) => {
  server = await startServer({ smtp: true });
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
});

test.afterEach(async () => {
  await server.stop();
});

function addLink(page: Page) {
  return page.getByRole("link", { name: "Add a mail server" });
}

function addDrawer(page: Page) {
  return page.getByRole("dialog", { name: "Add a mail server" });
}

function field(page: Page, label: string) {
  return addDrawer(page).getByLabel(label, { exact: true });
}

/** A fact's value on a source's page, or in its row on the list. */
function fact(page: Page, label: string) {
  return page
    .getByRole("main")
    .locator("div", { has: page.locator(`:scope > dt`, { hasText: label }) })
    .getByRole("definition");
}

/** By its text, because a long name's two parts don't join in a link's name. */
function sourceLink(page: Page) {
  return page
    .getByRole("list", { name: "Sources" })
    .getByRole("link")
    .filter({ hasText: "Office Postfix" });
}

function rowLink(page: Page) {
  return page
    .getByRole("list", { name: "Messages" })
    .getByRole("link", { name: /^Open / });
}

test("an administrator adds a mail server and sees what it delivers", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  let address = "";

  await test.step("add it by keyboard, without the key file", async () => {
    await page.goto(`${server.origin}/sources`);
    await expect(
      page.getByText("Collection needs the server's key"),
    ).toBeVisible();
    await expect(page.getByRole("link", { name: "Add a mailbox" })).toHaveCount(
      0,
    );
    await tabTo(page, addLink(page));
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/\/sources\?add=smtp$/);
    await expect(field(page, "Name")).toBeFocused();
    await page.keyboard.type("Office Postfix");
    await tabTo(page, field(page, "Networks"));
    await page.keyboard.type("127.0.0.1");
    await page.keyboard.press("Enter");
    await page.keyboard.type("2001:db8::/64");
    const reports = addDrawer(page).getByRole("checkbox", {
      name: "Sends journal reports",
    });
    await expect(reports).not.toBeChecked();
    await expect(reports).toHaveAccessibleDescription(
      /only for a mail server that wraps every message in a journal report.*Leave it off for Postfix or Google Workspace/,
    );
    await tabTo(page, addDrawer(page).getByRole("button", { name: "Save" }));
    await page.keyboard.press("Enter");
  });

  await test.step("its page shows the address and that nothing came yet", async () => {
    await expect(page).toHaveURL(/\/sources\/smtp\/\d+$/);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(
      "Office Postfix",
    );
    await expect(fact(page, "Last delivery")).toHaveText(
      "Nothing delivered yet",
    );
    await expect(fact(page, "Archived")).toHaveText("0 messages");
    await expect(fact(page, "Networks").getByRole("listitem")).toHaveText([
      "127.0.0.1/32",
      "2001:db8::/64",
    ]);
    await expect(fact(page, "Sends journal reports")).toHaveText("No");
    await expect(
      page.getByText(/any domain that leads to this server/),
    ).toBeVisible();

    await page.getByRole("button", { name: "Copy the address" }).click();
    await expect(page.getByText("Address copied.")).toBeVisible();
    address = await page.evaluate(() => navigator.clipboard.readText());
    expect(address).toMatch(/^[a-z2-7]{26}$/);
    await expect(page.getByText(address, { exact: true })).toBeVisible();
  });

  await deliver(server, {
    address,
    sender: "anna@example.test",
    message: MESSAGE,
  });

  await test.step("the source counts the message", async () => {
    await page.reload();
    await expect(fact(page, "Archived")).toHaveText("1 message");
    await expect(fact(page, "Last delivery").locator("time")).toBeVisible();
  });

  await test.step("the message shows, with its source and sender", async () => {
    await openMessages(page);
    const history = await openHistory(page, rowLink(page).first());
    const entry = history.getByRole("list").getByRole("listitem");
    await expect(entry).toHaveCount(1);
    await expect(entry).toContainText("Office Postfix");
    await expect(entry.locator("dt")).toHaveText([
      "Delivered over",
      "Envelope sender",
    ]);
    await expect(entry.locator("dd")).toHaveText(["SMTP", "anna@example.test"]);
    const download = page.waitForEvent("download");
    await history.getByRole("button", { name: "Download" }).click();
    const saved = await readFile(await (await download).path());
    expect(saved.equals(Buffer.from(MESSAGE))).toBe(true);
    expect((await download).suggestedFilename()).toBe(
      `${createHash("sha256").update(MESSAGE).digest("hex")}.eml`,
    );
  });

  await test.step("without the SMTP port, Sources says so and still lists it", async () => {
    await server.restart({ smtp: false });
    await page.goto(`${server.origin}/sources`);
    await expect(page.getByText(/^SMTP intake is off/)).toBeVisible();
    await expect(
      page.getByRole("link", { name: "section on SMTP" }),
    ).toHaveAttribute("href", /\/docs\/OPERATIONS\.md#receive-mail-over-smtp$/);
    await expect(sourceLink(page)).toBeVisible();
    await expect(fact(page, "Archived")).toHaveText("1 message");
    await expect(addLink(page)).toHaveCount(0);

    // The add form's own address opens nothing either.
    await page.goto(`${server.origin}/sources?add=smtp`);
    await expect(sourceLink(page)).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(0);

    await sourceLink(page).click();
    await expect(page.getByText(address, { exact: true })).toBeVisible();
  });
});

test("the form names what it can't take, and asks before it drops edits", async ({
  page,
}) => {
  await page.goto(`${server.origin}/sources`);
  await addLink(page).click();
  const save = addDrawer(page).getByRole("button", { name: "Save" });

  await test.step("empty fields", async () => {
    await save.click();
    await expect(field(page, "Name")).toBeFocused();
    await expect(field(page, "Name")).toHaveAccessibleDescription(
      /Enter a name of 1 to 100 characters\./,
    );
    await expect(field(page, "Networks")).toHaveAttribute(
      "aria-invalid",
      "true",
    );
  });

  await test.step("a range the server refuses", async () => {
    await field(page, "Name").fill("Office Postfix");
    await field(page, "Networks").fill("0.0.0.0/0");
    await save.click();
    await expect(field(page, "Networks")).toBeFocused();
    await expect(field(page, "Networks")).toHaveAccessibleDescription(
      /A range can't cover every address\./,
    );
    await expect(field(page, "Name")).not.toHaveAttribute("aria-invalid");
  });

  await test.step("a server restarted without the SMTP port", async () => {
    await field(page, "Networks").fill("127.0.0.1");
    await server.restart({ smtp: false });
    await save.click();
    await expect(addDrawer(page).getByRole("status").first()).toContainText(
      "SMTP intake is off",
    );
    await expect(addDrawer(page)).toContainText("Nothing was saved.");
    await expect(field(page, "Name")).toHaveValue("Office Postfix");
  });

  await test.step("an answer that never came", async () => {
    await page.route("**/api/sources/smtp", (route) => route.abort());
    await save.click();
    await expect(addDrawer(page)).toContainText(
      "Save didn't finish, so the mail server may or may not have been added.",
    );
    await page.unroute("**/api/sources/smtp");
  });

  await test.step("Back asks, and Discard leaves the list", async () => {
    await page.goBack();
    const confirmation = page.getByRole("dialog", {
      name: "Discard this source?",
    });
    await expect(confirmation).toBeVisible();
    await confirmation.getByRole("button", { name: "Keep editing" }).click();
    await expect(field(page, "Name")).toHaveValue("Office Postfix");
    await page.keyboard.press("Escape");
    await confirmation.getByRole("button", { name: "Discard source" }).click();
    await expect(addDrawer(page)).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/sources`);
    await expect(addLink(page)).toBeFocused();
  });
});

test("an unknown mail server shows the failed load", async ({ page }) => {
  await page.goto(`${server.origin}/sources/smtp/99`);
  await expect(page.getByText("This page couldn't be loaded.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Try again" })).toBeVisible();
});

test("a delivery names a message that can't be read", async ({ page }) => {
  const { address } = await addMailServer(page, server, "Office Postfix");
  // No header line comes first, so processing can't read it.
  await deliver(server, {
    address,
    sender: "",
    message: "Kein Kopf\r\nSubject: Zerlegt\r\n\r\nText.\r\n",
  });
  await expect(async () => {
    await page.reload();
    await expect(page.getByText("Couldn't be read")).toBeVisible({
      timeout: 1_000,
    });
  }).toPass();

  const named = /Office Postfix\s*\(no sender given\)/;
  const row = page
    .getByRole("list", { name: "Messages" })
    .getByRole("listitem");
  await expect(row).toContainText(named);
  const history = await openHistory(page, rowLink(page));
  await expect(history.getByRole("heading", { level: 2 })).toContainText(named);
  await expect(history.locator("dd").last()).toHaveText("(no sender given)");
  await page.keyboard.press("Escape");
  await expect(history).toBeHidden();
  const sheet = messageSheet(page);
  await expect(sheet.getByRole("heading", { level: 2 }).first()).toContainText(
    named,
  );
  await expect(historyButton(page)).toBeFocused();

  await sheet.getByRole("button", { name: /delete/i }).click();
  await expect(
    page.getByRole("dialog", { name: "Permanently delete this message?" }),
  ).toContainText(/Delivered by\s*Office Postfix\s*\(no sender given\)/);
});
