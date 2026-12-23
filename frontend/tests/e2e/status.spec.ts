import { createHash } from "node:crypto";
import { execFile } from "node:child_process";
import { mkdir, readdir, rename, rm, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { promisify } from "node:util";

import { expect, test, type Locator, type Page } from "@playwright/test";

import {
  blobPath,
  EMAIL,
  expectNoSidewaysScroll,
  openImport,
  openMessages,
  PASSWORD,
  signIn as signInPage,
  tabTo,
} from "./support/app";
import { importRead } from "./support/archive";
import { startServer, type TestServer } from "./support/server";
import { messageSheet, settledSheet } from "./support/view";
import { expectAccessible } from "./support/wcag";

// The status screen lists what the server knows since its latest start, the
// Status item counts the problems on every signed-in page, and a restart
// clears both. It shows the search and indexing states, and starts a rebuild
// after asking. Check integrity runs in the background, and its findings join
// the problems until they're settled. problems.spec.ts checks the counts of
// messages with processing problems, with the list they link to.

const CONTENT = Buffer.from(
  "From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Synthetic\r\n\r\nHello.\r\n",
);
const HASH = createHash("sha256").update(CONTENT).digest("hex");

// What the screen covers, with the start time, and where older failures are.
const COVERS = "This screen covers only the time since the server started at";
const OLDER = "Older failures are in the server log.";
const NOTHING_FOUND =
  "Found no leftover temporary files and no unreferenced originals.";
const NO_PROBLEMS =
  "No failures and no unreferenced originals since the latest start.";
// Unreadable originals and hash mismatches share this explanation.
const DAMAGED = "Damaged original";
const DAMAGED_MEANING =
  "The stored file can't be read or does not match its content hash.";
const RESTORE_OR_DELETE =
  "Import the original again, for example by extracting the file named by the hash from an older backup, or delete the message if it was deleted on purpose, such as during a backup.";
const UNREFERENCED_NEXT_STEP =
  "None needed. Importing the same file again uses it.";

let server: TestServer | null = null;

/** Starts a server with an account. afterEach stops it. */
async function start(
  options: Parameters<typeof startServer>[0] = {},
): Promise<TestServer> {
  server = await startServer(options);
  await server.createAccount(EMAIL, PASSWORD);
  return server;
}

test.afterEach(async () => {
  await server?.stop();
  server = null;
});

async function signIn(page: Page) {
  await signInPage(page, running());
}

/**
 * The Status item in the sidebar. Its name carries the problem count, so a
 * string must match all of it.
 */
function statusItem(page: Page, name: string | RegExp = /^Status/) {
  return page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name, exact: typeof name === "string" });
}

/** The server the test started. */
function running(): TestServer {
  if (server === null) throw new Error("no server runs");
  return server;
}

async function openStatus(page: Page) {
  await statusItem(page).click();
  await expect(page).toHaveURL(`${running().origin}/status`);
  await expect(page.getByRole("heading", { name: "Status" })).toBeVisible();
}

function section(page: Page, name: string) {
  return page.getByRole("region", { name });
}

/** One group in Problems: a failure category, or the unreferenced originals. */
function problem(page: Page, name: string) {
  return section(page, "Problems")
    .getByRole("listitem")
    .filter({ has: page.getByRole("heading", { name, exact: true }) });
}

/** The one hash shown in full in an entry. */
async function fullHash(entry: Locator): Promise<string> {
  const groups = entry.locator("code span");
  await expect(groups).toHaveCount(16);
  return (await groups.allTextContents()).join("");
}

/** The status the server answers, read with the browser's session cookie. */
async function readStatus(page: Page) {
  const response = await page.request.get(`${running().origin}/api/status`);
  expect(response.status()).toBe(200);
  return (await response.json()) as {
    started_at: string;
    failures: { at: string; message_id?: number }[];
    integrity: {
      state: string;
      started_at: string | null;
      last_finished_at: string | null;
    };
    search: {
      needs_rebuild: { cause: string; since: string } | null;
      rebuild: { id: number } | null;
    };
  };
}

