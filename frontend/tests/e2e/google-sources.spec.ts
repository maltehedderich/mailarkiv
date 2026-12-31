import { expect, test, type Page } from "@playwright/test";

import { EMAIL, PASSWORD, signIn } from "./support/app";
import {
  ALL_MAIL,
  GOOGLE_CLIENT,
  GOOGLE_USER,
  startGoogle,
  type GoogleServer,
} from "./support/google";
import { startServer, type TestServer } from "./support/server";
import {
  expectState,
  folderChoice,
  REMOVAL_WARNING,
  stateSection,
} from "./support/sources";
import { expectAccessible } from "./support/wcag";

// An administrator sets up the Google client, connects a mailbox, and connects
// it again after its access ended. Every screen on the way meets WCAG 2.2 AA in
// both themes and never scrolls sideways.

let google: GoogleServer;
let server: TestServer;

test.beforeEach(async ({ page }) => {
  google = await startGoogle(2);
  server = await startServer({
    collection: { caFile: google.caFile },
    google: google.setting,
  });
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
});

test.afterEach(async () => {
  await server.stop();
  await google.stop();
});

function drawer(page: Page) {
  return page.getByRole("dialog", { name: /^Add a Google mailbox/ });
}

/** Answers Google's page, which the button named `from` opens. */
async function atGoogle(page: Page, from: string, answer: string) {
  await page.getByRole("button", { name: from, exact: true }).click();
  await page.getByRole("link", { name: answer, exact: true }).click();
}

async function openDrawer(page: Page) {
  await page.getByRole("link", { name: "Add a Google mailbox" }).click();
}

async function enterClient(page: Page) {
  await page.getByLabel("Client ID").fill(GOOGLE_CLIENT.id);
  await page.getByLabel("Client secret").fill(GOOGLE_CLIENT.secret);
  await page.getByRole("button", { name: "Save client" }).click();
  await expect(
    drawer(page).getByRole("heading", { name: "Sign in at Google" }),
  ).toBeFocused();
}

for (const width of [1280, 360]) {
  test(`a Google mailbox is added and connected again at ${width} px`, async ({
    page,
  }) => {
    // Each screen is scanned twice.
    test.slow();
    await page.setViewportSize({ width, height: 800 });
    await page.goto(`${server.origin}/sources`);
    await expect(
      page.getByRole("link", { name: "Add a Google mailbox" }),
    ).toBeVisible();
    await expectAccessible(page, "the empty sources list");

    // The first time, the client comes before the sign-in.
    await openDrawer(page);
    await expect(
      drawer(page).getByRole("heading", { name: "Set up the Google client" }),
    ).toBeVisible();
    await expect(
      drawer(page).getByText(`${server.origin}/sources/google`),
    ).toBeVisible();
    await page.getByRole("button", { name: "Save client" }).click();
    await expect(page.getByLabel("Client ID")).toBeFocused();
    await expect(
      page.getByText("Enter the client secret from Google."),
    ).toBeVisible();
    await expectAccessible(page, "the client form with field problems");
    await enterClient(page);
    await expect(drawer(page).getByText("Step 1 of 2")).toBeVisible();
    await expectAccessible(page, "the sign-in step");

    // Saying no at Google leads back with the reason, and nothing is saved.
    await atGoogle(page, "Continue to Google", "Cancel");
    await expect(
      page.getByText("Google sent you back without access to a mailbox."),
    ).toBeVisible();
    await expectAccessible(page, "a sign-in that Google refused");
    await page.getByRole("link", { name: "Back to Sources" }).click();
    await openDrawer(page);

    // The folder with all mail is checked, whatever it's called.
    await atGoogle(page, "Continue to Google", "Allow");
    await expect(
      drawer(page).getByRole("heading", { name: "Choose folders" }),
    ).toBeVisible();
    await expect(page).toHaveURL(`${server.origin}/sources?add=google`);
    await expect(drawer(page).getByLabel("Name", { exact: true })).toHaveValue(
      GOOGLE_USER,
    );
    const folder = (name: string) =>
      folderChoice(page).getByRole("checkbox", { name, exact: true });
    await expect(folder(ALL_MAIL)).toBeChecked();
    await expect(folder("INBOX")).not.toBeChecked();
    await expect(drawer(page).getByText(REMOVAL_WARNING)).toBeVisible();
    await expectAccessible(page, "the folder choice");
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(page).toHaveURL(/\/sources\/\d+$/);
    await expectState(page, "Waiting", 10_000);
    await expect(page.getByText("2 messages", { exact: true })).toBeVisible();

    // A Google mailbox has no password to edit.
    await page.getByRole("button", { name: "Edit" }).click();
    await expect(folder("INBOX")).toBeVisible();
    await expect(page.getByLabel("Password")).toHaveCount(0);
    await expectAccessible(page, "the edit form");
    await page.getByRole("button", { name: "Cancel" }).click();

    // Without access, the source says so and offers the way back.
    await google.withdraw();
    await page.getByRole("button", { name: "Sync now" }).click();
    await expectState(page, "Needs attention", 10_000);
    await expect(
      stateSection(page).getByText("Google no longer accepts"),
    ).toBeVisible();
    await expectAccessible(page, "a source that lost its access");
    await atGoogle(page, "Connect again", "Allow");
    await expect(page).toHaveURL(/\/sources\/\d+$/);
    await expectState(page, "Waiting", 10_000);
    await expect(page.getByText("2 messages", { exact: true })).toBeVisible();

    await page.getByRole("button", { name: "Remove", exact: true }).click();
    await expect(page.getByText("its stored access is deleted")).toBeVisible();
    await expectAccessible(page, "the removal question");
    await page.getByRole("button", { name: "Cancel" }).click();

    // Changing the client warns, and can be left as it was.
    await page.goto(`${server.origin}/sources`);
    await expectAccessible(page, "the list with a Google mailbox");
    await openDrawer(page);
    await page.getByRole("button", { name: "Change client" }).click();
    await expect(page.getByLabel("Client ID")).toHaveValue(GOOGLE_CLIENT.id);
    await expect(page.getByLabel("Client secret")).toHaveValue("");
    await expect(
      page.getByText("With another client ID, every Google mailbox stops"),
    ).toBeVisible();
    await expectAccessible(page, "the client form while a mailbox uses it");
    await page.getByRole("button", { name: "Keep client" }).click();
    await expect(
      drawer(page).getByRole("heading", { name: "Sign in at Google" }),
    ).toBeFocused();
  });
}

