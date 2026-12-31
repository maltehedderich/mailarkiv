import { createServer } from "node:http";
import type { AddressInfo } from "node:net";

import { expect, test, type Page, type Response } from "@playwright/test";

import { EMAIL, openImport, openMessages, PASSWORD } from "./support/app";
import { importRead } from "./support/archive";
import { startExportGate } from "./support/exportgate";
import { startServer, type TestServer } from "./support/server";

// Direct requests without a session are tested in Go using the route table.
// These tests cover browser session behavior and requests another site makes
// from a signed-in administrator's browser.

const NEW_PASSWORD = "a different horse battery";
const ENDED = "Your session ended. Sign in again to continue.";
const CONTENT = Buffer.from(
  "From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Synthetic\r\n\r\nHello.\r\n",
);
const FRAMED_MARKER = "framedmarkerk2v8";
/** An HTML body and, as part 2, an HTML attachment, both with the marker. */
const FRAMED = Buffer.from(
  [
    "From: sender@example.test",
    "To: admin@example.test",
    "Subject: Framed",
    "MIME-Version: 1.0",
    'Content-Type: multipart/mixed; boundary="mix"',
    "",
    "--mix",
    "Content-Type: text/html; charset=utf-8",
    "",
    `<p>${FRAMED_MARKER}</p>`,
    "--mix",
    "Content-Type: text/html; charset=utf-8",
    'Content-Disposition: attachment; filename="page.html"',
    "",
    `<h1>${FRAMED_MARKER}</h1>`,
    "--mix--",
    "",
  ].join("\r\n"),
);

let server: TestServer;

// A row names its message by the file name until processing reads it, then
// by its subject, so the tests find rows by their links.
function rowLinks(page: Page) {
  return page
    .getByRole("list", { name: "Messages" })
    .getByRole("link", { name: /^Open / });
}

/** The toasts on the page, whose list is empty without any. */
function toasts(page: Page) {
  return page
    .getByRole("region", { name: "Notifications" })
    .getByRole("listitem");
}

test.beforeEach(async () => {
  server = await startServer();
});

test.afterEach(async () => {
  await server.stop();
});

async function submitSignIn(page: Page, email: string, password: string) {
  await page.getByLabel("Email address").fill(email);
  await page.getByLabel("Password").fill(password);
  const answered = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/session" &&
      response.request().method() === "POST",
  );
  await page.getByRole("button", { name: "Sign in" }).click();
  await answered;
}

/** Opens the app with no session and signs in from the sign-in page. */
async function signInFromStart(page: Page, origin = server.origin) {
  await page.goto(origin);
  await expect(page).toHaveURL(`${origin}/sign-in`);
  await submitSignIn(page, EMAIL, PASSWORD);
  await expect(page).toHaveURL(`${origin}/`);
}

/** Imports one file, then returns to the message list. */
async function importFile(page: Page) {
  await openImport(page);
  await page.getByLabel("Choose a file").setInputFiles({
    name: "synthetic.eml",
    mimeType: "message/rfc822",
    buffer: CONTENT,
  });
  await page.getByRole("button", { name: "Import" }).click();
  await expect(
    page.getByRole("region", { name: "Notifications" }),
  ).toContainText("Archived");
  await openMessages(page);
}

/** Waits for sign-in and returns its query. */
async function signInQuery(page: Page): Promise<URLSearchParams> {
  await expect(page).toHaveURL(/\/sign-in(\?|$)/);
  return new URL(page.url()).searchParams;
}

// The server sends frame-ancestors 'none', and the browser must refuse to
// show the page. The other site is a real server on 127.0.0.1, another origin
// than localhost: Chromium's local network checks would block a public
// origin's frame before MailArkiv answered at all.
test("another site can't show MailArkiv in a frame", async ({ page }) => {
  const other = await serveFramingPage(`${server.origin}/sign-in`);
  try {
    const answered = page.waitForResponse(`${server.origin}/sign-in`);
    const refused = page.waitForEvent("requestfailed", (request) =>
      request.url().startsWith(server.origin),
    );

    await page.goto(other.origin);

    // MailArkiv answered, so only the browser's refusal keeps the page out.
    const response = await answered;
    expect(response.status()).toBe(200);
    expect(response.headers()["content-security-policy"]).toContain(
      "frame-ancestors 'none'",
    );
    expect((await refused).failure()?.errorText).toBe(
      "net::ERR_BLOCKED_BY_RESPONSE",
    );
    // Chromium shows its own error page in the frame.
    await expect
      .poll(() => page.frames().map((frame) => frame.url()))
      .toEqual([`${other.origin}/`, "chrome-error://chromewebdata/"]);
    await expect(
      page.frameLocator("iframe").getByRole("heading", { name: "Sign in" }),
    ).toHaveCount(0);
  } finally {
    await other.close();
  }
});

