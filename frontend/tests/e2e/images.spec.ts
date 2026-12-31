import {
  expect,
  test,
  type Frame,
  type Locator,
  type Page,
} from "@playwright/test";

import { EMAIL, hold, PASSWORD, signIn } from "./support/app";
import { importRead, readMail, type MailFile } from "./support/archive";
import {
  IMAGE_HOST_LAUNCH,
  startImageHost,
  type ImageHost,
} from "./support/imagehost";
import { startServer, type TestServer } from "./support/server";
import { messageSheet, settledSheet } from "./support/view";
import { expectAccessible } from "./support/wcag";

// Embedded images show in their place from data: addresses, only in PNG,
// JPEG, GIF, and WebP, and always stay listed under Embedded images, below the
// body. Images from the internet wait for Load images, which lasts for one
// view of one message. A band above the preview says they aren't loaded, and
// its Why? opens the reason. Beside the body switch, Why don't links open?
// opens that reason.
// Each fixture names its images by alt text: "Shown: …" must show and
// "Hidden: …" must not.

const IMAGES = new URL("./fixtures/images/", import.meta.url);
const REMOTE = "remote.eml";
/** Images from the internet, and a plain text that shows the link. */
const REMOTE_WITH_TEXT = "remote-with-text.eml";
const LOADED = "Images from the internet are loaded for this view.";

test.use({ ignoreHTTPSErrors: true, launchOptions: IMAGE_HOST_LAUNCH });

let server: TestServer;
let host: ImageHost;

test.beforeEach(async ({ page }) => {
  server = await startServer();
  host = await startImageHost();
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
});

test.afterEach(async () => {
  await server.stop();
  await host.stop();
});

function frame(page: Page) {
  return page.frameLocator('iframe[title="Message body"]');
}

function why(sheet: Locator) {
  return sheet.getByRole("button", { name: "Why?", exact: true });
}

function linksWhy(sheet: Locator) {
  return sheet.getByRole("button", { name: "Why don't links open?" });
}

/** What a disclosure opens, found by its aria-controls. */
async function opened(sheet: Locator, button: Locator): Promise<Locator> {
  const id = await button.getAttribute("aria-controls");
  expect(id).toBeTruthy();
  return sheet.locator(`[id="${id}"]`);
}

/** Waits for fonts and for the sheet's slide-in, so boxes are final. */
async function settled(page: Page) {
  await page.evaluate(async () => {
    await document.fonts.ready;
    await Promise.allSettled(
      document.getAnimations().map((animation) => animation.finished),
    );
  });
}

function previewFrame(page: Page, id: number): Frame {
  const found = page.frame({ url: new RegExp(`/api/messages/${id}/html`) });
  if (found === null) throw new Error(`no preview of message ${id}`);
  return found;
}

interface Shown {
  alt: string;
  naturalWidth: number;
}

async function imagesIn(preview: Frame): Promise<Shown[]> {
  return preview.locator("img").evaluateAll((images: HTMLImageElement[]) =>
    images.map((image) => ({
      alt: image.alt,
      naturalWidth: image.naturalWidth,
    })),
  );
}

// Go tests cover which images show, and the size limit. Only a browser can
// tell that the preview's policy lets an image through.
test("an embedded image shows in its place, and a missing one doesn't", async ({
  page,
}) => {
  const mail = await readMail(IMAGES, "missing-part.eml");
  const id = (await importRead(page, server, [mail])).get(mail.name)!;
  await page.goto(`${server.origin}/?open=${id}`);
  await expect(frame(page).locator("body")).not.toBeEmpty();
  await expect
    .poll(async () =>
      (await imagesIn(previewFrame(page, id))).map(({ alt, naturalWidth }) => [
        alt,
        naturalWidth > 0,
      ]),
    )
    .toEqual([
      ["Hidden: missing", false],
      ["Shown: present", true],
    ]);
  await expect(
    page
      .getByRole("region", { name: /^Embedded images/ })
      .getByRole("listitem")
      .filter({ hasText: "present.png" })
      .getByRole("button", { name: /^Save / }),
  ).toBeVisible();
});

