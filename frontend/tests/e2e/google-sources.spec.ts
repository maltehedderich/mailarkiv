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
  openAdd,
  REMOVAL_WARNING,
  stateSection,
} from "./support/sources";
import { expectAccessible } from "./support/wcag";

// An administrator sets up the Google client, connects a mailbox, and connects
// it again after its access ended. Every screen on the way meets WCAG 2.2 AA in
// both themes and never scrolls sideways. Whatever goes wrong at Google leads
// back to where it can be tried again.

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

/** The drawer that has only the form for the Google client. */
function clientDrawer(page: Page) {
  return page.getByRole("dialog", { name: /^Google client/ });
}

function clientQuestion(page: Page) {
  return page.getByRole("dialog", { name: "Change to another Google client?" });
}

/** Answers Google's page, which the button named `from` opens. */
async function atGoogle(page: Page, from: string, answer: string) {
  await page.getByRole("button", { name: from, exact: true }).click();
  await page.getByRole("link", { name: answer, exact: true }).click();
}

async function openDrawer(page: Page) {
  await openAdd(page, "Google mailbox");
}

async function enterClient(page: Page, secret: string = GOOGLE_CLIENT.secret) {
  await page.getByLabel("Client ID").fill(GOOGLE_CLIENT.id);
  await page.getByLabel("Client secret").fill(secret);
  await page.getByRole("button", { name: "Save client" }).click();
  await expect(signInStep(page)).toBeFocused();
}

function signInStep(page: Page) {
  return drawer(page).getByRole("heading", { name: "Sign in at Google" });
}

function folderStep(page: Page) {
  return drawer(page).getByRole("heading", { name: "Choose folders" });
}

/** Connects GOOGLE_USER's mailbox and returns the address of its page. */
async function addGoogleMailbox(page: Page): Promise<string> {
  await page.goto(`${server.origin}/sources?add=google`);
  await enterClient(page);
  await atGoogle(page, "Continue to Google", "Allow");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page).toHaveURL(/\/sources\/\d+$/);
  await expectState(page, "Waiting", 10_000);
  return page.url();
}

/** A source's page says what was saved, and has focus at its name. */
async function expectSaid(page: Page, news: string) {
  await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
  await expect(page.getByRole("status").getByText(news)).toBeVisible();
}

/** The links under a sign-in that failed, in order. */
function ways(page: Page) {
  return page
    .getByRole("main")
    .getByRole("link", { name: /^(Try again|Back to|Change Google client)/ });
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
    await expect(page.getByText("Nothing was saved.")).toBeVisible();
    await expect(ways(page)).toHaveText(["Try again", "Back to Sources"]);
    await expectAccessible(page, "a sign-in that Google refused");
    await page.getByRole("link", { name: "Try again" }).click();
    await expect(signInStep(page)).toBeFocused();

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
    await expectSaid(page, "Mailbox added.");
    await expectState(page, "Waiting", 10_000);
    await expect(page.getByText("2 messages", { exact: true })).toBeVisible();

    // A Google mailbox has no password to edit.
    await page.getByRole("link", { name: "Edit" }).click();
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
    await expectSaid(page, "Mailbox connected again.");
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
    await expect(signInStep(page)).toBeFocused();
  });
}

