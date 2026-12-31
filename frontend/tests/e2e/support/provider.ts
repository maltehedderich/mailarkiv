import {
  expect,
  type BrowserContext,
  type Locator,
  type Page,
} from "@playwright/test";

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
  /** True for a provider that is on offer and doesn't answer. */
  unreachable: boolean;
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
      unreachable: false,
      ...offer,
    } satisfies Offer),
  });
  expect(response.status).toBe(204);
}

/** The license a server shows, in the server's own field names. */
export interface License {
  State: "none" | "rejected" | "valid" | "expiring" | "expired";
  Expires?: string;
  DaysLeft?: number;
}

/** Changes the license a running server shows, from its next answer on. */
export async function setLicense(
  server: TestServer,
  license: License,
): Promise<void> {
  const response = await fetch(`${server.providerOrigin()}/license`, {
    method: "PUT",
    body: JSON.stringify(license),
  });
  expect(response.status).toBe(204);
}

/** Lets a running server's access log be read, or closes it. */
export async function setAccessLogOpen(
  server: TestServer,
  open: boolean,
): Promise<void> {
  const response = await fetch(`${server.providerOrigin()}/access-log`, {
    method: "PUT",
    body: JSON.stringify(open),
  });
  expect(response.status).toBe(204);
}

/** The sign-in page's link to the provider. */
export function providerLink(page: Page, name = PROVIDER_NAME): Locator {
  return page.getByRole("link", { name: `Sign in with ${name}`, exact: true });
}

/**
 * Makes the provider remember this browser as this person, as one does after an
 * earlier sign-in. It then sends the browser straight back.
 */
export async function rememberAtProvider(
  context: BrowserContext,
  server: TestServer,
  { userId = "1", address = EMAIL }: { userId?: string; address?: string } = {},
): Promise<void> {
  await context.addCookies([
    {
      name: "providertest_person",
      value: new URLSearchParams({ user_id: userId, address }).toString(),
      url: server.providerOrigin(),
    },
  ]);
}

/** Counts the sign-ins a page starts at the provider from now on. */
export function countTrips(page: Page): () => number {
  let trips = 0;
  page.on("request", (request) => {
    if (request.url().includes("/api/test-provider/start")) trips++;
  });
  return () => trips;
}

/**
 * Lets the page's browser refuse the session cookie. It answers the way back
 * from the provider in the server's place, with the same redirect and no
 * cookie, which is all such a browser takes from it. Playwright can't do that
 * for a request that a redirect led to, so the provider mustn't remember the
 * browser.
 */
export async function refuseSessionCookie(page: Page): Promise<void> {
  await page.route("**/api/test-provider/callback?*", async (route) => {
    const answer = await fetch(route.request().url(), { redirect: "manual" });
    expect(answer.headers.get("set-cookie")).toContain("mailarkiv_session=");
    await route.fulfill({
      status: answer.status,
      headers: { location: answer.headers.get("location") ?? "" },
    });
  });
}

/** How a trip to the provider ends, as the server calls it. */
export type Outcome = "returned" | "refused" | "unfinished" | "unreachable";

/** Who comes back from the provider, and how the trip ends. */
interface Return {
  userId?: string;
  address?: string;
  outcome?: Outcome;
}

/** Chooses the provider on the sign-in page, then comes back from it. */
export async function signInThroughProvider(
  page: Page,
  server: TestServer,
  how: Return = {},
): Promise<void> {
  await providerLink(page).click();
  await returnFromProvider(page, server, how);
}

/** Comes back from the provider's page once the browser is there. */
export async function returnFromProvider(
  page: Page,
  server: TestServer,
  { userId = "1", address = EMAIL, outcome = "returned" }: Return = {},
): Promise<void> {
  await expect(
    page.getByRole("heading", { name: PROVIDER_NAME }),
  ).toBeVisible();
  expect(new URL(page.url()).origin).toBe(server.providerOrigin());
  await page.getByLabel("User ID").fill(userId);
  await page.getByLabel("Email address").fill(address);
  await page.getByLabel("Outcome").selectOption(outcome);
  await page.getByRole("button", { name: "Continue" }).click();
}