test("a damaged original is counted on every page, and a restart clears it", async ({
  page,
}) => {
  const started = await start();
  await signIn(page);

  await test.step("a clean start shows the start time and that recovery found nothing", async () => {
    await expect(statusItem(page, "Status")).toBeVisible();
    await openStatus(page);

    const { started_at } = await readStatus(page);
    const scope = page.getByText(COVERS);
    await expect(scope).toContainText(OLDER);
    await expect(scope.locator(`time[datetime="${started_at}"]`)).toBeVisible();
    await expect(section(page, "Problems")).toContainText(NO_PROBLEMS);
    await expect(section(page, "Recovery")).toContainText(NOTHING_FOUND);
    await expect(page.locator("body")).not.toContainText(/healthy/i);
    await expect(statusItem(page, "Status")).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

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
  const row = page
    .getByRole("list", { name: "Messages" })
    .getByRole("link", { name: /^Open / });
  await expect(row).toBeVisible();
  const id = new URL(
    (await row.getAttribute("href")) ?? "",
    started.origin,
  ).searchParams.get("open");
  expect(id).toMatch(/^\d+$/);
  await expect(statusItem(page, "Status")).toBeVisible();

  // Damage the stored copy and download it through the browser's session, so
  // the list page stays open and only an in-app navigation can update the
  // count.
  const blob = blobPath(started, HASH);
  await writeFile(blob, "Subject: not the original\r\n\r\n");
  const failed = await page.request.get(
    `${started.origin}/api/messages/${id}/original`,
  );
  expect(failed.status()).toBe(500);

  await openStatus(page);
  await expect(statusItem(page, "Status 1 problem")).toBeVisible();
  const failure = problem(page, DAMAGED);
  await expect(failure).toHaveCount(1);
  await expect(failure).toContainText(DAMAGED_MEANING);
  await expect(failure).toContainText(RESTORE_OR_DELETE);
  const [{ at }] = (await readStatus(page)).failures;
  const occurrence = failure.getByRole("listitem");
  await expect(occurrence).toHaveCount(1);
  await expect(occurrence.locator(`time[datetime="${at}"]`)).toBeVisible();
  await expect(occurrence).toContainText(`${CONTENT.length} bytes`);
  expect(await fullHash(occurrence)).toBe(HASH);
  await expect(page.locator("body")).not.toContainText(/healthy/i);

  // The message ID opens the message, whose history names the file to import
  // again.
  await occurrence.getByRole("link", { name: `Message ${id}` }).click();
  await expect(page).toHaveURL(`${started.origin}/?open=${id}`);
  const sheet = messageSheet(page);
  await settledSheet(sheet);
  await sheet.getByRole("button", { name: "History" }).click();
  const drawer = page.getByRole("dialog", { name: "History" });
  await expect(drawer).toContainText("synthetic.eml");
  await page.keyboard.press("Escape");
  await expect(drawer).toBeHidden();
  await page.keyboard.press("Escape");
  await expect(sheet).toBeHidden();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
  await expect(statusItem(page, "Status 1 problem")).toBeVisible();

  await started.restart();
  await page.goto(`${started.origin}/status`);

  await expect(page.getByRole("heading", { name: "Status" })).toBeVisible();
  await expect(page.getByText(COVERS)).toContainText(OLDER);
  await expect(section(page, "Problems")).toContainText(NO_PROBLEMS);
  await expect(page.getByText(DAMAGED)).toHaveCount(0);
  await expect(statusItem(page, "Status")).toBeVisible();
});

test("a restart after a crash lists the temp files removed and the unreferenced original", async ({
  page,
}) => {
  const started = await start();
  // What a crash leaves: a partial upload in tmp/, and a whole original whose
  // catalog entry was never written.
  await writeFile(join(started.dataDir, "tmp", "up-leftover"), "Subject: part");
  const blob = blobPath(started, HASH);
  await mkdir(dirname(blob), { recursive: true });
  await writeFile(blob, CONTENT);
  await started.restart();

  await signIn(page);
  await expect(statusItem(page, "Status 1 problem")).toBeVisible();
  await openStatus(page);

  const recovery = section(page, "Recovery");
  await expect(recovery).toContainText(/Temporary files removed\s*1(?!\d)/);
  await expect(recovery).toContainText(/Temporary files not removed\s*0(?!\d)/);
  await expect(recovery).toContainText(
    /Unreferenced originals found\s*1(?!\d)/,
  );

  const unreferenced = problem(page, "Unreferenced original");
  await expect(unreferenced).toContainText(UNREFERENCED_NEXT_STEP);
  const original = unreferenced.getByRole("listitem");
  await expect(original).toHaveCount(1);
  expect(await fullHash(original)).toBe(HASH);
  await expect(original).toContainText(`${CONTENT.length} bytes`);

  // Recovery never deletes a stored original.
  expect(await readdir(dirname(blob))).toEqual([HASH]);
  expect(await readdir(join(started.dataDir, "tmp"))).toEqual([]);
});

/** Imports a small message with its own subject through the API. */
async function importMessage(page: Page, n: number) {
  const response = await page.request.post(`${running().origin}/api/imports`, {
    headers: { "MailArkiv-File-Name": `message-${n}.eml` },
    data: Buffer.from(`Subject: Message ${n}\r\n\r\nBody ${n}.\r\n`),
  });
  expect(response.status()).toBe(201);
}

/**
 * Opens Status and reloads it until check passes. The screen shows what the
 * server knew when it loaded, so a change shows on the next load.
 */
async function statusUntil(page: Page, check: () => Promise<void>) {
  await page.goto(`${running().origin}/status`);
  await expect(async () => {
    await page.reload();
    await check();
  }).toPass({ timeout: 20_000 });
}

const run = promisify(execFile);

const CHANGED = "Subject: not the original\r\n\r\n";

/**
 * Damages a stored original, and puts a pipe in its place first. A check
 * stops there until the returned function sends the damaged bytes.
 */
async function damageAndHold(content: Buffer): Promise<() => Promise<void>> {
  const blob = blobPath(running(), content);
  await rm(blob);
  await run("mkfifo", [blob]);
  return async () => {
    await writeFile(blob, CHANGED);
    await writeFile(`${blob}.new`, CHANGED);
    await rename(`${blob}.new`, blob);
  };
}

/** Writes files among the stored originals that no message references. */
async function leaveUnreferenced(contents: Buffer[]) {
  await Promise.all(
    contents.map(async (content) => {
      const blob = blobPath(running(), content);
      await mkdir(dirname(blob), { recursive: true });
      await writeFile(blob, content);
    }),
  );
}

function checkButton(page: Page): Locator {
  return section(page, "Integrity").getByRole("button");
}

test("Check integrity shows its progress and findings, which deleting and importing settle", async ({
  context,
  page,
}) => {
  const started = await start();
  await signIn(page);
  const mail = ["Missing", "Damaged", "Damaged too", "Kept"].map((subject) =>
    Buffer.from(
      `From: sender@example.test\r\nSubject: ${subject}\r\n\r\nBody.\r\n`,
    ),
  );
  const [missing, damaged, damagedToo] = mail;
  const ids = await importRead(
    page,
    started,
    mail.map((content, index) => ({ name: `${index}.eml`, content })),
  );
  await statusWhenIndexed(page);
  const integrity = section(page, "Integrity");
  const button = checkButton(page);
  await expect(integrity).toContainText("Not run since the server started");
  await expect(button).toHaveText(/Check integrity/);

  await rm(blobPath(started, missing));
  await leaveUnreferenced([CONTENT]);
  const release = await damageAndHold(damaged);
  const releaseToo = await damageAndHold(damagedToo);
  const secondTab = await context.newPage();
  await secondTab.goto(`${started.origin}/status`);
  await expect(checkButton(secondTab)).toHaveAccessibleName("Check integrity");

  await test.step("the progress refreshes and focus stays on the button", async () => {
    await tabTo(page, button);
    await page.keyboard.press("Enter");
    await expect(button).toHaveAccessibleName("Checking…");
    await expect(button).toBeDisabled();
    await expect(integrity).toContainText("1 of 4 originals checked");
    await expect(integrity.getByRole("progressbar")).toHaveAttribute(
      "aria-valuenow",
      "25",
    );
    await expect(button).toBeFocused();
    // Findings show once the check has finished.
    await expect(section(page, "Problems")).toContainText(NO_PROBLEMS);
  });

  await test.step("a second tab's press shows the running check", async () => {
    const before = (await readStatus(page)).integrity;
    expect(before.state).toBe("running");
    await checkButton(secondTab).click();
    await expect(section(secondTab, "Integrity")).toContainText(
      "1 of 4 originals checked",
    );
    expect((await readStatus(page)).integrity.started_at).toBe(
      before.started_at,
    );
    await secondTab.close();
  });

  await release();
  await expect(integrity).toContainText("2 of 4 originals checked");
  await expect(button).toBeFocused();
  await releaseToo();

  const found =
    "1 missing original, 2 damaged originals, 1 unreferenced original";
  await expect(integrity).toContainText(found);
  await expect(integrity).toContainText("Finished at");
  await expect(
    integrity
      .getByRole("status")
      .filter({ hasText: `Integrity check: ${found}` }),
  ).toBeAttached();
  await expect(button).toHaveAccessibleName("Check integrity");
  await expect(button).toBeFocused();
  await expect(statusItem(page, "Status 4 problems")).toBeVisible();

  const lost = problem(page, "Missing original");
  await expect(lost).toContainText(RESTORE_OR_DELETE);
  const changed = problem(page, `${DAMAGED} 2 messages`);
  await expect(changed).toContainText(RESTORE_OR_DELETE);
  await expect(lost.getByRole("listitem")).toHaveCount(1);
  await expect(changed.getByRole("listitem")).toHaveCount(2);
  for (const [entry, content, name] of [
    [lost.getByRole("listitem"), missing, "0.eml"],
    [changed.getByRole("listitem").nth(0), damaged, "1.eml"],
    [changed.getByRole("listitem").nth(1), damagedToo, "2.eml"],
  ] as const) {
    await expect(
      entry.getByRole("link", { name: `Message ${ids.get(name)}` }),
    ).toBeVisible();
    await expect(entry).toContainText("Captured");
    await expect(entry).toContainText(`${content.length} bytes`);
    expect(await fullHash(entry)).toBe(
      createHash("sha256").update(content).digest("hex"),
    );
  }
  const unreferenced = problem(page, "Unreferenced original");
  await expect(unreferenced).toContainText(UNREFERENCED_NEXT_STEP);
  expect(await fullHash(unreferenced.getByRole("listitem"))).toBe(HASH);
  await expectAccessible(page, "Status with findings");
  await page.setViewportSize({ width: 360, height: 780 });
  await expectAccessible(page, "Status with findings at 360 px");
  await page.setViewportSize({ width: 1280, height: 720 });

  await test.step("deleting the message settles its missing original", async () => {
    await lost.getByRole("link", { name: /^Message/ }).click();
    await expect(page).toHaveURL(`${started.origin}/?open=${ids.get("0.eml")}`);
    const sheet = messageSheet(page);
    await settledSheet(sheet);
    await expect(sheet.getByRole("button", { name: "History" })).toBeVisible();
    await sheet.getByRole("button", { name: "Delete", exact: true }).click();
    await page
      .getByRole("dialog", { name: "Permanently delete this message?" })
      .getByRole("button", { name: "Permanently delete" })
      .click();
    await expect(sheet).toBeHidden();
    await openStatus(page);
    await expect(statusItem(page, "Status 3 problems")).toBeVisible();
    await expect(lost).toHaveCount(0);
    await expect(integrity).toContainText(
      "2 damaged originals, 1 unreferenced original",
    );
  });

  // Importing the same bytes puts the damaged ones back and uses the
  // unreferenced one, so the next check finds nothing.
  for (const content of [damaged, damagedToo, CONTENT]) {
    const response = await page.request.post(`${started.origin}/api/imports`, {
      data: content,
    });
    expect(response.ok()).toBe(true);
  }
  await page.reload();
  await expect(section(page, "Problems")).toContainText(NO_PROBLEMS);
  await expect(statusItem(page, "Status")).toBeVisible();
  const first = (await readStatus(page)).integrity.last_finished_at;
  await button.click();
  await expect(integrity.locator(`time[datetime="${first}"]`)).toHaveCount(0);
  await expect(integrity).toContainText("No problems found");
  await expect(statusItem(page, "Status")).toBeVisible();
});

test("more findings than Status lists are counted exactly at 360 px", async ({
  page,
}) => {
  const started = await start();
  await page.setViewportSize({ width: 360, height: 780 });
  await signIn(page);
  await leaveUnreferenced(
    Array.from({ length: 1000 }, (_, index) => Buffer.from(`file ${index}`)),
  );
  await page.goto(`${started.origin}/status`);
  await tabTo(page, checkButton(page));
  await page.keyboard.press("Enter");

  await expect(section(page, "Integrity")).toContainText(
    "1,000 unreferenced originals",
  );
  await expect(checkButton(page)).toBeFocused();
  const item = statusItem(page, "Status 1,000 problems");
  await expect(item.getByText("999+", { exact: true })).toBeVisible();
  const group = problem(page, "Unreferenced originals 1,000");
  await expect(group.getByRole("listitem")).toHaveCount(100);
  await expect(section(page, "Problems")).toContainText(
    "Showing 100 of 1,000 findings. The server log lists up to 1,000 from each check.",
  );
  await expectNoSidewaysScroll(page, "Status with 1,000 findings");
});

test("Problems never says there are none while findings without details are left", async ({
  page,
}) => {
  await start();
  await signIn(page);
  // The server keeps the details of a check's first 1,000 findings. Settling
  // that many takes too long here, so the page is told what would be left.
  await page.route("**/api/status", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: { ...(await response.json()), damaged_original_total: 500 },
    });
  });
  await openStatus(page);

  const problems = section(page, "Problems");
  await expect(problems).toContainText(
    "Showing 0 of 500 findings. The server log lists up to 1,000 from each check.",
  );
  await expect(problems).not.toContainText(NO_PROBLEMS);
  await expect(problems.getByRole("list")).toHaveCount(0);
});

