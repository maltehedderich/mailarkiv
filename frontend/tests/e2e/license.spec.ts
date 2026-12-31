import { expect, test, type Page } from "@playwright/test";

import { EMAIL, openMessages, PASSWORD, signIn } from "./support/app";
import { setAccessLogOpen, setLicense, type License } from "./support/provider";
import { startServer, type TestServer } from "./support/server";
import { expectAccessible } from "./support/wcag";

// A program that needs a license shows it on the status screen, and counts it
// beside Status on every page once someone has to act. The public program
// needs none and doesn't mention one.

const EXPIRES = "2027-12-31";

const STATES: { license: License; shows: string; counts: boolean }[] = [
  { license: { State: "none" }, shows: "No license file", counts: false },
  {
    license: { State: "valid", Expires: EXPIRES },
    shows: "Valid until 31 December 2027",
    counts: false,
  },
  {
    license: { State: "expiring", Expires: EXPIRES, DaysLeft: 18 },
    shows: "Expires in 18 days, on 31 December 2027",
    counts: true,
  },
  {
    license: { State: "expiring", Expires: EXPIRES, DaysLeft: 0 },
    shows: "Expires today",
    counts: true,
  },
  {
    license: { State: "expired", Expires: EXPIRES },
    shows: "Expired on 31 December 2027",
    counts: true,
  },
  {
    license: { State: "rejected" },
    shows: "The license file can't be used",
    counts: true,
  },
];

let server: TestServer | null = null;

test.afterEach(async () => {
  await server?.stop();
  server = null;
});

/** The Status item, whose name carries the problem count. */
function statusItem(page: Page, problems: 0 | 1) {
  return page.getByRole("navigation", { name: "Main" }).getByRole("link", {
    name: problems === 0 ? "Status" : "Status 1 problem",
    exact: true,
  });
}

for (const width of [1280, 360]) {
  test(`the license shows on Status and counts on every page at ${width} px`, async ({
    page,
  }) => {
    // Each state is scanned in both themes.
    test.slow();
    await page.setViewportSize({ width, height: 800 });
    const started = await startServer({ provider: { passwords: true } });
    server = started;
    await started.createAccount(EMAIL, PASSWORD);
    await signIn(page, started);

    for (const { license, shows, counts } of STATES) {
      await test.step(shows, async () => {
        await setLicense(started, license);
        const problems = counts ? 1 : 0;
        await page.goto(`${started.origin}/status`);
        const section = page.getByRole("region", { name: "License" });
        await expect(section).toContainText(shows);
        await expect(section).not.toContainText("access log");
        await expect(statusItem(page, problems)).toBeVisible();
        if (counts) {
          await expect(section).toContainText("restart the server");
          await expect(section).toContainText("sign in through the provider");
        } else {
          await expect(section).not.toContainText("restart the server");
          await expect(section).not.toContainText("the provider");
        }
        await expectAccessible(page, `Status, license: ${shows}`);

        await openMessages(page);
        await expect(statusItem(page, problems)).toBeVisible();
      });
    }
  });
}

test("Status says that the access log closes with the license", async ({
  page,
}) => {
  const started = await startServer({
    provider: { passwords: true, accessLog: true },
  });
  server = started;
  await started.createAccount(EMAIL, PASSWORD);
  await signIn(page, started);
  const section = page.getByRole("region", { name: "License" });

  await setLicense(started, {
    State: "expiring",
    Expires: EXPIRES,
    DaysLeft: 18,
  });
  await page.goto(`${started.origin}/status`);
  await expect(section).toContainText(
    "The access log closes after the last day, but MailArkiv still records who does what.",
  );

  await setLicense(started, { State: "expired", Expires: EXPIRES });
  await setAccessLogOpen(started, false);
  await page.reload();
  await expect(section).toContainText(
    "The access log is closed, but MailArkiv still records who does what.",
  );
});

test("the public program shows no license", async ({ page }) => {
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
  await page.goto(`${server.origin}/status`);
  await expect(page.getByRole("region", { name: "Problems" })).toBeVisible();
  await expect(page.getByRole("region", { name: "License" })).toHaveCount(0);
  await expect(statusItem(page, 0)).toBeVisible();
});
