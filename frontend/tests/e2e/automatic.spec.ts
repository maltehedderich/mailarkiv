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

/** The toast about something that may or may not have happened. */
const UNKNOWN =
  /Session ended\s+What you did last may not have gone through\.\s+Check it, and do it again if needed\./;

const FILE = {
  name: "synthetic.eml",
  mimeType: "message/rfc822",
  buffer: Buffer.from("Subject: Synthetic\r\n\r\nBody.\r\n"),
};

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

/** The toasts on the page, whose list is empty without any. */
function toasts(tab: Page) {
  return tab
    .getByRole("region", { name: "Notifications" })
    .getByRole("listitem");
}

/** Counts the pages the browser loads as a whole from now on. */
function countLoads(tab: Page): () => number {
  let loads = 0;
  tab.on("request", (request) => {
    if (request.isNavigationRequest()) loads++;
  });
  return () => loads;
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

/**
 * Ends every session, and holds back what the tab's next request to path
 * answers until another tab has signed in. Sign-in then finds a session and
 * leads straight back. Returns whether that has happened.
 */
async function signInMeanwhile(
  tab: Page,
  path: string,
): Promise<() => boolean> {
  let answered = false;
  await tab.route(
    (url) => url.pathname === path,
    async (route) => {
      const response = await route.fetch();
      expect(response.status()).toBe(401);
      const other = await tab.context().newPage();
      await open(other, "/import", "Import");
      await other.close();
      await route.fulfill({ response });
      answered = true;
    },
    { times: 1 },
  );
  await server.setPassword(EMAIL, PASSWORD);
  return () => answered;
}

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

test("a tab that notices the end only after another has signed in shows its page again", async ({
  context,
  page,
}) => {
  await rememberAtProvider(context, server);
  await page.clock.install();
  await open(page, "/sources", "Sources");
  await page.getByRole("link", { name: "Status" }).click();
  await expectPage(page, "/status", "Status");
  const trips = countTrips(page);

  // Twice, because the page must also notice the end of its new session.
  for (let nights = 0; nights < 2; nights++) {
    const answered = await signInMeanwhile(page, "/api/session");
    await showAgain(page);
    await expect.poll(answered).toBe(true);
    await expectPage(page, "/status", "Status");
    await page.waitForLoadState("networkidle");
    // Nobody did anything, so there's nothing to say.
    await expect(toasts(page)).toHaveCount(0);
    await page.clock.fastForward("01:00");
  }
  expect(trips()).toBe(0);

  await page.goBack();
  await expectPage(page, "/sources", "Sources");
});

test("a form whose save finds the session ended doesn't stay on Saving", async ({
  context,
  page,
}) => {
  await server.restart({ smtp: true });
  await setOffer(server, { automatic: true });
  await rememberAtProvider(context, server);
  await open(page, "/sources?add=smtp", "Sources");
  const drawer = page.getByRole("dialog", { name: "Add a mail server" });
  const name = drawer.getByLabel("Name", { exact: true });
  await name.fill("Office Postfix");
  await drawer.getByLabel("Networks", { exact: true }).fill("192.0.2.1");

  const answered = await signInMeanwhile(page, "/api/sources/smtp");
  const save = drawer.getByRole("button", { name: "Save", exact: true });
  await save.click();
  await expect.poll(answered).toBe(true);
  await expect(save).toBeEnabled();
  // As after any new sign-in, the page starts again and what was typed is gone.
  await expect(name).toHaveValue("");
  await drawer.getByRole("button", { name: "Cancel" }).click();
  await expect(drawer).toBeHidden();
  await expectPage(page, "/sources", "Sources");
  await expect(toasts(page)).toHaveText([UNKNOWN]);
});

for (const way of ["straight back", "through the provider"] as const) {
  test(`an import that finds the session ended says so after sign-in leads ${way}`, async ({
    context,
    page,
  }) => {
    await rememberAtProvider(context, server);
    await open(page, "/import", "Import");
    await page.getByLabel("Choose a file").setInputFiles(FILE);
    let uploads = 0;
    page.on("request", (request) => {
      if (new URL(request.url()).pathname === "/api/imports") uploads++;
    });
    const trips = countTrips(page);

    if (way === "straight back") await signInMeanwhile(page, "/api/session");
    else await server.setPassword(EMAIL, PASSWORD);
    await page.getByRole("button", { name: "Import", exact: true }).click();
    await expect(toasts(page)).toHaveText([
      /Not imported\s+The session had ended\.\s+Choose the file again\./,
    ]);
    await expectPage(page, "/import", "Import");
    expect(trips()).toBe(way === "straight back" ? 0 : 1);
    expect(uploads).toBe(0);

    await page.reload();
    await expectPage(page, "/import", "Import");
    await expect(toasts(page)).toHaveCount(0);
  });
}

test("an import that was under way when the session ended may have gone through", async ({
  context,
  page,
}) => {
  await rememberAtProvider(context, server);
  await open(page, "/import", "Import");
  await page.route("**/api/imports", () => {});
  await page.getByLabel("Choose a file").setInputFiles(FILE);
  const sent = page.waitForRequest("**/api/imports");
  await page.getByRole("button", { name: "Import", exact: true }).click();
  await sent;

  await server.setPassword(EMAIL, PASSWORD);
  await showAgain(page);
  await expect(toasts(page)).toHaveText([UNKNOWN]);
  await expectPage(page, "/import", "Import");
});

test("a page and a server that disagree about the session's end don't go round in circles", async ({
  context,
  page,
}) => {
  await rememberAtProvider(context, server);
  const other = await context.newPage();
  await open(other, "/import", "Import");
  await page.route("**/api/session", async (route) => {
    const response = await route.fetch();
    if (!response.ok()) return route.fulfill({ response });
    const json = { ...(await response.json()), expires_in: 0 };
    return route.fulfill({ response, json });
  });
  const loads = countLoads(page);

  await page.goto(`${server.origin}/status`);
  await expect(
    page.getByText("Your session ended. Sign in again to continue."),
  ).toBeVisible();
  await expect(providerLink(page)).toBeVisible();
  await page.waitForLoadState("networkidle");
  await expect(page).toHaveURL(
    `${server.origin}/sign-in?ended=1&show=password&next=%2Fstatus`,
  );
  // The page itself, and once more after sign-in led back to it.
  expect(loads()).toBe(2);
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
