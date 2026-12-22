import { chmod, rm, writeFile } from "node:fs/promises";
import { dirname } from "node:path";

import { expect, test, type Locator, type Page } from "@playwright/test";

import {
  blobPath,
  EMAIL,
  expectNoSidewaysScroll,
  hold,
  PASSWORD,
  signIn,
  tabTo,
} from "./support/app";
import { importRead, readMail } from "./support/archive";
import {
  startServer,
  type ServerOptions,
  type TestServer,
} from "./support/server";
import { messageSheet, settledSheet } from "./support/view";

// The message sheet deletes the one message it shows, whatever its state,
// after a confirmation that names it. Acceptance closes the sheet, returns
// focus to the list, and drops the message from the selection, while the
// rest of the selection stays. A notification says Deleting until the index
// entry and the original are gone, then Deleted. Only a refusal MailArkiv
// answered says Couldn't delete; an uncertain answer claims neither outcome.

const ERASE = Buffer.from(
  "From: Anna Schmidt <anna@example.test>\r\nTo: archive@example.test\r\n" +
    "Subject: Erase me\r\nDate: Tue, 10 Nov 2026 09:00:00 +0000\r\n\r\n" +
    "quickerase1z quickboth1z\r\n",
);
const KEEP = Buffer.from(
  "From: ben@example.test\r\nTo: archive@example.test\r\nSubject: Keep me\r\n" +
    "Date: Tue, 10 Nov 2026 08:00:00 +0000\r\n\r\nquickkeep1z quickboth1z\r\n",
);

let server: TestServer;
let running: TestServer | null = null;

/** Starts the server a test needs, with the administrator's account. */
async function start(options: ServerOptions = {}): Promise<void> {
  server = await startServer(options);
  running = server;
  await server.createAccount(EMAIL, PASSWORD);
}

test.afterEach(async () => {
  await running?.stop();
  running = null;
});

function list(page: Page): Locator {
  return page.getByRole("list", { name: "Messages" });
}

function selectionCount(page: Page): Locator {
  return page.getByRole("status").filter({ hasText: /selected/ });
}

function confirmation(page: Page): Locator {
  return page.getByRole("dialog", { name: "Permanently delete this message?" });
}

/** Counts deletion requests, so a test can prove only one was sent. */
function countDeletions(page: Page): { sent: number } {
  const count = { sent: 0 };
  page.on("request", (request) => {
    if (
      request.method() === "POST" &&
      /\/api\/messages\/\d+\/delete$/.test(new URL(request.url()).pathname)
    ) {
      count.sent++;
    }
  });
  return count;
}

async function waitUntilFound(page: Page, word: string, found: number) {
  await expect
    .poll(
      async () => {
        const response = await page.request.post(
          `${server.origin}/api/search`,
          {
            data: {
              words: word,
              from: "",
              to: "",
              subject: "",
              attachment: "",
              list_date_from: null,
              list_date_before: null,
              has_attachments: false,
              page: 1,
            },
          },
        );
        if (!response.ok()) return response.status();
        return ((await response.json()) as { total: number }).total;
      },
      { timeout: 60_000 },
    )
    .toBe(found);
}

