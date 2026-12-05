import { expect, type Locator, type Page } from "@playwright/test";

// A row's link opens its message in a sheet over the list, and the sheet's
// History opens the history drawer over the sheet.

/**
 * The message sheet. Its name is the message's subject, so it's found by the
 * stepping buttons only it has.
 */
export function messageSheet(page: Page): Locator {
  return page
    .getByRole("dialog")
    .filter({ has: page.getByRole("button", { name: "Next message" }) });
}

/**
 * Opens the message behind a row's link, and waits until the sheet shows it
 * or says why it can't.
 */
export async function openMessage(page: Page, link: Locator): Promise<Locator> {
  await link.click();
  await expect(page).toHaveURL(/[?&]open=\d+(&|$)/);
  const sheet = messageSheet(page);
  await expect(sheet).toBeVisible();
  await settledSheet(sheet);
  return sheet;
}

/** Waits until the sheet's body shows the open message, not the last one. */
export async function settledSheet(sheet: Locator): Promise<void> {
  await expect(sheet.locator("[aria-busy]")).toHaveAttribute(
    "aria-busy",
    "false",
  );
}

/** Opens the message behind a row's link, then its history. */
export async function openHistory(page: Page, link: Locator): Promise<Locator> {
  await openMessage(page, link);
  await historyButton(page).click();
  const drawer = page.getByRole("dialog", { name: /^History/ });
  await expect(drawer).toBeVisible();
  return drawer;
}

export function historyButton(page: Page): Locator {
  return page.getByRole("button", { name: "History", exact: true });
}

/** The ID of the message open in the sheet, from the list's address. */
export function viewedId(page: Page): string {
  const id = new URL(page.url()).searchParams.get("open");
  if (id === null) throw new Error(`no message open: ${page.url()}`);
  return id;
}
