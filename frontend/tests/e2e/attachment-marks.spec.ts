import { expect, test, type Locator, type Page } from "@playwright/test";

import { startServer, type TestServer } from "./support/server";

// A row's attachment mark ends on its subject cell's edge, so the marks down
// the list form one column. After the subject, they were ragged.

const EMAIL = "admin@example.test";
const PASSWORD = "correct horse battery";
const SUBJECTS = ["Vertrag", "Protokoll der Gesellschafterversammlung"];

let server: TestServer;

test.beforeEach(async () => {
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
});

test.afterEach(async () => {
  await server.stop();
});

async function signIn(page: Page) {
  await page.goto(server.origin);
  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

function rowOf(page: Page, subject: string): Locator {
  return page
    .getByRole("list", { name: "Messages" })
    .getByRole("listitem")
    .filter({ has: page.getByRole("link", { name: `Open ${subject}` }) });
}

/** A message with one PDF attachment. */
function withAttachment(subject: string): Buffer {
  return Buffer.from(
    [
      "From: anna@example.test",
      `Subject: ${subject}`,
      "MIME-Version: 1.0",
      'Content-Type: multipart/mixed; boundary="part"',
      "",
      "--part",
      "Content-Type: text/plain",
      "",
      "Hello.",
      "--part",
      'Content-Type: application/pdf; name="a.pdf"',
      'Content-Disposition: attachment; filename="a.pdf"',
      "Content-Transfer-Encoding: base64",
      "",
      "JVBERi0xLjQK",
      "--part--",
      "",
    ].join("\r\n"),
  );
}

/** Imports the messages and waits until processing has found their attachments. */
async function importMessages(page: Page) {
  for (const subject of SUBJECTS) {
    const response = await page.request.post(`${server.origin}/api/imports`, {
      headers: { "MailArkiv-File-Name": "attachment.eml" },
      data: withAttachment(subject),
    });
    expect(response.status()).toBe(201);
  }
  await expect(async () => {
    await page.reload();
    for (const subject of SUBJECTS) {
      await expect(
        rowOf(page, subject).getByText("Has attachments"),
      ).toHaveCount(1, { timeout: 1_000 });
    }
  }).toPass({ timeout: 30_000 });
}

test("attachment marks line up", async ({ page }) => {
  await signIn(page);
  await importMessages(page);

  for (const width of [1440, 900]) {
    await test.step(`at ${width} px`, async () => {
      await page.setViewportSize({ width, height: 900 });
      const marks = await Promise.all(
        SUBJECTS.map((subject) =>
          rowOf(page, subject)
            .locator(".attachments svg")
            .evaluate((icon) => icon.getBoundingClientRect().right),
        ),
      );
      expect(marks[0]).toBeCloseTo(marks[1], 0);
    });
  }
});
