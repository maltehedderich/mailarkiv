import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtemp, readdir, readFile, rm, stat } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";

import { expect, test, type Download, type Page } from "@playwright/test";

import { formatSize } from "../../src/lib/format/size";
import { importRead } from "./support/archive";
import {
  startExportGate,
  startPausedExport,
  type ExportGate,
} from "./support/exportgate";
import { startServer, type TestServer } from "./support/server";

// Selected rows export as one ZIP file that the browser saves itself, with
// each message's original bytes and a checksum file a common tool checks.
// The export's toast follows it on every screen and after a reload, says
// when it can't reach MailArkiv, and shows only what MailArkiv said. A
// transfer that breaks off, for any cause, leaves a download the browser
// marks as failed, and a toast that says Stopped.

const run = promisify(execFile);

const EMAIL = "admin@example.test";
const PASSWORD = "correct horse battery";

const UNUSABLE = "The file is incomplete and can't be used.";

// The server's round-trip samples: mail that is valid, broken, or odd in its
// bytes, which an export must keep exactly.
const SAMPLES: { name: string; content: Buffer }[] = [
  {
    name: "valid.eml",
    content: Buffer.from(
      "From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Valid\r\nDate: Fri, 06 Nov 2026 15:00:00 +0000\r\nMessage-ID: <valid@example.test>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello.\r\n",
    ),
  },
  {
    name: "broken-mime.eml",
    content: Buffer.from(
      'From: sender@example.test\r\nSubject: Broken\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary="never-closed"\r\n\r\n--never-closed\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\n!!not base64!!\r\n',
    ),
  },
  {
    name: "latin1.eml",
    content: Buffer.from(
      "From: sender@example.test\r\nSubject: Caf\xe9\r\nContent-Type: text/plain; charset=iso-8859-1\r\n\r\nGr\xfc\xdfe aus K\xf6ln \xff\xfe\r\n",
      "latin1",
    ),
  },
  {
    name: "no-id.eml",
    content: Buffer.from(
      "From: sender@example.test\r\nTo: admin@example.test\r\nSubject: No ID\r\n\r\nBody.\r\n",
    ),
  },
  {
    name: "mixed-endings.eml",
    content: Buffer.from(
      "From: sender@example.test\nSubject: Mixed\r\nX-Odd: one\r\r\n\nline one\rline two\r\nline three\n",
    ),
  },
  {
    name: "nul.eml",
    content: Buffer.from(
      "From: sender@example.test\r\nSubject: NUL\r\n\r\nbefore\x00after\x00\x00end\r\n",
    ),
  },
  {
    name: "unfinished.eml",
    content: Buffer.from(
      "From: sender@example.test\r\nSubject: Unfinished\r\n\r\nlast line",
    ),
  },
];

const sha256 = (content: Buffer) =>
  createHash("sha256").update(content).digest("hex");

let server: TestServer;
let work: string;

test.beforeEach(async () => {
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
  work = await mkdtemp(join(tmpdir(), "mailarkiv-export-e2e-"));
});

test.afterEach(async () => {
  await server.stop();
  await rm(work, { recursive: true, force: true });
});