test("images from the internet load only when asked, for that view", async ({
  page,
}) => {
  const remote: MailFile = {
    name: REMOTE,
    content: await host.fill(new URL(REMOTE, IMAGES)),
  };
  const other = await readMail(IMAGES, "screenshot.eml");
  const ids = await importRead(page, server, [remote, other]);
  const id = ids.get(REMOTE)!;
  const rows = page.getByRole("list", { name: "Messages" });
  const sheet = messageSheet(page);
  const close = sheet.getByRole("button", { name: "Close" });
  const notice = sheet.getByText("Images from the internet aren't loaded.");

  await page.goto(`${server.origin}/?open=${id}`);
  await expect(notice).toBeVisible();
  // What loading tells the sender waits behind Why?, which opens it in place.
  const reason = sheet.getByText(
    /can tell the sender when and from which network address (this|the) message was opened/,
  );
  await expect(reason).toBeHidden();
  await expect(why(sheet)).toHaveAttribute("aria-expanded", "false");
  await why(sheet).focus();
  await page.keyboard.press("Enter");
  await expect(why(sheet)).toHaveAttribute("aria-expanded", "true");
  await expect(reason).toBeVisible();
  await expect(await opened(sheet, why(sheet))).toHaveText(
    "Loading them can tell the sender when and from which network address this message was opened. They weren't archived, so they may differ from what arrived or be gone.",
  );
  await expectRemoteImages(page, id, false);
  expect(await host.requests()).toEqual([]);

  // From the keyboard, focus moves to the line that says they're loaded, and
  // the reasons stay open.
  await sheet.getByRole("button", { name: "Load images" }).focus();
  await page.keyboard.press("Enter");
  await expect(notice).toBeHidden();
  await expect(sheet.getByText(LOADED)).toBeFocused();
  await expect(reason).toBeVisible();
  // Loading images replaces the frame, so for a moment there is none, or the
  // old one detaches while it's read. The poll then tries again.
  await expect
    .poll(async () => {
      const preview = page.frame({
        url: new RegExp(`/api/messages/${id}/html`),
      });
      if (preview === null) return null;
      const shown = await imagesIn(preview).catch(() => null);
      return shown?.map(({ alt, naturalWidth }) => [alt, naturalWidth > 0]);
    })
    .toEqual([
      ["Remote: http", true],
      ["Remote: https", true],
      ["Remote: srcset", true],
    ]);
  // The host speaks only HTTPS, so the http: image arriving there came over
  // HTTPS.
  const paths = (await host.requests()).map(({ path }) => path);
  expect(paths).toContain("/img/http.png");
  expect(paths).toContain("/img/https.png");

  await test.step("the same message opened again", async () => {
    const before = (await host.requests()).length;
    await close.click();
    await expect(sheet).toBeHidden();
    await rows
      .getByRole("link", { name: "Open Images from the internet" })
      .click();
    await expect(notice).toBeVisible();
    await expectRemoteImages(page, id, false);
    expect((await host.requests()).length).toBe(before);
  });

  await test.step("another message, then this one", async () => {
    await sheet.getByRole("button", { name: "Load images" }).click();
    await expect(notice).toBeHidden();
    await close.click();
    await expect(sheet).toBeHidden();
    await rows.getByRole("link", { name: "Open Pasted screenshot" }).click();
    await expect(
      sheet.getByRole("heading", { name: "Pasted screenshot" }),
    ).toBeVisible();
    await close.click();
    await expect(sheet).toBeHidden();
    const before = (await host.requests()).length;
    await rows
      .getByRole("link", { name: "Open Images from the internet" })
      .click();
    await expect(notice).toBeVisible();
    await expectRemoteImages(page, id, false);
    expect((await host.requests()).length).toBe(before);
  });

  const preview = page.locator('iframe[title="Message body"]');
  const next = sheet.getByRole("button", { name: "Next message", exact: true });
  const previous = sheet.getByRole("button", {
    name: "Previous message",
    exact: true,
  });
  /**
   * Loads the images in the open view. Returns the buttons that step to the
   * other message and back: it's the list's only other row, so one of the
   * two steps to it, and the other steps back.
   */
  async function loadImages() {
    await expect(sheet).toHaveAccessibleName("Images from the internet");
    await expect(notice).toBeVisible();
    await sheet
      .getByRole("button", { name: "Load images", exact: true })
      .click();
    await expect(preview).toHaveAttribute(
      "src",
      `/api/messages/${id}/html?images=1`,
    );
    await expect
      .poll(() =>
        frame(page)
          .getByRole("img", { name: "Remote: https" })
          .evaluate((shown: HTMLImageElement) => shown.naturalWidth),
      )
      .toBeGreaterThan(0);
    const last = (await next.getAttribute("aria-disabled")) === "true";
    return { away: last ? previous : next, back: last ? next : previous };
  }

  await test.step("a step away and back, in the sheet", async () => {
    const unloaded = (await host.requests()).length;
    const { away, back } = await loadImages();
    await imagesSettled(page, id);
    const before = (await host.requests()).length;
    expect(before).toBeGreaterThan(unloaded);

    await away.click();
    await expect(sheet).toHaveAccessibleName("Pasted screenshot");
    await back.click();
    await expect(sheet).toHaveAccessibleName("Images from the internet");
    await expect(notice).toBeVisible();
    await expectRemoteImages(page, id, false);
    expect((await host.requests()).length).toBe(before);
  });

  await test.step("a step back before the other message arrives starts the view afresh", async () => {
    const { away, back } = await loadImages();
    const body = sheet.locator("[aria-busy]");
    const arrival = await hold(
      page,
      `**/api/messages/${ids.get(other.name)}/content`,
      { times: 1 },
    );

    await away.click();
    await expect(body).toHaveAttribute("aria-busy", "true");
    await back.click();
    await settledSheet(sheet);
    await expect(sheet).toHaveAccessibleName("Images from the internet");
    await expect(notice).toBeVisible();
    await expect(preview).toHaveAttribute("src", `/api/messages/${id}/html`);
    arrival.release();
  });
});