// A signed-in administrator visits another site that frames a message's
// preview and its HTML attachment. The browser refuses both frames, so
// neither shows anything from the message and nothing downloads.
test("another site can't show a preview or an attachment in a frame", async ({
  page,
}) => {
  await server.createAccount(EMAIL, PASSWORD);
  await signInFromStart(page);
  const imported = await page.request.post(`${server.origin}/api/imports`, {
    headers: { "MailArkiv-File-Name": "framed.eml" },
    data: FRAMED,
  });
  expect(imported.status()).toBe(201);
  const { message } = (await imported.json()) as { message: { id: number } };
  const preview = `${server.origin}/api/messages/${message.id}/html`;
  const attachment = `${server.origin}/api/messages/${message.id}/attachments/2`;
  // This site's own requests get the message, so a frame that showed it
  // would show the marker.
  for (const url of [preview, attachment]) {
    await expect
      .poll(async () => (await page.request.get(url)).text())
      .toContain(FRAMED_MARKER);
  }

  const other = await serveFramingPage(preview, attachment);
  try {
    const answers: Response[] = [];
    const refusals: string[] = [];
    let downloads = 0;
    page.on("response", (response) => {
      if (response.url().startsWith(server.origin)) answers.push(response);
    });
    page.on("requestfailed", (request) => {
      if (request.url().startsWith(server.origin)) {
        refusals.push(request.failure()?.errorText ?? "");
      }
    });
    page.on("download", () => downloads++);

    await page.goto(other.origin);

    // Chromium shows its own error page in each frame.
    await expect
      .poll(() => page.frames().map((frame) => frame.url()))
      .toEqual([
        `${other.origin}/`,
        "chrome-error://chromewebdata/",
        "chrome-error://chromewebdata/",
      ]);
    expect(refusals).toEqual([
      "net::ERR_BLOCKED_BY_RESPONSE",
      "net::ERR_BLOCKED_BY_RESPONSE",
    ]);
    // MailArkiv answered each request, so the browser's refusal is what kept
    // the frames empty.
    expect(answers.length).toBeGreaterThanOrEqual(2);
    for (const answer of answers) {
      expect(answer.headers()["content-security-policy"]).toMatch(
        /frame-ancestors '(none|self)'/,
      );
    }
    for (const frame of page.frames()) {
      expect(await frame.content()).not.toContain(FRAMED_MARKER);
    }
    expect(downloads).toBe(0);
  } finally {
    await other.close();
  }
});

// A signed-in administrator visits another site whose form posts an export
// of a real message. MailArkiv refuses it before reading the session or the
// body, and nothing downloads.
test("another site's form can't start an export", async ({ page }) => {
  await server.createAccount(EMAIL, PASSWORD);
  await signInFromStart(page);
  const ids = await importRead(page, server, [
    { name: "synthetic.eml", content: CONTENT },
  ]);
  // A form can't send JSON, but a text/plain one comes close. This sends
  // {"message_ids":[id],"x":"="}.
  const field = `{"message_ids":[${ids.get("synthetic.eml")}],"x":"`;
  const other = await serveOtherSite(
    `<form method="post" enctype="text/plain" action="${server.origin}/api/exports">` +
      `<input type="hidden" name='${field}' value='"}'>` +
      `<button>Export</button></form>`,
  );
  try {
    let downloads = 0;
    page.on("download", () => downloads++);
    await page.goto(other.origin);
    const answered = page.waitForResponse(`${server.origin}/api/exports`);

    await page.getByRole("button", { name: "Export" }).click();

    const answer = await answered;
    expect(answer.request().method()).toBe("POST");
    expect(answer.status()).toBe(403);
    expect(await answer.json()).toEqual({ error: "cross_origin" });
    expect(answer.headers()["content-disposition"]).toBeUndefined();
    expect(downloads).toBe(0);
  } finally {
    await other.close();
  }
});