test("a mailbox that Google opened is lost with a reload, not saved", async ({
  page,
}) => {
  await page.goto(`${server.origin}/sources?add=google`);
  await enterClient(page);
  await atGoogle(page, "Continue to Google", "Allow");
  await expect(
    drawer(page).getByRole("heading", { name: "Choose folders" }),
  ).toBeVisible();

  // Closing asks first, because the owner would have to sign in again.
  await page.keyboard.press("Escape");
  await expect(
    page.getByRole("heading", { name: "Discard this source?" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Keep editing" }).click();

  page.once("dialog", (dialog) => void dialog.accept());
  await page.reload();
  await expect(
    drawer(page).getByRole("heading", { name: "Sign in at Google" }),
  ).toBeVisible();
});

test("a mailbox that is a source already leads to it", async ({ page }) => {
  await page.goto(`${server.origin}/sources?add=google`);
  await enterClient(page);
  await atGoogle(page, "Continue to Google", "Allow");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page).toHaveURL(/\/sources\/\d+$/);
  const source = page.url();

  await page.goto(`${server.origin}/sources?add=google`);
  await atGoogle(page, "Continue to Google", "Allow");
  await page.getByRole("link", { name: "Open the existing source" }).click();
  await expect(page).toHaveURL(source);
});

test("a mailbox at Google's daily limit says when it goes on", async ({
  page,
}) => {
  await page.goto(`${server.origin}/sources?add=google`);
  await enterClient(page);
  await atGoogle(page, "Continue to Google", "Allow");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expectState(page, "Waiting");

  // The test mailbox is far too small to reach the limit, so the page is told
  // that it did.
  const reached = {
    state: "limit_reached",
    next_sync_at: new Date(Date.now() + 24 * 3_600_000).toISOString(),
    last_success: null,
  };
  await page.route(/\/api\/sources(\/\d+)?$/, async (route) => {
    const response = await route.fetch();
    const answer = await response.json();
    const json =
      "sources" in answer
        ? {
            ...answer,
            sources: answer.sources.map((source: object) => ({
              ...source,
              ...reached,
            })),
          }
        : { ...answer, ...reached };
    await route.fulfill({ response, json });
  });

  for (const width of [1280, 360]) {
    await page.setViewportSize({ width, height: 800 });
    await page.reload();
    await expectState(page, "Daily limit reached");
    await expect(stateSection(page)).toContainText("Goes on");
    await expect(stateSection(page)).toContainText(
      "Keep new mail in the mailbox until MailArkiv has caught up.",
    );
    // A sync before then would download nothing.
    await expect(page.getByRole("button", { name: "Sync now" })).toBeDisabled();
    await expect(page.getByRole("button", { name: "Pause" })).toBeEnabled();
    await expectAccessible(page, `the daily limit at ${width} px`);
  }
  await page.getByRole("link", { name: "Sources" }).first().click();
  await expect(
    page.getByRole("listitem").filter({ hasText: GOOGLE_USER }),
  ).toContainText("Daily limit reached");
  await expectAccessible(page, "the list with a mailbox at the daily limit");
});