test("deletes a processed search hit from its sheet and keeps the rest of the selection", async ({
  page,
}) => {
  await start();
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "erase.eml", content: ERASE },
    { name: "keep.eml", content: KEEP },
  ]);
  await waitUntilFound(page, "quickboth1z", 2);
  await page.reload();

  // The list has no Delete of its own, for rows or a selection.
  await list(page).getByRole("checkbox").nth(0).check();
  await expect(selectionCount(page)).toContainText("1 selected");
  await expect(page.getByRole("button", { name: "Delete" })).toHaveCount(0);

  await page.getByLabel("Search messages", { exact: true }).fill("quickboth1z");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  const hits = page.getByRole("list", { name: "Search results" });
  await expect(hits.getByRole("listitem")).toHaveCount(2);
  await hits.getByRole("checkbox").nth(0).check();
  await hits.getByRole("checkbox").nth(1).check();
  await expect(selectionCount(page)).toContainText("2 selected");
  await expect(page.getByRole("button", { name: "Delete" })).toHaveCount(0);
  await hits.getByRole("link", { name: /Erase me/ }).click();
  const sheet = messageSheet(page);
  await expect(sheet).toBeVisible();
  await settledSheet(sheet);

  const remove = sheet.getByRole("button", { name: "Delete", exact: true });
  await remove.click();
  const dialog = confirmation(page);
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
  await expect(dialog).toContainText("Erase me");
  await expect(dialog).toContainText("Anna Schmidt");
  await expect(dialog).toContainText("anna@example.test");
  await expect(dialog).toContainText("10 Nov 2026");
  await expect(dialog).toContainText(`${ERASE.length} B`);
  await expect(dialog).toContainText("This can't be undone.");
  await expect(dialog).toContainText(
    "Download the original first if you need a copy.",
  );
  await expect(dialog).toContainText(
    "Backups made before now keep a copy until they rotate out.",
  );
  await expect(dialog).toContainText("archives it as a new message.");
  // A screen reader hears which message before the consequences, with the
  // sender said once under its From label.
  await expect(dialog).toHaveAccessibleDescription(
    /^Subject\s*Erase me\s*From\s*Anna Schmidt\s*anna@example\.test\s*Date\s*10 Nov 2026.*MailArkiv deletes/,
  );
  await expect(dialog).not.toHaveAccessibleDescription(/From\W*From/);

  // Escape and Cancel change nothing, and focus goes back to Delete.
  const deletions = countDeletions(page);
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(sheet).toBeVisible();
  await expect(remove).toBeFocused();
  await remove.click();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  await expect(remove).toBeFocused();
  expect(deletions.sent).toBe(0);
  await expect(selectionCount(page)).toContainText("2 selected");

  // A second press while the first waits sends nothing more.
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route("**/api/messages/*/delete", async (route) => {
    await held;
    await route.continue();
  });
  await remove.click();
  const confirm = dialog.getByRole("button", {
    name: /^(Permanently delete|Deleting…)$/,
  });
  await confirm.click();
  await expect(confirm).toHaveText(/Deleting…/);
  // Off but focusable while it waits, so only a forced press reaches it.
  await confirm.click({ force: true });
  await page.keyboard.press("Escape");
  await expect(dialog).toBeVisible();
  release();

  await expect(sheet).toBeHidden();
  await expect(dialog).toBeHidden();
  expect(deletions.sent).toBe(1);
  await expect(
    page.getByRole("heading", { level: 1, name: "Messages" }),
  ).toBeFocused();
  await expect(
    page.getByText(/1 message permanently deleted\./).first(),
  ).toBeVisible();
  await expect(page).not.toHaveURL(/[?&]open=/);

  // The results refresh without it, and the other hit stays selected.
  await expect(hits.getByRole("listitem")).toHaveCount(1);
  await expect(hits).toContainText("Keep me");
  await expect(selectionCount(page)).toContainText("1 selected");
  await expect(hits.getByRole("checkbox")).toBeChecked();
  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(list(page).getByRole("listitem")).toHaveCount(1);
  await expect(list(page)).toContainText("Keep me");

  // The old address finds nothing.
  await page.goto(`${server.origin}/?open=${ids.get("erase.eml")}`);
  await expect(messageSheet(page)).toBeVisible();
  await expect(
    messageSheet(page).getByRole("button", { name: "Delete", exact: true }),
  ).toBeDisabled();
});

test("deletes messages whose preview fails, named from their capture", async ({
  page,
}) => {
  await start();
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "missing.eml", content: ERASE },
    { name: "damaged.eml", content: KEEP },
  ]);
  await rm(blobPath(server, ERASE));
  await rm(blobPath(server, KEEP));
  await writeFile(
    blobPath(server, KEEP),
    Buffer.from("not the archived bytes\r\n"),
  );

  // A direct link over Processing problems, where neither has a row.
  for (const [name, content] of [
    ["missing.eml", ERASE],
    ["damaged.eml", KEEP],
  ] as const) {
    await page.goto(`${server.origin}/problems?open=${ids.get(name)}`);
    const sheet = messageSheet(page);
    await expect(sheet).toBeVisible();
    await settledSheet(sheet);
    const remove = sheet.getByRole("button", { name: "Delete", exact: true });
    await expect(remove).toBeEnabled();
    await remove.click();
    const dialog = confirmation(page);
    // Labelled as its history labels where it came from.
    await expect(dialog).toHaveAccessibleDescription(
      new RegExp(`^Imported from\\s*${name.replace(".", "\\.")}`),
    );
    await expect(dialog).toContainText("Archived");
    await expect(dialog).toContainText(`${content.length} B`);
    await dialog.getByRole("button", { name: /Permanently delete/ }).click();
    await expect(sheet).toBeHidden();
    await expect(
      page.getByRole("heading", { level: 1, name: "Processing problems" }),
    ).toBeFocused();
    expect(
      (
        await page.request.get(`${server.origin}/api/messages/${ids.get(name)}`)
      ).status(),
    ).toBe(404);
  }
});

