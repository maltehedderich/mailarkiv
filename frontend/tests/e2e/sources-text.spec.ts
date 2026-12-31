import { expect, test, type Locator, type Page } from "@playwright/test";

import { EMAIL, expectNoSidewaysScroll, PASSWORD, signIn } from "./support/app";
import { startImap, type ImapServer } from "./support/imap";
import { startServer, type TestServer } from "./support/server";
import { connect, expectState, folderChoice, MAILBOX } from "./support/sources";
import { messageSheet, openHistory } from "./support/view";

// Folder names come from the mail server, so they're untrusted. Markup shows
// as text, a bidi override shows as its code, and a long name is cut in its
// middle, on every screen that names a folder. Nothing runs.

const MARKUP = "<img src=x onerror=alert(1)>";
const OVERRIDE = "Rechnungen‮fdp.exe";
const LONG =
  `Ablage ${"Projektunterlagen ".repeat(15)}`.padEnd(290, "x") + " Ende 2026";
const FOLDERS = [MARKUP, OVERRIDE, LONG];

let imap: ImapServer;
let server: TestServer;
let dialogs: string[];

test.beforeEach(async ({ page }) => {
  expect(LONG).toHaveLength(300);
  imap = await startImap({
    ...MAILBOX,
    folders: FOLDERS.map((name) => ({ name, messages: 1 })),
  });
  server = await startServer({ collection: { caFile: imap.caFile } });
  await server.createAccount(EMAIL, PASSWORD);
  dialogs = [];
  page.on("dialog", (dialog) => {
    dialogs.push(dialog.message());
    void dialog.dismiss();
  });
});

test.afterEach(async () => {
  await server.stop();
  await imap.stop();
});

/** Markup as text and the override as a code, never as themselves. */
async function expectPlainText(scope: Locator) {
  await expect(scope).toContainText(MARKUP);
  await expect(scope).toContainText("RechnungenU+202Efdp.exe");
  expect(await scope.textContent()).not.toContain("‮");
  await expect(scope.locator("img, script")).toHaveCount(0);
}

/** The long name has all its text, with its start cut short on screen. */
async function expectCut(scope: Locator) {
  const name = scope.locator("bdi", { hasText: LONG.slice(0, 40) }).first();
  await expect(name).toContainText(" Ende 2026");
  await expect
    .poll(
      () =>
        name.evaluate((bdi) => {
          const start = bdi.querySelector(".start");
          if (start === null) return false;
          return (
            start.querySelector(".rest") !== null ||
            start.classList.contains("hidden") ||
            start.scrollWidth > start.clientWidth
          );
        }),
      { message: "the long folder name is cut" },
    )
    .toBe(true);
}

async function expectNothingRan(page: Page) {
  expect(dialogs).toEqual([]);
  await expect(page.locator("img")).toHaveCount(0);
}

test("hostile and long folder names show as text on every screen", async ({
  page,
}) => {
  await signIn(page, server);
  await page.goto(`${server.origin}/sources?add`);
  await connect(page, imap);

  const choice = folderChoice(page);
  await expect(choice.getByRole("checkbox")).toHaveCount(4);
  await expectPlainText(choice);
  await expectCut(choice);
  await expectNoSidewaysScroll(page, "the folder choice");
  for (const name of [MARKUP, "RechnungenU+202Efdp.exe", LONG]) {
    await expect(
      choice.getByRole("checkbox", { name, exact: true }),
    ).toBeChecked();
  }
  await page.getByRole("textbox", { name: "Name", exact: true }).fill("Anna");
  await page.getByRole("button", { name: "Save", exact: true }).click();

  // The source's page.
  await expect(page).toHaveURL(/\/sources\/\d+$/);
  await expectState(page, "Waiting", 20_000);
  const folders = page.getByRole("region", { name: "Folders" });
  await expectPlainText(folders);
  await expectCut(folders);
  await expectNoSidewaysScroll(page, "the source");

  // The sources list names folders only for a source in trouble, and the first
  // three of those.
  await page.goto(`${server.origin}/sources`);
  const source = page.getByRole("listitem").filter({ hasText: "Anna" });
  await expect(source).toContainText(`${MAILBOX.user} on ${imap.host}`);
  await expect(source).not.toContainText(MARKUP);
  await page.route("**/api/sources", async (route) => {
    const response = await route.fetch();
    const answer = await response.json();
    Object.assign(answer.sources[0], {
      state: "needs_attention",
      next_sync_at: null,
      failure: {
        category: "sign_in_rejected",
        since: "2026-11-20T08:15:00.000Z",
        failed_attempts: 1,
        last_at: "2026-11-20T08:15:00.000Z",
        reply: null,
      },
      folders: [...FOLDERS, "Archiv", "INBOX"],
    });
    await route.fulfill({ response, json: answer });
  });
  await page.reload();
  await expect(source).toContainText("Needs attention");
  await expectPlainText(source);
  await expectCut(source);
  await expect(source).toContainText("and 2 more");
  await expect(source).not.toContainText("Archiv,");
  await expect(source).not.toContainText("INBOX");
  await expectNoSidewaysScroll(page, "the sources list");
  await page.unroute("**/api/sources");

  // A message row names its folder only until processing reads the message,
  // so each folder is checked in a history: whole in its entry, and cut in
  // its title.
  await page.goto(server.origin);
  const list = page.getByRole("list", { name: "Messages" });
  const rows = list.getByRole("listitem");
  await expect(rows).toHaveCount(3);
  await expect(list.locator("img, script")).toHaveCount(0);
  await expectNoSidewaysScroll(page, "the message list");

  const shown = new Map([
    [MARKUP, MARKUP],
    [OVERRIDE, "RechnungenU+202Efdp.exe"],
    [LONG, LONG],
  ]);
  const found: string[] = [];
  for (let index = 0; index < FOLDERS.length; index++) {
    const drawer = await openHistory(
      page,
      rows.nth(index).getByRole("link", { name: /^Open / }),
    );
    const entry = drawer.getByRole("listitem");
    await expect(entry).toHaveCount(1);
    const text = (await entry.textContent()) ?? "";
    const name = FOLDERS.find((folder) => text.includes(shown.get(folder)!));
    expect(name, `row ${index} names a folder`).toBeDefined();
    found.push(name!);
    if (name === LONG) {
      await expectCut(drawer.getByRole("heading", { level: 2 }));
    }
    expect(await drawer.textContent()).not.toContain("‮");
    await expect(drawer.locator("img, script")).toHaveCount(0);
    await drawer.getByRole("button", { name: "Close" }).click();
    await expect(drawer).toBeHidden();
    await messageSheet(page).getByRole("button", { name: "Close" }).click();
    await expect(messageSheet(page)).toBeHidden();
    await expect(rows).toHaveCount(3);
  }
  expect(found.toSorted()).toEqual(FOLDERS.toSorted());

  await expectNothingRan(page);
});