test("a check that can't start or can't read the originals says why", async ({
  page,
}) => {
  const started = await start();
  await signIn(page);
  await openStatus(page);
  const integrity = section(page, "Integrity");

  await page.route("**/api/integrity/check", (route) => route.abort());
  await checkButton(page).click();
  await expect(integrity.getByRole("status").first()).toHaveText(
    "The check didn't start. Try again. If this repeats, check the server log.",
  );
  await page.unroute("**/api/integrity/check");

  const blobs = join(started.dataDir, "blobs");
  await rename(blobs, `${blobs}.away`);
  await checkButton(page).click();
  await expect(integrity).toContainText("Stopped at");
  await expect(integrity).toContainText(
    "The folder with the stored originals is missing or isn't a folder.",
  );
  await expect(integrity).toContainText(
    "Check that the storage location is mounted, then check again.",
  );
  await expect(integrity).not.toContainText("The check didn't start.");
  await page.setViewportSize({ width: 360, height: 780 });
  await expectAccessible(page, "Status with a stopped check at 360 px");

  await rename(`${blobs}.away`, blobs);
  await checkButton(page).click();
  await expect(integrity).toContainText("No problems found");
});

/** A label and its value in a section's facts. */
function fact(label: string, value: string): RegExp {
  return new RegExp(`${label}\\s*${value}(?![\\d,])`);
}

