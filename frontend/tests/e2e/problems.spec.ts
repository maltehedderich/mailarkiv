import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtemp, readdir, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { formatSize } from "../../src/lib/format/size";
import {
  EMAIL,
  expectNoSidewaysScroll,
  importMany,
  openMessages,
  PASSWORD,
  signIn,
  tabTo,
} from "./support/app";
import {
  collectMalformedSet,
  SOURCE,
  startMalformedSet,
  type MalformedSet,
} from "./support/malformed";
import { startServer, type TestServer } from "./support/server";
import { openMessage, viewedId } from "./support/view";

const run = promisify(execFile);

const sha256 = (content: Buffer) =>
  createHash("sha256").update(content).digest("hex");

// The problem list holds exactly the messages processing read in part or
// couldn't read, in the list's order. Status counts them apart and links to
// the list. The list selects, exports, opens messages in the sheet, and
// opens their history as the message list does.

/** A label and its value in the facts of a section on Status. */
function fact(label: string, value: string): RegExp {
  return new RegExp(`${label}\\s*${value}(?![\\d,])`);
}

/**
 * The names of the rows with a fill. While the sheet is open that is only the
 * row it shows, marked as open, because the scrim keeps the pointer and focus
 * off the list.
 */
function markedRows(list: Locator): Promise<string[]> {
  return list
    .getByRole("listitem")
    .evaluateAll((items) =>
      items
        .filter(
          (item) =>
            getComputedStyle(item).backgroundColor !== "rgba(0, 0, 0, 0)",
        )
        .map(
          (item) =>
            item.querySelector("a[aria-label]")?.getAttribute("aria-label") ??
            "",
        ),
    );
}

/** The selection bar's count line. */
function selectedStatus(page: Page) {
  return page.getByRole("status").filter({ hasText: /selected$|selected\s/ });
}

