import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";

import { expect, test, type Page } from "@playwright/test";

import {
  EMAIL,
  openMessages,
  PASSWORD,
  signIn,
  tabTo,
  waitUntilIndexed,
} from "./support/app";
import { startServer, type TestServer } from "./support/server";
import {
  addMailServer,
  answerWithQuietSources,
  answerWithSmtpProblems,
  deliver,
  expectEncryptionRequired,
  expectRefused,
  expectTurnedAway,
} from "./support/smtp";
import { historyButton, messageSheet, openHistory } from "./support/view";

// An administrator adds a mail server, and what it delivers shows with where
// it came from. None of it needs the key file for IMAP passwords.

const MESSAGE =
  "From: Anna <anna@example.test>\r\nTo: ben@example.test\r\n" +
  "Subject: Lieferschein\r\n\r\nHallo Ben,\r\n.\r\nbis morgen.\r\n";

/** A journal report, as Exchange Online wraps a message in one. */
const REPORT = [
  "From: journal@example.test",
  "To: archive@archive.example.test",
  "Subject: Lieferschein",
  "X-MS-Journal-Report:",
  "MIME-Version: 1.0",
  'Content-Type: multipart/mixed; boundary="report"',
  "",
  "--report",
  "Content-Type: text/plain; charset=us-ascii",
  "",
  "Sender: anna@example.test",
  "Subject: Lieferschein",
  "Message-Id: <1@example.test>",
  "To: ben@example.test",
  "Bcc: carla@example.test",
  "",
  "--report",
  "Content-Type: message/rfc822",
  "",
  `${MESSAGE}--report--`,
  "",
].join("\r\n");

/** What the page of a source without a delivery says. */
const UNDELIVERED =
  /No delivery yet\s+Added \d+ \w+ \d{4}, \d\d:\d\d:\d\d(?!\s*[+-])/;

/**
 * How long a page waits between reloads while a mailbox syncs, or a mail
 * server hasn't delivered yet.
 */
const REFRESH_MS = 3_000;

/** As the server lists a mailbox during its first sync. */
const SYNCING_MAILBOX = {
  type: "imap",
  id: 1,
  name: "Anna",
  host: "imap.example.test",
  port: 993,
  security: "tls",
  user_name: "anna@example.test",
  sign_in: "password",
  state: "syncing",
  journal_mailbox: false,
  folders: ["INBOX"],
  progress: { archived: 120, found: 4500 },
  last_success: null,
  collected: 120,
  next_sync_at: null,
  paused_at: null,
  failure: null,
  problems: { unavailable_folders: 0, waiting_for_retry: 0, not_archived: 0 },
};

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
    const deliveries = page.getByRole("region", { name: "Deliveries" });
    await expect(deliveries).toContainText(UNDELIVERED);
    await expect(deliveries.getByRole("definition")).toHaveCount(0);
    // Only a server that sends journal reports can be Microsoft 365.
    await expect(
      page.getByRole("region", { name: "Microsoft 365" }),
    ).toHaveCount(0);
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
    ).toHaveAttribute("href", "https://docs.mailarkiv.com/smtp");
    await expect(sourceLink(page)).toBeVisible();
    await expect(fact(page, "Last delivery").locator("time")).toBeVisible();
    await expect(addLink(page)).toHaveCount(0);

    // The add form's own address opens nothing either.
    await page.goto(`${server.origin}/sources?add=smtp`);
    await expect(sourceLink(page)).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(0);

    await sourceLink(page).click();
    await expect(page.getByText(address, { exact: true })).toBeVisible();
    await expect(page.getByText(/^SMTP intake is off/)).toContainText(
      "This mail server can't deliver to MailArkiv.",
    );
  });
});

