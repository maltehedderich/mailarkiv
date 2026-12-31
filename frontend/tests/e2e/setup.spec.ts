import { expect, test, type Page } from "@playwright/test";

import { EMAIL, PASSWORD, signIn, tabTo } from "./support/app";
import {
  startServer,
  type ServerOptions,
  type TestServer,
} from "./support/server";
import { expectAccessible } from "./support/wcag";

// The first administrator of a new archive is created in the browser. The
// refusals and the race between two setups are tested in Go.

const CODE = "a setup code";

let server: TestServer;

test.afterEach(async () => {
  await server.stop();
});

/** Opens a new archive at its address, which leads to setup. */
async function openSetup(page: Page, options: ServerOptions = {}) {
  server = await startServer(options);
  await page.goto(server.origin);
  await expect(page).toHaveURL(`${server.origin}/setup`);
  await expect(
    page.getByRole("heading", { name: "Create the first account" }),
  ).toBeAttached();
}

const createButton = (page: Page) =>
  page.getByRole("button", { name: "Create the account" });

test("a new archive leads from setup to Messages, by keyboard and for good", async ({
  page,
  browser,
}) => {
  await openSetup(page);
  await expect(page.getByLabel("Setup code")).toHaveCount(0);

  await tabTo(page, page.getByLabel("Email address"));
  await page.keyboard.type(EMAIL);
  await tabTo(page, page.getByLabel("Password"));
  await page.keyboard.type(PASSWORD);
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await expect(page).toHaveURL(`${server.origin}/`);

  await server.restart();
  await page.reload();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();

  const other = await browser.newContext();
  const visitor = await other.newPage();
  await visitor.goto(`${server.origin}/setup`);
  await expect(visitor).toHaveURL(`${server.origin}/sign-in`);
  await signIn(visitor, server);
  await other.close();
});

test("a setup code is asked for, and a wrong one creates nothing", async ({
  page,
}) => {
  await openSetup(page, { setupCode: CODE });
  const code = page.getByLabel("Setup code");
  await code.fill("a wrong code");
  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password").fill(PASSWORD);
  await createButton(page).click();
  await expect(code).toHaveAccessibleDescription(
    /That setup code isn't right\./,
  );
  await expect(code).toBeFocused();
  await expectAccessible(page, "setup with a wrong code");

  await code.fill(CODE);
  await createButton(page).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
});

test("a refused address and password say why, down to 360 px", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 640 });
  await openSetup(page);
  await expectAccessible(page, "setup at 360 px");

  const email = page.getByLabel("Email address");
  const password = page.getByLabel("Password");
  await email.fill("admin");
  await password.fill("eleven char");
  await createButton(page).click();
  await expect(email).toHaveAccessibleDescription(
    /That email address isn't valid\./,
  );
  await expect(password).toHaveAccessibleDescription(
    /Passwords must have at least 12 characters\./,
  );
  await expect(email).toBeFocused();
  await expectAccessible(page, "setup with refused fields at 360 px");
});

test("a tab left open after someone else's setup leads to sign-in", async ({
  page,
}) => {
  await openSetup(page);
  await server.createAccount(EMAIL, PASSWORD);

  await page.getByLabel("Email address").fill("second@example.test");
  await page.getByLabel("Password").fill(PASSWORD);
  await createButton(page).click();
  await expect(page.getByRole("status")).toContainText(
    "This archive already has an account, so none was created here.",
  );
  await expectAccessible(page, "setup after it closed");

  await page.getByRole("link", { name: "Sign in" }).click();
  await expect(page).toHaveURL(`${server.origin}/sign-in`);
  await signIn(page, server);
});

// The account would be created, and the browser would drop its session.
test("over plain HTTP, setup sends nothing and says why", async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, "isSecureContext", { value: false });
  });
  await openSetup(page);
  await expect(page.getByText("This address uses plain HTTP")).toBeVisible();
  await expect(createButton(page)).toBeDisabled();
  await expectAccessible(page, "setup over plain HTTP");
});
