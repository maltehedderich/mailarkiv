import { expect, test, type Page } from "@playwright/test";

import { formatSize } from "../../src/lib/format/size";
import {
  encodeSelection,
  LIMIT_REASON,
  LIST_SCOPE,
  SELECTION_KEY,
} from "../../src/lib/selection/rules";
import { startServer, type TestServer } from "./support/server";
import { openMessage } from "./support/view";
import { openMessages } from "./support/views";

// The selection lasts across pages, a message, other screens, and reloads,
// and empties when the search changes, on Clear, and on sign-out. Export
// leaves it as it was.

const EMAIL = "admin@example.test";
const PASSWORD = "correct horse battery";

/** Every message has this many bytes, so a selection's size is known. */
const SIZE = mail(1).length;

/** A new search's messages are searchable within this time. */
const SEARCHABLE_WITHIN_MS = 60_000;

let server: TestServer;

test.beforeEach(async () => {
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
});

test.afterEach(async () => {
  await server.stop();
});

function mail(index: number): Buffer {
  const number = String(index).padStart(2, "0");
  return Buffer.from(
    `From: sender@example.test\r\nSubject: Message ${number}\r\n\r\nBody ${number}.\r\n`,
  );
}

async function signIn(page: Page) {
  await page.goto(server.origin);
  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

/** Imports `count` messages through the API, with the page's cookie. */
async function importMany(page: Page, count: number) {
  for (let index = 1; index <= count; index++) {
    const answer = await page.request.post(`${server.origin}/api/imports`, {
      headers: { "MailArkiv-File-Name": `message-${index}.eml` },
      data: mail(index),
    });
    expect(answer.status()).toBe(201);
  }
}

function rows(page: Page, name = "Messages") {
  return page.getByRole("list", { name }).getByRole("listitem");
}

function boxes(page: Page, name = "Messages") {
  return page.getByRole("list", { name }).getByRole("checkbox");
}

function pages(page: Page) {
  return page.getByRole("navigation", { name: "Pages" });
}

/** The bar's line, which reads "No messages selected" or "5 selected". */
function selected(page: Page) {
  return page.getByRole("status").filter({ hasText: /selected$|selected\s/ });
}

/** `size` is each message's, which is SIZE unless the test says otherwise. */
async function expectSelected(page: Page, count: number, size = SIZE) {
  if (count === 0) {
    await expect(selected(page)).toHaveText("No messages selected");
    return;
  }
  const shown = new Intl.NumberFormat("en-US").format(count);
  await expect(selected(page)).toHaveText(
    new RegExp(`^${shown} selected\\s*${formatSize(count * size)}$`),
  );
}

async function check(page: Page, indexes: number[], list = "Messages") {
  for (const index of indexes) {
    await boxes(page, list).nth(index).check();
  }
}

async function expectChecked(page: Page, indexes: number[], list = "Messages") {
  for (const index of indexes) {
    await expect(boxes(page, list).nth(index)).toBeChecked();
  }
}

/** Searches until every message is found, so all of them are indexed. */
async function searchUntil(page: Page, words: string, total: string) {
  await page.getByLabel("Search messages").fill(words);
  await expect(async () => {
    await page.getByRole("button", { name: "Search", exact: true }).click();
    await expect(page.getByText(total, { exact: true })).toBeVisible({
      timeout: 1_000,
    });
    await expect(page.getByText(/searched yet/)).toHaveCount(0);
  }).toPass({ timeout: SEARCHABLE_WITHIN_MS });
}

test("a selection lasts across pages, a message, other screens, a reload, and an export", async ({
  page,
}) => {
  await signIn(page);
  await importMany(page, 60);
  await page.reload();
  await expect(pages(page)).toContainText("1–50 of 60");
  await expectSelected(page, 0);
  await expect(page.getByRole("button", { name: "Export" })).toBeDisabled();

  await check(page, [0, 1, 2]);
  await expectSelected(page, 3);
  await pages(page).getByRole("link", { name: "Next page" }).click();
  await expect(rows(page)).toHaveCount(10);
  await check(page, [0, 1]);

  // Both pages' rows count, with Clear and Export.
  await expectSelected(page, 5);
  await expect(
    page.getByRole("button", { name: "Clear selection" }),
  ).toBeEnabled();
  await expect(page.getByRole("button", { name: "Export" })).toBeEnabled();

  // Page 3 is past the end, so the list moves back to page 2.
  await page.goto(`${server.origin}/?page=3`);
  await expect(page).toHaveURL(`${server.origin}/?page=2`);
  await expect(rows(page)).toHaveCount(10);
  await expectChecked(page, [0, 1]);
  await expectSelected(page, 5);

  await pages(page).getByRole("link", { name: "Previous page" }).click();
  await expect(rows(page)).toHaveCount(50);
  await expectChecked(page, [0, 1, 2]);
  await expect(boxes(page).nth(3)).not.toBeChecked();
  await expectSelected(page, 5);

  const sheet = await openMessage(
    page,
    rows(page)
      .nth(4)
      .getByRole("link", { name: /^Open / }),
  );
  await sheet.getByRole("button", { name: "Close" }).click();
  await expect(sheet).toBeHidden();
  await expectSelected(page, 5);

  // Another screen, then Back, then the list through the navigation.
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Status" })
    .click();
  await expect(page.getByRole("heading", { name: "Status" })).toBeVisible();
  await page.goBack();
  await expect(rows(page)).toHaveCount(50);
  await expectChecked(page, [0, 1, 2]);
  await expectSelected(page, 5);
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Status" })
    .click();
  await openMessages(page);
  await expectSelected(page, 5);

  await page.reload();
  await expect(rows(page)).toHaveCount(50);
  await expectChecked(page, [0, 1, 2]);
  await expectSelected(page, 5);

  const saved = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export", exact: true }).click();
  const download = await saved;
  expect(await download.failure()).toBeNull();
  const toast = page
    .getByRole("region", { name: "Notifications" })
    .getByRole("listitem");
  await expect(toast).toContainText("Sent");
  await expect(toast).toContainText("The file holds 5 messages.");
  await expectSelected(page, 5);
});

test("a new search, a changed filter, Clear, and sign-out each empty the selection", async ({
  page,
}) => {
  await signIn(page);
  await importMany(page, 5);
  await page.reload();
  await expect(rows(page)).toHaveCount(5);
  await check(page, [0, 1]);
  await expectSelected(page, 2);

  // A search empties a selection made in the list, and the reload of a
  // search keeps one made in its results.
  await searchUntil(page, "message", "5 messages match.");
  await expectSelected(page, 0);
  await check(page, [0, 3], "Search results");
  await expectSelected(page, 2);
  await page.reload();
  await expect(rows(page, "Search results")).toHaveCount(5);
  await expectChecked(page, [0, 3], "Search results");
  await expectSelected(page, 2);

  // The same messages under another filter are another search.
  const filters = page.getByRole("group", { name: "Filters" });
  await filters.getByRole("button", { name: /^From(:|$)/ }).click();
  const editor = page.getByRole("dialog", { name: "From filter" });
  await editor.getByLabel("From", { exact: true }).fill("sender");
  await editor.getByRole("button", { name: "Apply" }).click();
  await expect(
    page.getByText("5 messages match.", { exact: true }),
  ).toBeVisible();
  await expectSelected(page, 0);
  await expect(boxes(page, "Search results").nth(0)).not.toBeChecked();

  await check(page, [1, 2], "Search results");
  await expectSelected(page, 2);
  await page.getByRole("button", { name: "Clear selection" }).click();
  await expectSelected(page, 0);
  await expect(page.getByRole("heading", { name: "Messages" })).toBeFocused();

  // Back to the list is a switch, so it empties the selection too.
  await check(page, [1, 2], "Search results");
  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(rows(page)).toHaveCount(5);
  await expectSelected(page, 0);

  await check(page, [0, 4]);
  await expectSelected(page, 2);
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(rows(page)).toHaveCount(5);
  await expectSelected(page, 0);
});

test("the page control selects and clears the page, and shows a mixed page", async ({
  page,
}) => {
  await signIn(page);
  await importMany(page, 60);
  await page.reload();
  await expect(rows(page)).toHaveCount(50);
  const control = page.getByRole("checkbox", { name: "Select this page" });
  await expect(control).not.toBeChecked();

  await check(page, [2]);
  await expect(control).toBeChecked({ indeterminate: true });

  await control.click();
  await expect(control).toBeChecked();
  await expectSelected(page, 50);
  await expect(boxes(page).nth(49)).toBeChecked();

  // The next page has its own state, and its rows add to the first page's.
  await pages(page).getByRole("link", { name: "Next page" }).click();
  await expect(rows(page)).toHaveCount(10);
  await expect(control).not.toBeChecked();
  await control.click();
  await expectSelected(page, 60);

  await control.click();
  await expect(control).not.toBeChecked();
  await expectSelected(page, 50);
});

test("an addition past 10,000 changes nothing, and the bar says why", async ({
  page,
}) => {
  await signIn(page);
  await importMany(page, 1);

  // 10,000 IDs that name no message, in this tab's storage, as 10,000
  // selected rows would leave them.
  const full = encodeSelection({
    scope: LIST_SCOPE,
    sizes: new Map(
      Array.from({ length: 10_000 }, (_, index) => [1_000_000 + index, SIZE]),
    ),
  });
  await page.evaluate(
    ([key, value]) => sessionStorage.setItem(key, value),
    [SELECTION_KEY, full],
  );
  await page.reload();
  await expect(rows(page)).toHaveCount(1);
  await expectSelected(page, 10_000);

  const box = boxes(page).first();
  await box.click();
  await expect(box).not.toBeChecked();
  await expect(
    page.getByRole("status").filter({ hasText: LIMIT_REASON }),
  ).toHaveText(LIMIT_REASON);
  await expectSelected(page, 10_000);

  await page.getByRole("button", { name: "Clear selection" }).click();
  await expectSelected(page, 0);
  await expect(page.getByText(LIMIT_REASON)).toHaveCount(0);
  await box.check();
  await expectSelected(page, 1);
});

/** A customer's order, all of one size whatever the number. */
function order(index: number): Buffer {
  const number = String(index).padStart(3, "0");
  return Buffer.from(
    `From: kunde@example.test\r\nSubject: Order ${number}\r\n\r\nOrder ${number}.\r\n`,
  );
}

test("Select all takes every result of a search, on pages not opened", async ({
  page,
}) => {
  await signIn(page);
  for (let index = 1; index <= 312; index++) {
    const answer = await page.request.post(`${server.origin}/api/imports`, {
      headers: { "MailArkiv-File-Name": `order-${index}.eml` },
      data: order(index),
    });
    expect(answer.status()).toBe(201);
  }
  await importMany(page, 8);
  await page.reload();

  // A sender search, retried until every order is indexed.
  const filters = page.getByRole("group", { name: "Filters" });
  await filters.getByRole("button", { name: /^From(:|$)/ }).click();
  const editor = page.getByRole("dialog", { name: "From filter" });
  await editor.getByLabel("From", { exact: true }).fill("kunde");
  await editor.getByRole("button", { name: "Apply" }).click();
  await expect(async () => {
    await page.getByRole("button", { name: "Search", exact: true }).click();
    await expect(
      page.getByText("312 messages match.", { exact: true }),
    ).toBeVisible({ timeout: 1_000 });
    await expect(page.getByText(/searched yet/)).toHaveCount(0);
  }).toPass({ timeout: SEARCHABLE_WITHIN_MS });
  await expect(rows(page, "Search results")).toHaveCount(50);
  await check(page, [0], "Search results");

  await page.getByRole("button", { name: "Select all 312 results" }).click();
  const size = order(1).length;
  await expectSelected(page, 312, size);
  await expectChecked(page, [0, 49], "Search results");

  // The last page was never opened, and its 12 rows are selected.
  const next = pages(page).getByRole("button", { name: "Next page" });
  for (let turn = 1; turn <= 6; turn++) await next.click();
  await expect(pages(page)).toContainText("301–312 of 312");
  await expect(rows(page, "Search results")).toHaveCount(12);
  await expect(
    page.getByRole("checkbox", { name: "Select this page" }),
  ).toBeChecked();

  // Clearing one row keeps every other result.
  await boxes(page, "Search results").nth(3).uncheck();
  await expectSelected(page, 311, size);
  await expectChecked(page, [2, 4], "Search results");
});

test("Select all on the full list takes every message", async ({ page }) => {
  await signIn(page);
  await importMany(page, 60);
  await page.reload();
  await expect(pages(page)).toContainText("1–50 of 60");

  await page.getByRole("button", { name: "Select all 60 messages" }).click();
  await expectSelected(page, 60);
  await pages(page).getByRole("link", { name: "Next page" }).click();
  await expect(rows(page)).toHaveCount(10);
  await expect(
    page.getByRole("checkbox", { name: "Select this page" }),
  ).toBeChecked();
});

test("without search, list rows can be selected and exported, and Select all offers no search", async ({
  page,
}) => {
  await server.stop();
  server = await startServer({ search: "missing" });
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page);
  await importMany(page, 3);
  await page.reload();

  await page.getByLabel("Search messages").fill("message");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page.getByText(/^Search is unavailable\./)).toBeVisible();
  await expect(rows(page)).toHaveCount(3);
  await expect(
    page.getByRole("button", { name: /^Select all .*results?$/ }),
  ).toHaveCount(0);

  await check(page, [0, 2]);
  await expectSelected(page, 2);
  const saved = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export", exact: true }).click();
  expect(await (await saved).failure()).toBeNull();
  const toast = page
    .getByRole("region", { name: "Notifications" })
    .getByRole("listitem");
  await expect(toast).toContainText("Sent");
  await expect(toast).toContainText("The file holds 2 messages.");
});
