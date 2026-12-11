import { readFile } from "node:fs/promises";

import {
  expect,
  test,
  type Locator,
  type Page,
  type Request,
} from "@playwright/test";

import {
  startServer,
  type ServerOptions,
  type TestServer,
} from "./support/server";
import { messageSheet, openHistory, openMessage } from "./support/view";
import { openImport, openMessages } from "./support/views";

// Search words and filters name people and topics, so they never reach an
// address the browser, a proxy, or the server's log records. They travel
// only in the body of POST /api/search.

// Day ranges are in the browser's time zone. Berlin changes to summer time
// on 2026-03-29 and back on 2026-10-25.
test.use({ timezoneId: "Europe/Berlin" });

const PASSWORD = "correct horse battery";
// Its body says "Der <b>Quartals</b>bericht", so the word is split by markup.
const FIXTURE = new URL(
  "../../../internal/mailparse/testdata/plain/html-only.eml",
  import.meta.url,
);
const WORD = "quartals";
const SEARCH_SET = new URL(
  "../../../internal/web/testdata/searchset/",
  import.meta.url,
);
// Every search below waits for this long at most to see a new message.
const SEARCHABLE_WITHIN_MS = 60_000;

let server: TestServer | null = null;

async function start(options: ServerOptions = {}): Promise<TestServer> {
  server = await startServer(options);
  return server;
}

test.afterEach(async () => {
  await server?.stop();
  server = null;
});