test("Processing counts the messages waiting to be read again", async ({
  page,
}) => {
  await start();
  await signIn(page);
  await openStatus(page);
  const processing = section(page, "Processing");
  await expect(processing).toContainText(fact("Waiting to be read again", "0"));

  // A server reads a few messages again too fast to see, so its answer gets
  // the count of a large archive after an upgrade.
  await page.route("**/api/status", async (route) => {
    const response = await route.fetch();
    const status = await response.json();
    status.processing.rereads = 81204;
    await route.fulfill({ response, json: status });
  });
  await page.reload();
  await expect(processing).toContainText(
    fact("Waiting to be read again", "81,204"),
  );
  await expect(statusItem(page, "Status")).toBeVisible();

  await page.setViewportSize({ width: 360, height: 780 });
  await expectNoSidewaysScroll(page, "Status while messages are read again");
});

/** Opens Status once every message is indexed. */
async function statusWhenIndexed(page: Page) {
  const search = section(page, "Search");
  await statusUntil(page, async () => {
    await expect(search).toContainText(fact("Indexing", "Up to date"), {
      timeout: 1_000,
    });
    await expect(search).toContainText(fact("Waiting to be indexed", "0"), {
      timeout: 1_000,
    });
  });
}

test("Status opens with the archive's counts, and Indexed is unknown while search is unavailable", async ({
  page,
}) => {
  await start({ search: "missing" });
  await signIn(page);
  for (let n = 1; n <= 2; n++) await importMessage(page, n);
  await openStatus(page);

  await expect(section(page, "Search")).toContainText(
    fact("Search", "Unavailable"),
  );
  const first = page.getByRole("main").getByRole("region").first();
  await expect(first).toHaveAccessibleName("Archive");
  await expect(first).toContainText(fact("Captured", "2"));
  await expect(first).toContainText(fact("Indexed", "Unknown"));
  await expect(first).toContainText(fact("Couldn't be read", "0"));

  await page.setViewportSize({ width: 360, height: 780 });
  await expectAccessible(page, "Status while search is unavailable at 360 px");
  await expectNoSidewaysScroll(page, "Status while search is unavailable");
});

