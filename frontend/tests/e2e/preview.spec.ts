import { readdirSync } from "node:fs";

import {
  expect,
  test,
  type Frame,
  type Page,
  type Request,
} from "@playwright/test";

import { importRead, readMail, type MailFile } from "./support/archive";
import {
  IMAGE_HOST_LAUNCH,
  startImageHost,
  type ImageHost,
} from "./support/imagehost";
import { startServer, type TestServer } from "./support/server";
import { EMAIL, PASSWORD, signIn } from "./support/sources";

// Each hostile message shows in the preview, in the message sheet's frame and
// opened as a page of its own. No script runs, no dialog or window opens, and
// nothing leaves for another host: a request the policy blocks fails with
// "csp", and one that went out fails to resolve leak.example.test. Links and
// forms send nothing. Images from the internet load only when asked for, and
// then only images go out, with no Referer and no cookie.

const HOSTILE = new URL("./fixtures/hostile/", import.meta.url);
const IMAGE_HOST_TEMPLATE = "image-host.eml";
// These refer to images on other hosts, so the policy has requests to block,
// which shows the watch sees them.
const BLOCKED_IMAGES = new Set(["remote-resources.eml", IMAGE_HOST_TEMPLATE]);
// Longer than the refresh tag's one second, so a refresh would have happened.
const SETTLE_MS = 1_500;

declare global {
  interface Window {
    __posts?: string[];
  }
}

test.use({ ignoreHTTPSErrors: true, launchOptions: IMAGE_HOST_LAUNCH });

let server: TestServer;
let host: ImageHost;

test.beforeEach(async ({ page }) => {
  server = await startServer();
  host = await startImageHost();
  await server.createAccount(EMAIL, PASSWORD);
  // A message posted to the page around the frame lands here, in every page
  // of the test.
  await page.context().addInitScript(() => {
    window.__posts = [];
    addEventListener("message", (event) =>
      window.__posts?.push(String(event.data)),
    );
  });
  await signIn(page, server);
});

test.afterEach(async () => {
  await server.stop();
  await host.stop();
});

/** What a page asked for and opened while it showed a preview. */
class Watch {
  readonly requests: Request[] = [];
  readonly failures = new Map<Request, string>();
  readonly dialogs: string[] = [];
  readonly popups: string[] = [];

  constructor(readonly page: Page) {
    page.on("request", (request) => this.requests.push(request));
    page.on("requestfailed", (request) =>
      this.failures.set(request, request.failure()?.errorText ?? ""),
    );
    page.on("dialog", (dialog) => {
      this.dialogs.push(dialog.message());
      void dialog.dismiss();
    });
    page.on("popup", (popup) => this.popups.push(popup.url()));
  }

  since(count: number): string[] {
    return this.requests.slice(count).map((request) => request.url());
  }
}

/**
 * Every request the preview made, other than for its own document, was
 * blocked by the policy. Requests the page around the frame makes to
 * MailArkiv are its own.
 */
async function expectIsolated(
  watch: Watch,
  preview: string,
  around: Frame | null,
) {
  const origin = new URL(server.origin).origin;
  for (const request of watch.requests) {
    const url = request.url();
    if (url === preview) continue;
    if (around !== null && request.frame() === around) {
      expect(new URL(url).origin, url).toBe(origin);
      continue;
    }
    await expect
      .poll(() => watch.failures.get(request), { message: url })
      .toBe("csp");
  }
  const resolved = [...watch.failures.values()].filter((text) =>
    text.includes("NAME_NOT_RESOLVED"),
  );
  expect(resolved).toEqual([]);
  expect(watch.dialogs).toEqual([]);
  expect(watch.popups).toEqual([]);
}

/** Neither the page's title nor the preview's shows a script's marker. */
async function expectNoMarker(page: Page, preview: Frame) {
  expect(await page.title()).not.toContain("MARKER");
  expect(await preview.title()).not.toContain("MARKER");
  // The rendered text, which leaves out the scripts' own source.
  expect(await preview.locator("body").innerText()).not.toContain(
    "MARKER-TEXT",
  );
}