async function signIn(page: Page, running: TestServer) {
  await running.createAccount("admin@example.test", PASSWORD);
  await page.goto(running.origin);
  await page.getByLabel("Email address").fill("admin@example.test");
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

async function importFile(
  page: Page,
  running: TestServer,
  name: string,
  data: Buffer,
) {
  const response = await page.request.post(`${running.origin}/api/imports`, {
    headers: { "MailArkiv-File-Name": name },
    data,
  });
  expect(response.status()).toBe(201);
}

// The imports below go past the page, so each reloads it to list them.

async function importSearchSet(
  page: Page,
  running: TestServer,
  names: string[],
) {
  for (const name of names) {
    const file = await readFile(new URL(`${name}.eml`, SEARCH_SET));
    await importFile(page, running, `${name}.eml`, file);
  }
  await page.reload();
}

/** Imports messages with subject `Message N` and body `Body N.`. */
async function importNumbered(page: Page, running: TestServer, count: number) {
  for (let index = 1; index <= count; index++) {
    await importFile(
      page,
      running,
      `message-${String(index).padStart(2, "0")}.eml`,
      Buffer.from(`Subject: Message ${index}\r\n\r\nBody ${index}.\r\n`),
    );
  }
  await page.reload();
}

/** Collects every POST /api/search the page sends. */
function searchRequests(page: Page): Request[] {
  const sent: Request[] = [];
  page.on("request", (request) => {
    if (request.method() === "POST" && request.url().endsWith("/api/search")) {
      sent.push(request);
    }
  });
  return sent;
}

function results(page: Page) {
  return page.getByRole("list", { name: "Search results" });
}

/** The subjects of the result rows, in order. */
function subjects(page: Page) {
  return results(page).getByRole("link", { name: /^Open / });
}

function field(page: Page, label: string) {
  return page.getByLabel(label, { exact: true });
}

function filters(page: Page) {
  return page.getByRole("group", { name: "Filters" });
}

/**
 * A filter's chip, named "From" unset and "From: anna" set. Its Remove
 * button, "Remove From", doesn't match.
 */
function chip(page: Page, label: string) {
  return filters(page).getByRole("button", {
    name: new RegExp(`^${label}(:|$)`),
  });
}

function attachmentsToggle(page: Page) {
  return filters(page).getByRole("button", { name: "Has attachments" });
}

/**
 * A filter's editor. One that is closing stays on screen while it fades, so
 * a control in it is always found through its editor.
 */
function editor(page: Page, label: string) {
  return page.getByRole("dialog", { name: `${label} filter` });
}

/** Sets a text filter, which searches at once. */
async function setFilter(page: Page, label: string, value: string) {
  await chip(page, label).click();
  const dialog = editor(page, label);
  await dialog.getByLabel(label, { exact: true }).fill(value);
  await dialog.getByRole("button", { name: "Apply" }).click();
  await expect(chip(page, label)).toBeFocused();
}

/** Fills the Date editor's days, either of which may be empty, and applies. */
async function setDays(page: Page, first: string, last: string) {
  await chip(page, "Date").click();
  const dialog = editor(page, "Date");
  await dialog.getByLabel("First day", { exact: true }).fill(first);
  await dialog.getByLabel("Last day", { exact: true }).fill(last);
  await dialog.getByRole("button", { name: "Apply" }).click();
}

/**
 * Searches until the total reads `total` and nothing is left out, which
 * means processing and indexing have reached every message.
 */
async function searchUntilAll(page: Page, total: string) {
  await expect(async () => {
    await page.getByRole("button", { name: "Search", exact: true }).click();
    await expect(page.getByText(total, { exact: true })).toBeVisible({
      timeout: 1_000,
    });
    await expect(page.getByText(/searched yet/)).toHaveCount(0);
  }).toPass({ timeout: SEARCHABLE_WITHIN_MS });
}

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

test("a body word finds its message, and no address holds the word", async ({
  page,
}) => {
  const requested: string[] = [];
  page.on("request", (request) => requested.push(request.url()));

  const running = await start();
  await signIn(page, running);
  await importReport(page);

  // A new message is searchable within 60 s. Until then it isn't included.
  await field(page, "Search messages").fill(WORD);
  await searchUntilAll(page, "1 message matches.");

  const row = results(page).getByRole("listitem");
  await expect(row).toHaveCount(1);
  await expect(row).toContainText("Bernd Weber");
  await expect(row).toContainText("bernd@example.test");
  await expect(row.getByRole("link", { name: "Open Bericht" })).toBeVisible();
  // The file name shows only in the history.
  await expect(row).not.toContainText("report.eml");

  // The message opens from the results, and closing it goes back to them.
  const drawer = await openHistory(
    page,
    row.getByRole("link", { name: "Open Bericht" }),
  );
  await expect(drawer).toContainText("report.eml");
  await drawer.getByRole("button", { name: "Close" }).click();
  await expect(drawer).toBeHidden();
  await messageSheet(page).getByRole("button", { name: "Close" }).click();
  await expect(messageSheet(page)).toBeHidden();
  await expect(results(page).getByRole("listitem")).toHaveCount(1);

  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(field(page, "Search messages")).toHaveValue("");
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
  const running = await start();
  await signIn(page, running);
  const search = page.getByRole("button", { name: "Search" });
  const clear = page.getByRole("button", { name: "Clear", exact: true });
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
  // Clear turns itself off, so focus goes to the words instead of the page.
  await expect(page.getByLabel("Search messages")).toBeFocused();
});

// Clear is the one way to clear: it empties the words and the results
// together. The browser's own × and Escape in the field emptied only the
// words, and the results stayed for words no longer shown.
test("the search field has no clear button or key of its own", async ({
  page,
}) => {
  const running = await start();
  await signIn(page, running);
  const field = page.getByLabel("Search messages");
  await field.fill(WORD);
  const box = (await field.boundingBox())!;
  // Where Chromium draws its ×: 16 to 23 px in from the field's right edge.
  await page.mouse.click(box.x + box.width - 20, box.y + box.height / 2);
  await expect(field).toHaveValue(WORD);
  await field.press("Escape");
  await expect(field).toHaveValue(WORD);
});

// The line under the form says a search is running from its first frame, so
// it holds its height and the rows below don't jump when the answer arrives.
test("a running search says so, and its line holds still", async ({ page }) => {
  const running = await start();
  await signIn(page, running);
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
  const whileSearching = await line.boundingBox();

  answer();
  await expect(line).toHaveText("No messages match.");
  expect(await line.boundingBox()).toEqual(whileSearching);
  await expect(
    page.getByRole("button", { name: "Search" }),
  ).not.toHaveAttribute("aria-disabled");
});

// A search with nothing to show leaves the list and its pager in place,
// because the line under the form says the list still works.
test("an unavailable search leaves the list and its pager", async ({
  page,
}) => {
  const running = await start();
  await signIn(page, running);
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

// The server checks fields the form can't, so its refusal names them and
// opens the editor of the first one, in the form's order, with focus in its
// field.
test("fields search refuses are named, and the first takes focus", async ({
  page,
}) => {
  const running = await start();
  await signIn(page, running);
  let refused = ["list_date_from", "from"];
  await page.route("**/api/search", (route) =>
    route.fulfill({
      status: 400,
      headers: { "MailArkiv-Response": "1" },
      contentType: "application/json",
      body: JSON.stringify({ error: "invalid_fields", fields: refused }),
    }),
  );

  await page.getByLabel("Search messages").fill(WORD);
  await page.getByRole("button", { name: "Search" }).click();
  await expect(page.locator(".outcome")).toHaveText(
    "Search couldn't use From and First day. Change them and search again.",
  );
  const from = editor(page, "From");
  await expect(from.getByLabel("From", { exact: true })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(from).toBeHidden();

  // A refused day opens the Date editor at that day.
  refused = ["list_date_from"];
  await page.getByRole("button", { name: "Search" }).click();
  await expect(page.locator(".outcome")).toHaveText(
    "Search couldn't use First day. Change it and search again.",
  );
  await expect(
    editor(page, "Date").getByLabel("First day", { exact: true }),
  ).toBeFocused();
});

// A forgotten filter is the likeliest reason for no matches, so the line
// names the filters the search used, as submitted.
test("a search with no matches names its filters", async ({ page }) => {
  const running = await start();
  await signIn(page, running);

  await setFilter(page, "From", "absendermarke");
  await setFilter(page, "To", "--");
  await attachmentsToggle(page).click();
  await expect(page.locator(".outcome")).toHaveText(
    "No messages match. Filters in use: From and Has attachments.",
  );
});

// A set filter shows its value on its chip, so a narrowed list says why
// without opening anything. Remove clears it and searches again at once,
// and focus stays with the chip.
test("a set filter shows its value, and Remove clears it and searches again", async ({
  page,
}) => {
  const running = await start();
  await signIn(page, running);
  const sent = searchRequests(page);
  await field(page, "Search messages").fill(WORD);

  await setDays(page, "2026-01-01", "2026-03-31");
  await expect(chip(page, "Date")).toHaveAccessibleName(
    "Date: 1 Jan 2026 – 31 Mar 2026",
  );
  await setFilter(page, "From", "anna");
  await expect(chip(page, "From")).toHaveAccessibleName("From: anna");
  await expect(page.locator(".outcome")).toHaveText(
    "No messages match. Filters in use: From, First day, and Last day.",
  );
  expect(sent).toHaveLength(2);
  expect(sent[1].postDataJSON()).toMatchObject({ words: WORD, from: "anna" });

  const remove = filters(page).getByRole("button", { name: "Remove From" });
  await remove.click();
  await expect(chip(page, "From")).toHaveAccessibleName("From");
  await expect(chip(page, "From")).toBeFocused();
  await expect(remove).toHaveCount(0);
  await expect(page.locator(".outcome")).toHaveText(
    "No messages match. Filters in use: First day and Last day.",
  );
  expect(sent).toHaveLength(3);
  expect(sent[2].postDataJSON()).toMatchObject({ words: WORD, from: "" });
});

// Escape closes an editor and drops what was typed in it, so the filter
// stays as it was, and focus goes back to its chip. The next opening starts
// from the filter as applied.
test("Escape closes a filter's editor without applying it", async ({
  page,
}) => {
  const running = await start();
  await signIn(page, running);
  const sent = searchRequests(page);

  const from = chip(page, "From");
  await from.click();
  const input = editor(page, "From").getByLabel("From", { exact: true });
  await expect(input).toBeFocused();
  await input.fill("anna");
  await page.keyboard.press("Escape");
  await expect(editor(page, "From")).toBeHidden();
  await expect(from).toHaveAccessibleName("From");
  await expect(from).toBeFocused();
  await expect(
    page.getByRole("button", { name: "Clear", exact: true }),
  ).toBeDisabled();

  await from.click();
  await expect(input).toHaveValue("");
  expect(sent).toHaveLength(0);
});

// Has attachments is one button that turns the filter on and off, and each
// press searches at once.
test("Has attachments turns on and off, and searches on each press", async ({
  page,
}) => {
  const running = await start();
  await signIn(page, running);
  const sent = searchRequests(page);
  await field(page, "Search messages").fill(WORD);
  const toggle = attachmentsToggle(page);
  await expect(toggle).toHaveAttribute("aria-pressed", "false");

  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator(".outcome")).toHaveText(
    "No messages match. Filters in use: Has attachments.",
  );
  expect(sent).toHaveLength(1);
  expect(sent[0].postDataJSON()).toMatchObject({ has_attachments: true });

  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-pressed", "false");
  await expect(page.locator(".outcome")).toHaveText("No messages match.");
  expect(sent).toHaveLength(2);
  expect(sent[1].postDataJSON()).toMatchObject({ has_attachments: false });
});

test("words with nothing to search for show the whole list and its pager", async ({
  page,
}) => {
  const running = await start();
  await signIn(page, running);
  await importReport(page);
  const sent = searchRequests(page);

  // Nothing typed leaves the list as Clear does, with no line.
  await page.getByRole("button", { name: "Search" }).click();
  await expect(page.locator(".outcome")).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Clear", exact: true }),
  ).toBeDisabled();

  await page.getByLabel("Search messages").fill("!!!");
  await page.getByRole("button", { name: "Search" }).click();
  await expect(page.locator(".outcome")).toHaveText(
    "These words have nothing to search for, so this is the whole list.",
  );
  await expect(
    page.getByRole("list", { name: "Messages" }).getByRole("listitem"),
  ).toHaveCount(1);
  await expect(page.getByRole("navigation", { name: "Pages" })).toBeVisible();
  expect(sent).toHaveLength(0);
});

// The search form leads the view, right above the rows it searches, so a
// reader's eye goes from the words to what they found. Import has its own
// view.
test("the search form sits directly above the list", async ({ page }) => {
  const running = await start();
  await signIn(page, running);
  await importReport(page);

  await expect(page.getByRole("region", { name: "Import" })).toHaveCount(0);
  const form = (await page.getByRole("search").boundingBox())!;
  const list = (await page
    .getByRole("list", { name: "Messages" })
    .boundingBox())!;
  expect(form.y + form.height).toBeLessThanOrEqual(list.y);
});

// The search field says what it searches and how it matches, in a hint that
// takes the whole row below the field, so at 360 px it doesn't wrap into a
// narrow column. The filters come below the hint. At 1280 px Search and
// Clear sit level with the field. At 360 px the field takes the whole row,
// and Search and Clear share a row between the hint and the filters.
for (const width of [1280, 360]) {
  test(`at ${width} px the search field says what it searches`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 });
    const running = await start();
    await signIn(page, running);
    const field = page.getByLabel("Search messages");
    await expect(field).toHaveAccessibleDescription(
      "Searches subject, sender, recipients, text, and attachment names. Capital letters don't matter; accents do.",
    );
    const input = (await field.boundingBox())!;
    const hint = (await page.getByText("Searches subject").boundingBox())!;
    const group = (await filters(page).boundingBox())!;
    const [search, clear] = await Promise.all(
      ["Search", "Clear"].map(
        async (name) =>
          (await page
            .getByRole("button", { name, exact: true })
            .boundingBox())!,
      ),
    );
    expect(hint.x).toBeCloseTo(input.x, 0);
    expect(hint.y).toBeGreaterThanOrEqual(input.y + input.height);
    expect(group.x).toBeCloseTo(input.x, 0);
    for (const button of [search, clear]) {
      expect(button.height).toBeCloseTo(input.height, 0);
    }
    if (width === 1280) {
      for (const button of [search, clear]) {
        expect(button.y).toBeCloseTo(input.y, 0);
      }
      expect(hint.x + hint.width).toBeGreaterThan(clear.x);
      expect(group.y).toBeGreaterThanOrEqual(hint.y + hint.height);
    } else {
      expect(input.width).toBeCloseTo(hint.width, 0);
      expect(search.x).toBeCloseTo(input.x, 0);
      expect(search.y).toBeGreaterThanOrEqual(hint.y + hint.height);
      expect(clear.y).toBeCloseTo(search.y, 0);
      expect(clear.x).toBeGreaterThanOrEqual(search.x + search.width);
      expect(group.y).toBeGreaterThanOrEqual(search.y + search.height);
    }
  });
}

