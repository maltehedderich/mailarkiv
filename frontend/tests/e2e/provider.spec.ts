import { expect, test, type Page } from "@playwright/test";

import { EMAIL, importFile, PASSWORD, signIn } from "./support/app";
import {
  countTrips,
  PROVIDER_NAME,
  providerLink,
  refuseSessionCookie,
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

// Whoever the provider lets in could otherwise find out who has an account.
test("everyone who isn't accepted sees the same page", async ({ page }) => {
  const disabled = "left@example.test";
  await server.createAccount(disabled, PASSWORD);
  await server.disableAccount(disabled);
  await page.goto(server.origin);
  await signInThroughProvider(page, server, { userId: "1" });
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await page.context().clearCookies();

  const pages: string[] = [];
  for (const person of [
    { userId: "2", address: "nobody@example.test" },
    // User 1 has this account since the sign-in above.
    { userId: "2", address: EMAIL },
    { userId: "2", address: disabled },
  ]) {
    await page.goto(`${server.origin}/status`);
    await signInThroughProvider(page, server, person);
    await expect(page).toHaveURL(
      `${server.origin}/sign-in?show=refused&next=%2Fstatus`,
    );
    await expect(page.getByText("MailArkiv didn't accept it")).toBeVisible();
    await expect(providerLink(page)).toBeVisible();
    await expect(page.getByLabel("Email address")).toHaveValue("");
    pages.push(await page.getByRole("main").innerText());
  }
  expect(new Set(pages).size).toBe(1);
  expect(pages[0]).not.toContain("@");
  await expectAccessible(page, "sign-in after a refusal");
});

test("a canceled sign-in says it didn't finish, and the next try works", async ({
  page,
}) => {
  await page.goto(`${server.origin}/status`);
  await signInThroughProvider(page, server, { outcome: "unfinished" });
  await expect(page).toHaveURL(
    `${server.origin}/sign-in?show=unfinished&next=%2Fstatus`,
  );
  await expect(
    page.getByText(`The sign-in at ${PROVIDER_NAME} didn't finish.`),
  ).toBeVisible();
  await expect(page.getByLabel("Email address")).toBeVisible();

  await signInThroughProvider(page, server);
  await expect(page).toHaveURL(`${server.origin}/status`);
});

test("a browser that drops the session cookie makes one trip and says so", async ({
  page,
}) => {
  await refuseSessionCookie(page);
  const trips = countTrips(page);

  await page.goto(`${server.origin}/status`);
  await signInThroughProvider(page, server);
  await expect(page.getByText("didn't keep the sign-in")).toBeVisible();
  await expect(providerLink(page)).toBeVisible();
  // Long enough for another trip to have started.
  await page.waitForLoadState("networkidle");
  await expect(page).toHaveURL(
    `${server.origin}/sign-in?show=returned&next=%2Fstatus`,
  );
  expect(trips()).toBe(1);
});

test("without passwords, the sign-in page has only the provider", async ({
  page,
}) => {
  await server.restart({ passwords: false });
  await page.goto(server.origin);
  await expect(providerLink(page)).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await expect(page.getByRole("button")).toHaveCount(0);
  await expectAccessible(page, "sign-in with only a provider");

  await signInThroughProvider(page, server);
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
});

test("with passwords on, a password and the provider both sign in", async ({
  page,
}) => {
  await page.goto(server.origin);
  await expect(providerLink(page)).toBeVisible();
  await signIn(page, server);
  await page.context().clearCookies();

  await page.goto(server.origin);
  await expect(page.getByLabel("Email address")).toBeVisible();
  await signInThroughProvider(page, server);
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
});

test("a form left open while passwords were turned off says so and goes away", async ({
  page,
}) => {
  const form = page.getByLabel("Email address");
  await page.goto(`${server.origin}/sign-in?next=%2Fstatus`);
  await form.fill(EMAIL);
  await page.getByLabel("Password", { exact: true }).fill(PASSWORD);
  await server.restart({ passwords: false });

  await page.keyboard.press("Enter");
  await expect(page.getByRole("status")).toHaveText(
    /^Password sign-in is off on this server\./,
  );
  await expect(form).toHaveCount(0);
  await expect(page.getByRole("button")).toHaveCount(0);
  // The field that had the focus is gone.
  await expect(
    page.getByRole("heading", { name: "Sign in", exact: true }),
  ).toBeFocused();
  await expectAccessible(page, "sign-in after passwords were turned off");

  await page.keyboard.press("Tab");
  await expect(providerLink(page)).toBeFocused();
  await signInThroughProvider(page, server);
  await expect(page).toHaveURL(`${server.origin}/status`);
});

const NOBODY =
  "Nobody can sign in right now. The person who runs this server can change that.";

/** Opens Status with the session a browser already has. */
async function expectSignedIn(page: Page) {
  await page.goto(`${server.origin}/status`);
  await expect(page).toHaveURL(`${server.origin}/status`);
  await expect(
    page.getByRole("heading", { name: "Status", level: 1 }),
  ).toBeVisible();
}

test("a provider that can't be reached says so once, and works when it's back", async ({
  browser,
  page,
}) => {
  const signedIn = await browser.newPage();
  await signIn(signedIn, server);
  await setOffer(server, { automatic: true, unreachable: true });
  const trips = countTrips(page);

  await page.goto(`${server.origin}/status`);
  await expect(
    page.getByText(`MailArkiv couldn't reach ${PROVIDER_NAME}.`),
  ).toBeVisible();
  await expect(providerLink(page)).toBeVisible();
  await expect(page.getByLabel("Email address")).toBeVisible();
  // Long enough for another trip to have started.
  await page.waitForLoadState("networkidle");
  await expect(page).toHaveURL(
    `${server.origin}/sign-in?show=unreachable&next=%2Fstatus`,
  );
  expect(trips()).toBe(1);
  await expectAccessible(page, "sign-in with a provider out of reach");
  await expectSignedIn(signedIn);
  await signedIn.close();

  await setOffer(server, { automatic: true });
  await signInThroughProvider(page, server);
  await expect(page).toHaveURL(`${server.origin}/status`);
});

test("without passwords and a provider, the page says that nobody can sign in", async ({
  browser,
  page,
}) => {
  await server.restart({ passwords: false });
  const signedIn = await browser.newPage();
  await signedIn.goto(server.origin);
  await signInThroughProvider(signedIn, server);
  await expect(
    signedIn.getByRole("heading", { name: "Messages" }),
  ).toBeVisible();

  // A page opened before the provider went away still has its button.
  await page.goto(`${server.origin}/status`);
  await expect(providerLink(page)).toBeVisible();
  await setOffer(server, { offered: false, automatic: true });
  await providerLink(page).click();
  await expect(page.getByText(NOBODY)).toBeVisible();
  await expect(page).toHaveURL(`${server.origin}/sign-in`);
  const trips = countTrips(page);

  await page.goto(`${server.origin}/status`);
  await expect(page.getByText(NOBODY)).toBeVisible();
  await expect(page.getByRole("link")).toHaveCount(0);
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await expect(page.getByRole("button")).toHaveCount(0);
  // Whoever opens the page can do nothing about the license.
  await expect(page.getByRole("main")).not.toContainText(/license/i);
  await page.waitForLoadState("networkidle");
  await expect(page).toHaveURL(`${server.origin}/sign-in?next=%2Fstatus`);
  expect(trips()).toBe(0);
  await expectAccessible(page, "sign-in while nobody can");

  await expectSignedIn(signedIn);
  // Only this tab knows that it had a session.
  await signedIn.context().clearCookies();
  await signedIn.reload();
  await expect(signedIn.getByText(NOBODY)).toBeVisible();
  await expect(
    signedIn.getByText("Your session ended.", { exact: true }),
  ).toBeVisible();
  await signedIn.close();
});

test("with passwords on, a provider that goes away leaves only the form", async ({
  browser,
  page,
}) => {
  const signedIn = await browser.newPage();
  await signedIn.goto(server.origin);
  await signInThroughProvider(signedIn, server);
  await expect(
    signedIn.getByRole("heading", { name: "Messages" }),
  ).toBeVisible();
  await setOffer(server, { offered: false, automatic: true });
  await expectSignedIn(signedIn);
  await signedIn.close();

  await page.goto(server.origin);
  await expect(page.getByLabel("Email address")).toBeVisible();
  await expect(page.getByRole("link")).toHaveCount(0);
  await expect(page.getByText(NOBODY)).toHaveCount(0);
  await signIn(page, server);
});