test("the confirmation stays with the message it names", async ({ page }) => {
  await start();
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "erase.eml", content: ERASE },
    { name: "keep.eml", content: KEEP },
  ]);
  await page.reload();
  await list(page)
    .getByRole("link", { name: /Erase me/ })
    .click();
  const sheet = messageSheet(page);
  await settledSheet(sheet);
  const remove = sheet.getByRole("button", { name: "Delete", exact: true });

  // The next message's reply is held, so Delete waits for it to arrive. It
  // stays focusable meanwhile, so J pressed on it keeps focus in the sheet.
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(
    `**/api/messages/${ids.get("keep.eml")}/content`,
    async (route) => {
      await held;
      await route.continue();
    },
  );
  await remove.focus();
  await page.keyboard.press("j");
  await expect(remove).toHaveAttribute("aria-disabled", "true");
  await expect(remove).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(confirmation(page)).toBeHidden();
  release();
  await settledSheet(sheet);
  await expect(remove).toBeEnabled();
  await expect(remove).toBeFocused();
  await remove.click();
  await expect(confirmation(page)).toContainText("Keep me");

  // Back closes the sheet and the confirmation with it. Nothing is sent.
  const deletions = countDeletions(page);
  await page.goBack();
  await expect(confirmation(page)).toBeHidden();
  await expect(sheet).toBeHidden();
  expect(deletions.sent).toBe(0);
  await expect(list(page).getByRole("listitem")).toHaveCount(2);
});

/** The tab's deletion notification, in whichever live region shows it. */
function notification(page: Page): Locator {
  return page
    .getByRole("region", { name: "Notifications" })
    .getByRole("listitem")
    .filter({
      hasText:
        /\b(Unconfirmed|Deleting|Deleted|Deletion not found|Operation not found)\b/,
    });
}

/** The request keys the page reads progress by. */
function readKeys(page: Page): Set<string> {
  const keys = new Set<string>();
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    const match = /^\/api\/operations\/([^/]+)$/.exec(path);
    if (request.method() === "GET" && match !== null) keys.add(match[1]);
  });
  return keys;
}

function processing(page: Page): Locator {
  return page.getByRole("region", { name: "Processing" });
}

/** Opens Status by its link, so the tab keeps following its operation. */
async function openStatus(page: Page): Promise<void> {
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: /^Status/ })
    .click();
  await expect(
    page.getByRole("heading", { level: 1, name: "Status" }),
  ).toBeVisible();
}

