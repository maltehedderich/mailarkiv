import { expect, type Locator, type Page } from "@playwright/test";

import type { ImapServer } from "./imap";
import type { TestServer } from "./server";

// What the sources specs share: the test IMAP mailbox and source UI helpers.

/** The mailbox on the test IMAP server. Synthetic, under example.test. */
export const MAILBOX = {
  user: "anna@example.test",
  password: "mailbox password 7c2e",
} as const;

/** The removal warning, shown before Save and on adding a folder. */
export const REMOVAL_WARNING =
  "Messages stay in the archive after you remove a folder or the source.";

export interface Connection {
  name: string;
  user?: string;
  password?: string;
}

/**
 * Opens an add form from the list: through the menu, or on an empty list by
 * the form's own link.
 */
export async function openAdd(
  page: Page,
  choice: "IMAP mailbox" | "Google mailbox",
): Promise<void> {
  const menu = page.getByRole("button", { name: "Add a mailbox", exact: true });
  const link = page.getByRole("main").getByRole("link", {
    name: choice === "IMAP mailbox" ? "Add a mailbox" : "Add a Google mailbox",
    exact: true,
  });
  await expect(menu.or(link)).toBeVisible();
  if (await menu.isVisible()) {
    await menu.click();
    await page.getByRole("menuitem", { name: choice }).click();
  } else await link.click();
}

/** Fills the add drawer's first step and presses Connect, by pointer. */
export async function connect(
  page: Page,
  imap: ImapServer,
  {
    user = MAILBOX.user,
    password = MAILBOX.password,
  }: Omit<Connection, "name"> = {},
): Promise<void> {
  await page.getByLabel("Server", { exact: true }).fill(imap.host);
  await page.getByLabel("Port", { exact: true }).fill(String(imap.port));
  await page.getByLabel("User name", { exact: true }).fill(user);
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Connect" }).click();
}

/** The add form's folder checklist. */
export function folderChoice(page: Page): Locator {
  return page.getByRole("group", { name: "Folders" });
}

/**
 * Adds a mailbox through the add drawer and returns once its page is open. It
 * collects the folders that the form checks at first, without those in uncheck.
 */
export async function addMailbox(
  page: Page,
  server: TestServer,
  imap: ImapServer,
  connection: Connection,
  uncheck: string[] = [],
): Promise<void> {
  await page.goto(`${server.origin}/sources?add`);
  await connect(page, imap, connection);
  await page
    .getByRole("textbox", { name: "Name", exact: true })
    .fill(connection.name);
  for (const folder of uncheck) {
    await folderChoice(page)
      .getByRole("checkbox", { name: folder, exact: true })
      .uncheck();
  }
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page).toHaveURL(/\/sources\/\d+$/);
  await expect(
    page.getByRole("heading", { name: connection.name, level: 1 }),
  ).toBeVisible();
}

/** The source page's State section. */
export function stateSection(page: Page): Locator {
  return page.getByRole("region", { name: "State" });
}

/** Waits for the state word, which reloads every 3 seconds while syncing. */
export async function expectState(
  page: Page,
  word: string,
  timeout?: number,
): Promise<void> {
  await expect(stateSection(page).getByText(word, { exact: true })).toBeVisible(
    { timeout },
  );
}
