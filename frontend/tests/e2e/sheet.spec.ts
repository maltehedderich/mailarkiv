import {
  expect,
  test,
  type Locator,
  type Page,
  type Request,
} from "@playwright/test";

import { EMAIL, hold, PASSWORD, signIn } from "./support/app";
import { importRead, type MailFile } from "./support/archive";
import { startServer, type TestServer } from "./support/server";
import { historyButton, messageSheet, settledSheet } from "./support/view";

// A message opens in a sheet over the list it came from. The list's address
// says which message is open, so Back closes the sheet, and a reload or a
// pasted address opens it again. Previous and Next, or K and J, step through
// the list and turn its pages, and the list behind shows where the reader is.

/** The list shows 50 rows a page. */
const PAGE_SIZE = 50;
/** Enough messages for a second page. */
const TWO_PAGES = PAGE_SIZE + 2;
// In every message's body, so a search for it finds them all.
const WORD = "quittung";

declare global {
  interface Window {
    __sheetCloses?: number;
  }
}

/**
 * Imports messages with subject `Message N`, one minute apart, so the list,
 * newest first, runs from Message `count` down to Message 1. Waits until
 * processing has read them, and returns each one's ID by its subject.
 */
async function importNumbered(
  page: Page,
  server: TestServer,
  count: number,
): Promise<Map<string, number>> {
  const files: MailFile[] = [];
  for (let n = 1; n <= count; n++) {
    const minute = String(n).padStart(2, "0");
    files.push({
      name: `message-${minute}.eml`,
      content: Buffer.from(
        `Date: Tue, 10 Nov 2026 09:${minute}:00 +0000\r\n` +
          `Subject: Message ${n}\r\n\r\n` +
          `Quittung ${n}.\r\n`,
      ),
    });
  }
  const byFile = await importRead(page, server, files);
  return new Map(
    [...byFile].map(([name, id]) => [
      `Message ${Number(/\d+/.exec(name)![0])}`,
      id,
    ]),
  );
}

function messages(page: Page) {
  return page.getByRole("list", { name: "Messages" });
}

function rowLink(list: Locator, subject: string) {
  return list.getByRole("link", { name: `Open ${subject}`, exact: true });
}

function pager(page: Page) {
  return page.getByRole("navigation", { name: "Pages" });
}

/** The sheet's place in the list, such as "Message 12 of 52". */
function position(sheet: Locator) {
  return sheet.getByText(/^Message [\d,]+ of [\d,]+$/);
}

function stepButton(sheet: Locator, direction: "Previous" | "Next") {
  return sheet.getByRole("button", {
    name: `${direction} message`,
    exact: true,
  });
}

/** Each row's link name and fill, in list order. */
function rowFills(list: Locator): Promise<{ name: string; fill: string }[]> {
  return list.getByRole("listitem").evaluateAll((items) =>
    items.map((item) => ({
      name:
        item.querySelector("a[aria-label]")?.getAttribute("aria-label") ?? "",
      fill: getComputedStyle(item).backgroundColor,
    })),
  );
}

/**
 * The rows with a fill. While the sheet is open that is only the row it
 * shows, marked as open, because the scrim keeps the pointer and focus off
 * the list.
 */
async function markedRows(list: Locator): Promise<string[]> {
  return (await rowFills(list))
    .filter(({ fill }) => fill !== "rgba(0, 0, 0, 0)")
    .map(({ name }) => name);
}

/** The fill of the row whose link has this name. */
async function rowFill(list: Locator, name: string): Promise<string> {
  const row = (await rowFills(list)).find((found) => found.name === name);
  if (row === undefined) throw new Error(`no row ${name}`);
  return row.fill;
}

/** Collects every request for a page of the list. */
function listRequests(page: Page): Request[] {
  const sent: Request[] = [];
  page.on("request", (request) => {
    if (/\/api\/messages(\?.*)?$/.test(request.url())) sent.push(request);
  });
  return sent;
}

/** Counts the sheet's closings from here on, in window.__sheetCloses. */
async function countCloses(sheet: Locator) {
  await sheet.evaluate((dialog) => {
    window.__sheetCloses = 0;
    dialog.addEventListener("close", () => {
      window.__sheetCloses = (window.__sheetCloses ?? 0) + 1;
    });
  });
}