// While the administrator's own tab waits for an export's file, another site
// links to the file and frames it. Neither gets the file or takes it, so the
// tab's own download still completes. The gate holds the tab's request until
// the other site's requests have been answered.
test("another site can't fetch or frame an export's file", async ({ page }) => {
  await server.createAccount(EMAIL, PASSWORD);
  const gate = await startExportGate(server.origin);
  try {
    await signInFromStart(page, gate.origin);
    await importRead(page, server, [
      { name: "synthetic.eml", content: CONTENT },
    ]);
    await page.reload();
    await expect(rowLinks(page)).toHaveCount(1);
    await page.getByRole("checkbox", { name: "Select this page" }).check();

    gate.holdFile();
    const started = page.waitForResponse(
      (answer) =>
        answer.url() === `${gate.origin}/api/exports` &&
        answer.request().method() === "POST",
    );
    const saved = page.waitForEvent("download");
    await page.getByRole("button", { name: "Export", exact: true }).click();
    const { export: record } = (await (await started).json()) as {
      export: { file_address: string };
    };
    await expect.poll(() => gate.files).toBe(1);

    const file = `${server.origin}${record.file_address}`;
    const other = await serveOtherSite(
      `<a href="${file}" download>Get the export</a>` +
        `<iframe title="Framed export" src="${file}"></iframe>`,
    );
    try {
      const visitor = await page.context().newPage();
      const answers: Response[] = [];
      let downloads = 0;
      visitor.on("response", (answer) => {
        if (answer.url() === file) answers.push(answer);
      });
      visitor.on("download", () => downloads++);
      const refused = visitor.waitForEvent(
        "requestfailed",
        (request) => request.url() === file,
      );

      await visitor.goto(other.origin);

      // MailArkiv answered the frame, so the browser's refusal is what kept
      // it empty.
      expect((await refused).failure()?.errorText).toBe(
        "net::ERR_BLOCKED_BY_RESPONSE",
      );
      await expect
        .poll(() => visitor.frames().map((frame) => frame.url()))
        .toEqual([`${other.origin}/`, "chrome-error://chromewebdata/"]);

      const followed = visitor.waitForResponse(file);
      await visitor.getByRole("link", { name: "Get the export" }).click();
      // The page shows the link's answer, a JSON error. The frame's answer
      // was never shown, so its body can't be read.
      expect(await (await followed).json()).toHaveProperty("error");

      expect(answers).toHaveLength(2);
      for (const answer of answers) {
        expect([401, 403]).toContain(answer.status());
        expect(answer.headers()["content-disposition"]).toBeUndefined();
        expect(answer.headers()["content-security-policy"]).toContain(
          "frame-ancestors 'none'",
        );
      }
      expect(downloads).toBe(0);
    } finally {
      await other.close();
    }

    gate.releaseFile();
    const download = await saved;
    expect(await download.failure()).toBeNull();
    await expect(
      page.getByRole("region", { name: "Notifications" }),
    ).toContainText("Sent");
  } finally {
    await gate.close();
  }
});

// While the request runs, the button says so and keeps
// focus, and a second press doesn't send the form again.
test("sign-in shows that it's working and sends the form once", async ({
  page,
}) => {
  await server.createAccount(EMAIL, PASSWORD);
  await page.goto(`${server.origin}/sign-in`);
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  let posts = 0;
  await page.route("**/api/session", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    posts++;
    await held;
    await route.continue();
  });

  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password").fill("not the password");
  await page.getByRole("button", { name: "Sign in" }).click();

  const busy = page.getByRole("button", { name: "Signing in…" });
  await expect(busy).toHaveAttribute("aria-disabled", "true");
  await expect(busy).toBeFocused();
  await page.keyboard.press("Enter");

  release();
  await expect(
    page.getByText("That email address and password don't match."),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Sign in" })).toBeFocused();
  expect(posts).toBe(1);
});

/** Serves a page on another origin that frames each of `urls`. */
function serveFramingPage(
  ...urls: string[]
): Promise<{ origin: string; close(): Promise<void> }> {
  return serveOtherSite(
    urls
      .map(
        (url, index) =>
          `<iframe title="Framed ${index + 1}" src="${url}"></iframe>`,
      )
      .join(""),
  );
}