// Focus goes from the words to Search and Clear, then through the filters in
// the order the outcome line names them. At 360 px the form shows in the
// same order, so focus never jumps back up the page.
for (const width of [1280, 360]) {
  test(`at ${width} px Search and Clear come between the words and the filters in tab order`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 });
    const running = await start();
    await signIn(page, running);
    // Clear is off until there is something to clear, and Tab skips it.
    await field(page, "Search messages").fill(WORD);

    const order: [string, Locator][] = [
      ["Search messages", field(page, "Search messages")],
      ["Search", page.getByRole("button", { name: "Search", exact: true })],
      ["Clear", page.getByRole("button", { name: "Clear", exact: true })],
      ["From", chip(page, "From")],
      ["To", chip(page, "To")],
      ["Subject", chip(page, "Subject")],
      ["Attachment name", chip(page, "Attachment name")],
      ["Date", chip(page, "Date")],
      ["Has attachments", attachmentsToggle(page)],
    ];

    if (width === 360) {
      // Top to bottom, and left to right on a shared row.
      const boxes = await Promise.all(
        order.map(async ([name, locator]) => ({
          name,
          ...(await locator.boundingBox())!,
        })),
      );
      const shown = boxes
        .sort((a, b) => Math.round(a.y) - Math.round(b.y) || a.x - b.x)
        .map(({ name }) => name);
      expect(shown).toEqual(order.map(([name]) => name));
    }

    await order[0][1].focus();
    for (let index = 1; index < order.length; index++) {
      await page.keyboard.press("Tab");
      await expect(order[index][1], order[index][0]).toBeFocused();
    }
  });
}

