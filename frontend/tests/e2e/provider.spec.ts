import { expect, test } from "@playwright/test";

import { EMAIL, importFile, PASSWORD, signIn } from "./support/app";
import {
  providerLink,
  setOffer,
  signInThroughProvider,
} from "./support/provider";
import { startServer, type TestServer } from "./support/server";
import {
  messageSheet,
  openMessage,
  settledSheet,
  viewedId,
} from "./support/view";
import { expectAccessible } from "./support/wcag";

// Signing in through an identity provider, which is a page on another site. The
// browser keeps the Strict session cookie from it, so these journeys show that
// the way back works in a real browser.

const SUBJECT = "Quarterly figures";
const CONTENT = Buffer.from(
  `From: sender@example.test\r\nTo: admin@example.test\r\nSubject: ${SUBJECT}\r\n\r\nHello.\r\n`,
);

let server: TestServer;

test.beforeEach(async () => {
  server = await startServer({ provider: { passwords: true } });
  await server.createAccount(EMAIL, PASSWORD);
});

test.afterEach(async () => {
  await server.stop();
});

test("the provider signs in from a link to one message, and that message opens", async ({
  page,
}) => {
  await signIn(page, server);
  await importFile(page, server, "figures.eml", CONTENT);
  await page.reload();
  const row = page.getByRole("link", { name: `Open ${SUBJECT}` });
  await openMessage(page, row);
  const link = page.url();
  const id = viewedId(page);
  await page.context().clearCookies();

  await page.goto(link);
  await expect(providerLink(page)).toBeVisible();
  await signInThroughProvider(page, server);

  await expect(page).toHaveURL(link);
  const sheet = messageSheet(page);
  await expect(sheet).toBeVisible();
  await settledSheet(sheet);
  await expect(sheet.getByRole("heading", { name: SUBJECT })).toBeVisible();
  expect(viewedId(page)).toBe(id);
});

test("a way back to another site opens the archive", async ({ page }) => {
  const elsewhere = `next=${encodeURIComponent("https://evil.example.test/")}`;
  await page.goto(`${server.origin}/sign-in?${elsewhere}`);
  await signInThroughProvider(page, server);
  await expect(page).toHaveURL(`${server.origin}/`);
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();

  // The provider's answer passes the address back, so it's checked again.
  await page.goto(`${server.origin}/sign-in?show=returned&${elsewhere}`);
  await expect(page).toHaveURL(`${server.origin}/`);
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
});

test("the sign-in page with a provider is accessible", async ({ page }) => {
  const form = page.getByLabel("Email address");
  await page.goto(server.origin);
  await expect(providerLink(page)).toBeVisible();
  await expect(form).toBeVisible();
  await expectAccessible(page, "sign-in with a provider and passwords");

  await page.goto(`${server.origin}/sign-in?show=returned`);
  await expect(page.getByText("didn't keep the sign-in")).toBeVisible();
  await expect(providerLink(page)).toBeVisible();
  await expectAccessible(page, "sign-in after a session that wasn't kept");

  // The longest name an operator can set, without a place to break it.
  const longest = "W".repeat(100);
  await setOffer(server, { name: longest });
  await page.setViewportSize({ width: 360, height: 740 });
  await page.reload();
  await expect(providerLink(page, longest)).toBeVisible();
  await expectAccessible(page, "sign-in with the longest provider name");
});

test("without passwords, the sign-in page has only the provider", async ({
  page,
}) => {
  await server.stop();
  server = await startServer({ provider: { passwords: false } });
  await page.goto(server.origin);
  await expect(providerLink(page)).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await expect(page.getByRole("button")).toHaveCount(0);
  await expectAccessible(page, "sign-in with only a provider");
});
