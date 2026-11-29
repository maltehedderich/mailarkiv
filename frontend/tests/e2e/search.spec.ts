import { readFile } from "node:fs/promises";

import { expect, test, type Page } from "@playwright/test";

import { startServer, type TestServer } from "./support/server";
import { openImport, openMessages } from "./support/views";

// A message is found by a word from its body. The words name people and
// topics, so they never reach an address the browser, a proxy, or the
// server's log records.

const PASSWORD = "correct horse battery";
// Its body says "Der <b>Quartals</b>bericht", so the word is split by markup.
const FIXTURE = new URL(
  "../../../internal/mailparse/testdata/plain/html-only.eml",
  import.meta.url,
);
const WORD = "quartals";

let server: TestServer;

test.beforeEach(async () => {
  server = await startServer();
});

test.afterEach(async () => {
  await server.stop();
});

async function signIn(page: Page) {
  await server.createAccount("admin@example.test", PASSWORD);
  await page.goto(server.origin);
  await page.getByLabel("Email address").fill("admin@example.test");
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

test("a body word finds its message, and no address holds the word", async ({
  page,
}) => {
  const requested: string[] = [];
  page.on("request", (request) => requested.push(request.url()));

  await signIn(page);
  await importReport(page);

  // A new message is searchable within 60 s. Until then it isn't included.
  const results = page.getByRole("list", { name: "Search results" });
  await page.getByLabel("Search messages").fill(WORD);
  await expect(async () => {
    await page.getByRole("button", { name: "Search" }).click();
    await expect(page.getByText("1 message matches.")).toBeVisible({
      timeout: 1_000,
    });
  }).toPass({ timeout: 60_000 });

  const row = results.getByRole("listitem");
  await expect(row).toHaveCount(1);
  await expect(row).toContainText("Bernd Weber");
  await expect(row).toContainText("bernd@example.test");
  await expect(
    row.getByRole("link", { name: "History of Bericht" }),
  ).toBeVisible();
  // The file name shows only in the history.
  await expect(row).not.toContainText("report.eml");

  // The history opens over the results and closes back to them.
  await row.getByRole("link", { name: "History of Bericht" }).click();
  const drawer = page.getByRole("dialog", { name: "History" });
  await expect(drawer).toContainText("report.eml");
  await drawer.getByRole("button", { name: "Close" }).click();
  await expect(drawer).toBeHidden();
  await expect(results.getByRole("listitem")).toHaveCount(1);

  await page.getByRole("button", { name: "Clear" }).click();
  await expect(page.getByLabel("Search messages")).toHaveValue("");
  await expect(
    page.getByRole("list", { name: "Messages" }).getByRole("listitem"),
  ).toHaveCount(1);

  expect(page.url().toLowerCase()).not.toContain(WORD);
  expect(requested.length).toBeGreaterThan(0);
  for (const url of requested) {
    expect(url.toLowerCase()).not.toContain(WORD);
  }
});

// Search and Clear keep their places before, during, and after a search, so
// a second click lands where the first did. Clear used to appear after the
// first search and move Search 63 px to the left.
test("Search and Clear stay in place through a search", async ({ page }) => {
  await signIn(page);
  const search = page.getByRole("button", { name: "Search" });
  const clear = page.getByRole("button", { name: "Clear" });
  const places = async () => [
    await search.boundingBox(),
    await clear.boundingBox(),
  ];

  // Nothing to clear yet.
  await expect(clear).toBeDisabled();
  const before = await places();

  let answer = () => {};
  const held = new Promise<void>((resolve) => (answer = resolve));
  await page.route("**/api/search", async (route) => {
    await held;
    await route.continue();
  });
  await page.getByLabel("Search messages").fill(WORD);
  await expect(clear).toBeEnabled();
  const sent = page.waitForRequest("**/api/search");
  await search.click();
  await sent;
  expect(await places()).toEqual(before);

  answer();
  await expect(page.getByText("No messages match.")).toBeVisible();
  expect(await places()).toEqual(before);

  await clear.click();
  await expect(page.getByLabel("Search messages")).toHaveValue("");
  await expect(clear).toBeDisabled();
  expect(await places()).toEqual(before);
});

// Clear is the one way to clear: it empties the words and the results
// together. The browser's own × in the field emptied only the words, and the
// results stayed for words no longer shown.
test("the search field has no clear button of its own", async ({ page }) => {
  await signIn(page);
  const field = page.getByLabel("Search messages");
  await field.fill(WORD);
  const box = (await field.boundingBox())!;
  // Where Chromium draws its ×: 16 to 23 px in from the field's right edge.
  await page.mouse.click(box.x + box.width - 20, box.y + box.height / 2);
  await expect(field).toHaveValue(WORD);
});

/** Imports the fixture, then returns to the list, where it is the one row. */
async function importReport(page: Page) {
  await openImport(page);
  await page.getByLabel("Choose a file").setInputFiles({
    name: "report.eml",
    mimeType: "message/rfc822",
    buffer: await readFile(FIXTURE),
  });
  await page.getByRole("button", { name: "Import" }).click();
  await expect(
    page.getByRole("region", { name: "Notifications" }),
  ).toContainText("Archived");
  await openMessages(page);
  await expect(
    page.getByRole("list", { name: "Messages" }).getByRole("listitem"),
  ).toHaveCount(1);
}

// The line under the form says a search is running from its first frame, so
// it holds its height and the rows below don't jump when the answer arrives.
test("a running search says so, and its line holds still", async ({ page }) => {
  await signIn(page);
  let answer = () => {};
  const held = new Promise<void>((resolve) => (answer = resolve));
  await page.route("**/api/search", async (route) => {
    await held;
    await route.continue();
  });

  await page.getByLabel("Search messages").fill(WORD);
  const sent = page.waitForRequest("**/api/search");
  await page.getByRole("button", { name: "Search" }).click();
  await sent;
  const line = page.locator(".outcome");
  await expect(line).toHaveText("Searching…");
  // Busy, and still focusable, so focus stays on it.
  const button = page.getByRole("button", { name: "Searching…" });
  await expect(button).toHaveAttribute("aria-disabled", "true");
  await expect(button).toBeFocused();
  const running = await line.boundingBox();

  answer();
  await expect(line).toHaveText("No messages match.");
  expect(await line.boundingBox()).toEqual(running);
  await expect(
    page.getByRole("button", { name: "Search" }),
  ).not.toHaveAttribute("aria-disabled");
});

// A search with nothing to show leaves the list and its pager in place,
// because the line under the form says the list still works.
test("an unavailable search leaves the list and its pager", async ({
  page,
}) => {
  await signIn(page);
  await importReport(page);
  await page.route("**/api/search", (route) =>
    route.fulfill({
      status: 503,
      headers: { "MailArkiv-Response": "1" },
      contentType: "application/json",
      body: JSON.stringify({
        error: "search_unavailable",
        cause: "search_process_stopped",
        next_start_at: null,
      }),
    }),
  );

  await page.getByLabel("Search messages").fill(WORD);
  await page.getByRole("button", { name: "Search" }).click();
  await expect(page.locator(".outcome")).toContainText("Search is unavailable");
  await expect(
    page.getByRole("list", { name: "Messages" }).getByRole("listitem"),
  ).toHaveCount(1);
  await expect(page.getByRole("navigation", { name: "Pages" })).toBeVisible();
});

test("words with nothing to search for show the whole list and its pager", async ({
  page,
}) => {
  await signIn(page);
  await importReport(page);

  await page.getByLabel("Search messages").fill("!!!");
  await page.getByRole("button", { name: "Search" }).click();
  await expect(page.locator(".outcome")).toHaveText(
    "These words have nothing to search for, so this is the whole list.",
  );
  await expect(
    page.getByRole("list", { name: "Messages" }).getByRole("listitem"),
  ).toHaveCount(1);
  await expect(page.getByRole("navigation", { name: "Pages" })).toBeVisible();
});

// The search form leads the view, right above the rows it searches, so a
// reader's eye goes from the words to what they found. Import has its own
// view.
test("the search form sits directly above the list", async ({ page }) => {
  await signIn(page);
  await importReport(page);

  await expect(page.getByRole("region", { name: "Import" })).toHaveCount(0);
  const form = (await page.getByRole("search").boundingBox())!;
  const list = (await page
    .getByRole("list", { name: "Messages" })
    .boundingBox())!;
  expect(form.y + form.height).toBeLessThanOrEqual(list.y);
});

// The search field says what it searches and how it matches. Its buttons sit
// level with the field, and the hint takes the whole row below them, so at
// 360 px it doesn't wrap into a narrow column.
for (const width of [1280, 360]) {
  test(`at ${width} px the search field says what it searches`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 });
    await signIn(page);
    const field = page.getByLabel("Search messages");
    await expect(field).toHaveAccessibleDescription(
      "Searches subject, sender, recipients, text, and attachment names. Capital letters don't matter; accents do.",
    );
    const input = (await field.boundingBox())!;
    for (const name of ["Search", "Clear"]) {
      const button = (await page
        .getByRole("button", { name, exact: true })
        .boundingBox())!;
      expect(button.y).toBeCloseTo(input.y, 0);
      expect(button.height).toBeCloseTo(input.height, 0);
    }
    const hint = (await page.getByText("Searches subject").boundingBox())!;
    const clear = (await page
      .getByRole("button", { name: "Clear" })
      .boundingBox())!;
    expect(hint.x).toBeCloseTo(input.x, 0);
    expect(hint.y).toBeGreaterThanOrEqual(input.y + input.height);
    expect(hint.x + hint.width).toBeGreaterThan(clear.x);
  });
}