/** A fixture with the image host's address filled in. */
async function filled(name: string): Promise<MailFile> {
  return { name, content: await host.fill(new URL(name, IMAGES)) };
}

/** Opens a message in the sheet and waits until its boxes are final. */
async function openSettled(page: Page, id: number | undefined) {
  await page.goto(`${server.origin}/?open=${id}`);
  const sheet = messageSheet(page);
  await settledSheet(sheet);
  await expect(frame(page).locator("body")).not.toBeEmpty();
  await settled(page);
  return sheet;
}

async function box(locator: Locator) {
  const found = await locator.boundingBox();
  if (found === null) throw new Error(`${locator} has no box`);
  return found;
}

const HELD = "Images from the internet aren't loaded.";
const LINKS_REMOVED =
  "Opening a link would load a page from the internet inside the preview, so MailArkiv removes link addresses from the HTML.";

test("Why don't links open? beside the switch says where a link's address is", async ({
  page,
}) => {
  const ids = await importRead(page, server, [
    await filled(REMOTE_WITH_TEXT),
    await filled(REMOTE),
  ]);
  const cases = [
    {
      name: REMOTE_WITH_TEXT,
      follow:
        "To follow a link, copy its address from Plain text. If Plain text doesn't show it, download the original and open it in a mail app.",
    },
    {
      name: REMOTE,
      follow:
        "To follow a link, download the original and open it in a mail app.",
    },
  ];
  for (const { name, follow } of cases) {
    const sheet = await openSettled(page, ids.get(name));
    const button = linksWhy(sheet);
    const answer = await opened(sheet, button);
    await expect(button, name).toHaveAttribute("aria-expanded", "false");
    await expect(answer, name).toBeHidden();
    await button.focus();
    await page.keyboard.press("Enter");
    await expect(button, name).toHaveAttribute("aria-expanded", "true");
    await expect(answer, name).toBeVisible();
    await expect(answer, name).toHaveText(`${LINKS_REMOVED} ${follow}`);
  }

  // It explains the HTML, so Plain text has none.
  const sheet = messageSheet(page);
  await openSettled(page, ids.get(REMOTE_WITH_TEXT));
  await sheet.getByRole("button", { name: "Plain text", exact: true }).click();
  await expect(linksWhy(sheet)).toHaveCount(0);
  await sheet.getByRole("button", { name: "HTML", exact: true }).click();
  await expect(linksWhy(sheet)).toBeVisible();
});

/** Each is at most one line tall, and each starts after the one before. */
async function expectOneRow(parts: Locator[], what: string) {
  const boxes = await Promise.all(
    parts.map(async (part) => ({
      ...(await box(part)),
      line: await part.evaluate((element) =>
        parseFloat(getComputedStyle(element).lineHeight),
      ),
    })),
  );
  for (const found of boxes) {
    expect(found.height, what).toBeLessThan(2 * found.line);
  }
  const lowestTop = Math.max(...boxes.map(({ y }) => y));
  const highestBottom = Math.min(...boxes.map((b) => b.y + b.height));
  expect(lowestTop, what).toBeLessThan(highestBottom);
  for (let i = 1; i < boxes.length; i++) {
    expect(boxes[i].x, what).toBeGreaterThanOrEqual(
      boxes[i - 1].x + boxes[i - 1].width,
    );
  }
}

