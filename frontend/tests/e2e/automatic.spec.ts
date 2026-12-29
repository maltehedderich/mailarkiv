import { expect, test, type Page } from "@playwright/test";

import { EMAIL, PASSWORD, signIn } from "./support/app";
import {
  countTrips,
  PROVIDER_NAME,
  providerLink,
  refuseSessionCookie,
  rememberAtProvider,
  returnFromProvider,
  setOffer,
} from "./support/provider";
import { startSignInGate } from "./support/proxy";
import { startServer, type TestServer } from "./support/server";
import { expectAccessible } from "./support/wcag";

// With automatic redirect on, the sign-in page goes to the identity provider by
// itself, and one that remembers the browser sends it straight back. These
// journeys show that nobody has to click, that sign-out still holds, and that
// nothing goes round in circles.

const SIGNED_OUT = `You're signed out of MailArkiv. You may still be signed in at ${PROVIDER_NAME}.`;

let server: TestServer;

test.beforeEach(async () => {
  server = await startServer({ provider: { passwords: true } });
  await server.createAccount(EMAIL, PASSWORD);
  await setOffer(server, { automatic: true });
});

test.afterEach(async () => {
  await server.stop();
});

/** Opens a page in a tab, which needs no click. */
async function open(tab: Page, path: string, heading: string) {
  await tab.goto(server.origin + path);
  await expectPage(tab, path, heading);
}

async function expectPage(tab: Page, path: string, heading: string) {
  await expect(tab).toHaveURL(server.origin + path);
  await expect(
    tab.getByRole("heading", { name: heading, level: 1 }),
  ).toBeVisible();
}

/**
 * Sends the event a browser sends when it shows a tab again, because headless
 * Chromium shows them all. The page then reads its session.
 */
async function showAgain(tab: Page) {
  await tab.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
}

/** Waits until a tab that has lost its session reads a new one. */
function newSession(tab: Page) {
  return tab.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/session" &&
      response.status() === 200,
  );
}

test("a browser the provider remembers opens a page without a click", async ({
  context,
  page,
}) => {
  await rememberAtProvider(context, server);
  const trips = countTrips(page);
  await open(page, "/status", "Status");
  expect(trips()).toBe(1);

  // With a session there is nothing to ask the provider.
  await page.goto(`${server.origin}/sign-in?next=%2Fsources`);
  await expectPage(page, "/sources", "Sources");
  expect(trips()).toBe(1);

  // Back finds the pages, and none of the stops on the way to them.
  await page.goBack();
  await expectPage(page, "/status", "Status");
  await page.goBack();
  expect(page.url()).toBe("about:blank");
});

test("sign-out holds in every tab that was open, until a new one signs in", async ({
  context,
  page,
}) => {
  await rememberAtProvider(context, server);
  await open(page, "/sources", "Sources");
  const other = await context.newPage();
  await open(other, "/status", "Status");
  const trips = [countTrips(page), countTrips(other)];

  await page.getByRole("button", { name: "Sign out" }).click();
  for (const reload of [false, true]) {
    if (reload) await page.reload();
    await expect(page).toHaveURL(`${server.origin}/sign-in?show=signed-out`);
    await expect(page.getByText(SIGNED_OUT)).toBeVisible();
    await expect(page.getByText(/session ended/i)).toHaveCount(0);
    await expect(providerLink(page)).toBeVisible();
    await expect(page.getByLabel("Email address")).toBeVisible();
  }
  await expectAccessible(page, "sign-in after a sign-out");

  await showAgain(other);
  await expect(other).toHaveURL(
    `${server.origin}/sign-in?show=signed-out&next=%2Fstatus`,
  );
  await expect(other.getByText(SIGNED_OUT)).toBeVisible();

  // The address in this tab is that of a signed-in page again. The router can
  // leave it in the address bar, so the screen counts.
  await page.goto(`${server.origin}/sources`);
  await expect(page.getByText(SIGNED_OUT)).toBeVisible();

  for (const tab of [page, other]) await tab.waitForLoadState("networkidle");
  expect(trips.map((count) => count())).toEqual([0, 0]);

  const fresh = await context.newPage();
  await open(fresh, "/", "Messages");
});

test("tabs whose session ended each return to their own page", async ({
  context,
}) => {
  await rememberAtProvider(context, server);
  const pages = [
    ["/status", "Status"],
    ["/sources", "Sources"],
    ["/import", "Import"],
  ] as const;
  const tabs: Page[] = [];
  for (const [path, heading] of pages) {
    const tab = await context.newPage();
    await open(tab, path, heading);
    tabs.push(tab);
  }

  // A new password ends every session.
  await server.setPassword(EMAIL, PASSWORD);
  const sessions = tabs.map(newSession);
  await Promise.all(tabs.map(showAgain));
  await Promise.all(sessions);
  for (const [index, [path, heading]] of pages.entries()) {
    await expectPage(tabs[index], path, heading);
  }
});

