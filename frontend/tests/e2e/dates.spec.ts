import { expect, test, type Locator, type Page } from "@playwright/test";

import { EMAIL, PASSWORD, signIn, waitUntilIndexed } from "./support/app";
import { startServer, type TestServer } from "./support/server";
import { messageSheet } from "./support/view";

// A row's date starts on the edge of the "Date" head, marked or not, and
// gives its full time with the UTC offset on hover. A date that is the
// archive time is marked, and one note under the list says what the mark
// means while a marked row is on the page. A message's own date shows its
// seconds, and its offset on hover too.

const NOTE = "Marked dates show when MailArkiv first archived the message";

let server: TestServer;

test.beforeEach(async ({ page }) => {
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
  await page.setViewportSize({ width: 1440, height: 900 });
});

test.afterEach(async () => {
  await server.stop();
});

function rowOf(page: Page, subject: string): Locator {
  return page
    .getByRole("list", { name: "Messages" })
    .getByRole("listitem")
    .filter({
      has: page.getByRole("link", { name: `Open ${subject}`, exact: true }),
    });
}

/** Imports a message and waits until processing has read it. */
async function importMessage(page: Page, subject: string, headers = "") {
  const response = await page.request.post(`${server.origin}/api/imports`, {
    headers: { "MailArkiv-File-Name": `${subject}.eml` },
    data: Buffer.from(
      `From: anna@example.test\r\nSubject: ${subject}\r\n${headers}\r\nHello.\r\n`,
    ),
  });
  expect(response.status()).toBe(201);
  // A row names its message by the subject once processing has read it, and by
  // the file name, which starts with the subject here, until then.
  await waitUntilIndexed(page, server);
  await page.reload();
  await expect(rowOf(page, subject)).toHaveCount(1);
}

test("dates line up with their head, and a note explains the mark", async ({
  page,
}) => {
  await signIn(page, server);

  await importMessage(
    page,
    "Dated",
    "Date: Tue, 1 Sep 2020 10:00:00 +0200\r\n",
  );
  // The browser's time zone sets the hour, so only its shape is fixed.
  await expect(rowOf(page, "Dated").locator("time")).toHaveText(
    /^1 Sep 2020, \d\d:00$/,
  );
  await expect(rowOf(page, "Dated").locator("a:has(time)")).toHaveAttribute(
    "title",
    /^1 Sep 2020, \d\d:00:00 [+-]\d\d:\d\d$/,
  );
  await expect(rowOf(page, "Dated").getByTitle("Archive time")).toHaveCount(0);
  await expect(page.getByText(NOTE)).toHaveCount(0);

  await importMessage(page, "Undated");
  await expect(rowOf(page, "Undated").getByTitle("Archive time")).toHaveCount(
    1,
  );
  await expect(page.getByText(NOTE)).toBeVisible();

  const edges = await page.evaluate(() => {
    const left = (node: Node) => {
      const range = document.createRange();
      range.selectNodeContents(node);
      return range.getBoundingClientRect().left;
    };
    const head = [...document.querySelectorAll(".heads span")].find(
      (span) => span.textContent === "Date",
    )!;
    const times = document.querySelectorAll('[aria-label="Messages"] time');
    // A time holds only its visible text.
    return {
      head: left(head),
      times: [...times].map((time) => left(time.lastChild!)),
    };
  });
  expect(edges.times).toHaveLength(2);
  for (const time of edges.times) {
    expect(time).toBeCloseTo(edges.head, 0);
  }
});

test.describe("in a known time zone", () => {
  test.use({ timezoneId: "Europe/Berlin" });

  test("a message's date shows its seconds, and its offset only on hover", async ({
    page,
  }) => {
    await signIn(page, server);
    // The hour that repeats when the clocks go back, first and second time.
    await importMessage(
      page,
      "Summer",
      "Date: Sun, 25 Oct 2020 02:30:09 +0200\r\n",
    );
    await importMessage(
      page,
      "Winter",
      "Date: Sun, 25 Oct 2020 02:30:09 +0100\r\n",
    );

    for (const [subject, offset] of [
      ["Summer", "+02:00"],
      ["Winter", "+01:00"],
    ]) {
      await rowOf(page, subject)
        .getByRole("link", { name: `Open ${subject}` })
        .click();
      const sheet = messageSheet(page);
      const date = sheet
        .locator("dl > div")
        .filter({ has: page.getByText("Date", { exact: true }) })
        .locator("time");
      await expect(date).toHaveText("25 Oct 2020, 02:30:09");
      await date.hover();
      await expect(sheet.locator("time[title]:hover")).toHaveAttribute(
        "title",
        `25 Oct 2020, 02:30:09 ${offset}`,
      );
      await sheet.getByRole("button", { name: "Close" }).click();
      await expect(sheet).toBeHidden();
    }
  });
});