test.describe("with the malformed set", () => {
  let set: MalformedSet;
  let work: string;

  test.beforeEach(async () => {
    set = await startMalformedSet();
    work = await mkdtemp(join(tmpdir(), "mailarkiv-problems-e2e-"));
  });

  test.afterEach(async () => {
    await set.stop();
    await rm(work, { recursive: true, force: true });
  });

  test("a stale deletion requires fresh confirmation for the surviving message", async ({
    page,
  }) => {
    await collectMalformedSet(page, set);
    const api = set.server.origin + "/api/processing-problems";
    await page.goto(set.server.origin + "/problems");
    const boxes = page
      .getByRole("list", { name: "Processing problems" })
      .getByRole("checkbox");
    await boxes.nth(0).check();
    await boxes.nth(1).check();
    const remove = page.getByRole("button", { name: "Delete", exact: true });
    await remove.click();
    const { items } = await (await page.request.get(api)).json();
    expect(
      (
        await page.request.post(api + "/delete", {
          data: { message_ids: [items[0].id] },
        })
      ).status(),
    ).toBe(202);
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("textbox").fill("2");
    const confirm = dialog.getByRole("button", { name: "Permanently delete" });
    await confirm.click();
    await expect(dialog).toBeHidden();
    await expect(page.getByText(/Review the updated selection/)).toBeVisible();
    await expect(selectedStatus(page)).toContainText("1 selected");
    await expect(boxes).toHaveCount(4);
    await remove.click();
    await expect(dialog).toHaveAccessibleName("Permanently delete 1 message?");
    await expect(dialog.getByRole("textbox")).toHaveCount(0);
    await confirm.click();
    await expect(
      page.getByText("1 message permanently deleted."),
    ).toBeVisible();
    await expect(boxes).toHaveCount(3);
  });
  test("retry and permanently delete the remaining problems", async ({
    page,
  }) => {
    await collectMalformedSet(page, set);
    const api = set.server.origin + "/api/";
    await page.goto(set.server.origin + "/problems");
    await page.getByRole("button", { name: "Select all 5 messages" }).click();
    const { items } = await (
      await page.request.get(api + "processing-problems")
    ).json();
    await page.getByRole("button", { name: "Retry processing" }).click();
    await expect(page.getByText("5 messages reprocessed.")).toBeVisible();
    await expect(
      page.getByText("0 cleared, 5 still have problems, 0 failed."),
    ).toBeVisible();
    await page.reload();
    await expect(page.getByText("5 messages reprocessed.")).toBeVisible();
    await expect(selectedStatus(page)).toContainText("5 selected");
    await page.setViewportSize({ width: 360, height: 780 });
    const remove = page.getByRole("button", { name: "Delete", exact: true });
    await remove.click();
    const dialog = page.getByRole("dialog");
    const cancel = dialog.getByRole("button", { name: "Cancel" });
    await expect(cancel).toBeFocused();
    await cancel.click();
    await expect(remove).toBeFocused();
    await remove.click();
    const confirm = dialog.getByRole("button", { name: "Permanently delete" });
    await dialog.getByRole("textbox").fill("05");
    await expect(confirm).toBeDisabled();
    await dialog.getByRole("textbox").fill("5");
    await confirm.click();
    await expect(
      page.getByText("5 messages permanently deleted."),
    ).toBeVisible();
    await expect(
      page.getByText("No problems in the messages processed so far."),
    ).toBeVisible();
    for (const { id } of items) {
      for (const path of [
        "",
        "/content",
        "/html",
        "/text",
        "/attachments/1",
        "/original",
      ]) {
        expect(
          (await page.request.get(api + "messages/" + id + path)).status(),
        ).toBe(404);
      }
    }
    expect(
      (
        await page.request.post(api + "exports", {
          data: { message_ids: items.map(({ id }: { id: number }) => id) },
        })
      ).status(),
    ).toBe(409);
    const list = await (await page.request.get(api + "messages")).json();
    expect(list.total).toBe(5);
  });
  test("the problem list holds exactly the problem messages", async ({
    page,
  }) => {
    await collectMalformedSet(page, set);

    await test.step("Status shows the message counts and the search states", async () => {
      // The screen shows what the server knew when it loaded, so it loads
      // again until every message is indexed.
      await page.goto(`${set.server.origin}/status`);
      const search = page.getByRole("region", { name: "Search" });
      await expect(async () => {
        await page.reload();
        await expect(search).toContainText(fact("Indexing", "Up to date"), {
          timeout: 1_000,
        });
        await expect(search).toContainText(fact("Waiting to be indexed", "0"), {
          timeout: 1_000,
        });
      }).toPass({ timeout: 20_000 });

      await expect(search).toContainText(fact("Search", "Available"));
      await expect(search).toContainText(fact("Search process restarts", "0"));
      // Search holds every message but the one that couldn't be read.
      const archive = page.getByRole("region", { name: "Archive" });
      await expect(archive).toContainText(fact("Captured", "10"));
      await expect(archive).toContainText(fact("Indexed", "9"));
      await expect(archive).toContainText(fact("Couldn't be read", "1"));
      const processing = page.getByRole("region", { name: "Processing" });
      await expect(processing).toContainText(fact("Not processed yet", "0"));
      await expect(processing).toContainText(
        fact("Processed with problems", "4"),
      );
      await expect(processing).not.toContainText("Couldn't be read");
      // Messages with processing problems have their own list and don't count.
      await expect(
        page
          .getByRole("navigation", { name: "Main" })
          .getByRole("link", { name: "Status", exact: true }),
      ).toBeVisible();
      await expect(page.locator("body")).not.toContainText(/healthy/i);

      await processing
        .getByRole("link", { name: "Processing problems" })
        .click();
      await expect(page).toHaveURL(`${set.server.origin}/problems`);
    });

    await expect(
      page.getByRole("heading", { name: "Processing problems", level: 1 }),
    ).toBeVisible();

    // The unreadable message's list date is its archive time, after every
    // Date header in the set.
    const list = page.getByRole("list", { name: "Processing problems" });
    await expect(list.getByRole("link", { name: /^Open / })).toHaveText(
      [
        `${SOURCE}INBOX`,
        "Abgeschnitten",
        "Ohne Grenze",
        "Unbekannter Zeichensatz",
        "Bericht mit kaputtem Anhang",
      ].map((text) => new RegExp(text.replace(/[()]/g, "\\$&"))),
    );
    await expect(page.getByText("1–5 of 5")).toBeVisible();

    // A message opens over the problem list, and closing it goes back to it.
    const sheet = await openMessage(
      page,
      list.getByRole("link", { name: "Open Ohne Grenze" }),
    );
    await expect(page).toHaveURL(/\/problems\?open=\d+$/);
    const id = viewedId(page);
    const position = sheet.getByText(/^Message [\d,]+ of [\d,]+$/);
    await expect(sheet).toHaveAccessibleName("Ohne Grenze");
    await expect(position).toHaveText("Message 3 of 5");
    await expect.poll(() => markedRows(list)).toEqual(["Open Ohne Grenze"]);
    await sheet.getByRole("button", { name: "Close" }).click();
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(/\/problems$/);
    await expect(page.getByText("1–5 of 5")).toBeVisible();

    await test.step("Next steps through the problem list, and Back closes the sheet on it", async () => {
      await list
        .getByRole("link", { name: "Open Ohne Grenze", exact: true })
        .click();
      await expect(page).toHaveURL(/\/problems\?open=\d+$/);
      await expect(sheet).toHaveAccessibleName("Ohne Grenze");
      await expect(position).toHaveText("Message 3 of 5");
      await sheet
        .getByRole("button", { name: "Next message", exact: true })
        .click();
      await expect(sheet).toHaveAccessibleName("Unbekannter Zeichensatz");
      await expect(position).toHaveText("Message 4 of 5");
      await expect
        .poll(() => markedRows(list))
        .toEqual(["Open Unbekannter Zeichensatz"]);

      await page.goBack();
      await expect(sheet).toBeHidden();
      await expect(page).toHaveURL(`${set.server.origin}/problems`);
      await expect(page.getByText("1–5 of 5")).toBeVisible();
      await expect(
        list.getByRole("link", {
          name: "Open Unbekannter Zeichensatz",
          exact: true,
        }),
      ).toBeFocused();
    });

    // A history opened over the problem list, as Status links to one, closes
    // back to it.
    await page.goto(`${set.server.origin}/problems?message=${id}`);
    const drawer = page.getByRole("dialog", { name: /^History of / });
    await expect(drawer).toBeVisible();
    await drawer.getByRole("button", { name: "Close" }).click();
    await expect(drawer).toBeHidden();
    await expect(page).toHaveURL(/\/problems$/);
    await expect(
      list.getByRole("link", { name: "Open Ohne Grenze" }),
    ).toBeFocused();

    await page.setViewportSize({ width: 360, height: 780 });
    await expectNoSidewaysScroll(page, "Processing problems");
  });

  test("Status links to the problem list when only an unreadable message is on it", async ({
    page,
  }) => {
    await collectMalformedSet(page, set);
    const api = `${set.server.origin}/api/processing-problems`;
    const { items } = (await (await page.request.get(api)).json()) as {
      items: { id: number; processing: string }[];
    };
    const readInPart = items.filter(
      ({ processing }) => processing !== "unreadable",
    );
    expect(readInPart).toHaveLength(4);
    const deleted = await page.request.post(`${api}/delete`, {
      data: { message_ids: readInPart.map(({ id }) => id) },
    });
    expect(deleted.status()).toBe(202);

    await page.goto(`${set.server.origin}/status`);
    const archive = page.getByRole("region", { name: "Archive" });
    await expect(archive).toContainText(fact("Captured", "6"));
    await expect(archive).toContainText(fact("Couldn't be read", "1"));
    const processing = page.getByRole("region", { name: "Processing" });
    await expect(processing).toContainText(
      fact("Processed with problems", "0"),
    );
    await processing.getByRole("link", { name: "Processing problems" }).click();
    await expect(page.getByText("1–1 of 1")).toBeVisible();
  });

  test("selects and exports rows including an unreadable message, separate from Messages", async ({
    page,
  }) => {
    await collectMalformedSet(page, set);
    await page.goto(`${set.server.origin}/problems`);

    const list = page.getByRole("list", { name: "Processing problems" });
    const boxes = list.getByRole("checkbox");
    const pageBox = page.getByRole("checkbox", { name: "Select this page" });
    await expect(boxes).toHaveCount(5);
    await expect(selectedStatus(page)).toHaveText("No messages selected");
    await expect(page.getByRole("button", { name: "Export" })).toBeDisabled();
    await expect(
      page.getByRole("button", { name: "Select all 5 messages" }),
    ).toBeVisible();

    await test.step("the page and row checkboxes work by keyboard", async () => {
      await tabTo(page, pageBox);
      await page.keyboard.press("Space");
      await expect(pageBox).toBeChecked();
      await expect(selectedStatus(page)).toContainText("5 selected");
      await page.keyboard.press("Space");
      await expect(pageBox).not.toBeChecked();
      await expect(selectedStatus(page)).toHaveText("No messages selected");

      // Row 0 is the unreadable unreadable-header.eml.
      for (const [index, count] of [
        [0, "1 selected"],
        [1, "2 selected"],
        [2, "3 selected"],
      ] as const) {
        await tabTo(page, boxes.nth(index));
        await page.keyboard.press("Space");
        await expect(boxes.nth(index)).toBeChecked();
        await expect(selectedStatus(page)).toContainText(count);
      }
      await expect(pageBox).toBeChecked({ indeterminate: true });
    });

    await test.step("Export downloads the 3 originals byte for byte with valid manifest entries", async () => {
      const saved = page.waitForEvent("download");
      await page.getByRole("button", { name: "Export", exact: true }).click();
      const toast = page
        .getByRole("region", { name: "Notifications" })
        .getByRole("listitem");
      await expect(toast).toContainText(/Sending|Sent/);

      const download = await saved;
      const file = join(work, download.suggestedFilename());
      await download.saveAs(file);
      expect(await download.failure()).toBeNull();
      await expect(toast).toContainText("Sent");
      await expect(toast).toContainText("The file holds 3 messages.");

      const out = join(work, "out");
      await run("unzip", ["-q", file, "-d", out]);
      await run("sha256sum", ["-c", "--strict", "SHA256SUMS"], { cwd: out });
      const names = await readdir(join(out, "messages"));
      expect(names).toHaveLength(3);

      const unreadable = await readFile(
        fileURLToPath(
          new URL(
            "../../../internal/mailparse/testdata/malformed/unreadable-header.eml",
            import.meta.url,
          ),
        ),
      );
      const unreadableHash = sha256(unreadable);
      const exportedUnreadable = await readFile(
        join(out, "messages", `${unreadableHash}.eml`),
      );
      expect(exportedUnreadable.equals(unreadable)).toBe(true);

      const manifest = JSON.parse(
        await readFile(join(out, "manifest.json"), "utf8"),
      ) as {
        result: string;
        counts: { selected: number; exported: number; left_out: number };
        messages: {
          path: string | null;
          sha256: string;
          size: number;
          message_id: number;
          first_archived_at: string;
          status: string;
          history: unknown[];
        }[];
      };
      expect(manifest.result).toBe("complete");
      expect(manifest.counts).toEqual({
        selected: 3,
        exported: 3,
        left_out: 0,
      });
      const unreadableEntry = manifest.messages.find(
        (entry) => entry.sha256 === unreadableHash,
      );
      expect(unreadableEntry).toMatchObject({
        path: `messages/${unreadableHash}.eml`,
        sha256: unreadableHash,
        size: unreadable.length,
        status: "exported",
      });
      expect(unreadableEntry?.message_id).toBeGreaterThan(0);
      expect(unreadableEntry?.history).toHaveLength(1);

      // Each row keeps its individual download button.
      const single = page.waitForEvent("download");
      await list
        .getByRole("listitem")
        .first()
        .getByRole("button", { name: /^Download / })
        .click();
      expect((await single).suggestedFilename()).toBe(`${unreadableHash}.eml`);
    });

    await test.step("the selection survives reload and Back, stays off Messages, and is replaced by selecting there", async () => {
      await page.reload();
      await expect(boxes).toHaveCount(5);
      await expect(selectedStatus(page)).toContainText("3 selected");
      for (const index of [0, 1, 2]) {
        await expect(boxes.nth(index)).toBeChecked();
      }

      await openMessages(page);
      await expect(selectedStatus(page)).toHaveText("No messages selected");
      await expect(
        page
          .getByRole("list", { name: "Messages" })
          .getByRole("checkbox", { checked: true }),
      ).toHaveCount(0);

      await page.goBack();
      await expect(page).toHaveURL(`${set.server.origin}/problems`);
      await expect(selectedStatus(page)).toContainText("3 selected");
      for (const index of [0, 1, 2]) {
        await expect(boxes.nth(index)).toBeChecked();
      }

      // Selecting on Messages replaces the Processing problems selection.
      await openMessages(page);
      await page
        .getByRole("list", { name: "Messages" })
        .getByRole("checkbox")
        .first()
        .check();
      await expect(selectedStatus(page)).toContainText("1 selected");

      await page.goto(`${set.server.origin}/problems`);
      await expect(selectedStatus(page)).toHaveText("No messages selected");
      await expect(list.getByRole("checkbox", { checked: true })).toHaveCount(
        0,
      );

      // Clear empties the selection and moves focus to the heading.
      await boxes.first().check();
      await page.getByRole("button", { name: "Clear selection" }).click();
      await expect(selectedStatus(page)).toHaveText("No messages selected");
      await expect(
        page.getByRole("heading", { name: "Processing problems", level: 1 }),
      ).toBeFocused();
    });
  });
});