test("a killed search process is listed with its time and counted", async ({
  page,
}) => {
  test.skip(
    process.platform !== "linux",
    "finds the search process in /proc, which only Linux has",
  );
  await start();
  await signIn(page);
  await expect(statusItem(page, "Status")).toBeVisible();

  await running().killSearch();
  const stopped = problem(page, "Search process stopped");
  const search = section(page, "Search");
  await statusUntil(page, async () => {
    await expect(stopped).toHaveCount(1, { timeout: 1_000 });
    await expect(search).toContainText(fact("Search", "Available"), {
      timeout: 1_000,
    });
  });

  const [failure] = (await readStatus(page)).failures;
  await expect(stopped.locator(`time[datetime="${failure.at}"]`)).toBeVisible();
  await expect(stopped).toContainText("The search process exited or crashed.");
  await expect(stopped).toContainText("Signal 9");
  await expect(search).toContainText(fact("Search process restarts", "1"));
  await expect(statusItem(page, "Status 1 problem")).toBeVisible();
});

test("Rebuild asks first, then shows Rebuilding with its progress", async ({
  page,
}) => {
  await start({ search: { faults: "" } });
  await signIn(page);
  for (let n = 1; n <= 3; n++) await importMessage(page, n);
  await statusWhenIndexed(page);
  // The rebuild's first batch never gets its answer, which holds the rebuild
  // at its start.
  await running().restart({ searchFaults: "after-commit=hang" });
  await page.goto(`${running().origin}/status`);

  const search = section(page, "Search");
  const rebuild = search.getByRole("button", { name: "Rebuild index" });
  await tabTo(page, rebuild);
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", {
    name: "Rebuild the search index?",
  });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(rebuild).toBeFocused();
  expect((await readStatus(page)).search.rebuild).toBeNull();

  await rebuild.click();
  await dialog.getByRole("button", { name: "Rebuild index" }).click();
  await expect(dialog).toBeHidden();
  await expect(search).toContainText(fact("Indexing", "Rebuilding"));
  await expect(search).toContainText(/(?<![\d,])0 of 3 messages/);
  await expect(search).toContainText(`Started by ${EMAIL}`);
  await expect(
    search.getByRole("button", { name: "Rebuild index" }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("heading", { name: "Search", level: 2 }),
  ).toBeFocused();

  await page.setViewportSize({ width: 360, height: 780 });
  await expectNoSidewaysScroll(page, "Status while rebuilding");
});