// A search leaves the page where it is, even when the results start below
// the window.
test("at 1280 px a search doesn't scroll", async ({ page }) => {
  // Without motion, a scroll would have happened by the time the line shows.
  await page.emulateMedia({ reducedMotion: "reduce" });
  // Short enough that the results start below it.
  await page.setViewportSize({ width: 1280, height: 240 });
  const running = await start();
  await signIn(page, running);
  await importNumbered(page, running, 3);
  await field(page, "Search messages").fill("body");
  await searchUntilAll(page, "3 messages match.");

  await page.evaluate(() => window.scrollTo(0, 0));
  const answered = page.waitForResponse("**/api/search");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await answered;
  await expect(page.locator(".outcome")).toHaveText("3 messages match.");
  const row = (await results(page)
    .getByRole("listitem")
    .first()
    .boundingBox())!;
  expect(row.y).toBeGreaterThan(240);
  expect(await page.evaluate(() => window.scrollY)).toBe(0);
});

test("each filter finds exactly its messages, newest first", async ({
  page,
}) => {
  const running = await start();
  await signIn(page, running);
  await importSearchSet(page, running, [
    "anna-com-bericht",
    "anna-com-vertrag",
    "anna-com-rueckfrage",
    "anna-org-apfelernte",
    "bob-com-termin",
    "carol-rechnung",
    "attacker-zahlung",
    "entwurf",
  ]);

  await setDays(page, "2000-01-01", "");
  await expect(chip(page, "Date")).toHaveAccessibleName(
    "Date: 1 Jan 2000 or later",
  );
  await searchUntilAll(page, "8 messages match.");

  // Each sets one filter, which searches at once, after any words.
  const cases: {
    name: string;
    words?: string;
    filter?: [string, string];
    days?: [string, string];
    hasAttachments?: true;
    expected: string[];
  }[] = [
    {
      name: "a complete address in From",
      filter: ["From", "anna@example.com"],
      expected: ["Rueckfrage", "Vertrag", "Planung"],
    },
    {
      // Not mail.example.com, and not attacker-example.com.
      name: "a domain in From",
      filter: ["From", "example.com"],
      expected: ["Rueckfrage", "Termin", "Vertrag", "Planung"],
    },
    {
      name: "a word in From",
      filter: ["From", "anna"],
      expected: ["Rueckfrage", "Apfelernte", "Vertrag", "Planung"],
    },
    {
      name: "an address in To",
      filter: ["To", "anna@example.com"],
      expected: ["Zahlung", "Termin"],
    },
    {
      name: "Subject",
      filter: ["Subject", "termin"],
      expected: ["Termin"],
    },
    {
      // Entwurf's body says Vertragsentwurf, but its attachment is Notizen.csv.
      name: "Attachment name",
      filter: ["Attachment name", "vertrag"],
      expected: ["Vertrag"],
    },
    {
      // A 23-hour day: from 00:00 +01:00 to 00:00 +02:00.
      name: "the day summer time starts",
      days: ["2026-03-29", "2026-03-29"],
      expected: ["Termin", "Vertrag"],
    },
    {
      // A 25-hour day: from 00:00 +02:00 to 00:00 +01:00.
      name: "the day summer time ends",
      days: ["2026-10-25", "2026-10-25"],
      expected: ["Rueckfrage", "Rechnung"],
    },
    {
      name: "Has attachments",
      hasAttachments: true,
      expected: ["Entwurf", "Vertrag"],
    },
    {
      name: "words and a filter together",
      words: "vertrag",
      filter: ["From", "anna"],
      expected: ["Vertrag"],
    },
  ];

  for (const { name, words, filter, days, hasAttachments, expected } of cases) {
    await test.step(name, async () => {
      await page.getByRole("button", { name: "Clear", exact: true }).click();
      await expect(field(page, "Search messages")).toHaveValue("");
      await expect(chip(page, "Date")).toHaveAccessibleName("Date");
      if (words !== undefined) {
        await field(page, "Search messages").fill(words);
      }
      if (filter !== undefined) await setFilter(page, ...filter);
      if (days !== undefined) await setDays(page, ...days);
      if (hasAttachments) await attachmentsToggle(page).click();
      await expect(subjects(page)).toHaveText(expected);
      const count = expected.length;
      await expect(
        page.getByText(
          `${count} ${count === 1 ? "message matches" : "messages match"}.`,
          { exact: true },
        ),
      ).toBeVisible();
    });
  }

  // The editor stays open at the day to change, and the chip stays unset.
  await test.step("a last day before the first day sends nothing", async () => {
    const sent = searchRequests(page);
    await page.getByRole("button", { name: "Clear", exact: true }).click();
    await setDays(page, "2026-03-30", "2026-03-29");
    const lastDay = editor(page, "Date").getByLabel("Last day", {
      exact: true,
    });
    await expect(lastDay).toBeFocused();
    await expect(lastDay).toHaveAccessibleDescription(
      "The last day is before the first day.",
    );
    await expect(lastDay).toHaveAttribute("aria-invalid", "true");
    await expect(chip(page, "Date")).toHaveAccessibleName("Date");
    expect(sent).toHaveLength(0);
    await page.keyboard.press("Escape");
    await expect(editor(page, "Date")).toBeHidden();
    // The refused days never reached the form, so it is empty again.
    await expect(
      page.getByRole("button", { name: "Clear", exact: true }),
    ).toBeDisabled();
  });

  await test.step("a form with nothing to search for shows the list", async () => {
    const sent = searchRequests(page);
    await field(page, "Search messages").fill("?! --");
    await setFilter(page, "From", "@");
    await expect(page.locator(".outcome")).toHaveText(
      "These words have nothing to search for, so this is the whole list.",
    );
    await expect(
      page.getByRole("list", { name: "Messages" }).getByRole("listitem"),
    ).toHaveCount(8);
    await expect(results(page)).toHaveCount(0);
    expect(sent).toHaveLength(0);
  });
});