/** A message with an unknown character set, all of one size. */
function problemMail(index: number): Buffer {
  const number = String(index).padStart(2, "0");
  return Buffer.from(
    `From: sender@example.test\r\nSubject: Problem ${number}\r\nMIME-Version: 1.0\r\n` +
      `Content-Type: text/plain; charset=x-unknown\r\n\r\nBody ${number}.\r\n`,
  );
}

test.describe("with several pages of problems", () => {
  let server: TestServer;
  let work: string;

  test.beforeEach(async () => {
    server = await startServer();
    await server.createAccount(EMAIL, PASSWORD);
    work = await mkdtemp(join(tmpdir(), "mailarkiv-problems-all-e2e-"));
  });

  test.afterEach(async () => {
    await server.stop();
    await rm(work, { recursive: true, force: true });
  });

  test("Select all takes every problem across unopened pages and exports them, and hides past 10,000", async ({
    page,
  }) => {
    await signIn(page, server);

    const problems = 55;
    await importMany(page, server, problems, (index) => ({
      name: `problem-${index}.eml`,
      content: problemMail(index),
    }));
    // Clean messages must not join Processing problems' Select all.
    await importMany(page, server, 3, (index) => ({
      name: `clean-${index}.eml`,
      content: Buffer.from(
        `From: sender@example.test\r\nSubject: Clean ${index}\r\n\r\nClean ${index}.\r\n`,
      ),
    }));

    await expect
      .poll(
        async () => {
          const answer = await page.request.get(
            `${server.origin}/api/processing-problems`,
          );
          if (!answer.ok()) return answer.status();
          return ((await answer.json()) as { total: number }).total;
        },
        { message: "every problem message is processed", timeout: 60_000 },
      )
      .toBe(problems);

    await page.goto(`${server.origin}/problems`);
    const pages = page.getByRole("navigation", { name: "Pages" });
    await expect(pages).toContainText(`1–50 of ${problems}`);

    await page
      .getByRole("button", { name: `Select all ${problems} messages` })
      .click();
    const totalSize = formatSize(problems * problemMail(1).length);
    await expect(selectedStatus(page)).toHaveText(
      new RegExp(`^${problems} selected\\s*${totalSize}$`),
    );

    // Page 2 was never opened, and all 5 of its rows are selected.
    await pages.getByRole("link", { name: "Next page" }).click();
    await expect(pages).toContainText(`51–${problems} of ${problems}`);
    await expect(
      page
        .getByRole("list", { name: "Processing problems" })
        .getByRole("listitem"),
    ).toHaveCount(5);
    await expect(
      page.getByRole("checkbox", { name: "Select this page" }),
    ).toBeChecked();

    const saved = page.waitForEvent("download");
    await page.getByRole("button", { name: "Export", exact: true }).click();
    const download = await saved;
    const file = join(work, download.suggestedFilename());
    await download.saveAs(file);
    expect(await download.failure()).toBeNull();
    const out = join(work, "out");
    await run("unzip", ["-q", file, "-d", out]);
    expect(await readdir(join(out, "messages"))).toHaveLength(problems);

    // Check narrow layout with Select all, pager, and active selection bar.
    await page.setViewportSize({ width: 360, height: 780 });
    await expectNoSidewaysScroll(page, "Processing problems");

    // Past 10,000 problems, Select all isn't offered.
    await page.route("**/api/processing-problems*", async (route) => {
      const real = await route.fetch();
      const body = (await real.json()) as Record<string, unknown>;
      await route.fulfill({
        response: real,
        json: { ...body, total: 10_001 },
      });
    });
    await page.goto(`${server.origin}/problems`);
    await expect(pages).toContainText("1–50 of 10,001");
    await expect(page.getByRole("button", { name: /^Select all/ })).toHaveCount(
      0,
    );
  });
});