test("follows a deletion whose answer was lost until index and storage cleanup finish", async ({
  page,
}) => {
  // Storage cleanup tries again 30 seconds after it fails.
  test.setTimeout(180_000);
  await start({ search: { faults: "" } });
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "erase.eml", content: ERASE },
    { name: "keep.eml", content: KEEP },
  ]);
  await waitUntilFound(page, "quickboth1z", 2);
  // The index commits each removal and never answers, so cleanup waits at
  // its first step.
  await server.restart({ searchFaults: "after-commit=hang" });

  await page.goto(`${server.origin}/?open=${ids.get("erase.eml")}`);
  const sheet = messageSheet(page);
  await settledSheet(sheet);
  const deletions = countDeletions(page);
  const keys = readKeys(page);
  const said = notification(page);

  // MailArkiv commits the deletion, and its answer never reaches the page.
  await page.route("**/api/messages/*/delete", async (route) => {
    await route.fetch();
    await route.abort();
  });
  const { release } = await hold(page, "**/api/operations/*");
  await sheet.getByRole("button", { name: "Delete", exact: true }).click();
  await confirmation(page)
    .getByRole("button", { name: "Permanently delete" })
    .click();

  // Nothing proves either outcome yet, so nothing claims one.
  await expect(confirmation(page)).toBeHidden();
  await expect(sheet).toBeVisible();
  await expect(said).toContainText("Unconfirmed");
  await expect(said).toContainText("Erase me");
  await expect(said).toContainText(
    "MailArkiv hasn't confirmed whether the deletion started.",
  );
  await expect(said).not.toContainText(/Delet|Couldn't/);

  // Reading the saved key finds the deletion accepted. The row that takes
  // the deleted one's place gets focus.
  release();
  await expect(sheet).toBeHidden();
  await expect(
    list(page).getByRole("link", { name: "Open Keep me", exact: true }),
  ).toBeFocused();
  await expect(said).toContainText("Deleting");
  // One message has no count of done or bar, and is named while the tab
  // holds its name.
  await expect(said).toContainText("Erase me");
  await expect(said).not.toContainText("0 of 1");
  await expect(said.getByRole("progressbar")).toHaveCount(0);
  await expect(said).toContainText(
    "If this stops, check Status for search or storage failures.",
  );
  await expect(list(page).getByRole("listitem")).toHaveCount(1);
  await expect(list(page)).toContainText("Keep me");

  // Search pauses rather than show stale results.
  await page.getByLabel("Search messages", { exact: true }).fill("quickkeep1z");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(
    page.getByText("Search is removing deleted messages."),
  ).toBeVisible();

  // While it runs, the tab can't start another. The confirmation says so as
  // it opens, without claiming a failed try, and Permanently delete stays
  // off but focusable. Nothing is typed after this, because the sheet closes
  // by going back, and the list's saved search form returns once that lands.
  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await list(page)
    .getByRole("link", { name: /Keep me/ })
    .click();
  await settledSheet(sheet);
  await sheet.getByRole("button", { name: "Delete", exact: true }).click();
  const waiting = confirmation(page);
  await expect(waiting.getByRole("status")).toHaveText(
    "Another deletion or retry from this tab is still running. Wait for it to finish, then delete this message.",
  );
  await expect(waiting).toHaveAccessibleDescription(/still running/);
  const blocked = waiting.getByRole("button", { name: "Permanently delete" });
  await expect(blocked).toHaveAttribute("aria-disabled", "true");
  await blocked.focus();
  await page.keyboard.press("Enter");
  await expect(waiting).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(waiting).toBeHidden();
  await page.keyboard.press("Escape");
  await expect(sheet).toBeHidden();

  await openStatus(page);
  await expect(processing(page)).toContainText("1 pending deletion.");
  await expect(processing(page)).toContainText(
    "Check search and indexing if progress stops.",
  );
  await expect(said).toContainText("Deleting");

  // A reload follows the same deletion by its saved key. The tab no longer
  // holds the message's name, so it counts it instead.
  await page.reload();
  await expect(said).toContainText("Deleting");
  await expect(said).toContainText("1 message is being deleted.");
  await expect(said).not.toContainText("Erase me");

  // The original's folder is read-only, so storage cleanup fails and waits.
  const folder = dirname(blobPath(server, ERASE));
  await chmod(folder, 0o500);
  try {
    await server.restart({ searchFaults: "" });
    await waitUntilFound(page, "quickkeep1z", 1);
    await waitUntilFound(page, "quickerase1z", 0);
    await expect(async () => {
      await page.reload();
      await expect(processing(page)).toContainText(
        "MailArkiv couldn't remove 1 stored original. Check storage permissions.",
        { timeout: 1_000 },
      );
    }).toPass({ timeout: 60_000 });
    await expect(processing(page)).toContainText("1 pending deletion.");
    await expect(said).toContainText("Deleting");
    await expect(said).toContainText("1 message is being deleted.");
  } finally {
    await chmod(folder, 0o700);
  }

  // Deleted shows only once the original is gone too.
  await expect(said).toContainText("Deleted", { timeout: 60_000 });
  await expect(said).toContainText("1 message permanently deleted.");
  await page.reload();
  await expect(processing(page)).not.toContainText("pending deletion");
  expect(deletions.sent).toBe(1);
  expect(keys.size).toBe(1);
});