/** Signs in on the sign-in screen the page shows. */
async function fillSignIn(page: Page) {
  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

async function signIn(page: Page, origin = server.origin) {
  await page.goto(origin);
  await fillSignIn(page);
}

function toast(page: Page) {
  return page
    .getByRole("region", { name: "Notifications" })
    .getByRole("listitem");
}

test("exports three selected rows as a ZIP file the browser saves", async ({
  page,
}) => {
  await signIn(page);
  await importRead(page, server, SAMPLES);
  await page.reload();
  const rows = page.getByRole("list", { name: "Messages" });
  await expect(rows.getByRole("listitem")).toHaveCount(SAMPLES.length);

  for (const index of [0, 1, 2]) {
    await rows.getByRole("checkbox").nth(index).check();
  }
  const selected = await rows
    .getByRole("listitem")
    .filter({ has: page.getByRole("checkbox", { checked: true }) })
    .count();
  expect(selected).toBe(3);
  await expect(
    page.getByRole("status").filter({ hasText: "selected" }),
  ).toHaveText(/^3 selected\s+\d/);

  const address = page.url();
  const saved = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export", exact: true }).click();
  await expect(toast(page)).toContainText("Sending");

  const download = await saved;
  expect(download.suggestedFilename()).toMatch(
    /^mailarkiv-export-\d{8}T\d{6}Z\.zip$/,
  );
  const file = join(work, download.suggestedFilename());
  await download.saveAs(file);
  expect(await download.failure()).toBeNull();
  expect(page.url()).toBe(address);

  // Each extracted original equals one of the inputs, and is named by its
  // hash.
  const out = join(work, "out");
  await run("unzip", ["-q", file, "-d", out]);
  const names = (await readdir(join(out, "messages"))).sort();
  expect(names).toHaveLength(3);
  const inputs = new Set(SAMPLES.map(({ content }) => sha256(content)));
  for (const name of names) {
    const content = await readFile(join(out, "messages", name));
    expect(name).toBe(`${sha256(content)}.eml`);
    expect(inputs.has(sha256(content)), name).toBe(true);
  }
  await run("sha256sum", ["-c", "--strict", "SHA256SUMS"], { cwd: out });

  const { size } = await stat(file);
  await expect(toast(page)).toContainText("Sent");
  await expect(toast(page)).toContainText(download.suggestedFilename());
  await expect(toast(page)).toContainText(formatSize(size));
  await expect(toast(page)).toContainText("The file holds 3 messages.");
});

/** Where the server keeps the original with this hash. */
function blobPath(hash: string) {
  return join(
    server.dataDir,
    "blobs",
    hash.slice(0, 2),
    hash.slice(2, 4),
    hash,
  );
}

test("a missing original stops the export before the download, and the offer exports the others", async ({
  page,
}) => {
  await signIn(page);
  await importRead(page, server, SAMPLES);
  await page.reload();
  const rows = page.getByRole("list", { name: "Messages" });
  await expect(rows.getByRole("listitem")).toHaveCount(SAMPLES.length);
  await page.getByRole("checkbox", { name: "Select this page" }).check();
  const [missing] = SAMPLES;
  await rm(blobPath(sha256(missing.content)));

  let downloads = 0;
  page.on("download", () => (downloads += 1));
  await page.getByRole("button", { name: "Export", exact: true }).click();
  const notice = toast(page).filter({ hasText: "Not started" });
  await expect(notice).toContainText(
    "Nothing was exported. 1 selected message's stored original is missing or damaged:",
  );
  const named = notice
    .getByRole("list", { name: "Messages not exported" })
    .getByRole("listitem");
  await expect(named).toHaveCount(1);
  await expect(named).toContainText("Valid");
  await expect(named).toContainText("Stored original missing");
  expect(downloads).toBe(0);

  const others = SAMPLES.length - 1;
  const saved = page.waitForEvent("download");
  await notice
    .getByRole("button", { name: `Export the other ${others} messages` })
    .click();
  await expect(
    page.getByRole("status").filter({ hasText: "selected" }),
  ).toHaveText(new RegExp(`^${others} selected\\s`));
  const download = await saved;
  const file = join(work, download.suggestedFilename());
  await download.saveAs(file);
  expect(await download.failure()).toBeNull();

  const out = join(work, "out");
  await run("unzip", ["-q", file, "-d", out]);
  const names = await readdir(join(out, "messages"));
  expect(names).toHaveLength(others);
  expect(names).not.toContain(`${sha256(missing.content)}.eml`);
  const sent = toast(page).filter({ hasText: "Sent" });
  await expect(sent).toContainText(`The file holds ${others} messages.`);
  await expect(notice).toHaveCount(0);
});

// Another tab or session deleted selected messages, and this tab missed the
// update. Its export sends nothing, drops only those messages from the
// selection, and the rest go out only when Export is pressed again.
test("a selection made stale elsewhere downloads nothing until Export is pressed again", async ({
  browser,
  page,
}) => {
  await signIn(page);
  const ids = await importRead(page, server, SAMPLES);
  const other = await browser.newContext();
  const otherPage = await other.newPage();
  await signIn(otherPage);
  async function deleteElsewhere(name: string) {
    const answer = await otherPage.request.post(
      `${server.origin}/api/messages/${ids.get(name)}/delete`,
      { data: { request_id: `stale-tab-deletion-${name.replace(".", "-")}` } },
    );
    expect(answer.status(), name).toBe(202);
  }

  await page.reload();
  const rows = page.getByRole("list", { name: "Messages" });
  const box = (subject: string) =>
    rows
      .getByRole("listitem")
      .filter({ hasText: subject })
      .getByRole("checkbox");
  for (const subject of ["Valid", "No ID", "Unfinished"]) {
    await box(subject).check();
  }
  const selected = page.getByRole("status").filter({ hasText: "selected" });
  await expect(selected).toHaveText(/^3 selected\s/);
  await deleteElsewhere("valid.eml");

  let downloads = 0;
  page.on("download", () => (downloads += 1));
  let starts = 0;
  page.on("request", (request) => {
    if (
      request.method() === "POST" &&
      new URL(request.url()).pathname === "/api/exports"
    ) {
      starts += 1;
    }
  });
  const exportButton = page.getByRole("button", {
    name: "Export",
    exact: true,
  });
  await exportButton.click();
  const notice = toast(page).filter({ hasText: "Not started" });
  await expect(notice).toContainText(
    "Nothing was exported. 1 selected message is no longer in the archive, so it was removed from the selection.",
  );
  await expect(notice).toContainText(
    "Review the 2 messages still selected, then export again.",
  );
  await expect(selected).toHaveText(/^2 selected\s/);
  await expect(box("No ID")).toBeChecked();
  await expect(box("Unfinished")).toBeChecked();
  expect(downloads).toBe(0);
  expect(starts).toBe(1);

  const saved = page.waitForEvent("download");
  await exportButton.click();
  const download = await saved;
  const file = join(work, download.suggestedFilename());
  await download.saveAs(file);
  expect(await download.failure()).toBeNull();
  const out = join(work, "out");
  await run("unzip", ["-q", file, "-d", out]);
  const names = (await readdir(join(out, "messages"))).sort();
  const survivors = SAMPLES.filter(({ name }) =>
    ["no-id.eml", "unfinished.eml"].includes(name),
  ).map(({ content }) => `${sha256(content)}.eml`);
  expect(names).toEqual(survivors.sort());
  await expect(toast(page).filter({ hasText: "Sent" })).toContainText(
    "The file holds 2 messages.",
  );

  // A selection whose every message is gone leaves nothing to export.
  await page.getByRole("button", { name: "Clear selection" }).click();
  await box("NUL").check();
  await deleteElsewhere("nul.eml");
  await exportButton.click();
  await expect(notice).toContainText(
    "1 selected message is no longer in the archive",
  );
  await expect(notice).toContainText("Select the messages again and export.");
  await expect(selected).toHaveText("No messages selected");
  expect(downloads).toBe(1);
  expect(starts).toBe(3);
  await other.close();
});

// The gate holds each of these files partway, so the export is still running
// when the test acts on it.
test.describe("an export held partway", () => {
  let gate: ExportGate;

  test.beforeEach(async () => {
    gate = await startExportGate(server.origin);
  });

  test.afterEach(async () => {
    await gate.close();
  });

  async function pausedExport(page: Page): Promise<Download> {
    await signIn(page, gate.origin);
    return startPausedExport(page, server, gate);
  }

  test("the toast stays on another screen and after a reload, says when MailArkiv can't be reached, and ends Sent", async ({
    page,
  }) => {
    const download = await pausedExport(page);

    await test.step("another screen and back", async () => {
      await page.getByRole("link", { name: "Status" }).click();
      await expect(page.getByRole("heading", { name: "Status" })).toBeVisible();
      await expect(toast(page)).toContainText("Sending");
      await page.getByRole("link", { name: "Messages" }).click();
      await expect(
        page.getByRole("heading", { name: "Messages" }),
      ).toBeVisible();
      await expect(toast(page)).toContainText("Sending");
    });

    await test.step("a reload", async () => {
      await page.reload();
      await expect(
        page.getByRole("heading", { name: "Messages" }),
      ).toBeVisible();
      await expect(toast(page)).toHaveCount(1);
      await expect(toast(page)).toContainText("Sending");
    });

    await test.step("MailArkiv can't be reached", async () => {
      gate.failState();
      await expect(toast(page)).toContainText(
        "MailArkiv can't be reached, so the export's progress can't be shown. Trying again.",
      );
      await expect(toast(page)).toContainText("Sending");
    });

    await test.step("the file finishes meanwhile", async () => {
      // The file finishes while the page can't hear it, so Sent waits for an
      // answer.
      gate.resume();
      expect(await download.failure()).toBeNull();
      await expect(toast(page)).not.toContainText("Sent");
      gate.passState();
      await expect(toast(page)).toContainText("Sent", { timeout: 15_000 });
      await expect(toast(page)).not.toContainText("can't be reached");
      await expect(toast(page)).toContainText(download.suggestedFilename());
    });
  });

  test("a dropped connection fails the download and stops the export", async ({
    page,
  }) => {
    const download = await pausedExport(page);
    gate.cut();
    expect(await download.failure()).not.toBeNull();
    await expect(toast(page)).toContainText("Stopped");
    await expect(toast(page)).toContainText(
      `The transfer broke off. ${UNUSABLE}`,
    );
  });

  test("a restart fails the download, and the toast says MailArkiv restarted", async ({
    page,
  }) => {
    const download = await pausedExport(page);
    await server.restart();
    // MailArkiv's answer ended at the restart. The gate passes on what it
    // holds, then the break.
    gate.resume();
    expect(await download.failure()).not.toBeNull();
    await expect(toast(page)).toContainText("Stopped", { timeout: 30_000 });
    await expect(toast(page)).toContainText(`MailArkiv restarted. ${UNUSABLE}`);
  });

  test("signing out in another tab stops the export and opens sign-in", async ({
    page,
  }) => {
    const download = await pausedExport(page);
    const other = await page.context().newPage();
    await other.goto(gate.origin);
    await other.getByRole("button", { name: "Sign out" }).click();
    await expect(other).toHaveURL(`${gate.origin}/sign-in`);

    // The export checks the session before its next message.
    gate.resume();
    expect(await download.failure()).not.toBeNull();
    await expect(page).toHaveURL(/\/sign-in\?/, { timeout: 15_000 });

    // This tab kept the export, so the next sign-in shows how it ended.
    await fillSignIn(page);
    await expect(toast(page)).toContainText("Stopped");
    await expect(toast(page)).toContainText(`The session ended. ${UNUSABLE}`);
  });
});
