import { expect, test, type Page } from "@playwright/test";

import { EMAIL, PASSWORD, signIn, tabTo } from "./support/app";
import { startImap, type ImapServer } from "./support/imap";
import { startServer, type TestServer } from "./support/server";
import {
  connect,
  expectState,
  folderChoice,
  MAILBOX,
  REMOVAL_WARNING,
} from "./support/sources";
import { expectAccessible } from "./support/wcag";

// Every sources screen has no sideways scroll at 360 px and meets WCAG 2.2 AA
// in both themes.

let server: TestServer;
let imap: ImapServer;

test.beforeEach(async () => {
  imap = await startImap({
    ...MAILBOX,
    folders: [
      { name: "INBOX", messages: 2 },
      { name: "Gesendete Objekte", messages: 1 },
    ],
  });
  server = await startServer({ collection: { caFile: imap.caFile } });
  await server.createAccount(EMAIL, PASSWORD);
});

test.afterEach(async () => {
  await server.stop();
  await imap.stop();
});

/** Checks or unchecks Journal mailbox by keyboard alone. */
async function toggleJournalMailbox(page: Page, checked: boolean) {
  const box = page.getByRole("checkbox", { name: "Journal mailbox" });
  await expect(box).toBeChecked({ checked: !checked });
  await tabTo(page, box);
  await page.keyboard.press("Space");
  await expect(box).toBeChecked({ checked });
}

/**
 * Opens each sources screen in turn and runs check on each: the empty
 * list, the add form plain, with field problems, and with a failed check,
 * the folder choice, a source, its edit form, its remove confirmation, and
 * the list with the source. Both forms are checked with Journal mailbox on.
 */
async function visitSourceScreens(
  page: Page,
  check: (screen: string) => Promise<void>,
) {
  await signIn(page, server);
  await page.goto(`${server.origin}/sources`);
  await expect(
    page.getByRole("heading", { name: "No sources yet" }),
  ).toBeVisible();
  await check("the empty sources list");

  await page.getByRole("link", { name: "Add a source" }).click();
  await expect(
    page.getByRole("heading", { name: "Connect to the mailbox" }),
  ).toBeVisible();
  await check("the add form");

  await page.getByRole("button", { name: "Connect" }).click();
  await expect(page.getByLabel("Server", { exact: true })).toHaveAttribute(
    "aria-invalid",
    "true",
  );
  await check("the add form with field problems");

  await connect(page, imap, { password: "not the mailbox password" });
  await expect(
    page.getByText("Sign-in rejected", { exact: true }),
  ).toBeVisible();
  await check("the add form with a failed check");

  await connect(page, imap);
  await expect(folderChoice(page).getByRole("checkbox")).toHaveCount(2);
  await toggleJournalMailbox(page, true);
  await check("the folder choice");
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(
    page.getByRole("dialog", { name: "Discard this source?" }),
  ).toBeVisible();
  await check("the discard confirmation");
  await page.getByRole("button", { name: "Keep editing" }).click();
  // Saved unmarked, so the edit form has a box to check.
  await toggleJournalMailbox(page, false);
  await page.getByLabel("Name", { exact: true }).fill("Anna");

  await page.getByRole("button", { name: "Save" }).click();
  await expectState(page, "Waiting", 20_000);
  await check("a source");

  await page.getByRole("button", { name: "Edit" }).click();
  await expect(page.getByText(REMOVAL_WARNING)).toBeVisible();
  await toggleJournalMailbox(page, true);
  await check("the edit form");
  await page.getByRole("button", { name: "Cancel" }).click();

  await page.getByRole("button", { name: "Remove", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Remove Anna?" });
  await expect(dialog).toBeVisible();
  await check("the remove confirmation");
  await dialog.getByRole("button", { name: "Cancel" }).click();

  await page.goto(`${server.origin}/sources`);
  await expect(page.getByRole("link", { name: "Anna" })).toBeVisible();
  await check("the sources list");
}

for (const width of [1280, 360]) {
  test(`the sources screens meet WCAG 2.2 AA in both themes at ${width} px`, async ({
    page,
  }) => {
    // Each screen is scanned twice.
    test.slow();
    await page.setViewportSize({ width, height: 800 });
    await visitSourceScreens(page, (screen) => expectAccessible(page, screen));
  });
}