/** Serves a page with `body` on another origin. */
async function serveOtherSite(
  body: string,
): Promise<{ origin: string; close(): Promise<void> }> {
  const framer = createServer((_request, response) => {
    response.writeHead(200, { "Content-Type": "text/html" });
    response.end(`<!doctype html><title>Another site</title>${body}`);
  });
  await new Promise<void>((resolve) =>
    framer.listen(0, "127.0.0.1", () => resolve()),
  );
  // A server listening on a TCP port always reports an AddressInfo.
  const address = framer.address() as AddressInfo;
  return {
    origin: `http://127.0.0.1:${address.port}`,
    close: () =>
      new Promise<void>((resolve, reject) =>
        framer.close((error) => (error ? reject(error) : resolve())),
      ),
  };
}

// Only a tab that had a signed-in page open is told its session ended.
// Signing in still returns to the page asked for.
test("a first visit with no session shows only sign-in, and no session-ended message", async ({
  page,
}) => {
  await server.createAccount(EMAIL, PASSWORD);

  await test.step("the archive's address", async () => {
    await page.goto(server.origin);

    await expect(page).toHaveURL(`${server.origin}/sign-in`);
    await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
    // The only action on the page is signing in.
    await expect(page.getByRole("button")).toHaveText(["Sign in"]);
    await expect(
      page.getByRole("link", { name: /create|sign up|register/i }),
    ).toHaveCount(0);
    await expect(page.getByText(/session ended/i)).toHaveCount(0);
  });

  // The server's download redirect always says ended=1. A new tab ignores it.
  await page.goto(`${server.origin}/sign-in?ended=1&next=%2F`);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await expect(page.getByText(/session ended/i)).toHaveCount(0);

  await page.goto(`${server.origin}/?page=1`);
  await expect(page).toHaveURL(`${server.origin}/sign-in?next=%2F%3Fpage%3D1`);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await expect(page.getByText(/session ended/i)).toHaveCount(0);

  await submitSignIn(page, EMAIL, PASSWORD);
  await expect(page).toHaveURL(`${server.origin}/?page=1`);
});

// A new password ends the session, the next action opens sign-in with the
// message, and signing in returns to the page.
test("a session ended by a new password opens sign-in, then returns to the page", async ({
  page,
}) => {
  await server.createAccount(EMAIL, PASSWORD);
  await signInFromStart(page);
  await page.goto(`${server.origin}/import`);
  await expect(page.getByRole("heading", { name: "Import" })).toBeVisible();

  await server.setPassword(EMAIL, NEW_PASSWORD);

  const imports: string[] = [];
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/api/imports") {
      imports.push(request.method());
    }
  });
  await page.getByLabel("Choose a file").setInputFiles({
    name: "synthetic.eml",
    mimeType: "message/rfc822",
    buffer: CONTENT,
  });
  await page.getByRole("button", { name: "Import" }).click();

  await expect(page).toHaveURL(
    `${server.origin}/sign-in?ended=1&next=%2Fimport`,
  );
  await expect(page.getByText(ENDED)).toBeVisible();
  // The session check runs before the upload, so no byte was sent.
  expect(imports).toEqual([]);

  await submitSignIn(page, EMAIL, NEW_PASSWORD);
  await expect(page).toHaveURL(`${server.origin}/import`);
  await expect(page.getByRole("heading", { name: "Import" })).toBeVisible();
  await expect(toasts(page)).toHaveText([/Not imported/]);
});

// A page left open opens sign-in when the session's 12 hours run out, with no
// action, and the mail is gone from the screen.
test("a page left open opens sign-in when the session runs out", async ({
  page,
}) => {
  await server.createAccount(EMAIL, PASSWORD);
  await page.clock.install();
  await signInFromStart(page);
  await importFile(page);
  await expect(rowLinks(page)).toHaveCount(1);

  await page.clock.fastForward("12:00:00");

  await expect(page).toHaveURL(`${server.origin}/sign-in?ended=1`);
  await expect(page.getByText(ENDED)).toBeVisible();
  await expect(rowLinks(page)).toHaveCount(0);
});