test("Needs rebuild shows its cause, since when, and Rebuild", async ({
  page,
}) => {
  await start({ search: { faults: "" } });
  await signIn(page);
  await importMessage(page, 1);
  await statusWhenIndexed(page);
  const archive = section(page, "Archive");
  await expect(archive).toContainText(fact("Indexed", "1"));
  // The active index then fails to open, which marks it damaged.
  await running().restart({ searchFaults: "on-open=fail" });
  await page.goto(`${running().origin}/status`);

  const search = section(page, "Search");
  await expect(search).toContainText(fact("Search", "Needs rebuild"));
  await expect(search).toContainText(fact("Indexing", "Stopped"));
  await expect(archive).toContainText(fact("Captured", "1"));
  await expect(archive).toContainText(fact("Indexed", "Unknown"));
  const needsRebuild = (await readStatus(page)).search.needs_rebuild;
  expect(needsRebuild?.cause).toBe("index_damaged");
  const since = search.locator(`time[datetime="${needsRebuild?.since}"]`);
  await expect(since).toBeVisible();
  await expect(search).toContainText("Index damaged");
  await expect(
    search.getByRole("button", { name: "Rebuild index" }),
  ).toBeVisible();
  await expect(problem(page, "Index needs rebuild")).toHaveCount(1);
  // The event, and search while it needs a rebuild.
  await expect(statusItem(page, "Status 2 problems")).toBeVisible();

  await page.setViewportSize({ width: 360, height: 780 });
  await expectNoSidewaysScroll(page, "Status while search needs a rebuild");
});