test("a page left open until its session runs out returns to itself", async ({
  context,
  page,
}) => {
  await rememberAtProvider(context, server);
  await page.clock.install();
  await open(page, "/sources", "Sources");
  const trips = countTrips(page);

  // The browser's clock moves and the server's doesn't, so the session ends
  // there in another way.
  await server.setPassword(EMAIL, PASSWORD);
  const session = newSession(page);
  await page.clock.fastForward("12:00:00");
  await session;
  await expectPage(page, "/sources", "Sources");
  expect(trips()).toBe(1);
});

test("the password address stays, whatever the provider remembers", async ({
  context,
  page,
}) => {
  await rememberAtProvider(context, server);
  const trips = countTrips(page);
  await page.goto(`${server.origin}/sign-in?show=password`);
  await expect(page.getByLabel("Email address")).toBeVisible();
  await expect(providerLink(page)).toBeVisible();
  // Long enough for a trip to have started.
  await page.waitForLoadState("networkidle");
  await expect(page).toHaveURL(`${server.origin}/sign-in?show=password`);
  expect(trips()).toBe(0);
});

test("a person MailArkiv refuses makes one trip", async ({ context, page }) => {
  await rememberAtProvider(context, server, {
    userId: "2",
    address: "nobody@example.test",
  });
  const trips = countTrips(page);
  await page.goto(`${server.origin}/status`);
  await expect(page.getByText("MailArkiv didn't accept it")).toBeVisible();
  await page.waitForLoadState("networkidle");
  await expect(page).toHaveURL(
    `${server.origin}/sign-in?show=refused&next=%2Fstatus`,
  );
  expect(trips()).toBe(1);
});

test("a browser that drops the session cookie makes one trip", async ({
  page,
}) => {
  await refuseSessionCookie(page);
  const trips = countTrips(page);
  await page.goto(`${server.origin}/status`);
  await returnFromProvider(page, server);
  await expect(page.getByText("didn't keep the sign-in")).toBeVisible();
  await page.waitForLoadState("networkidle");
  await expect(page).toHaveURL(
    `${server.origin}/sign-in?show=returned&next=%2Fstatus`,
  );
  expect(trips()).toBe(1);
});

// The provider returns to the server's own address and not to the proxy's, so
// here the redirect is off.
test("behind a proxy that wants a sign-in, the page loads itself again once", async ({
  page,
}) => {
  await setOffer(server, { automatic: false });
  const gate = await startSignInGate(server.origin);
  try {
    const loads: string[] = [];
    page.on("request", (request) => {
      if (!request.isNavigationRequest()) return;
      const { pathname, search } = new URL(request.url());
      loads.push(pathname + search);
    });
    const address = "/sign-in?ended=1&next=%2Fsources";
    const form = page.getByLabel("Email address");

    await test.step("a proxy that never lets the browser through", async () => {
      gate.ask({ passes: false });
      await page.goto(gate.origin + address);
      await expect(form).toBeVisible();
      await expect(providerLink(page)).toHaveCount(0);
      await page.waitForLoadState("networkidle");
      expect(loads).toEqual([address, address]);
      expect(gate.refused).toBe(2);
    });

    await test.step("a session that ended together with the proxy's", async () => {
      gate.ask();
      await page.clock.install();
      await signIn(page, gate.origin);
      // The proxy asks each time, and the same tab does its part each time.
      for (let nights = 0; nights < 2; nights++) {
        await page.getByRole("link", { name: "Sources", exact: true }).click();
        await expect(
          page.getByRole("heading", { name: "Sources", level: 1 }),
        ).toBeVisible();
        await server.setPassword(EMAIL, PASSWORD);
        gate.ask();
        loads.length = 0;

        await page.clock.fastForward("12:00:00");
        await expect(providerLink(page)).toBeVisible();
        await expect(page).toHaveURL(gate.origin + address);
        await page.waitForLoadState("networkidle");
        expect(loads).toEqual([address]);

        await form.fill(EMAIL);
        await page.getByLabel("Password", { exact: true }).fill(PASSWORD);
        await page.getByRole("button", { name: "Sign in" }).click();
        await expect(page).toHaveURL(`${gate.origin}/sources`);
      }
    });
  } finally {
    await gate.close();
  }
});
