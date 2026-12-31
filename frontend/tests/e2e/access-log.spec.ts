import { readFile } from "node:fs/promises";

import { expect, test, type Page } from "@playwright/test";

import {
  EMAIL,
  expectNoSidewaysScroll,
  importFile,
  PASSWORD,
  signIn,
} from "./support/app";
import { setAccessLogOpen } from "./support/provider";
import { startServer, type TestServer } from "./support/server";
import { addMailServer } from "./support/smtp";
import { expectAccessible } from "./support/wcag";

// A server that keeps an access log shows who did what. The public program
// keeps none and doesn't mention one.

const SECOND = "second@example.test";
const COMMAND = "Command on the server";

let server: TestServer | null = null;

test.afterEach(async () => {
  await server?.stop();
  server = null;
});

function navItem(page: Page) {
  return page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Access log", exact: true });
}

function records(page: Page) {
  return page.getByRole("list", { name: "Access log" }).getByRole("listitem");
}

/** Checks records from the newest: the action, who acted, and the outcome. */
async function expectRecords(
  page: Page,
  expected: [action: string, who: string, outcome?: string][],
): Promise<void> {
  for (const [index, [action, who, outcome = "Done"]] of expected.entries()) {
    const record = records(page).nth(index);
    await expect(record).toContainText(action);
    await expect(record).toContainText(who);
    await expect(record).toContainText(outcome);
  }
}

async function startRecording(
  page: Page,
  { smtp = false } = {},
): Promise<TestServer> {
  const started = await startServer({
    provider: { passwords: true, accessLog: true },
    smtp,
  });
  server = started;
  await started.createAccount(EMAIL, PASSWORD);
  await signIn(page, started);
  return started;
}

for (const width of [1280, 1000, 360]) {
  test(`a message someone opened and downloaded is in the access log at ${width} px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 });
    const started = await startRecording(page);
    await importFile(
      page,
      started,
      "report.eml",
      Buffer.from("Subject: Quarterly report\r\n\r\nNumbers.\r\n"),
    );
    await page.goto(`${started.origin}/?open=1`);
    const sheet = page.getByRole("dialog");
    await expect(sheet).toContainText("Numbers.");
    const saved = page.waitForEvent("download");
    await sheet.getByRole("button", { name: "Download original" }).click();
    await saved;
    await page.keyboard.press("Escape");

    await navItem(page).click();
    await expect(
      page.getByRole("heading", { name: "Access log" }),
    ).toBeVisible();
    await expect(navItem(page)).toHaveAttribute("aria-current", "page");
    // Newest first. Opening the message took several requests, and is one
    // record.
    await expect(records(page)).toHaveCount(7);
    await expectRecords(page, [
      ["Opened the access log", EMAIL],
      ["Downloaded message 1", EMAIL],
      ["Opened message 1", EMAIL],
      ["Imported message 1", EMAIL],
      ["Signed in with a password", EMAIL],
      [`Created the account ${EMAIL}`, COMMAND],
      ["Recording turned on", "MailArkiv"],
    ]);
    // Short in the row, and exact under the pointer.
    const time = records(page).first().locator("time");
    await expect(time).toHaveText(
      /^\s*\d{1,2} [A-Z][a-z]{2} \d{4}, \d\d:\d\d\s*$/,
    );
    await expect(time).toHaveAttribute(
      "title",
      /^\d{1,2} [A-Z][a-z]{2} \d{4}, \d\d:\d\d:\d\d [+-]\d\d:\d\d$/,
    );
    await expectNoSidewaysScroll(page, "Access log");
    // The longest label in the tab bar, and the one that would wrap.
    const label = await navItem(page).evaluate((link) => ({
      cut: link.scrollHeight - link.clientHeight,
      over: link.scrollWidth - link.clientWidth,
    }));
    expect(label).toEqual({ cut: 0, over: 0 });
    await expectAccessible(page, `Access log at ${width} px`);

    // From the record to what it is about, and back.
    await records(page).nth(2).getByRole("link", { name: "message 1" }).click();
    await expect(sheet).toContainText("Quarterly report");
    await page.goBack();
    await expect(records(page).first()).toBeVisible();
  });
}

for (const width of [1280, 360]) {
  test(`the access log says what each action was about at ${width} px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    const started = await startRecording(page, { smtp: true });
    const api = `${started.origin}/api`;
    for (const subject of ["First", "Second"]) {
      await importFile(
        page,
        started,
        `${subject}.eml`,
        Buffer.from(`Subject: ${subject}\r\n\r\nText.\r\n`),
      );
    }
    const post = (path: string, data?: object) =>
      page.request.post(`${api}${path}`, { data });
    // A name can hold any character, and it's as long as a name can get.
    const kept = await addMailServer(page, started, "Postfix\u202E in Berlin");
    const gone = await addMailServer(page, started, "W".repeat(100));
    await page.request.delete(`${api}/sources/smtp/${gone.id}`);
    await page.request.delete(`${api}/sources/smtp/99`);
    await post("/integrity/check");
    const { export: exported } = (await (
      await post("/exports", { message_ids: [1, 2] })
    ).json()) as { export: { file_address: string } };
    await page.request.get(started.origin + exported.file_address);
    await post("/messages/2/delete", { request_id: "a".repeat(20) });
    await started.disableAccount(EMAIL);
    await started.createAccount(SECOND, PASSWORD);
    await signIn(page, `${started.origin}/sign-in`, { email: SECOND });

    await navItem(page).click();
    await expectRecords(page, [
      ["Opened the access log", SECOND],
      ["Signed in with a password", SECOND],
      [`Created the account ${SECOND}`, COMMAND],
      [`Disabled the account ${EMAIL}`, COMMAND],
      ["Deleted message 2", EMAIL],
      ["Exported 2 messages", EMAIL],
      ["Started an integrity check", EMAIL],
      ["Removed the mail server 99, which doesn't exist", EMAIL, "Refused"],
      [`Removed the mail server ${"W".repeat(100)} (removed)`, EMAIL],
      [`Added the mail server ${"W".repeat(100)} (removed)`, EMAIL],
      ["Added the mail server PostfixU+202E in Berlin", EMAIL],
      ["Imported message 2", EMAIL],
    ]);
    await expectNoSidewaysScroll(page, "Access log");
    await expectAccessible(page, `Access log of many actions at ${width} px`);

    await records(page).nth(10).getByRole("link").click();
    await expect(page).toHaveURL(`${started.origin}/sources/smtp/${kept.id}`);
  });
}