test("an administrator follows the steps for Microsoft 365 until the first report", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  // A reload would show anything, so what appears by itself needs time for one.
  const appears = { timeout: REFRESH_MS + 7_000 };
  const steps = page.getByRole("region", { name: "Microsoft 365" });
  const deliveries = page.getByRole("region", { name: "Deliveries" });
  const question = steps.getByRole("button", {
    name: "How do I connect Microsoft 365?",
  });
  const domain = steps.getByLabel("Domain", { exact: true });

  await test.step("the form takes Microsoft's networks with one button", async () => {
    await page.goto(`${server.origin}/sources`);
    await addLink(page).click();
    await addDrawer(page)
      .getByRole("button", { name: "Fill in for Microsoft 365" })
      .click();
    await expect(field(page, "Name")).toHaveValue("Microsoft 365");
    await expect(
      addDrawer(page).getByRole("checkbox", { name: "Sends journal reports" }),
    ).toBeChecked();
    const networks = field(page, "Networks");
    await expect(networks).toHaveValue(/^40\.92\.0\.0\/15\n/);
    // The test delivers from this host.
    await networks.fill(`${await networks.inputValue()}\n127.0.0.1`);
    await addDrawer(page).getByRole("button", { name: "Save" }).click();
    await expect(page).toHaveURL(/\/sources\/smtp\/\d+$/);
  });

  const address = await page
    .getByRole("region", { name: "Address" })
    .getByRole("code")
    .innerText();

  await test.step("its page opens with the steps, and says that it waits", async () => {
    await expect(question).toHaveAttribute("aria-expanded", "true");
    await expect(steps.getByRole("heading", { level: 3 })).toHaveText([
      "1. Point the domain to MailArkiv",
      "2. Set the mailbox for undeliverable reports",
      "3. Create the journal rule",
      "4. Send a message, and wait for its report",
    ]);
    await expect(steps).toContainText(
      "Without the mailbox, that report is lost",
    );
    await expect(steps).toContainText(
      "Neither this mailbox nor the address in the rule can be in Exchange Online.",
    );
    await expect(deliveries).toContainText(UNDELIVERED);
  });

  await test.step("the values to copy hold the domain and the address", async () => {
    await expect(steps).toContainText(`"${address}@DOMAIN"`);
    await domain.fill("archive.example.test");
    await steps
      .getByRole("button", { name: "Copy the journal address" })
      .click();
    await expect(steps.getByText("Journal address copied.")).toBeVisible();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
      `${address}@archive.example.test`,
    );
    await steps
      .getByRole("button", { name: "Copy the command that creates the rule" })
      .click();
    await expect(
      steps.getByText("Command that creates the rule copied."),
    ).toBeVisible();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
      `New-JournalRule -Name "MailArkiv" -JournalEmailAddress "${address}@archive.example.test" -Scope Global -Enabled $true`,
    );
  });

  await test.step("a refused delivery shows its reason by itself", async () => {
    await expectRefused(server, "a".repeat(26));
    const refused = deliveries.getByRole("list", {
      name: "Refused deliveries",
    });
    await expect(refused.getByRole("listitem")).toHaveCount(1, appears);
    await expect(refused).toContainText("Unknown address");
    await expect(refused.locator("time")).toBeVisible();
    await expect(deliveries.getByRole("status")).toHaveText(
      "Delivery refused: Unknown address.",
    );
    // Who sent the message, and to which address, stays out.
    await expect(deliveries).not.toContainText("anna@example.test");
    await expect(deliveries).not.toContainText("a".repeat(26));
    await expect(deliveries).toContainText(UNDELIVERED);
  });

  await test.step("the first report shows its time by itself", async () => {
    await deliver(server, { address, sender: "", message: REPORT });
    await expect(fact(page, "Archived")).toHaveText("1 message", appears);
    await expect(deliveries).not.toContainText("No delivery yet");
    await expect(fact(page, "Last delivery").locator("time")).toBeVisible();
    await expect(deliveries.getByRole("status")).toHaveText(
      "The first delivery has arrived.",
    );
    await expect(deliveries.getByRole("list")).toHaveCount(0);
    // The page never reloaded as a whole, and the steps stayed open.
    await expect(domain).toHaveValue("archive.example.test");
  });

  await test.step("the steps stay on the source's page", async () => {
    await page.goto(`${server.origin}/sources`);
    await page
      .getByRole("list", { name: "Sources" })
      .getByRole("link")
      .filter({ hasText: "Microsoft 365" })
      .click();
    await expect(question).toHaveAttribute("aria-expanded", "false");
    await expect(domain).toBeHidden();
    await question.click();
    await expect(domain).toBeVisible();
  });

  await test.step("the archive shows the message inside the report", async () => {
    await openMessages(page);
    await expect(
      page.getByRole("list", { name: "Messages" }).getByRole("listitem"),
    ).toContainText("Lieferschein");
  });
});

