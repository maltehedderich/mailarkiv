import { expect, type Locator, type Page } from "@playwright/test";

import { EMAIL } from "./app";
import type { TestServer } from "./server";

// The stand-in identity provider, a page on another site that signs in whoever
// a test names. Its program is in internal/testkit/providertest.

/** What the provider is called until a test changes the offer. */
export const PROVIDER_NAME = "Example ID";

/** What the server offers on its sign-in page. */
export interface Offer {
  /** False for a provider that can't be used. */
  offered: boolean;
  name: string;
  automatic: boolean;
}

/** Changes what a running server offers, from its next answer on. */
export async function setOffer(
  server: TestServer,
  offer: Partial<Offer>,
): Promise<void> {
  const response = await fetch(`${server.providerOrigin()}/control`, {
    method: "PUT",
    body: JSON.stringify({
      offered: true,
      name: PROVIDER_NAME,
      automatic: false,
      ...offer,
    } satisfies Offer),
  });
  expect(response.status).toBe(204);
}

/** The sign-in page's link to the provider. */
export function providerLink(page: Page, name = PROVIDER_NAME): Locator {
  return page.getByRole("link", { name: `Sign in with ${name}`, exact: true });
}

/** How a trip to the provider ends, as the server calls it. */
export type Outcome = "returned" | "refused" | "unfinished" | "unreachable";

/**
 * Chooses the provider on the sign-in page, then comes back from it as this
 * person, or with another outcome.
 */
export async function signInThroughProvider(
  page: Page,
  server: TestServer,
  {
    userId = "1",
    address = EMAIL,
    outcome = "returned",
  }: { userId?: string; address?: string; outcome?: Outcome } = {},
): Promise<void> {
  await providerLink(page).click();
  await expect(
    page.getByRole("heading", { name: PROVIDER_NAME }),
  ).toBeVisible();
  expect(new URL(page.url()).origin).toBe(server.providerOrigin());
  await page.getByLabel("User ID").fill(userId);
  await page.getByLabel("Email address").fill(address);
  await page.getByLabel("Outcome").selectOption(outcome);
  await page.getByRole("button", { name: "Continue" }).click();
}