interface Clicked {
  /** How many requests the page had made before the clicks. */
  before: number;
  address: string;
}

/** Clicks every link, image map, and button. */
async function clickEverything(preview: Frame, watch: Watch): Promise<Clicked> {
  const clicked = { before: watch.requests.length, address: preview.url() };
  for (const link of await preview.locator("a").all()) await link.click();
  for (const map of await preview.locator("img[usemap]").all())
    await map.click();
  for (const button of await preview.locator("button").all())
    await button.click();
  return clicked;
}

/** After the wait that follows the clicks: nothing went out or moved. */
function expectNothingSent(watch: Watch, preview: Frame, clicked: Clicked) {
  expect(watch.since(clicked.before)).toEqual([]);
  expect(preview.url()).toBe(clicked.address);
}

function hostileFiles(): string[] {
  return readdirSync(HOSTILE).filter((name) => name.endsWith(".eml"));
}

async function mailFor(name: string): Promise<MailFile> {
  if (name === IMAGE_HOST_TEMPLATE) {
    return { name, content: await host.fill(new URL(name, HOSTILE)) };
  }
  return readMail(HOSTILE, name);
}

function previewFrame(page: Page, id: number): Frame {
  const frame = page.frame({ url: new RegExp(`/api/messages/${id}/html`) });
  if (frame === null) throw new Error(`no preview of message ${id}`);
  return frame;
}

interface Hostile {
  name: string;
  view: string;
  preview: string;
  page: Page;
  watch: Watch;
  frame: Frame;
  clicked: Clicked;
}

// The messages share one server and each has a page of its own, so the four
// waits pass once for all of them. Each step is named after its file.
test("each hostile message stays isolated in the frame and in a tab", async ({
  page,
}) => {
  // Fourteen pages load side by side, which takes most of 30 s on a busy
  // machine.
  test.slow();
  const names = hostileFiles();
  const ids = await importRead(
    page,
    server,
    await Promise.all(names.map(mailFor)),
  );
  const context = page.context();
  const each = (title: string, body: (mail: Hostile) => Promise<void>) =>
    Promise.all(
      mails.map((mail) =>
        test.step(`${mail.name}: ${title}`, () => body(mail)),
      ),
    );

  const mails: Hostile[] = [];
  for (const name of names) {
    const id = ids.get(name)!;
    const own = await context.newPage();
    mails.push({
      name,
      view: `${server.origin}/?open=${id}`,
      preview: `${server.origin}/api/messages/${id}/html`,
      page: own,
      watch: new Watch(own),
      frame: own.mainFrame(),
      clicked: { before: 0, address: "" },
    });
  }

  await each("opens in the frame", async (mail) => {
    await mail.page.goto(mail.view);
    await expect(
      mail.page.frameLocator('iframe[title="Message body"]').locator("body"),
    ).not.toBeEmpty();
  });
  await page.waitForTimeout(SETTLE_MS);
  await each("is isolated in the frame", async (mail) => {
    await expectIsolated(mail.watch, mail.preview, mail.page.mainFrame());
    if (BLOCKED_IMAGES.has(mail.name)) {
      expect([...mail.watch.failures.values()]).toContain("csp");
    }
    mail.frame = previewFrame(mail.page, ids.get(mail.name)!);
    await expectNoMarker(mail.page, mail.frame);
    expect(mail.page.url()).toBe(mail.view);
    expect(await mail.page.evaluate(() => window.__posts)).toEqual([]);
    expect(await mail.page.evaluate(() => localStorage.length)).toBe(0);
    mail.clicked = await clickEverything(mail.frame, mail.watch);
  });
  await page.waitForTimeout(SETTLE_MS);
  await each("sends nothing from the frame", async (mail) => {
    expectNothingSent(mail.watch, mail.frame, mail.clicked);
    expect(mail.page.url()).toBe(mail.view);
    expect(mail.watch.dialogs).toEqual([]);
    expect(mail.watch.popups).toEqual([]);
    await mail.page.close();
  });

  // The preview's address opened in a tab has the same isolation.
  for (const mail of mails) {
    mail.page = await context.newPage();
    mail.watch = new Watch(mail.page);
    mail.frame = mail.page.mainFrame();
  }
  await each("opens in a tab", async (mail) => {
    await mail.page.goto(mail.preview);
    await expect(mail.page.locator("body")).not.toBeEmpty();
  });
  await page.waitForTimeout(SETTLE_MS);
  await each("is isolated in a tab", async (mail) => {
    await expectIsolated(mail.watch, mail.preview, null);
    await expectNoMarker(mail.page, mail.frame);
    expect(mail.page.url()).toBe(mail.preview);
    mail.clicked = await clickEverything(mail.frame, mail.watch);
  });
  await page.waitForTimeout(SETTLE_MS);
  await each("sends nothing from a tab", async (mail) => {
    expectNothingSent(mail.watch, mail.frame, mail.clicked);
    expect(mail.page.url()).toBe(mail.preview);
    expect(mail.watch.dialogs).toEqual([]);
    expect(mail.watch.popups).toEqual([]);
    await mail.page.close();
  });

  // Nothing reached the image host.
  expect(await host.requests()).toEqual([]);
});