test.describe("over the message list", () => {
  let server: TestServer;

  test.beforeEach(async ({ page }) => {
    server = await startServer();
    await server.createAccount(EMAIL, PASSWORD);
    await signIn(page, server);
  });

  test.afterEach(async () => {
    await server.stop();
  });

  test("a row opens the sheet over the list in place, and Back closes it", async ({
    page,
  }) => {
    const ids = await importNumbered(page, server, TWO_PAGES);
    await page.reload();
    const list = messages(page);
    const sheet = messageSheet(page);

    // The 30th row is below the fold, so the list has scrolled to reach it.
    const row = rowLink(list, "Message 23");
    await row.scrollIntoViewIfNeeded();
    const scrolled = await page.evaluate(() => scrollY);
    expect(scrolled).toBeGreaterThan(0);

    // The sheet opens at once, before its content arrives, and the row shows
    // the click from then until the sheet closes.
    await test.step("the row stays marked from the click until Close", async () => {
      await page.mouse.move(0, 0);
      const rest = await rowFill(list, "Open Message 23");
      const content = await hold(
        page,
        `**/api/messages/${ids.get("Message 23")}/content`,
        { times: 1 },
      );

      await row.click();
      await page.mouse.move(0, 0);
      await expect.poll(() => rowFill(list, "Open Message 23")).not.toBe(rest);
      const marked = await rowFill(list, "Open Message 23");
      await expect(page).toHaveURL(
        `${server.origin}/?open=${ids.get("Message 23")}`,
      );
      await expect(sheet).toBeVisible();
      await expect(sheet.locator("[aria-busy]")).toHaveAttribute(
        "aria-busy",
        "true",
      );

      content.release();
      await settledSheet(sheet);
      await expect(
        sheet.getByRole("heading", { name: "Message 23" }),
      ).toBeVisible();
      expect(await rowFill(list, "Open Message 23")).toBe(marked);

      await sheet.getByRole("button", { name: "Close" }).click();
      await expect(sheet).toBeHidden();
      await expect.poll(() => rowFill(list, "Open Message 23")).toBe(rest);
    });

    await row.click();
    await expect(page).toHaveURL(
      `${server.origin}/?open=${ids.get("Message 23")}`,
    );
    await expect(sheet).toHaveAccessibleName("Message 23");
    await expect(position(sheet)).toHaveText("Message 30 of 52");
    await expect(list.getByRole("listitem")).toHaveCount(PAGE_SIZE);
    await expect.poll(() => markedRows(list)).toEqual(["Open Message 23"]);
    const mark = await rowFill(list, "Open Message 23");
    expect(await page.evaluate(() => scrollY)).toBe(scrolled);

    await page.goBack();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/`);
    await expect.poll(() => rowFill(list, "Open Message 23")).not.toBe(mark);
    expect(await page.evaluate(() => scrollY)).toBe(scrolled);

    // A row on another page keeps the page in its address, and the sheet
    // counts its place in the whole list.
    await pager(page).getByRole("link", { name: "Next page" }).click();
    await expect(page).toHaveURL(`${server.origin}/?page=2`);
    const last = rowLink(list, "Message 1");
    const opened = `/?page=2&open=${ids.get("Message 1")}`;
    await expect(last).toHaveAttribute("href", opened);
    await last.click();
    await expect(page).toHaveURL(`${server.origin}${opened}`);
    await expect(position(sheet)).toHaveText("Message 52 of 52");
    await page.goBack();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/?page=2`);
  });

  test("Previous and Next, and K and J, step through the list in one history entry", async ({
    page,
  }) => {
    const ids = await importNumbered(page, server, 3);
    await page.reload();
    const list = messages(page);
    const sheet = messageSheet(page);
    const previous = stepButton(sheet, "Previous");
    const next = stepButton(sheet, "Next");
    const announced = sheet.getByRole("status").filter({ hasText: /: / });

    await rowLink(list, "Message 3").click();
    await expect(sheet).toHaveAccessibleName("Message 3");
    await expect(position(sheet)).toHaveText("Message 1 of 3");
    // At an end the button stays focusable, so it says it's off with
    // aria-disabled.
    await expect(previous).toHaveAttribute("aria-disabled", "true");
    await expect(previous).not.toHaveAttribute("disabled");
    await expect(next).not.toHaveAttribute("aria-disabled");
    const listed = listRequests(page);

    await next.click();
    await expect(page).toHaveURL(
      `${server.origin}/?open=${ids.get("Message 2")}`,
    );
    await expect(sheet).toHaveAccessibleName("Message 2");
    await expect(position(sheet)).toHaveText("Message 2 of 3");
    await expect(announced).toHaveText("Message 2 of 3: Message 2");
    await expect(next).toBeFocused();
    await expect.poll(() => markedRows(list)).toEqual(["Open Message 2"]);

    await next.click();
    await expect(sheet).toHaveAccessibleName("Message 1");
    await expect(position(sheet)).toHaveText("Message 3 of 3");
    await expect(next).toHaveAttribute("aria-disabled", "true");
    await expect(previous).not.toHaveAttribute("aria-disabled");
    await expect.poll(() => markedRows(list)).toEqual(["Open Message 1"]);

    // Next at the end keeps focus and goes nowhere.
    await expect(next).toBeFocused();
    await page.keyboard.press("Enter");
    await settledSheet(sheet);
    await expect(next).toBeFocused();
    await expect(position(sheet)).toHaveText("Message 3 of 3");
    await expect(page).toHaveURL(
      `${server.origin}/?open=${ids.get("Message 1")}`,
    );

    await previous.click();
    await expect(sheet).toHaveAccessibleName("Message 2");
    await expect(position(sheet)).toHaveText("Message 2 of 3");
    await previous.click();
    await expect(sheet).toHaveAccessibleName("Message 3");
    await expect(position(sheet)).toHaveText("Message 1 of 3");

    // Focus is on Previous, in the sheet, so J and K step.
    await page.keyboard.press("j");
    await expect(sheet).toHaveAccessibleName("Message 2");
    await expect(position(sheet)).toHaveText("Message 2 of 3");
    await page.keyboard.press("j");
    await expect(sheet).toHaveAccessibleName("Message 1");
    await expect(position(sheet)).toHaveText("Message 3 of 3");
    await page.keyboard.press("k");
    await expect(sheet).toHaveAccessibleName("Message 2");
    await expect(position(sheet)).toHaveText("Message 2 of 3");
    // With a modifier the key is left to the browser and screen readers, so
    // only the K after it steps.
    await page.keyboard.press("Shift+J");
    await page.keyboard.press("k");
    await expect(sheet).toHaveAccessibleName("Message 3");
    await expect(position(sheet)).toHaveText("Message 1 of 3");

    // Each step replaced the sheet's entry and kept the list it shows.
    expect(listed).toHaveLength(0);
    await page.goBack();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/`);
    await expect(list.getByRole("listitem")).toHaveCount(3);
  });

  test("Next past a page's last row turns the list and keeps the sheet open", async ({
    page,
  }) => {
    const ids = await importNumbered(page, server, TWO_PAGES);
    await page.reload();
    const list = messages(page);
    const sheet = messageSheet(page);
    const previous = stepButton(sheet, "Previous");
    const next = stepButton(sheet, "Next");

    await rowLink(list, "Message 3").click();
    await expect(sheet).toHaveAccessibleName("Message 3");
    await expect(position(sheet)).toHaveText("Message 50 of 52");
    await countCloses(sheet);

    await next.click();
    await expect(page).toHaveURL(
      `${server.origin}/?page=2&open=${ids.get("Message 2")}`,
    );
    await expect(sheet).toHaveAccessibleName("Message 2");
    await expect(position(sheet)).toHaveText("Message 51 of 52");
    await expect(pager(page)).toContainText("51–52 of 52");
    await expect.poll(() => markedRows(list)).toEqual(["Open Message 2"]);

    // Previous on the first row turns back and opens the page's last.
    await previous.click();
    await expect(page).toHaveURL(
      `${server.origin}/?open=${ids.get("Message 3")}`,
    );
    await expect(sheet).toHaveAccessibleName("Message 3");
    await expect(position(sheet)).toHaveText("Message 50 of 52");
    await expect(pager(page)).toContainText("1–50 of 52");
    await expect.poll(() => markedRows(list)).toEqual(["Open Message 3"]);

    await next.click();
    await expect(page).toHaveURL(
      `${server.origin}/?page=2&open=${ids.get("Message 2")}`,
    );
    await expect(position(sheet)).toHaveText("Message 51 of 52");
    expect(await page.evaluate(() => window.__sheetCloses)).toBe(0);

    // Back closes the sheet on the page the reader ended on.
    await page.goBack();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/?page=2`);
    await expect(pager(page)).toContainText("51–52 of 52");
    await expect(list.getByRole("listitem")).toHaveCount(2);
  });

  test("stepping through search results turns their pages, and no address holds the words", async ({
    page,
  }) => {
    const addresses: string[] = [];
    page.on("request", (request) => addresses.push(request.url()));
    page.on("framenavigated", (frame) => addresses.push(frame.url()));
    await importNumbered(page, server, TWO_PAGES);
    await page.reload();
    const sheet = messageSheet(page);
    const previous = stepButton(sheet, "Previous");
    const next = stepButton(sheet, "Next");
    const results = page.getByRole("list", { name: "Search results" });
    const links = results.getByRole("link", { name: /^Open / });
    const subjects = async () =>
      (
        await links.evaluateAll((found) =>
          found.map((link) => link.getAttribute("aria-label")),
        )
      ).map((label) => label?.replace(/^Open /, ""));

    const field = page.getByLabel("Search messages", { exact: true });
    await field.fill(WORD);
    // Processing and indexing may not have reached every message yet.
    await expect(async () => {
      await page.getByRole("button", { name: "Search", exact: true }).click();
      await expect(page.getByText("52 messages match.")).toBeVisible({
        timeout: 1_000,
      });
      await expect(page.getByText(/searched yet/)).toHaveCount(0);
    }).toPass({ timeout: 60_000 });
    await expect(links).toHaveCount(PAGE_SIZE);
    const first = await subjects();

    await links.nth(PAGE_SIZE - 2).click();
    await expect(page).toHaveURL(/\/\?open=\d+$/);
    await expect(sheet).toHaveAccessibleName(first[PAGE_SIZE - 2]!);
    await expect(position(sheet)).toHaveText("Message 49 of 52");
    await countCloses(sheet);

    await next.click();
    await expect(sheet).toHaveAccessibleName(first[PAGE_SIZE - 1]!);
    await expect(position(sheet)).toHaveText("Message 50 of 52");

    await next.click();
    await expect(pager(page)).toContainText("51–52 of 52");
    await expect(links).toHaveCount(2);
    const second = await subjects();
    await expect(sheet).toHaveAccessibleName(second[0]!);
    await expect(position(sheet)).toHaveText("Message 51 of 52");
    await expect(page).toHaveURL(/\/\?open=\d+$/);
    await expect.poll(() => markedRows(results)).toEqual([`Open ${second[0]}`]);

    await previous.click();
    await expect(pager(page)).toContainText("1–50 of 52");
    await expect(sheet).toHaveAccessibleName(first[PAGE_SIZE - 1]!);
    await expect(position(sheet)).toHaveText("Message 50 of 52");

    await next.click();
    await expect(pager(page)).toContainText("51–52 of 52");
    await expect(sheet).toHaveAccessibleName(second[0]!);
    expect(await page.evaluate(() => window.__sheetCloses)).toBe(0);

    // Back closes the sheet over the results the reader ended on.
    await page.goBack();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/`);
    await expect(field).toHaveValue(WORD);
    await expect(pager(page)).toContainText("51–52 of 52");
    await expect(links).toHaveCount(2);

    expect(addresses.length).toBeGreaterThan(0);
    for (const address of addresses) {
      expect(address.toLowerCase()).not.toContain(WORD);
    }
  });

  test("closing gives focus to the row of the message shown last", async ({
    page,
  }) => {
    await importNumbered(page, server, TWO_PAGES);
    await page.reload();
    const list = messages(page);
    const sheet = messageSheet(page);

    await rowLink(list, "Message 52").click();
    await expect(
      sheet.getByRole("heading", { name: "Message 52" }),
    ).toBeFocused();
    // Twenty rows down, past the fold, where the sheet's steps scrolled the
    // list behind it.
    for (let number = 2; number <= 20; number++) {
      await page.keyboard.press("j");
      await expect(position(sheet)).toHaveText(`Message ${number} of 52`);
    }
    await expect(sheet).toHaveAccessibleName("Message 33");
    await expect(rowLink(list, "Message 33")).toBeInViewport();

    await sheet.getByRole("button", { name: "Close" }).click();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/`);
    await expect(rowLink(list, "Message 33")).toBeFocused();
    await expect(rowLink(list, "Message 33")).toBeInViewport();
  });

  test("a reload or an old address opens the sheet over the list", async ({
    page,
  }) => {
    const ids = await importNumbered(page, server, 3);
    await page.reload();
    const list = messages(page);
    const sheet = messageSheet(page);
    const id = ids.get("Message 2")!;
    const opened = `${server.origin}/?open=${id}`;

    await test.step("a reload", async () => {
      await rowLink(list, "Message 2").click();
      await expect(sheet).toHaveAccessibleName("Message 2");
      // A reload right after the click can still load the address before it.
      await expect(page).toHaveURL(opened);
      await page.reload();
      await expect(page).toHaveURL(opened);
      await expect(sheet).toHaveAccessibleName("Message 2");
      await expect(position(sheet)).toHaveText("Message 2 of 3");
      await expect(list.getByRole("listitem")).toHaveCount(3);

      // The tab now starts on the sheet's address, and Back within it still
      // closes what the last entry opened.
      await historyButton(page).click();
      const drawer = page.getByRole("dialog", { name: /^History of / });
      await expect(drawer).toBeVisible();
      await page.goBack();
      await expect(drawer).toBeHidden();
      await expect(sheet).toHaveAccessibleName("Message 2");
      await expect(page).toHaveURL(opened);

      await sheet.getByRole("button", { name: "Close" }).click();
      await expect(sheet).toBeHidden();
      await expect(page).toHaveURL(`${server.origin}/`);
      await expect(rowLink(list, "Message 2")).toBeFocused();
    });

    await test.step("the full page's old address", async () => {
      await page.goto(`${server.origin}/messages/${id}`);
      await expect(page).toHaveURL(opened);
      await expect(sheet).toHaveAccessibleName("Message 2");
      await expect(list.getByRole("listitem")).toHaveCount(3);
      // The redirect took the old address's place, so Back leaves both.
      await page.goBack();
      await expect(page).toHaveURL(`${server.origin}/`);
      await expect(sheet).toBeHidden();
    });

    await test.step("the old address of its history", async () => {
      await page.goto(`${server.origin}/messages/${id}?history`);
      await expect(page).toHaveURL(`${opened}&message=${id}`);
      const drawer = page.getByRole("dialog", { name: /^History of / });
      await expect(drawer).toBeVisible();
      await expect(sheet).toHaveAccessibleName("Message 2");
      // The drawer is on top, so its Close takes the click, and the sheet
      // stays under it.
      await drawer.getByRole("button", { name: "Close" }).click();
      await expect(drawer).toBeHidden();
      await expect(sheet).toHaveAccessibleName("Message 2");
      await expect(page).toHaveURL(opened);

      // History opened from the sheet adds its own entry, so Back closes
      // History first.
      await historyButton(page).click();
      await expect(drawer).toBeVisible();
      await expect(page).toHaveURL(`${opened}&message=${id}`);
      await page.goBack();
      await expect(drawer).toBeHidden();
      await expect(sheet).toHaveAccessibleName("Message 2");
      await expect(page).toHaveURL(opened);
    });
  });

  test("History reached by Forward closes back to the sheet's entry", async ({
    page,
  }) => {
    const ids = await importNumbered(page, server, 3);
    await page.reload();
    const sheet = messageSheet(page);
    const drawer = page.getByRole("dialog", { name: /^History of / });
    const id = ids.get("Message 2")!;
    const opened = `${server.origin}/?open=${id}`;

    await rowLink(messages(page), "Message 2").click();
    await expect(sheet).toHaveAccessibleName("Message 2");
    await historyButton(page).click();
    await expect(drawer).toBeVisible();
    await page.goBack();
    await expect(drawer).toBeHidden();
    await expect(page).toHaveURL(opened);
    await expect(sheet).toBeVisible();
    await page.goForward();
    await expect(drawer).toBeVisible();
    await expect(page).toHaveURL(`${opened}&message=${id}`);

    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
    await expect(sheet).toHaveAccessibleName("Message 2");
    await expect(page).toHaveURL(opened);
    // The drawer's entry is left for Forward, so Back next closes the sheet.
    await page.goBack();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/`);
  });

  test("History during a step opens the history of the message stepped to", async ({
    page,
  }) => {
    const ids = await importNumbered(page, server, 3);
    await page.reload();
    const sheet = messageSheet(page);
    const drawer = page.getByRole("dialog", { name: /^History of / });
    const id = ids.get("Message 2")!;
    const stepped = `${server.origin}/?open=${id}`;

    await rowLink(messages(page), "Message 3").click();
    await expect(sheet).toHaveAccessibleName("Message 3");
    // Each navigation reads the session again, so the step's address waits
    // on it.
    const session = await hold(page, "**/api/session", { times: 1 });
    await page.keyboard.press("j");
    await expect(position(sheet)).toHaveText("Message 2 of 3");
    expect(page.url()).toBe(`${server.origin}/?open=${ids.get("Message 3")}`);

    await historyButton(page).click();
    await expect(drawer).toBeVisible();
    await expect(page).toHaveURL(`${stepped}&message=${id}`);
    session.release();
    await expect(sheet).toHaveAccessibleName("Message 2");

    // The step landed before the drawer's entry was added, so Back shows the
    // message the history is for.
    await page.goBack();
    await expect(drawer).toBeHidden();
    await expect(page).toHaveURL(stepped);
    await expect(sheet).toHaveAccessibleName("Message 2");
    await page.goBack();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/`);
  });

  test("a step before the sheet's address lands keeps the list behind the sheet", async ({
    page,
  }) => {
    const ids = await importNumbered(page, server, 3);
    await page.reload();
    const list = messages(page);
    const sheet = messageSheet(page);
    await expect(list.getByRole("listitem")).toHaveCount(3);

    // The sheet shows the message while its address waits on the session.
    const session = await hold(page, "**/api/session", { times: 1 });
    await rowLink(list, "Message 3").click();
    await expect(sheet).toHaveAccessibleName("Message 3");
    expect(page.url()).toBe(`${server.origin}/`);
    await page.keyboard.press("j");
    await expect(page).toHaveURL(
      `${server.origin}/?open=${ids.get("Message 2")}`,
    );
    session.release();
    await expect(sheet).toHaveAccessibleName("Message 2");

    await page.keyboard.press("Escape");
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/`);
    await expect(rowLink(list, "Message 2")).toBeFocused();
  });

  test("History before the sheet's address lands keeps the list behind the sheet", async ({
    page,
  }) => {
    const ids = await importNumbered(page, server, 3);
    await page.reload();
    const list = messages(page);
    const sheet = messageSheet(page);
    const drawer = page.getByRole("dialog", { name: /^History of / });
    const id = ids.get("Message 3")!;
    const opened = `${server.origin}/?open=${id}`;
    await expect(list.getByRole("listitem")).toHaveCount(3);

    const session = await hold(page, "**/api/session", { times: 1 });
    await rowLink(list, "Message 3").click();
    await expect(sheet).toHaveAccessibleName("Message 3");
    expect(page.url()).toBe(`${server.origin}/`);
    await historyButton(page).click();
    await expect(drawer).toBeVisible();
    await expect(page).toHaveURL(`${opened}&message=${id}`);
    session.release();

    await page.goBack();
    await expect(drawer).toBeHidden();
    await expect(page).toHaveURL(opened);
    await page.goBack();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${server.origin}/`);
  });

  test("a session read that fails during a step doesn't stop stepping", async ({
    page,
  }) => {
    await importNumbered(page, server, 3);
    await page.reload();
    const sheet = messageSheet(page);

    await rowLink(messages(page), "Message 3").click();
    await expect(sheet).toHaveAccessibleName("Message 3");
    await page.route("**/api/session", (route) => route.abort(), {
      times: 1,
    });
    await page.keyboard.press("j");
    await expect(sheet).toHaveAccessibleName("Message 2");
    await expect(position(sheet)).toHaveText("Message 2 of 3");
    await expect(stepButton(sheet, "Next")).not.toHaveAttribute(
      "aria-disabled",
    );

    await page.keyboard.press("j");
    await expect(sheet).toHaveAccessibleName("Message 1");
    await expect(position(sheet)).toHaveText("Message 3 of 3");
    await expect(messages(page).getByRole("listitem")).toHaveCount(3);
  });

  test("a search page that fails during a step leaves the sheet where it was", async ({
    page,
  }) => {
    const ids = await importNumbered(page, server, TWO_PAGES);
    await page.reload();
    const sheet = messageSheet(page);
    const results = page.getByRole("list", { name: "Search results" });
    const links = results.getByRole("link", { name: /^Open / });
    const address = `${server.origin}/?open=${ids.get("Message 2")}`;

    await page.getByLabel("Search messages", { exact: true }).fill(WORD);
    // Processing and indexing may not have reached every message yet.
    await expect(async () => {
      await page.getByRole("button", { name: "Search", exact: true }).click();
      await expect(page.getByText("52 messages match.")).toBeVisible({
        timeout: 1_000,
      });
    }).toPass({ timeout: 60_000 });
    await links.nth(PAGE_SIZE - 1).click();
    await expect(position(sheet)).toHaveText("Message 50 of 52");
    await stepButton(sheet, "Next").click();
    await expect(pager(page)).toContainText("51–52 of 52");
    // Results come newest first, as the list does. The sheet names the message
    // before the turn's last navigation lands, and ignores a step until then.
    await expect(sheet).toHaveAccessibleName("Message 2");
    await expect(page).toHaveURL(address);
    await settledSheet(sheet);

    // The list shows again under the failed search, and its first page ends
    // with Message 3. The sheet stays on the message it was on.
    await page.route("**/api/search", (route) => route.abort(), { times: 1 });
    await stepButton(sheet, "Previous").click();
    await expect(page.getByText("Search didn't finish.")).toBeVisible();
    await expect(messages(page).getByRole("listitem")).toHaveCount(PAGE_SIZE);
    await settledSheet(sheet);
    await expect(sheet).toHaveAccessibleName("Message 2");
    await expect(page).toHaveURL(address);
  });

  test("a slow message holds up neither the next one nor the sheet opened again", async ({
    page,
  }) => {
    const ids = await importNumbered(page, server, 3);
    await page.reload();
    const list = messages(page);
    const sheet = messageSheet(page);
    // Message 2's read never answers.
    const slow = `**/api/messages/${ids.get("Message 2")}/content`;
    await page.route(slow, () => {});

    await rowLink(list, "Message 3").click();
    await expect(sheet).toHaveAccessibleName("Message 3");
    await page.keyboard.press("j");
    await expect(position(sheet)).toHaveText("Message 2 of 3");
    await page.keyboard.press("j");
    await expect(sheet).toHaveAccessibleName("Message 1");
    await expect(position(sheet)).toHaveText("Message 3 of 3");

    await page.keyboard.press("k");
    await expect(position(sheet)).toHaveText("Message 2 of 3");
    await page.keyboard.press("Escape");
    await expect(sheet).toBeHidden();
    await rowLink(list, "Message 3").click();
    await expect(sheet).toHaveAccessibleName("Message 3");
  });

  test("closing while a page turns gives focus to the list's heading", async ({
    page,
  }) => {
    await importNumbered(page, server, TWO_PAGES);
    await page.reload();
    const sheet = messageSheet(page);

    await rowLink(messages(page), "Message 3").click();
    await expect(position(sheet)).toHaveText("Message 50 of 52");
    const nextPage = await hold(page, /\/api\/messages\?page=2$/, {
      times: 1,
    });
    await page.keyboard.press("j");
    await expect(page).toHaveURL(`${server.origin}/?page=2`);

    // Neither the row that opened the sheet nor the one it was on is on the
    // page that arrives.
    await page.keyboard.press("Escape");
    await expect(sheet).toBeHidden();
    nextPage.release();
    await expect(pager(page)).toContainText("51–52 of 52");
    await expect(
      page.getByRole("heading", { level: 1, name: "Messages" }),
    ).toBeFocused();
  });
});
