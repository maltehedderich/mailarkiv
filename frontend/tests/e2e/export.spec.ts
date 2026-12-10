import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtemp, readdir, readFile, rm, stat } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";

import { expect, test, type Page } from "@playwright/test";

import { formatSize } from "../../src/lib/format/size";
import { importRead } from "./support/archive";
import { startServer, type TestServer } from "./support/server";
import { openHistory } from "./support/view";

// Selected rows export as one ZIP file that the browser saves itself, with
// each message's original bytes and a checksum file a common tool checks.

const run = promisify(execFile);

const EMAIL = "admin@example.test";
const PASSWORD = "correct horse battery";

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
  work = await mkdtemp(join(tmpdir(), "mailarkiv-export-e2e-"));
});

test.afterEach(async () => {
  await server.stop();
  await rm(work, { recursive: true, force: true });
});

async function signIn(page: Page) {
  await server.createAccount(EMAIL, PASSWORD);
  await page.goto(server.origin);
  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

function toasts(page: Page) {
  return page.getByRole("region", { name: "Notifications" });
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
  const toast = toasts(page).getByRole("listitem");
  await expect(toast).toContainText("Sending");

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
  await expect(toast).toContainText("Sent");
  await expect(toast).toContainText(download.suggestedFilename());
  await expect(toast).toContainText(formatSize(size));
  await expect(toast).toContainText("The file holds 3 messages.");
});

interface ManifestImport {
  kind: string;
  recorded_at: string;
  account_email: string;
  file_name: string | null;
}

test("the manifest lists a message's imports oldest first, as the drawer does", async ({
  page,
}) => {
  await signIn(page);
  const [{ content }] = SAMPLES;
  for (const [name, status] of [
    ["first.eml", 201],
    ["second.eml", 200],
  ] as const) {
    const answer = await page.request.post(`${server.origin}/api/imports`, {
      headers: { "MailArkiv-File-Name": encodeURIComponent(name) },
      data: content,
    });
    expect(answer.status(), name).toBe(status);
  }
  await page.reload();
  const rows = page.getByRole("list", { name: "Messages" });
  await expect(rows.getByRole("listitem")).toHaveCount(1);

  await rows.getByRole("checkbox").check();
  const saved = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export", exact: true }).click();
  const download = await saved;
  const file = join(work, download.suggestedFilename());
  await download.saveAs(file);
  const out = join(work, "out");
  await run("unzip", ["-q", file, "-d", out]);
  const manifest = JSON.parse(
    await readFile(join(out, "manifest.json"), "utf8"),
  ) as { messages: { sha256: string; history: ManifestImport[] }[] };
  expect(manifest.messages).toHaveLength(1);
  const [message] = manifest.messages;
  expect(message.sha256).toBe(sha256(content));

  // The drawer lists newest first, so its entries read backwards are the
  // manifest's.
  const drawer = await openHistory(
    page,
    rows.getByRole("link", { name: /^Open / }),
  );
  const entries = drawer.getByRole("listitem");
  await expect(entries).toHaveCount(2);
  const shown = [];
  for (const entry of await entries.all()) {
    shown.push({
      kind: "import",
      recorded_at: await entry.locator("time").getAttribute("datetime"),
      account_email: EMAIL,
      file_name: (await entry.locator(".name").textContent())?.trim(),
    });
  }
  shown.reverse();
  expect(shown.map(({ file_name }) => file_name)).toEqual([
    "first.eml",
    "second.eml",
  ]);
  expect(message.history).toEqual(shown);
});