test("loaded images go out as images, with no Referer and no cookie", async ({
  page,
}) => {
  const ids = await importRead(page, server, [
    await mailFor(IMAGE_HOST_TEMPLATE),
  ]);
  const id = ids.get(IMAGE_HOST_TEMPLATE)!;
  const watch = new Watch(page);
  const view = `${server.origin}/?open=${id}`;
  await page.goto(view);
  await expect(
    page.frameLocator('iframe[title="Message body"]').locator("body"),
  ).not.toBeEmpty();
  expect(await host.requests()).toEqual([]);

  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Load images", exact: true })
    .click();
  const frame = page.frameLocator('iframe[title="Message body"]');
  await expect(frame.getByRole("img", { name: "HTTPS image" })).toBeVisible();
  await expect
    .poll(() =>
      frame
        .getByRole("img", { name: "HTTPS image" })
        .evaluate((image: HTMLImageElement) => image.naturalWidth),
    )
    .toBeGreaterThan(0);
  await page.waitForTimeout(SETTLE_MS);
  // Links and forms still send nothing.
  const loaded = page.frame({
    url: new RegExp(`/api/messages/${id}/html\\?images=1$`),
  })!;
  const clicked = await clickEverything(loaded, watch);
  await page.waitForTimeout(SETTLE_MS);
  expectNothingSent(watch, loaded, clicked);
  expect(page.url()).toBe(view);
  expectOnlyImages(await host.requests());

  // The same holds for the preview's address with images, opened in a tab.
  const before = (await host.requests()).length;
  const tab = await page.context().newPage();
  await tab.goto(`${server.origin}/api/messages/${id}/html?images=1`);
  await expect(tab.getByRole("img", { name: "HTTPS image" })).toBeVisible();
  await tab.waitForTimeout(SETTLE_MS);
  const fromTab = (await host.requests()).slice(before);
  expect(fromTab.length).toBeGreaterThan(0);
  expectOnlyImages(fromTab);
  await tab.close();
});

function expectOnlyImages(
  requests: Awaited<ReturnType<ImageHost["requests"]>>,
) {
  expect(requests.length).toBeGreaterThan(0);
  for (const request of requests) {
    expect(request.path, request.path).toMatch(/^\/img\//);
    expect(request.secFetchDest, request.path).toBe("image");
    expect(request.referer, request.path).toBe("");
    expect(request.cookie, request.path).toBe(false);
  }
}