for (const { width, how } of [
  { width: 1280, how: "a click" },
  { width: 360, how: "Enter" },
] as const) {
  test(`at ${width} px the images band sits below the switch row, and Load images by ${how} leaves the preview in place and focuses the loaded line`, async ({
    page,
  }) => {
    const ids = await importRead(page, server, [
      await filled(REMOTE_WITH_TEXT),
    ]);
    await page.setViewportSize({ width, height: 800 });
    const sheet = await openSettled(page, ids.get(REMOTE_WITH_TEXT));

    const reason = await opened(sheet, why(sheet));
    const band = reason.locator("..");
    const answer = await opened(sheet, linksWhy(sheet));
    const load = sheet.getByRole("button", { name: "Load images" });
    const previewTop = async () =>
      (await box(page.locator('iframe[title="Message body"]'))).y;

    // Why don't links open? stays clear of the switch, wrapping under it
    // where the row is narrow, and the band starts below both and holds its
    // buttons.
    const choices = await box(
      sheet.getByRole("group", { name: "Show body as" }),
    );
    const links = await box(linksWhy(sheet));
    const apart =
      links.x >= choices.x + choices.width ||
      links.y >= choices.y + choices.height;
    expect(apart, "Why don't links open? overlaps the switch").toBe(true);
    const notes = await box(band);
    expect(notes.y).toBeGreaterThanOrEqual(choices.y + choices.height);
    expect(notes.y).toBeGreaterThanOrEqual(links.y + links.height);
    for (const button of [load, why(sheet)]) {
      const inside = await box(button);
      expect(inside.x).toBeGreaterThanOrEqual(notes.x);
      expect(inside.y).toBeGreaterThanOrEqual(notes.y);
      expect(inside.x + inside.width).toBeLessThanOrEqual(
        notes.x + notes.width,
      );
      expect(inside.y + inside.height).toBeLessThanOrEqual(
        notes.y + notes.height,
      );
    }

    if (width === 1280) {
      const held = sheet.getByText(HELD, { exact: true });
      await expectOneRow([held, why(sheet), load], "images held");
    }

    const closed = await previewTop();
    await linksWhy(sheet).click();
    await why(sheet).click();
    await expect(answer).toBeVisible();
    await expect(reason).toBeVisible();
    // The links answer opens between the switch row and the band.
    const between = await box(answer);
    expect(between.y).toBeGreaterThanOrEqual(links.y + links.height);
    expect(between.y + between.height).toBeLessThanOrEqual((await box(band)).y);
    await expectAccessible(page, `both reasons open at ${width} px`);
    const open = await previewTop();
    if (how === "Enter") {
      await load.focus();
      await page.keyboard.press("Enter");
    } else {
      await load.click();
    }
    await expect(sheet.getByText(LOADED)).toBeFocused();
    await expect(page.locator('iframe[title="Message body"]')).toHaveAttribute(
      "src",
      /\?images=1$/,
    );
    expect(await previewTop()).toBe(open);
    await expect(reason).toBeVisible();
    await why(sheet).click();
    await linksWhy(sheet).click();
    await expect(reason).toBeHidden();
    await expect(answer).toBeHidden();
    expect(await previewTop()).toBe(closed);
    if (width === 1280) {
      const loaded = sheet.getByText(LOADED, { exact: true });
      await expectOneRow([loaded, why(sheet)], "images loaded");
    }
  });
}

async function expectRemoteImages(page: Page, id: number, loaded: boolean) {
  await expect(
    frame(page).getByRole("img", { name: "Remote: https" }),
  ).toBeAttached();
  await expect(page.locator('iframe[title="Message body"]')).toHaveAttribute(
    "src",
    loaded ? `/api/messages/${id}/html?images=1` : `/api/messages/${id}/html`,
  );
  await imagesSettled(page, id);
  for (const image of await imagesIn(previewFrame(page, id))) {
    expect(image.naturalWidth, image.alt).toBe(0);
  }
}

/**
 * Waits until every image in the preview has loaded or failed, so the host has
 * got every request it will get. An image still loading has no width either.
 */
async function imagesSettled(page: Page, id: number) {
  await expect
    .poll(async () => {
      // Loading images replaces the frame, so for a moment there is none, or
      // the old one detaches while it's read.
      const preview = page.frame({
        url: new RegExp(`/api/messages/${id}/html`),
      });
      if (preview === null) return false;
      return preview
        .evaluate(
          () =>
            document.readyState === "complete" &&
            document.images.length > 0 &&
            [...document.images].every((image) => image.complete),
        )
        .catch(() => false);
    })
    .toBe(true);
}