test("deletes by keyboard at 360 px from a direct link whose preview failed", async ({
  page,
}) => {
  await start();
  await page.setViewportSize({ width: 360, height: 780 });
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "erase.eml", content: ERASE },
    { name: "keep.eml", content: KEEP },
  ]);
  await rm(blobPath(server, ERASE));
  await page.goto(`${server.origin}/?open=${ids.get("erase.eml")}`);
  const sheet = messageSheet(page);
  await settledSheet(sheet);
  const deletions = countDeletions(page);

  const remove = sheet.getByRole("button", { name: "Delete", exact: true });
  await tabTo(page, remove);
  await page.keyboard.press("Enter");
  const dialog = confirmation(page);
  const cancel = dialog.getByRole("button", { name: "Cancel" });
  await expect(cancel).toBeFocused();
  await expect(dialog).toContainText("Erase me");
  await expect(dialog).toContainText(`${ERASE.length} B`);
  await expectNoSidewaysScroll(page, "the confirmation at 360 px");
  const box = await dialog.boundingBox();
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x + box!.width).toBeLessThanOrEqual(360);

  // Escape, and Enter on the focused Cancel, change nothing.
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(remove).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(cancel).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(dialog).toBeHidden();
  await expect(remove).toBeFocused();
  expect(deletions.sent).toBe(0);

  await page.keyboard.press("Enter");
  await expect(cancel).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(
    dialog.getByRole("button", { name: "Permanently delete" }),
  ).toBeFocused();
  await page.keyboard.press("Enter");

  // The row that takes the deleted one's place gets focus.
  await expect(sheet).toBeHidden();
  await expect(
    list(page).getByRole("link", { name: "Open Keep me", exact: true }),
  ).toBeFocused();
  const said = notification(page);
  await expect(said).toContainText("Deleted", { timeout: 30_000 });
  await expect(said).toContainText("1 message permanently deleted.");
  expect(deletions.sent).toBe(1);
  await expect(list(page).getByRole("listitem")).toHaveCount(1);
  await expectNoSidewaysScroll(page, "the notification at 360 px");
  const toast = await said.boundingBox();
  expect(toast!.x).toBeGreaterThanOrEqual(0);
  expect(toast!.x + toast!.width).toBeLessThanOrEqual(360);

  // Dismiss is reachable by keyboard, and focus doesn't fall to the page.
  const dismiss = said.getByRole("button", { name: "Dismiss" });
  await tabTo(page, dismiss);
  await page.keyboard.press("Enter");
  await expect(said).toHaveCount(0);
  await expect(page.locator("body")).not.toBeFocused();
});

/** A message with its own subject and date, so the list orders it. */
function dated(
  subject: string,
  hour: number,
): { name: string; content: Buffer } {
  return {
    name: `${subject.toLowerCase()}.eml`,
    content: Buffer.from(
      `From: ben@example.test\r\nTo: archive@example.test\r\nSubject: ${subject}\r\n` +
        `Date: Tue, 10 Nov 2026 ${String(hour).padStart(2, "0")}:00:00 +0000\r\n\r\n${subject}\r\n`,
    ),
  };
}

test("after a deletion, the row that takes the message's place gets focus", async ({
  page,
}) => {
  await start();
  await signIn(page, server);
  const malformed = new URL(
    "../../../internal/mailparse/testdata/malformed/",
    import.meta.url,
  );
  await importRead(page, server, [
    dated("First", 9),
    dated("Second", 8),
    dated("Third", 7),
    await readMail(malformed, "cut-off.eml"),
    await readMail(malformed, "broken-base64.eml"),
  ]);
  const said = notification(page);

  async function remove(rows: Locator, name: string) {
    await rows.getByRole("link", { name: `Open ${name}`, exact: true }).click();
    const sheet = messageSheet(page);
    await settledSheet(sheet);
    await sheet.getByRole("button", { name: "Delete", exact: true }).click();
    await confirmation(page)
      .getByRole("button", { name: "Permanently delete" })
      .click();
    await expect(sheet).toBeHidden();
  }

  // A middle row's place goes to the row below it.
  await page.goto(`${server.origin}/`);
  const messages = list(page);
  await expect(messages.getByRole("listitem")).toHaveCount(5);
  await remove(messages, "Second");
  await expect(
    messages.getByRole("link", { name: "Open Third", exact: true }),
  ).toBeFocused();
  await expect(messages.getByRole("listitem")).toHaveCount(4);
  await expect(said).toContainText("Deleted", { timeout: 30_000 });

  // On Processing problems too, where the last row's place goes to the row
  // above it.
  await page.goto(`${server.origin}/problems`);
  const problems = page.getByRole("list", { name: "Processing problems" });
  await expect(problems.getByRole("listitem")).toHaveCount(2);
  await remove(problems, "Bericht mit kaputtem Anhang");
  await expect(
    problems.getByRole("link", { name: "Open Abgeschnitten", exact: true }),
  ).toBeFocused();
  await expect(problems.getByRole("listitem")).toHaveCount(1);
});

