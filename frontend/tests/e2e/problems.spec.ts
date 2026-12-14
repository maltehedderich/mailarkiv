import { expect, test, type Locator } from "@playwright/test";

import {
  collectMalformedSet,
  SOURCE,
  startMalformedSet,
  type MalformedSet,
} from "./support/malformed";
import { expectNoSidewaysScroll } from "./support/sources";
import { openMessage, viewedId } from "./support/view";

// The problem list holds exactly the messages processing read in part or
// couldn't read, in the list's order. Status counts them apart and links to
// the list. The list opens them in the sheet as the message list does, and
// opens their history in place.

let set: MalformedSet;

test.beforeEach(async () => {
  set = await startMalformedSet();
});

test.afterEach(async () => {
  await set.stop();
});

/** A label and its value in Status's Search or Processing facts. */
function fact(label: string, value: string): RegExp {
  return new RegExp(`${label}\\s*${value}(?![\\d,])`);
}

/**
 * The names of the rows with a fill. While the sheet is open that is only the
 * row it shows, marked as open, because the scrim keeps the pointer and focus
 * off the list.
 */
function markedRows(list: Locator): Promise<string[]> {
  return list
    .getByRole("listitem")
    .evaluateAll((items) =>
      items
        .filter(
          (item) =>
            getComputedStyle(item).backgroundColor !== "rgba(0, 0, 0, 0)",
        )
        .map(
          (item) =>
            item.querySelector("a[aria-label]")?.getAttribute("aria-label") ??
            "",
        ),
    );
}

test("the problem list holds exactly the problem messages", async ({
  page,
}) => {
  await collectMalformedSet(page, set);

  await test.step("Status shows the search states and the processing counts", async () => {
    // The screen shows what the server knew when it loaded, so it loads
    // again until every message is indexed.
    await page.goto(`${set.server.origin}/status`);
    const search = page.getByRole("region", { name: "Search" });
    await expect(async () => {
      await page.reload();
      await expect(search).toContainText(fact("Indexing", "Up to date"), {
        timeout: 1_000,
      });
      await expect(search).toContainText(fact("Waiting to be indexed", "0"), {
        timeout: 1_000,
      });
    }).toPass({ timeout: 20_000 });

    await expect(search).toContainText(fact("Search", "Available"));
    await expect(search).toContainText(fact("Search process restarts", "0"));
    const processing = page.getByRole("region", { name: "Processing" });
    await expect(processing).toContainText(fact("Not processed yet", "0"));
    await expect(processing).toContainText(
      fact("Processed with problems", "4"),
    );
    await expect(processing).toContainText(fact("Couldn't be read", "1"));
    // Messages with processing problems have their own list and don't count.
    await expect(
      page
        .getByRole("navigation", { name: "Main" })
        .getByRole("link", { name: "Status", exact: true }),
    ).toBeVisible();
    await expect(page.locator("body")).not.toContainText(/healthy/i);

    await processing.getByRole("link", { name: "Processing problems" }).click();
    await expect(page).toHaveURL(`${set.server.origin}/problems`);
  });

  await expect(
    page.getByRole("heading", { name: "Processing problems", level: 1 }),
  ).toBeVisible();

  // The unreadable message's list date is its archive time, after every
  // Date header in the set.
  const list = page.getByRole("list", { name: "Processing problems" });
  await expect(list.getByRole("link", { name: /^Open / })).toHaveText(
    [
      `${SOURCE}INBOX`,
      "Abgeschnitten",
      "Ohne Grenze",
      "Unbekannter Zeichensatz",
      "Bericht mit kaputtem Anhang",
    ].map((text) => new RegExp(text.replace(/[()]/g, "\\$&"))),
  );
  await expect(page.getByText("1–5 of 5")).toBeVisible();

  // A message opens over the problem list, and closing it goes back to it.
  const sheet = await openMessage(
    page,
    list.getByRole("link", { name: "Open Ohne Grenze" }),
  );
  await expect(page).toHaveURL(/\/problems\?open=\d+$/);
  const id = viewedId(page);
  const position = sheet.getByText(/^Message [\d,]+ of [\d,]+$/);
  await expect(sheet).toHaveAccessibleName("Ohne Grenze");
  await expect(position).toHaveText("Message 3 of 5");
  await expect.poll(() => markedRows(list)).toEqual(["Open Ohne Grenze"]);
  await sheet.getByRole("button", { name: "Close" }).click();
  await expect(sheet).toBeHidden();
  await expect(page).toHaveURL(/\/problems$/);
  await expect(page.getByText("1–5 of 5")).toBeVisible();

  await test.step("Next steps through the problem list, and Back closes the sheet on it", async () => {
    await list
      .getByRole("link", { name: "Open Ohne Grenze", exact: true })
      .click();
    await expect(page).toHaveURL(/\/problems\?open=\d+$/);
    await expect(sheet).toHaveAccessibleName("Ohne Grenze");
    await expect(position).toHaveText("Message 3 of 5");
    await sheet
      .getByRole("button", { name: "Next message", exact: true })
      .click();
    await expect(sheet).toHaveAccessibleName("Unbekannter Zeichensatz");
    await expect(position).toHaveText("Message 4 of 5");
    await expect
      .poll(() => markedRows(list))
      .toEqual(["Open Unbekannter Zeichensatz"]);

    await page.goBack();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(`${set.server.origin}/problems`);
    await expect(page.getByText("1–5 of 5")).toBeVisible();
    await expect(
      list.getByRole("link", {
        name: "Open Unbekannter Zeichensatz",
        exact: true,
      }),
    ).toBeFocused();
  });

  // A history opened over the problem list, as Status links to one, closes
  // back to it.
  await page.goto(`${set.server.origin}/problems?message=${id}`);
  const drawer = page.getByRole("dialog", { name: /^History of / });
  await expect(drawer).toBeVisible();
  await drawer.getByRole("button", { name: "Close" }).click();
  await expect(drawer).toBeHidden();
  await expect(page).toHaveURL(/\/problems$/);
  await expect(
    list.getByRole("link", { name: "Open Ohne Grenze" }),
  ).toBeFocused();

  await page.setViewportSize({ width: 360, height: 780 });
  await expectNoSidewaysScroll(page, "Processing problems");
});