test("a failed session read during navigation keeps the expiry deadline", async ({
  page,
}) => {
  await server.createAccount(EMAIL, PASSWORD);
  await page.clock.install();
  await signInFromStart(page);
  await page.route("**/api/session", (route) =>
    route.fulfill({
      status: 500,
      json: { error: "internal_error" },
      headers: { "MailArkiv-Response": "1" },
    }),
  );
  await page.getByRole("link", { name: "Sources", exact: true }).click();
  await expect(page).toHaveURL(`${server.origin}/sources`);
  await expect(page.getByText("This page couldn't be loaded.")).toBeVisible();

  await page.clock.fastForward("12:00:00");
  await expect(page).toHaveURL(
    `${server.origin}/sign-in?ended=1&next=%2Fsources`,
  );
  await expect(page.getByText(ENDED)).toBeVisible();
});

// Headless Chromium doesn't change visibility, so the test sends the event
// the browser would when showing the tab again.
test("a page shown again after a new password opens sign-in", async ({
  page,
}) => {
  await server.createAccount(EMAIL, PASSWORD);
  await signInFromStart(page);
  // A failed navigation read must also keep the visibility listeners.
  await page.route("**/api/session", (route) => route.abort());
  await page.getByRole("link", { name: "Sources", exact: true }).click();
  await expect(page).toHaveURL(`${server.origin}/sources`);
  await expect(page.getByText("This page couldn't be loaded.")).toBeVisible();
  await page.unroute("**/api/session");

  await server.setPassword(EMAIL, NEW_PASSWORD);
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );

  await expect(page).toHaveURL(
    `${server.origin}/sign-in?ended=1&next=%2Fsources`,
  );
  await expect(page.getByText(ENDED)).toBeVisible();

  await submitSignIn(page, EMAIL, NEW_PASSWORD);
  await expect(page).toHaveURL(`${server.origin}/sources`);
});

// The page fetches the file, gets a marked 401, and opens sign-in. The
// browser saves nothing.
test("a download after the session ended opens sign-in", async ({ page }) => {
  await server.createAccount(EMAIL, PASSWORD);
  await signInFromStart(page);
  await importFile(page);
  await page.goto(`${server.origin}/?page=1`);
  const download = page
    .getByRole("list", { name: "Messages" })
    .getByRole("button", { name: /download/i });
  await expect(download).toBeVisible();

  await server.setPassword(EMAIL, NEW_PASSWORD);

  let downloads = 0;
  page.on("download", () => downloads++);
  await download.click();

  const query = await signInQuery(page);
  expect(query.get("ended")).toBe("1");
  expect(query.get("next")).toBe("/?page=1");
  await expect(page.getByText(ENDED)).toBeVisible();
  expect(downloads).toBe(0);

  await submitSignIn(page, EMAIL, NEW_PASSWORD);
  await expect(page).toHaveURL(`${server.origin}/?page=1`);
  await expect(toasts(page)).toHaveText([
    /What you did last may not have gone through/,
  ]);

  // A sign-out leaves nothing to say to whoever comes next.
  await server.setPassword(EMAIL, PASSWORD);
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL(`${server.origin}/sign-in`);
  await submitSignIn(page, EMAIL, PASSWORD);
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await expect(toasts(page)).toHaveCount(0);
});

test("sign-out opens sign-in, and Back shows no list", async ({ page }) => {
  await server.createAccount(EMAIL, PASSWORD);
  await signInFromStart(page);
  await importFile(page);
  const list = page.getByRole("list", { name: "Messages" });
  await expect(rowLinks(page)).toHaveCount(1);

  await page.getByRole("button", { name: "Sign out" }).click();

  await expect(page).toHaveURL(`${server.origin}/sign-in`);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await expect(page.getByText(/session ended/i)).toHaveCount(0);
  // The server ended the session, not only this page.
  const status = await page.evaluate(
    async () => (await fetch("/api/session")).status,
  );
  expect(status).toBe(401);

  // Back reaches the list's URL, whose load reads the session again.
  const reread = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/session" &&
      response.request().method() === "GET",
  );
  await page.goBack();
  expect((await reread).status()).toBe(401);

  // The router shows sign-in but keeps the history entry Back reached, so the
  // address bar can still read /, so assert against the rendered screen.
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await expect(list).toHaveCount(0);
  await expect(rowLinks(page)).toHaveCount(0);
  await expect(page.getByText(/session ended/i)).toHaveCount(0);

  // Signing in from there still opens the list.
  await submitSignIn(page, EMAIL, PASSWORD);
  await expect(page).toHaveURL(`${server.origin}/`);
  await expect(rowLinks(page)).toHaveCount(1);
});