test("the list shows a mail server's first delivery by itself", async ({
  page,
}) => {
  const { address } = await addMailServer(page, server, "Office Postfix");
  await page.goto(`${server.origin}/sources`);
  const row = page
    .getByRole("list", { name: "Sources" })
    .getByRole("listitem")
    .filter({ hasText: "Office Postfix" });
  await expect(row).toContainText(/No delivery yet\s+Added/);
  await expect(row.getByRole("definition")).toHaveCount(0);
  await deliver(server, {
    address,
    sender: "anna@example.test",
    message: MESSAGE,
  });
  await expect(fact(page, "Last delivery").locator("time")).toBeVisible({
    timeout: REFRESH_MS + 7_000,
  });
  await expect(row).not.toContainText("No delivery yet");
  await expect(page.getByRole("main").getByRole("status").first()).toHaveText(
    "Office Postfix: a delivery has arrived",
  );
});

test("a mail server's page comes back by itself with the network", async ({
  page,
}) => {
  const { id } = await addMailServer(page, server, "Office Postfix");
  await page.goto(`${server.origin}/sources/smtp/${id}`);
  const waiting = page.getByText(UNDELIVERED);
  await expect(waiting).toBeVisible();

  // The page reloads until the first delivery, and this one gets no answer.
  await page.route("**/api/**", (route) => route.abort());
  await expect(page.getByText("This page couldn't be loaded.")).toBeVisible();
  await expect(waiting).toHaveCount(0);

  await page.unroute("**/api/**");
  await page.evaluate(() => window.dispatchEvent(new Event("online")));
  await expect(waiting).toBeVisible();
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
    await server.restart({ smtp: true });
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

test("the form says when an address stands for a whole range", async ({
  page,
}) => {
  await page.goto(`${server.origin}/sources`);
  await addLink(page).click();
  const save = addDrawer(page).getByRole("button", { name: "Save" });
  await expect(field(page, "Name")).toBeFocused();
  await page.keyboard.type("Office Postfix");
  const note = addDrawer(page)
    .getByRole("status")
    .filter({ hasText: "is saved as" });

  await field(page, "Networks").fill("192.0.2.0/24\n10.0.0.0/24");
  await field(page, "Networks").press("End");
  // Over the pause after which it looks at what was typed.
  await page.waitForTimeout(600);
  await expect(note).toHaveCount(0);

  const before = await save.boundingBox();
  await field(page, "Networks").fill("192.0.2.0/24\n10.0.0.5/24");
  await expect(note).toHaveText(
    /^\s*10\.0\.0\.5\/24 is saved as 10\.0\.0\.0\/24, a range of 256 addresses\.\s+To allow only 10\.0\.0\.5, leave out \/24\.\s*$/,
  );
  await expect(note).toBeInViewport({ ratio: 1 });
  expect(await save.boundingBox()).toEqual(before);

  await save.click();
  await expect(fact(page, "Networks").getByRole("listitem")).toHaveText([
    "192.0.2.0/24",
    "10.0.0.0/24",
  ]);
});

test("the field being typed in stays in view above a note on a small phone", async ({
  page,
}) => {
  await page.setViewportSize({ width: 320, height: 568 });
  await page.goto(`${server.origin}/sources?add=smtp`);
  const networks = field(page, "Networks");
  // At the lower end of what shows, as while typing down the form.
  await networks.evaluate((box) => box.scrollIntoView({ block: "end" }));
  await networks.fill("10.0.0.5/24\n2001:db8::25/64");
  await expect(networks).toBeInViewport({ ratio: 1 });
  await expect(
    addDrawer(page).getByText("10.0.0.5/24 is saved as"),
  ).toBeVisible();
  await expect(networks).toBeInViewport({ ratio: 1 });
  await expect(networks).toBeFocused();
});

test("closing the form after a save without an answer shows what was saved", async ({
  page,
}) => {
  await page.goto(`${server.origin}/sources`);
  await addLink(page).click();
  await field(page, "Name").fill("Office Postfix");
  await field(page, "Networks").fill("127.0.0.1");
  // The server saves the source, and its answer gets lost.
  await page.route("**/api/sources/smtp", async (route) => {
    await route.fetch();
    await route.abort();
  });
  await addDrawer(page).getByRole("button", { name: "Save" }).click();
  await expect(addDrawer(page)).toContainText(
    "Close this form and look for it in the list before you try again.",
  );

  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Discard source" }).click();
  await expect(addDrawer(page)).toBeHidden();
  await expect(sourceLink(page)).toBeVisible();
  // The empty list's link, which opened the form, went away with it.
  await expect(
    page.getByRole("heading", { name: "Sources", level: 1 }),
  ).toBeFocused();
});

test("a sync on the list doesn't take the form that covers it", async ({
  page,
}) => {
  await page.clock.install();
  let reads = 0;
  await page.route("**/api/sources", async (route) => {
    reads += 1;
    const response = await route.fetch();
    const answer = await response.json();
    answer.sources.push(SYNCING_MAILBOX);
    await route.fulfill({ response, json: answer });
  });
  await page.goto(`${server.origin}/sources`);
  // The list sets its reload once it shows a sync.
  await expect(
    page.getByRole("main").getByText("Syncing", { exact: true }),
  ).toBeVisible();
  await page.clock.fastForward(REFRESH_MS);
  await expect.poll(() => reads).toBe(2);

  await addLink(page).click();
  await field(page, "Name").fill("Office Postfix");
  // A reload that fails would close the form and drop what was typed.
  await page.route("**/api/sources", (route) => {
    reads += 1;
    return route.abort();
  });
  const before = reads;
  await page.clock.fastForward(2 * REFRESH_MS);
  // Sent after any reload, so its answer proves that none was.
  await page.evaluate(() => fetch("/api/session"));
  expect(reads).toBe(before);
  await expect(field(page, "Name")).toHaveValue("Office Postfix");
});

test("an administrator replaces an address, changes the networks, and removes the source", async ({
  page,
}) => {
  const { id, address } = await addMailServer(page, server, "Office Postfix");
  const path = `${server.origin}/sources/smtp/${id}`;
  const delivery = { sender: "anna@example.test", message: MESSAGE };
  const shownAddress = page
    .getByRole("region", { name: "Address" })
    .getByRole("code");
  await page.goto(path);

  await test.step("Cancel keeps the address", async () => {
    const replace = page.getByRole("button", { name: "Replace address" });
    await tabTo(page, replace);
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", {
      name: "Replace the address of Office Postfix?",
    });
    await expect(dialog).toContainText(
      /copies already queued for it.*add a second source/s,
    );
    await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(dialog).toBeHidden();
    await expect(replace).toBeFocused();
    await expect(shownAddress).toHaveText(address);
    await deliver(server, { ...delivery, address });
  });

  let replaced = "";
  await test.step("the old address is refused and the new one works", async () => {
    await page.getByRole("button", { name: "Replace address" }).click();
    const dialog = page.getByRole("dialog", { name: /^Replace the address/ });
    await dialog.getByRole("button", { name: "Replace address" }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByText(/^Address replaced\./)).toBeVisible();
    await expect(shownAddress).toHaveText(/^[a-z2-7]{26}$/);
    replaced = await shownAddress.innerText();
    expect(replaced).not.toBe(address);
    await expectRefused(server, address);
    await deliver(server, { ...delivery, address: replaced });
  });

  const edit = page.getByRole("link", { name: "Edit" });
  const drawer = page.getByRole("dialog", { name: "Edit mail server" });
  const networks = drawer.getByLabel("Networks", { exact: true });

  await test.step("Back asks before it drops an edit", async () => {
    await edit.click();
    await expect(page).toHaveURL(`${path}?edit`);
    await expect(drawer.getByLabel("Name", { exact: true })).toBeFocused();
    await expect(networks).toHaveValue("127.0.0.1/32");
    await networks.fill("0.0.0.0/0");
    await drawer.getByRole("button", { name: "Save" }).click();
    await expect(networks).toHaveAccessibleDescription(
      /A range can't cover every address\./,
    );
    await page.goBack();
    const confirmation = page.getByRole("dialog", {
      name: "Discard your changes?",
    });
    await confirmation.getByRole("button", { name: "Discard changes" }).click();
    await expect(drawer).toBeHidden();
    await expect(page).toHaveURL(path);
    await expect(edit).toBeFocused();
    await expect(fact(page, "Networks")).toHaveText("127.0.0.1/32");
  });

  await test.step("a network taken off the list is turned away", async () => {
    await edit.click();
    await networks.fill("192.0.2.0/24");
    await drawer.getByRole("button", { name: "Save" }).click();
    await expect(drawer).toBeHidden();
    await expect(page).toHaveURL(path);
    await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
    await expect(page.getByText("Changes saved.")).toBeVisible();
    await expect(fact(page, "Networks")).toHaveText("192.0.2.0/24");
    await expectTurnedAway(server);
  });

  await test.step("an edit at its own address, of every field", async () => {
    await page.goto(`${path}?edit`);
    await drawer.getByLabel("Name", { exact: true }).fill("Main office");
    await networks.fill("192.0.2.0/24\n127.0.0.1");
    await drawer
      .getByRole("checkbox", { name: "Sends journal reports" })
      .check();
    await drawer.getByRole("button", { name: "Save" }).click();
    await expect(drawer).toBeHidden();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(
      "Main office",
    );
    await expect(fact(page, "Networks").getByRole("listitem")).toHaveText([
      "192.0.2.0/24",
      "127.0.0.1/32",
    ]);
    await expect(fact(page, "Sends journal reports")).toHaveText("Yes");
    await expect(shownAddress).toHaveText(replaced);
    await deliver(server, { ...delivery, address: replaced });
  });

  await test.step("remove it, and its name stays in the history", async () => {
    await page.getByRole("button", { name: "Remove", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Remove Main office?" });
    await expect(dialog).toContainText(
      "The messages it delivered stay in the archive",
    );
    await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
    await dialog.getByRole("button", { name: "Remove source" }).click();
    await expect(page).toHaveURL(`${server.origin}/sources`);
    await expect(
      page.getByRole("heading", { name: "No sources yet" }),
    ).toBeVisible();
    await expectTurnedAway(server);

    await openMessages(page);
    const history = await openHistory(page, rowLink(page).first());
    await expect(
      history.getByRole("list").getByRole("listitem").first(),
    ).toContainText("Main office");
  });
});

test("Status says what was refused, why, and what to do", async ({ page }) => {
  const { id } = await addMailServer(page, server, "Office Postfix");
  await expectRefused(server, "a".repeat(26));
  await expectRefused(server, "a".repeat(26));
  await expectEncryptionRequired(server);

  const problems = page.getByRole("region", { name: "Problems" });
  const problem = (name: string) =>
    problems
      .getByRole("listitem")
      .filter({ has: page.getByRole("heading", { name, exact: true }) });
  const intake = page.getByRole("region", { name: "SMTP intake" });
  const statusItem = page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Status 2 problems", exact: true });

  await test.step("a refusal counts once, however often it repeats", async () => {
    // Search counts as a problem until its program has started.
    await waitUntilIndexed(page, server);
    await page.goto(`${server.origin}/status`);
    await expect(statusItem).toBeVisible();
    const address = problem("Unknown address");
    await expect(address).toContainText(
      "Compare the address in the mail server with the one on the source's page.",
    );
    const refused = address.getByRole("listitem");
    await expect(refused).toHaveCount(1);
    await expect(refused).toContainText("2 times, last");
    await expect(refused.locator("time")).toBeVisible();

    const encryption = problem("No encryption");
    await expect(encryption).toContainText(
      "Turn on encryption for deliveries to MailArkiv in the mail server.",
    );
    await expect(encryption.getByRole("listitem").locator("time")).toHaveCount(
      1,
    );
    await expect(intake).toContainText("Listening");
    await expect(fact(page, "Connections turned away")).toHaveText("0");
  });

  await test.step("a connection turned away shows its address and doesn't count", async () => {
    await page.goto(`${server.origin}/sources/smtp/${id}?edit`);
    const drawer = page.getByRole("dialog", { name: "Edit mail server" });
    await drawer.getByLabel("Networks", { exact: true }).fill("192.0.2.1");
    await drawer.getByRole("button", { name: "Save" }).click();
    await expect(drawer).toBeHidden();
    await expectTurnedAway(server);

    await page.goto(`${server.origin}/status`);
    await expect(fact(page, "Connections turned away")).toHaveText("1");
    await expect(fact(page, "Latest at").locator("time")).toBeVisible();
    await expect(fact(page, "Latest from")).toHaveText("127.0.0.1");
    await expect(intake).toContainText(
      "Scanners try every open mail port, so these aren't counted as problems.",
    );
    await expect(statusItem).toBeVisible();
  });

  await test.step("a restart clears them, and Status says that intake is off", async () => {
    await server.restart({ smtp: false });
    await page.reload();
    await expect(intake).toContainText("Off");
    await expect(intake.getByRole("term")).toHaveCount(0);
    await expect(problem("Unknown address")).toHaveCount(0);
  });
});

test("a quiet mail server is marked on Sources, its page, and Status", async ({
  page,
}) => {
  await addMailServer(page, server, "Office Postfix");
  await page.route("**/api/sources", answerWithQuietSources);
  await page.route("**/api/sources/smtp/*", answerWithQuietSources);
  await page.route("**/api/status", answerWithSmtpProblems);
  const normal =
    "No delivery for at least 24 hours. This can be normal, such as on a weekend.";

  await page.goto(`${server.origin}/sources`);
  const row = page
    .getByRole("list", { name: "Sources" })
    .getByRole("listitem")
    .filter({ hasText: "Office Postfix" });
  await expect(row).toContainText("Quiet");
  await expect(row).toContainText(normal);
  // After a day without its first delivery, a source is quiet, not new.
  await expect(row).not.toContainText("No delivery yet");
  await expect(fact(page, "Last delivery")).toHaveText("None yet");

  await sourceLink(page).click();
  const deliveries = page.getByRole("region", { name: "Deliveries" });
  await expect(deliveries).toContainText("Quiet");
  await expect(deliveries).toContainText(normal);
  await expect(deliveries).toContainText("check that SMTP intake is on");
  await expect(deliveries).not.toContainText("No delivery yet");
  await expect(fact(page, "Last delivery")).toHaveText("None yet");

  await page.goto(`${server.origin}/status`);
  const quiet = page
    .getByRole("region", { name: "Problems" })
    .getByRole("listitem")
    .filter({ has: page.getByRole("heading", { name: /^Quiet/ }) });
  await expect(quiet).toContainText(normal);
  await expect(quiet.getByRole("link").first()).toHaveAttribute(
    "href",
    "/sources/smtp/1",
  );
  await expect(quiet.getByRole("listitem").nth(1)).toContainText(
    "No delivery yet, added",
  );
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
  await waitUntilIndexed(page, server);
  await page.reload();
  await expect(page.getByText("Couldn't be read")).toBeVisible();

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