function chip(page: Page, name: string | RegExp) {
  return page
    .getByRole("group", { name: "Filters" })
    .getByRole("button", { name });
}

/** Picks an option of the Person or Action filter and applies it. */
async function choose(page: Page, filter: string, option: string) {
  await chip(page, new RegExp(`^${filter}`)).click();
  const editor = page.getByRole("dialog", { name: `${filter} filter` });
  await editor
    .getByRole("combobox", { name: filter, exact: true })
    .selectOption(option);
  await editor.getByRole("button", { name: "Apply" }).click();
}

/** Downloads the CSV file and returns its rows without the header. */
async function downloadRows(page: Page): Promise<string[]> {
  const saved = page.waitForEvent("download");
  await page.getByRole("button", { name: "Download CSV" }).click();
  const download = await saved;
  expect(download.suggestedFilename()).toBe("mailarkiv-access-log.csv");
  const text = await readFile(await download.path(), "utf8");
  return text.trimEnd().split("\n").slice(1);
}

for (const width of [1280, 360]) {
  test(`filters show who opened a message, and the file holds the same, at ${width} px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 });
    const started = await startRecording(page);
    for (const subject of ["First", "Second"]) {
      await importFile(
        page,
        started,
        `${subject}.eml`,
        Buffer.from(`Subject: ${subject}\r\n\r\nText.\r\n`),
      );
    }
    await started.createAccount(SECOND, PASSWORD);
    await page.request.get(`${started.origin}/api/messages/2`);
    await page.getByRole("button", { name: "Sign out" }).click();
    await signIn(page, `${started.origin}/sign-in`, { email: SECOND });

    // From a message's history to everyone who opened it.
    await page.goto(`${started.origin}/?message=2`);
    await page.getByRole("link", { name: "Who opened it" }).click();
    await expect(page).toHaveURL(`${started.origin}/access-log?message_id=2`);
    const outcome = page.getByRole("main").getByRole("status");
    await expect(outcome).toHaveText("3 records match.");
    await expect(chip(page, "Message: 2")).toBeVisible();
    await expectRecords(page, [
      ["Opened message 2", SECOND],
      ["Opened message 2", EMAIL],
      ["Imported message 2", EMAIL],
    ]);
    await expectNoSidewaysScroll(page, "Filtered access log");
    await expectAccessible(page, `Filtered access log at ${width} px`);

    await choose(page, "Action", "Opened a message");
    await expect(outcome).toHaveText("2 records match.");
    await expect(chip(page, "Action: Opened a message")).toBeFocused();
    await choose(page, "Person", EMAIL);
    await expect(outcome).toHaveText("1 record matches.");
    expect(await downloadRows(page)).toEqual([
      expect.stringMatching(
        /^\d+,\d{4}-\d\d-\d\d \d\d:\d\d:\d\d,person,admin@example\.test,message_open,done,2,1,,,,$/,
      ),
    ]);

    // The address holds the filter, so a reload and Back do too.
    await page.reload();
    await expect(outcome).toHaveText("1 record matches.");
    await expect(chip(page, `Person: ${EMAIL}`)).toBeVisible();
    await page.goBack();
    await expect(outcome).toHaveText("2 records match.");
    await chip(page, "Remove Message").click();
    await expect(outcome).toHaveText("2 records match.");
    await chip(page, "Remove Action").click();
    await expect(outcome).toHaveCount(0);
    await expect(records(page).last()).toContainText("Recording turned on");
  });
}

test("the access log's filters by day and by number say what is wrong", async ({
  page,
}) => {
  const started = await startRecording(page);
  await page.goto(`${started.origin}/access-log`);
  const outcome = page.getByRole("main").getByRole("status");

  await chip(page, "Message").click();
  const number = page.getByLabel("Message number");
  await number.fill("Quarterly report");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog")).toContainText(
    "Type the message's number, such as 1284.",
  );
  await expect(number).toBeFocused();
  await expectAccessible(page, "Access log, message filter");
  await number.fill("4711");
  await page.keyboard.press("Enter");
  await expect(outcome).toHaveText("No records match.");
  await expect(records(page)).toHaveCount(0);
  await expectAccessible(page, "Access log, no records match");
  expect(await downloadRows(page)).toEqual([]);
  await chip(page, "Remove Message").click();

  await chip(page, "Date").click();
  const today = await page.evaluate(() => new Date().toLocaleDateString("sv"));
  await page.getByLabel("First day").fill(today);
  await page.getByLabel("Last day").fill("2020-01-01");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog")).toContainText(
    "The last day is before the first day.",
  );
  await page.getByLabel("Last day").fill(today);
  await page.keyboard.press("Enter");
  await expect(outcome).toHaveText(/^\d+ records match\.$/);
  await expect(page).toHaveURL(
    `${started.origin}/access-log?first_day=${today}&last_day=${today}`,
  );
  await expect(records(page).last()).toContainText("Recording turned on");
});

test("a CSV file that can't be had says why", async ({ page }) => {
  const started = await startRecording(page);
  await page.goto(`${started.origin}/access-log`);
  const outcome = page.getByRole("main").getByRole("status");
  await page.route("**/api/access-log/csv", (route) => route.abort());
  await page.getByRole("button", { name: "Download CSV" }).click();
  await expect(outcome).toHaveText(
    "The CSV file wasn't downloaded. Try again. If this repeats, check the server log.",
  );
  await page.unroute("**/api/access-log/csv");
  await setAccessLogOpen(started, false);
  await page.getByRole("button", { name: "Download CSV" }).click();
  await expect(outcome).toContainText("because the license has ended.");
});

test("the access log has pages, and names each person", async ({ page }) => {
  const started = await startRecording(page);
  // Each message that isn't in the archive is a request of its own.
  for (let id = 101; id <= 150; id++) {
    const response = await page.request.get(
      `${started.origin}/api/messages/${id}`,
    );
    expect(response.status()).toBe(404);
  }
  await started.createAccount(SECOND, PASSWORD);
  await page.getByRole("button", { name: "Sign out" }).click();
  await signIn(page, `${started.origin}/sign-in`, { email: SECOND });

  await navItem(page).click();
  const pages = page.getByRole("navigation", { name: "Pages" });
  await expect(pages).toContainText("1–50 of 57");
  await expectRecords(page, [
    ["Opened the access log", SECOND],
    ["Signed in with a password", SECOND],
    ["Signed out", EMAIL],
    [`Created the account ${SECOND}`, COMMAND],
    ["Opened message 150", EMAIL, "Refused"],
  ]);
  await pages.getByRole("link", { name: "Next page" }).click();
  await expect(page).toHaveTitle("Access log, page 2 · MailArkiv");
  await expect(records(page)).toHaveCount(7);
  await expect(records(page).last()).toContainText("Recording turned on");

  await page.goto(`${started.origin}/access-log?page=9`);
  await expect(page).toHaveURL(`${started.origin}/access-log?page=2`);
});

test("a closed access log says why and shows nothing", async ({ page }) => {
  const started = await startRecording(page);
  await setAccessLogOpen(started, false);
  await page.reload();
  await navItem(page).click();
  await expect(page.getByRole("main")).toContainText(
    "The access log is closed, because the license has ended.",
  );
  await expect(records(page)).toHaveCount(0);
  await expectAccessible(page, "Access log, closed");

  await setAccessLogOpen(started, true);
  await page.reload();
  await expect(records(page).first()).toContainText("Opened the access log");
});

test("the public program has no access log", async ({ page }) => {
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
  await expect(navItem(page)).toHaveCount(0);
  await page.goto(`${server.origin}/access-log`);
  await expect(page.getByRole("main")).toContainText(
    "This server doesn't keep an access log.",
  );
});