test("at 360 px the sheet's toolbar fits a seven-digit place beside Delete", async ({
  page,
}) => {
  await start();
  await page.setViewportSize({ width: 360, height: 780 });
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "erase.eml", content: ERASE },
    { name: "keep.eml", content: KEEP },
  ]);
  // The list answers as the last page of 5,000,000 messages.
  await page.route("**/api/messages*", async (route) => {
    const real = await route.fetch();
    const body = (await real.json()) as { page_size: number };
    const total = 5_000_000;
    await route.fulfill({
      response: real,
      json: { ...body, total, page: Math.ceil(total / body.page_size) },
    });
  });
  await page.goto(`${server.origin}/?open=${ids.get("keep.eml")}`);
  const sheet = messageSheet(page);
  await settledSheet(sheet);
  // Boxes are final once the sheet has slid in.
  await page.evaluate(() =>
    Promise.allSettled(
      document.getAnimations().map((animation) => animation.finished),
    ),
  );

  // The number shows alone and whole, and screen readers still hear the
  // total.
  const place = sheet.getByText(/^Message [\d,]+ of [\d,]+$/);
  await expect(place).toHaveText(/^Message \d,\d{3},\d{3} of 5,000,000$/);
  const widths = await place.evaluate((element) => {
    const number = Array.from(element.childNodes).find(
      (node) =>
        node.nodeType === Node.TEXT_NODE && /\d/.test(node.textContent ?? ""),
    );
    const range = document.createRange();
    range.selectNodeContents(number!);
    return {
      number: range.getBoundingClientRect().width,
      shown: element.getBoundingClientRect().width,
    };
  });
  expect(widths.number).toBeGreaterThan(0);
  expect(widths.number).toBeLessThanOrEqual(widths.shown + 0.5);
  await expectNoSidewaysScroll(page, "the sheet at 360 px");

  // Close stays on screen, and the buttons keep at least 8 px between them.
  const boxes = await Promise.all(
    ["History", "Download original", "Delete", "Close"].map(async (name) => {
      const box = await sheet
        .getByRole("button", { name, exact: true })
        .boundingBox();
      return box!;
    }),
  );
  const close = boxes.at(-1)!;
  expect(close.x + close.width).toBeLessThanOrEqual(360);
  for (let index = 1; index < boxes.length; index++) {
    const before = boxes[index - 1];
    expect(boxes[index].x - (before.x + before.width)).toBeGreaterThanOrEqual(
      8,
    );
  }
});