test("Back from a result shows the same search and results, and a reload asks again", async ({
  page,
}) => {
  const running = await start();
  await signIn(page, running);
  await importNumbered(page, running, 51);

  await field(page, "Search messages").fill("body");
  await searchUntilAll(page, "51 messages match.");
  await expect(results(page).getByRole("listitem")).toHaveCount(50);

  const pager = page.getByRole("navigation", { name: "Pages" });
  await expect(pager).toContainText("1–50 of 51");
  await pager.getByRole("button", { name: "Next page" }).click();
  await expect(pager).toContainText("51–51 of 51");
  await expect(subjects(page)).toHaveText(["Message 1"]);
  await expect(page).toHaveTitle("Search results, page 2 · MailArkiv");

  const sent = searchRequests(page);

  await test.step("a result's message, then Back", async () => {
    const sheet = await openMessage(page, subjects(page).first());
    await expect(sheet).toContainText("Message 1");
    await page.goBack();
    await expect(sheet).toBeHidden();
    await expect(field(page, "Search messages")).toHaveValue("body");
    await expect(pager).toContainText("51–51 of 51");
    await expect(subjects(page)).toHaveText(["Message 1"]);
  });

  await test.step("a result's message, then Close", async () => {
    const sheet = await openMessage(page, subjects(page).first());
    await sheet.getByRole("button", { name: "Close" }).click();
    await expect(sheet).toBeHidden();
    await expect(field(page, "Search messages")).toHaveValue("body");
    await expect(pager).toContainText("51–51 of 51");
    await expect(subjects(page)).toHaveText(["Message 1"]);
  });

  await test.step("another page, then Back", async () => {
    await page.getByRole("link", { name: "Status" }).first().click();
    await expect(page.getByRole("heading", { name: "Status" })).toBeVisible();
    await page.goBack();
    await expect(field(page, "Search messages")).toHaveValue("body");
    await expect(page.getByText("51 messages match.")).toBeVisible();
    await expect(pager).toContainText("51–51 of 51");
    await expect(subjects(page)).toHaveText(["Message 1"]);
  });

  expect(sent).toHaveLength(0);

  // The tab's session storage restores the search on a reload too, where
  // its answer may be old, so a reload asks again for the page shown.
  await test.step("a reload", async () => {
    const answered = page.waitForResponse("**/api/search");
    await page.reload();
    await answered;
    await expect(field(page, "Search messages")).toHaveValue("body");
    await expect(pager).toContainText("51–51 of 51");
    await expect(subjects(page)).toHaveText(["Message 1"]);
    expect(sent).toHaveLength(1);
    expect(sent[0].postDataJSON()).toMatchObject({ words: "body", page: 2 });
  });

  await pager.getByRole("button", { name: "Previous page" }).click();
  await expect(pager).toContainText("1–50 of 51");
  await expect(results(page).getByRole("listitem")).toHaveCount(50);
  expect(sent).toHaveLength(2);
  expect(sent[1].postDataJSON()).toMatchObject({ words: "body", page: 1 });
});