test("a mailbox that Google opened outlasts a reload, and nothing else", async ({
  page,
}) => {
  await page.goto(`${server.origin}/sources?add=google`);
  await enterClient(page);
  const answered = page.waitForRequest("**/api/sources/google/finish");
  await atGoogle(page, "Continue to Google", "Allow");
  const { code } = (await answered).postDataJSON() as { code: string };
  await expect(folderStep(page)).toBeVisible();

  // What the tab keeps for it can't open a mailbox.
  const kept = await page.evaluate(() =>
    JSON.stringify([Object.entries(sessionStorage), history.state]),
  );
  expect(kept).toContain(GOOGLE_USER);
  expect(kept).not.toContain(GOOGLE_CLIENT.secret);
  expect(kept).not.toContain(code);
  expect(kept).not.toMatch(/(access|refresh)-/);

  page.on("dialog", (dialog) => void dialog.accept());
  await page.reload();
  await expect(folderStep(page)).toBeVisible();
  await expect(drawer(page).getByLabel("Name", { exact: true })).toHaveValue(
    GOOGLE_USER,
  );

  // Closing asks first, because the owner would have to sign in again.
  await page.keyboard.press("Escape");
  await expect(
    page.getByRole("heading", { name: "Discard this source?" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Keep editing" }).click();
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Discard source" }).click();
  await expect(page).toHaveURL(`${server.origin}/sources`);

  // Discarded, it's gone, also for Back.
  await openDrawer(page);
  await expect(signInStep(page)).toBeVisible();
  await page.goBack();
  await expect(drawer(page)).toBeHidden();
  await page.goBack();
  await expect(signInStep(page)).toBeVisible();

  // One that was reloaded can still be saved. Then Back doesn't offer it again.
  await atGoogle(page, "Continue to Google", "Allow");
  await expect(folderStep(page)).toBeVisible();
  await page.reload();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page).toHaveURL(/\/sources\/\d+$/);
  await page.goBack();
  await expect(signInStep(page)).toBeVisible();
});

for (const where of ["the same tab", "another tab"]) {
  test(`a mailbox that Google opened is never shown to who signs in next in ${where}`, async ({
    context,
    page,
  }) => {
    const other = { email: "carla@example.test", password: "another long one" };
    await server.createAccount(other.email, other.password);
    await page.goto(`${server.origin}/sources?add=google`);
    await enterClient(page);
    await atGoogle(page, "Continue to Google", "Allow");
    await expect(folderStep(page)).toBeVisible();

    // The session ends while the tab shows another site, so no page of MailArkiv
    // sees it end.
    page.on("dialog", (dialog) => void dialog.accept());
    await page.goto("about:blank");
    await server.setPassword(EMAIL, "a new password 5e1f");

    const tab = where === "another tab" ? await context.newPage() : page;
    await signIn(tab, server, other);
    await page.goto(`${server.origin}/sources`);
    await openDrawer(page);
    await expect(signInStep(page)).toBeVisible();
    await expect(page.getByText(GOOGLE_USER)).toHaveCount(0);
    const kept = await page.evaluate(() =>
      JSON.stringify({ ...sessionStorage }),
    );
    expect(kept).not.toContain(GOOGLE_USER);
  });
}

test("a session that ends while a source connects again leads back to that source", async ({
  page,
}) => {
  const source = await addGoogleMailbox(page);
  await google.withdraw();
  await page.getByRole("button", { name: "Sync now" }).click();
  await expectState(page, "Needs attention", 10_000);

  await page.getByRole("button", { name: "Connect again" }).click();
  const allow = page.getByRole("link", { name: "Allow", exact: true });
  await expect(allow).toBeVisible();
  const password = "a new password 5e1f";
  await server.setPassword(EMAIL, password);
  await allow.click();
  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();

  await expect(page.getByText("This sign-in at Google is over.")).toBeVisible();
  await expect(page.getByText("Nothing was changed.")).toBeVisible();
  await expect(ways(page)).toHaveText(["Back to the source"]);
  await page.getByRole("link", { name: "Back to the source" }).click();
  await expect(page).toHaveURL(source);
});

test("a sign-in that fails leads back to what it was for", async ({ page }) => {
  // The way to the source and back to a new mailbox takes six sign-ins.
  test.slow();
  const source = await addGoogleMailbox(page);
  const toSource = () => expect(ways(page)).toHaveText(["Back to the source"]);
  const toNew = () =>
    expect(ways(page)).toHaveText(["Try again", "Back to Sources"]);
  /** Answers the next finished sign-in in the server's place. */
  const finishWith = (status: number, json: object) =>
    page.route(
      "**/api/sources/google/finish",
      (route) =>
        route.fulfill({ status, json, headers: { "MailArkiv-Response": "1" } }),
      { times: 1 },
    );

  await google.withdraw();
  await page.getByRole("button", { name: "Sync now" }).click();
  await expectState(page, "Needs attention", 10_000);

  // Cancel at Google, for the source.
  await atGoogle(page, "Connect again", "Cancel");
  await expect(page.getByText("Nothing was changed.")).toBeVisible();
  await toSource();
  await page.getByRole("link", { name: "Back to the source" }).click();
  await expect(page).toHaveURL(source);

  // The wrong account.
  await finishWith(422, {
    error: "other_account",
    user_name: "carla@example.test",
  });
  await atGoogle(page, "Connect again", "Allow");
  await expect(
    page.getByText("this source collects from another account"),
  ).toBeVisible();
  await expect(page.getByText("Nothing was changed.")).toBeVisible();
  await toSource();

  // A new mailbox after that isn't taken for the source.
  await page.goto(`${server.origin}/sources?add=google`);
  await atGoogle(page, "Continue to Google", "Cancel");
  await expect(page.getByText("Nothing was saved.")).toBeVisible();
  await toNew();

  // The address works only once.
  await page.getByRole("link", { name: "Try again" }).click();
  await finishWith(503, {});
  await atGoogle(page, "Continue to Google", "Allow");
  await expect(
    page.getByText("The sign-in at Google didn't finish."),
  ).toBeVisible();
  await toNew();
  await page.goto(`${server.origin}/sources/google?state=used&code=used`);
  await expect(page.getByText("This sign-in at Google is over.")).toBeVisible();
  await toNew();

  // Trying again can't help here.
  await page.getByRole("link", { name: "Try again" }).click();
  await atGoogle(page, "Continue to Google", "Allow");
  await expect(
    page.getByRole("link", { name: "Open the existing source" }),
  ).toBeVisible();
  await expect(ways(page)).toHaveText(["Back to Sources"]);
});

test("a client that Google refuses leads to the form for the client", async ({
  page,
}) => {
  await page.goto(`${server.origin}/sources?add=google`);
  await enterClient(page, "synthetic-wrong-secret");
  await atGoogle(page, "Continue to Google", "Allow");
  await expect(
    page.getByText("Google doesn't accept the Google client."),
  ).toBeVisible();
  await expect(ways(page)).toHaveText([
    "Change Google client",
    "Try again",
    "Back to Sources",
  ]);
  await expectAccessible(page, "a sign-in with a client that Google refused");
  await page.getByRole("link", { name: "Change Google client" }).click();

  const form = clientDrawer(page);
  await expect(
    form.getByRole("heading", { name: "Change the Google client" }),
  ).toBeVisible();
  await expect(form.getByLabel("Client ID")).toBeFocused();
  await expect(form.getByLabel("Client ID")).toHaveValue(GOOGLE_CLIENT.id);
  await expect(form.getByRole("button", { name: "Keep client" })).toHaveCount(
    0,
  );
  await expectAccessible(page, "the form for the client alone");

  // An error goes once its field is corrected, and only that one.
  await form.getByLabel("Client ID").fill("1234");
  await form.getByRole("button", { name: "Save client" }).click();
  await expect(form.getByLabel("Client ID")).toBeFocused();
  const idProblem = form.getByText("Enter the client ID from Google");
  const secretProblem = form.getByText("Enter the client secret from Google.");
  await expect(idProblem).toBeVisible();
  await expect(secretProblem).toBeVisible();
  await form.getByLabel("Client ID").fill(GOOGLE_CLIENT.id);
  await expect(idProblem).toBeHidden();
  await expect(secretProblem).toBeVisible();

  // Behind the open drawer, the page's status would say it to nobody.
  await page.evaluate(() => {
    const said: { text: string; behind: boolean }[] = [];
    Object.assign(window, { said });
    new MutationObserver(() => {
      const text = [...document.querySelectorAll("main [role=status]")]
        .map((status) => status.textContent.trim())
        .join("");
      const behind = document.querySelector("dialog:modal") !== null;
      if (text !== "") said.push({ text, behind });
    }).observe(document.querySelector("main")!, {
      childList: true,
      characterData: true,
      subtree: true,
    });
  });
  await form.getByLabel("Client secret").fill(GOOGLE_CLIENT.secret);
  await form.getByRole("button", { name: "Save client" }).click();
  await expect(page).toHaveURL(`${server.origin}/sources`);
  await expect(page.getByText("Google client saved.")).toBeInViewport();
  const said = await page.evaluate(
    () =>
      (window as unknown as { said: { text: string; behind: boolean }[] }).said,
  );
  expect(said[0]).toEqual({
    text: expect.stringContaining("Google client saved."),
    behind: false,
  });

  await openDrawer(page);
  await atGoogle(page, "Continue to Google", "Allow");
  await expect(folderStep(page)).toBeVisible();
});

test("another client ID asks first, because every Google mailbox stops", async ({
  page,
}) => {
  const source = await addGoogleMailbox(page);
  await page.goto(`${server.origin}/sources`);
  const change = page.getByRole("link", { name: "Change Google client" });
  await change.click();
  const form = clientDrawer(page);
  const id = form.getByLabel("Client ID");
  const secret = form.getByLabel("Client secret");
  const save = form.getByRole("button", { name: "Save client" });
  const question = clientQuestion(page);
  const heading = page.getByRole("heading", { name: "Sources", level: 1 });

  // Without a secret nothing would be saved, so there's nothing to ask.
  await id.fill(" 5678.apps.googleusercontent.com ");
  await save.click();
  await expect(
    form.getByText("Enter the client secret from Google."),
  ).toBeVisible();
  await expect(question).toBeHidden();

  await secret.fill("synthetic-other-secret");
  await save.click();
  await expect(
    question.getByText(
      "1 Google mailbox stops at its next sync. Its owner has to sign in at Google again.",
    ),
  ).toBeVisible();
  await expect(question.getByRole("button", { name: "Cancel" })).toBeFocused();
  await expectAccessible(page, "the question before another client");

  /**
   * Closes the question with a key. Focus goes back once the dialog has said
   * that it closed, and typing before that could end up in another field.
   */
  const answer = async (key: "Enter" | "Escape") => {
    const closing = await question.evaluateHandle((dialog) => ({
      closed: new Promise<void>((resolve) => {
        dialog.addEventListener("close", () => resolve(), { once: true });
      }),
    }));
    await page.keyboard.press(key);
    await closing.evaluate(({ closed }) => closed);
    await expect(question).toBeHidden();
  };

  // Cancel keeps what was typed, and focus goes back to the button.
  await answer("Enter");
  await expect(save).toBeFocused();
  await expect(id).toHaveValue("5678.apps.googleusercontent.com");
  await expect(secret).toHaveValue("synthetic-other-secret");
  const saved = await page.request.get(`${server.origin}/api/sources/google`);
  expect(await saved.json()).toEqual({ client_id: GOOGLE_CLIENT.id });

  // From the field, focus goes back to the field.
  await id.press("Enter");
  await expect(question).toBeVisible();
  await answer("Escape");
  await expect(id).toBeFocused();

  // A new secret for the same client isn't asked about.
  await id.fill(` ${GOOGLE_CLIENT.id}`);
  await secret.fill(GOOGLE_CLIENT.secret);
  await save.click();
  await expect(page.getByText("Google client saved.")).toBeVisible();
  await expect(heading).toBeFocused();

  // With the other client, the mailbox stops, and its page leads back here.
  await change.click();
  await id.fill("5678.apps.googleusercontent.com");
  await secret.fill("synthetic-other-secret");
  await save.click();
  await question.getByRole("button", { name: "Change client" }).click();
  await expect(page.getByText("Google client saved.")).toBeVisible();
  await expect(heading).toBeFocused();

  await page.goto(source);
  await page.getByRole("button", { name: "Sync now" }).click();
  await expectState(page, "Needs attention", 10_000);
  await expect(
    stateSection(page).getByText("Google doesn't accept the Google client."),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Connect again" }),
  ).toBeVisible();
  await expectAccessible(page, "a source whose client Google refuses");
  await page.getByRole("link", { name: "Change Google client" }).click();
  await expect(form.getByLabel("Client ID")).toHaveValue(
    "5678.apps.googleusercontent.com",
  );
});

test("the question before another client counts the Google mailboxes", async ({
  page,
}) => {
  await addGoogleMailbox(page);
  await page.route("**/api/sources", async (route) => {
    const response = await route.fetch();
    const answer = await response.json();
    const [mailbox] = answer.sources;
    const copy = (id: number, change: object = {}) => ({
      ...mailbox,
      id,
      ...change,
    });
    const sources = [
      copy(1),
      copy(2),
      copy(3, { sign_in: "password" }),
      copy(4),
    ];
    await route.fulfill({ response, json: { ...answer, sources } });
  });
  await page.goto(`${server.origin}/sources?add=google`);
  await page.getByRole("button", { name: "Change client" }).click();
  await page.getByLabel("Client ID").fill("5678.apps.googleusercontent.com");
  await page.getByLabel("Client secret").fill("synthetic-other-secret");
  await page.getByRole("button", { name: "Save client" }).click();
  await expect(
    clientQuestion(page).getByText(
      "3 Google mailboxes stop at their next sync. Each one's owner has to sign in at Google again.",
    ),
  ).toBeVisible();
});

test("an address that Google won't accept says so before the sign-in", async ({
  page,
}) => {
  const source = await addGoogleMailbox(page);
  await google.withdraw();
  await page.getByRole("button", { name: "Sync now" }).click();
  await expectState(page, "Needs attention", 10_000);

  // The same server under a name that Google takes only with HTTPS.
  const { pathname, port } = new URL(source);
  const origin = `http://archive.localhost:${port}`;
  const reason = /^Google won't accept this address\./;
  await signIn(page, origin);
  await page.goto(`${origin}/sources?add=google`);
  await expect(signInStep(page)).toBeFocused();
  const go = page.getByRole("button", { name: "Continue to Google" });
  await expect(go).toBeDisabled();
  await expect(go).toHaveAccessibleDescription(reason);
  await expectAccessible(page, "the sign-in step at a refused address");

  // The keyboard reaches the button and its reason, and pressing does nothing.
  const buttons = page.getByRole("button", { name: "Cancel" });
  await buttons.focus();
  await page.keyboard.press("Tab");
  await expect(go).toBeFocused();
  let started = false;
  page.on("request", (request) => {
    started ||= request.url().endsWith("/google/sign-in");
  });
  await page.keyboard.press("Enter");
  await expect(go).toBeFocused();

  // The client can still be saved, because it serves the whole installation.
  await page.getByRole("button", { name: "Change client" }).click();
  await expect(drawer(page).getByText(reason)).toBeVisible();
  await expect(page.getByRole("button", { name: "Save client" })).toBeEnabled();

  await page.goto(`${origin}${pathname}`);
  const again = page.getByRole("button", { name: "Connect again" });
  await expect(again).toBeDisabled();
  await expect(again).toHaveAccessibleDescription(reason);
  await again.focus();
  await page.keyboard.press("Enter");
  await expect(again).toHaveText("Connect again");
  await expectAccessible(page, "a source at a refused address");
  expect(started).toBe(false);
});

test("a Google client that can't be read can be read again", async ({
  page,
}) => {
  await page.route("**/api/sources/google", (route) => route.abort(), {
    times: 2,
  });
  await page.goto(`${server.origin}/sources?add=google`);
  const problem = drawer(page).getByText(
    "Reading the Google client didn't finish.",
  );
  await expect(problem).toBeVisible();
  await expectAccessible(page, "a drawer without its client");
  const again = page.getByRole("button", { name: "Try again" });
  await again.click();
  await expect(problem).toBeVisible();
  await expect(again).toBeFocused();
  await again.click();
  await expect(page.getByLabel("Client ID")).toBeFocused();
});

test("a mailbox without All Mail says what that costs", async ({ page }) => {
  await page.route("**/api/sources/google/finish", async (route) => {
    const response = await route.fetch();
    const answer = await response.json();
    answer.mailbox.folders = answer.mailbox.folders.filter(
      (folder: { name: string }) => folder.name !== ALL_MAIL,
    );
    await route.fulfill({ response, json: answer });
  });
  await page.goto(`${server.origin}/sources?add=google`);
  await enterClient(page);
  await atGoogle(page, "Continue to Google", "Allow");
  await expect(
    drawer(page).getByText("Gmail doesn't show MailArkiv the All Mail folder."),
  ).toBeVisible();
  await expect(
    drawer(page).getByText("Then press Sign in again."),
  ).toBeVisible();
  await expect(
    folderChoice(page).getByRole("checkbox", { name: "INBOX", exact: true }),
  ).toBeChecked();
  await expectAccessible(page, "the folder choice without All Mail");

  await page.getByRole("button", { name: "Sign in again" }).click();
  await expect(signInStep(page)).toBeFocused();
});

test("a source left open shows its next sync, except in the edit form", async ({
  page,
}) => {
  const source = await addGoogleMailbox(page);
  await page.clock.install();
  const due = new Date(Date.now() + 5 * 60_000).toISOString();
  let reads = 0;
  await page.route(/\/api\/sources\/\d+$/, async (route) => {
    reads += 1;
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: { ...(await response.json()), next_sync_at: due },
    });
  });
  await page.goto(source);
  await expectState(page, "Waiting");
  expect(reads).toBe(1);

  await page.clock.fastForward("04:50");
  expect(reads).toBe(1);
  await page.clock.fastForward("00:15");
  await expect.poll(() => reads).toBeGreaterThan(1);

  await page.getByRole("link", { name: "Edit" }).click();
  await expect(page.getByLabel("Name", { exact: true })).toBeVisible();
  const before = reads;
  await page.clock.fastForward("10:00");
  expect(reads).toBe(before);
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