test("a proven rollback says Couldn't delete, and an unknown operation asks for a review", async ({
  page,
}) => {
  await start();
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "erase.eml", content: ERASE },
  ]);
  await page.goto(`${server.origin}/?open=${ids.get("erase.eml")}`);
  const sheet = messageSheet(page);
  await settledSheet(sheet);

  // MailArkiv answers that the deletion rolled back.
  await page.route("**/api/messages/*/delete", (route) =>
    route.fulfill({
      status: 500,
      headers: { "MailArkiv-Response": "1" },
      contentType: "application/json",
      body: JSON.stringify({ error: "catalog_write_failed" }),
    }),
  );
  await sheet.getByRole("button", { name: "Delete", exact: true }).click();
  const dialog = confirmation(page);
  const confirm = dialog.getByRole("button", { name: "Permanently delete" });
  await confirm.click();
  await expect(dialog.getByRole("status")).toContainText(
    "Couldn't delete. MailArkiv couldn't save the deletion, so nothing changed.",
  );
  await expect(dialog.getByRole("status")).toContainText("Try again.");
  await expect(dialog).toBeVisible();
  await expect(notification(page)).toHaveCount(0);

  // A start that never reached MailArkiv leaves no operation under its key.
  await page.unroute("**/api/messages/*/delete");
  await page.route("**/api/messages/*/delete", (route) => route.abort());
  await confirm.click();
  await expect(dialog).toBeHidden();
  const said = notification(page);
  await expect(said).toContainText("Deletion not found");
  await expect(said).toContainText("Erase me");
  await expect(said).toContainText(
    "MailArkiv has no record of this deletion. The message may still be in the archive.",
  );
  await expect(said).toContainText(
    "Refresh the page and review the message before trying again.",
  );
  await expect(said).not.toContainText(/Deleting|Deleted|Couldn't/);
  await expect(sheet).toBeVisible();
  expect(
    (
      await page.request.get(
        `${server.origin}/api/messages/${ids.get("erase.eml")}`,
      )
    ).status(),
  ).toBe(200);
});

test("a message deleted elsewhere can't be confirmed again", async ({
  page,
}) => {
  await start();
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "erase.eml", content: ERASE },
  ]);
  await page.goto(`${server.origin}/?open=${ids.get("erase.eml")}`);
  const sheet = messageSheet(page);
  await settledSheet(sheet);
  await sheet.getByRole("button", { name: "Delete", exact: true }).click();
  const dialog = confirmation(page);
  await expect(dialog).toBeVisible();

  // Another tab deletes it while this confirmation is open.
  const answer = await page.request.post(
    `${server.origin}/api/messages/${ids.get("erase.eml")}/delete`,
    { data: { request_id: "deleted-in-another-tab" } },
  );
  expect(answer.status()).toBe(202);
  const deletions = countDeletions(page);
  const confirm = dialog.getByRole("button", { name: "Permanently delete" });
  await confirm.click();
  await expect(dialog.getByRole("status")).toContainText(
    "This message is no longer in the archive.",
  );

  // Nothing is left to delete, so only Close acts.
  await expect(confirm).toHaveAttribute("aria-disabled", "true");
  await expect(confirm).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(dialog).toBeVisible();
  expect(deletions.sent).toBe(1);
  await expect(dialog.getByRole("status")).toContainText(
    "Close the message and review the list.",
  );
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toBeHidden();

  // The sheet has read the message again and shows that it's gone, with
  // its actions off. Focus stays in the sheet, on its Close.
  await expect(sheet).toContainText("This message isn't in the archive.");
  await expect(
    sheet.getByRole("button", { name: "Delete", exact: true }),
  ).toBeDisabled();
  await expect(
    sheet.getByRole("button", { name: "History", exact: true }),
  ).toBeDisabled();
  await expect(
    sheet.getByRole("button", { name: "Close", exact: true }),
  ).toBeFocused();
});

test("deleting a message whose original is missing leaves no failure on Status", async ({
  page,
}) => {
  await start();
  await signIn(page, server);
  const ids = await importRead(page, server, [
    { name: "erase.eml", content: ERASE },
    { name: "keep.eml", content: KEEP },
  ]);
  await rm(blobPath(server, ERASE));
  // Opening the message reads the original and finds it gone.
  await page.goto(`${server.origin}/?open=${ids.get("erase.eml")}`);
  const sheet = messageSheet(page);
  await settledSheet(sheet);
  const missing = page.getByRole("heading", {
    name: "Missing original",
    exact: true,
  });
  await page.goto(`${server.origin}/status`);
  await expect(missing).toBeVisible();

  await page.getByRole("link", { name: /^Message \d+$/ }).click();
  await settledSheet(sheet);
  await sheet.getByRole("button", { name: "Delete", exact: true }).click();
  await confirmation(page)
    .getByRole("button", { name: "Permanently delete" })
    .click();
  await expect(notification(page)).toContainText("Deleted", {
    timeout: 60_000,
  });

  await openStatus(page);
  await expect(missing).toHaveCount(0);
  await expect(
    page
      .getByRole("navigation", { name: "Main" })
      .getByRole("link", { name: "Status", exact: true }),
  ).toBeVisible();
});