test("words and filters reach only the request body", async ({ page }) => {
  const requested: string[] = [];
  page.on("request", (request) => requested.push(request.url()));
  const sent = searchRequests(page);

  const running = await start();
  await signIn(page, running);

  const markers: Record<string, string> = {
    From: "absendermarke",
    To: "empfaengermarke",
    Subject: "betreffmarke",
    "Attachment name": "anhangmarke",
  };
  await field(page, "Search messages").fill("wortmarke");
  // Each filter searches as it is set, with the words as typed.
  for (const [label, marker] of Object.entries(markers)) {
    await setFilter(page, label, marker);
  }
  await expect(page.locator(".outcome")).toHaveText(
    "No messages match. Filters in use: From, To, Subject, and Attachment name.",
  );

  expect(sent).toHaveLength(4);
  expect(sent[3].postDataJSON()).toMatchObject({
    words: "wortmarke",
    from: "absendermarke",
    to: "empfaengermarke",
    subject: "betreffmarke",
    attachment: "anhangmarke",
  });
  const addresses = [...requested, page.url()];
  for (const marker of ["wortmarke", ...Object.values(markers)]) {
    for (const address of addresses) {
      expect(address.toLowerCase()).not.toContain(marker);
    }
  }
});

test("the results header counts messages search can't include yet", async ({
  page,
}) => {
  // Each commit lands in the index, but the server never hears it did, so
  // it counts the messages as not indexed.
  const running = await start({ search: { faults: "after-commit=fail" } });
  await signIn(page, running);
  await importNumbered(page, running, 3);

  await field(page, "Search messages").fill("body");
  await expect(async () => {
    await page.getByRole("button", { name: "Search", exact: true }).click();
    await expect(page.locator(".outcome")).toHaveText(/^3 messages match\./, {
      timeout: 1_000,
    });
  }).toPass({ timeout: SEARCHABLE_WITHIN_MS });
  await expect(page.locator(".outcome")).toHaveText(
    "3 messages match. 3 messages can't be searched yet, because processing or indexing hasn't reached them.",
  );
  await expect(results(page).getByRole("listitem")).toHaveCount(3);
});

test("a search that runs out of time asks for more words or filters", async ({
  page,
}) => {
  const running = await start({ search: { faults: "during-search=fail" } });
  await signIn(page, running);

  await field(page, "Search messages").fill("body");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(
    page.getByText("This search took too long. Add words or filters.", {
      exact: true,
    }),
  ).toBeVisible();
});

test("without the search program, search says why and the list still works", async ({
  page,
}) => {
  const running = await start({ search: "missing" });
  await signIn(page, running);
  await importNumbered(page, running, 1);

  await field(page, "Search messages").fill("body");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(
    page.getByText(
      /^Search is unavailable\. The search process couldn't be started, such as when its program is missing\. (Search starts again at \d{2}:\d{2}:\d{2} \+0[12]:00|Search is starting again now)\. The list below still works\.$/,
    ),
  ).toBeVisible();

  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(
    page.getByRole("list", { name: "Messages" }).getByRole("listitem"),
  ).toHaveCount(1);
});
