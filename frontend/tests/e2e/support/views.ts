import { expect, type Page } from "@playwright/test";

// Moving between views through the main navigation, as a person would.

/** Opens the Import view. */
export async function openImport(page: Page): Promise<void> {
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Import" })
    .click();
  await expect(page.getByRole("heading", { name: "Import" })).toBeVisible();
}

/** Opens the message list. */
export async function openMessages(page: Page): Promise<void> {
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Messages" })
    .click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}
