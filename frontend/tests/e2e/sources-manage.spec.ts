import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { expect, test, type Page } from "@playwright/test";

import { EMAIL, importFile, PASSWORD, signIn } from "./support/app";
import { startImap, type ImapServer } from "./support/imap";
import { startServer, type TestServer } from "./support/server";
import {
  addMailbox,
  connect,
  expectState,
  folderChoice,
  MAILBOX,
  REMOVAL_WARNING,
  stateSection,
} from "./support/sources";
import { openHistory } from "./support/view";

// An administrator pauses, resumes, syncs, edits, and removes a source.

let imap: ImapServer;
let server: TestServer;

/**
 * Starts the mail server and MailArkiv, and signs in. With holdFrom 1, a sync
 * lasts until imap.release().
 */
async function start(page: Page, holdFrom?: number) {
  imap = await startImap({
    ...MAILBOX,
    folders: [
      { name: "INBOX", messages: 3 },
      { name: "Projekte", messages: 2 },
    ],
    holdFrom,
  });
  server = await startServer({ collection: { caFile: imap.caFile } });
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
}

test.afterEach(async () => {
  await server.stop();
  await imap.stop();
});

function sourceSection(page: Page) {
  return page.getByRole("region", { name: "Source" });
}

// Edit and Remove sit in the page header, beside the source's name.
function sourceAction(page: Page, name: "Edit" | "Remove") {
  return page.getByRole("main").getByRole("button", { name, exact: true });
}

function foldersSection(page: Page) {
  return page.getByRole("region", { name: "Folders" });
}

// Proton Pass, Bitwarden, LastPass, and 1Password each skip a field only
// for their own attribute, and some ignore autocomplete="off".
async function expectIgnoredByPasswordManagers(page: Page, label: string) {
  const input = page.getByLabel(label, { exact: true });
  await expect(input).toHaveAttribute("autocomplete", "off");
  await expect(input).toHaveAttribute("data-protonpass-ignore", "true");
  await expect(input).toHaveAttribute("data-bwignore", "");
  await expect(input).toHaveAttribute("data-lpignore", "true");
  await expect(input).toHaveAttribute("data-1p-ignore", "");
}

test("the scrim closes an empty drawer and confirms before discarding edits", async ({
  page,
}) => {
  await start(page);
  await page.goto(`${server.origin}/sources`);
  const add = page.getByRole("link", { name: "Add a mailbox" });
  const drawer = page.getByRole("dialog", { name: /^Add a mailbox/ });
  await add.click();
  await expect(page.getByLabel("Server", { exact: true })).toBeFocused();
  await test.step("password managers fill only the mailbox sign-in", async () => {
    for (const label of ["Server", "Port"]) {
      await expectIgnoredByPasswordManagers(page, label);
    }
    const userName = page.getByLabel("User name", { exact: true });
    await expect(userName).toHaveAttribute("autocomplete", "username");
    await expect(userName).not.toHaveAttribute("data-protonpass-ignore");
    const password = page.getByLabel("Password", { exact: true });
    await expect(password).toHaveAttribute("autocomplete", "current-password");
    await expect(password).not.toHaveAttribute("data-protonpass-ignore");
  });
  await page.mouse.click(10, 100);
  await expect(drawer).toBeHidden();
  await expect(add).toBeFocused();

  await add.click();
  const host = page.getByLabel("Server", { exact: true });
  await host.fill("imap.example.test");
  // A drag that starts inside the drawer must not count as an outside click.
  await host.hover();
  await page.mouse.down();
  await page.mouse.move(10, 100);
  await page.mouse.up();
  const confirmation = page.getByRole("dialog", {
    name: "Discard this source?",
  });
  await expect(confirmation).toBeHidden();
  await page.mouse.click(10, 100);
  await expect(confirmation).toBeVisible();
  await expect(
    confirmation.getByRole("button", { name: "Keep editing" }),
  ).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(confirmation).toBeHidden();
  await expect(host).toHaveValue("imap.example.test");
  await page.mouse.click(10, 100);
  await confirmation.getByRole("button", { name: "Discard source" }).click();
  await expect(drawer).toBeHidden();
  await expect(page).toHaveURL(`${server.origin}/sources`);
  await expect(add).toBeFocused();
});

test("Back preserves edits until confirmed and Forward opens a fresh drawer", async ({
  page,
}) => {
  await start(page);
  await page.goto(`${server.origin}/sources`);
  await page.getByRole("link", { name: "Add a mailbox" }).click();
  await connect(page, imap);
  await expect(
    page.getByRole("textbox", { name: "Name", exact: true }),
  ).toBeVisible();
  await page.goBack();
  const confirmation = page.getByRole("dialog", {
    name: "Discard this source?",
  });
  await expect(confirmation).toBeVisible();
  await expect(page).toHaveURL(`${server.origin}/sources?add`);
  await confirmation.getByRole("button", { name: "Keep editing" }).click();
  await expect(
    page.getByRole("textbox", { name: "Name", exact: true }),
  ).toHaveValue(MAILBOX.user);
  await page.goBack();
  await confirmation.getByRole("button", { name: "Discard source" }).click();
  // The address changes before the Back navigation's load ends. Forward in
  // that gap cancels it, so the drawer never closes and nothing resets.
  await expect(
    page.getByRole("dialog", { name: /^Add a mailbox/ }),
  ).toBeHidden();
  await expect(page).toHaveURL(`${server.origin}/sources`);
  await page.goForward();
  const host = page.getByLabel("Server", { exact: true });
  await expect(host).toBeFocused();
  await expect(host).toHaveValue("");

  await test.step("Cancel from the folder step confirms and reopening focuses Server", async () => {
    await page.goto(`${server.origin}/sources?add`);
    await connect(page, imap);
    await expect(
      page.getByRole("textbox", { name: "Name", exact: true }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    await page.getByRole("button", { name: "Discard source" }).click();
    await expect(page).toHaveURL(`${server.origin}/sources`);
    await page.getByRole("link", { name: "Add a mailbox" }).click();
    await expect(host).toBeFocused();
  });
});

test("a pending save blocks Back, Escape, Close, Cancel, and the scrim", async ({
  page,
}) => {
  await start(page);
  await page.goto(`${server.origin}/sources`);
  await page.getByRole("link", { name: "Add a mailbox" }).click();
  await connect(page, imap);
  await expect(
    page.getByRole("textbox", { name: "Name", exact: true }),
  ).toBeVisible();
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  let saves = 0;
  await page.route("**/api/sources", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    saves += 1;
    await held;
    await route.continue();
  });
  try {
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect.poll(() => saves).toBe(1);
    await page.goBack();
    await page.keyboard.press("Escape");
    await page
      .getByRole("button", { name: "Close", exact: true })
      .click({ force: true });
    await page
      .getByRole("button", { name: "Cancel", exact: true })
      .click({ force: true });
    await page.mouse.click(10, 100);
    await expect(page).toHaveURL(`${server.origin}/sources?add`);
    await expect(page.getByRole("button", { name: "Saving…" })).toBeVisible();
    await expect(
      page.getByRole("dialog", { name: "Discard this source?" }),
    ).toBeHidden();
  } finally {
    release();
  }
  await expect(page).toHaveURL(/\/sources\/\d+$/);
  expect(saves).toBe(1);
});

test("a server that refuses passwords gets one warning, and its form for Google asks before it takes over", async ({
  page,
}) => {
  await start(page);
  // Without the slide, the field's place is final at once.
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(`${server.origin}/sources?add`);
  const drawer = page.getByRole("dialog", { name: /^Add a mailbox/ });
  const host = page.getByLabel("Server", { exact: true });
  await expect(host).toBeFocused();
  const before = await host.boundingBox();

  // Screen readers say what a status gains, so count how often it gains.
  const warning = drawer
    .getByRole("status")
    .filter({ hasText: "Google refuses a mailbox's own password." });
  await drawer.evaluate((element) => {
    const said: string[] = [];
    Object.assign(window, { said });
    new MutationObserver((records) => {
      const added = records.flatMap(({ addedNodes }) => [...addedNodes]);
      const text = added.map((node) => node.textContent?.trim()).join("");
      if (text !== "") said.push(text);
    }).observe(element.querySelector("footer") as Element, {
      childList: true,
      characterData: true,
      subtree: true,
    });
  });
  const said = () =>
    page.evaluate(() => (window as unknown as { said: string[] }).said.length);

  await host.pressSequentially("IMAP.gmail.com");
  await expect(warning).toBeVisible();
  expect(await host.boundingBox()).toEqual(before);
  await page.getByLabel("User name", { exact: true }).fill("anna@example.test");
  expect(await said()).toBe(1);

  await host.fill("imap.gmail.com.example.test");
  await expect(warning).toHaveCount(0);

  await host.fill("outlook.office365.com");
  await expect(
    drawer.getByText("Microsoft doesn't accept passwords over IMAP"),
  ).toBeVisible();
  const guide = drawer.getByRole("link", { name: /^page on Microsoft 365/ });
  await expect(guide).toHaveAttribute("target", "_blank");
  // SMTP intake is off, so the link would lead to nothing.
  await expect(
    drawer.getByRole("link", { name: "Add a mail server" }),
  ).toHaveCount(0);

  await host.fill("imap.googlemail.com");
  await expect(warning).toBeVisible();
  const google = warning.getByRole("link", { name: "Add a Google mailbox" });
  const confirmation = page.getByRole("dialog", {
    name: "Discard this source?",
  });
  await google.click();
  await confirmation.getByRole("button", { name: "Keep editing" }).click();
  await expect(host).toHaveValue("imap.googlemail.com");
  await expect(google).toBeFocused();
  await google.click();
  await confirmation.getByRole("button", { name: "Discard source" }).click();
  await expect(page).toHaveURL(`${server.origin}/sources?add=google`);
  await expect(drawer).toBeHidden();
  await expect(
    page.getByRole("dialog", { name: /^Add a Google mailbox/ }),
  ).toBeVisible();
});

test("the warning about Microsoft 365 leads to the form for a mail server", async ({
  page,
}) => {
  await start(page);
  await server.restart({ smtp: true });
  await page.goto(`${server.origin}/sources?add`);
  const drawer = page.getByRole("dialog", { name: /^Add a mailbox/ });
  await page.getByLabel("Server", { exact: true }).fill("smtp.office365.com.");
  await drawer.getByRole("link", { name: "Add a mail server" }).click();
  await page.getByRole("button", { name: "Discard source" }).click();
  await expect(page).toHaveURL(`${server.origin}/sources?add=smtp`);
  await expect(drawer).toBeHidden();
  await expect(
    page.getByRole("button", { name: "Fill in for Microsoft 365" }),
  ).toBeVisible();
});

test("the folder step shows several folders on a phone", async ({ page }) => {
  await start(page);
  await page.route("**/api/sources/check", (route) =>
    route.fulfill({
      headers: { "MailArkiv-Response": "1" },
      json: {
        folders: Array.from({ length: 12 }, (_, index) => ({
          name: `Ordner ${index + 1}`,
          messages: index,
        })),
      },
    }),
  );
  await page.setViewportSize({ width: 360, height: 740 });
  await page.goto(`${server.origin}/sources?add`);
  await connect(page, imap);
  const boxes = folderChoice(page).getByRole("checkbox");
  await expect(boxes).toHaveCount(12);
  await expect(boxes.nth(4)).toBeInViewport({ ratio: 1 });
});

test("a toast that comes once one drawer has led to another shows in the open one", async ({
  page,
}) => {
  await start(page);
  await importFile(page, server, "a.eml", Buffer.from("Subject: A\r\n\r\nA"));
  await page.reload();
  let answer = () => {};
  const held = new Promise<void>((resolve) => (answer = resolve));
  await page.route("**/api/messages/*/original", async (route) => {
    await held;
    await route.abort();
  });
  await page
    .getByRole("list", { name: "Messages" })
    .getByRole("button", { name: /download/i })
    .click();
  await page.getByRole("link", { name: "Sources", exact: true }).click();
  await page.getByRole("link", { name: "Add a mailbox" }).click();
  await page.getByLabel("Server", { exact: true }).fill("imap.gmail.com");
  const first = page.getByRole("dialog", { name: /^Add a mailbox/ });
  await first.getByRole("link", { name: "Add a Google mailbox" }).click();
  await page.getByRole("button", { name: "Discard source" }).click();
  await expect(first).toBeHidden();

  answer();
  const second = page.getByRole("dialog", { name: /^Add a Google mailbox/ });
  await expect(
    second.getByRole("region", { name: "Notifications" }),
  ).toContainText("Download failed");
  await page.keyboard.press("Escape");
  await expect(second).toBeHidden();
  await expect(
    page.getByRole("region", { name: "Notifications" }),
  ).toContainText("Download failed");
});

test("the limit and the missing All Mail folder show only for the host that has the limit", async ({
  page,
}) => {
  await start(page);
  await page.route("**/api/sources/check", (route) =>
    route.fulfill({
      headers: { "MailArkiv-Response": "1" },
      json: {
        folders: [
          { name: "INBOX", messages: 12 },
          { name: "Rechnungen", messages: 4 },
          { name: "[Gmail]/Papierkorb", messages: 1, trash: true },
        ],
      },
    }),
  );
  await page.goto(`${server.origin}/sources?add`);
  const limit = page.getByText("at most 2,000 MB a day");
  const missing = page.getByText("doesn't show MailArkiv the All Mail folder");
  const host = page.getByLabel("Server", { exact: true });

  await host.fill("imap.gmail.com");
  await page.getByLabel("User name", { exact: true }).fill("anna@example.test");
  await page.getByLabel("Password", { exact: true }).fill("app password");
  await page.getByRole("button", { name: "Connect" }).click();
  await expect(limit).toBeVisible();
  await expect(missing).toBeVisible();
  await expect(
    page.getByText("Then press Change details, then Connect."),
  ).toBeVisible();

  await page.getByRole("button", { name: "Change details" }).click();
  await host.fill("imap.googlemail.com");
  await page.getByRole("button", { name: "Connect" }).click();
  await expect(
    folderChoice(page).getByText("they look like trash or spam"),
  ).toBeVisible();
  await expect(limit).toHaveCount(0);
  await expect(missing).toHaveCount(0);
});

test("a refused field's line goes when that field changes, and focus stays", async ({
  page,
}) => {
  await start(page);
  await page.goto(`${server.origin}/sources?add`);
  const host = page.getByLabel("Server", { exact: true });
  const port = page.getByLabel("Port", { exact: true });
  const userName = page.getByLabel("User name", { exact: true });
  const password = page.getByLabel("Password", { exact: true });
  await port.fill("70000");
  await page.getByRole("button", { name: "Connect" }).click();
  for (const field of [host, port, userName, password]) {
    await expect(field).toHaveAttribute("aria-invalid", "true");
  }
  await expect(host).toBeFocused();

  await page.keyboard.type("i");
  await expect(host).not.toHaveAttribute("aria-invalid");
  await expect(host).toBeFocused();
  for (const field of [port, userName, password]) {
    await expect(field).toHaveAttribute("aria-invalid", "true");
  }

  // The typed port stays through the switch, and it's still wrong.
  await page.getByRole("radio", { name: "STARTTLS" }).check();
  await expect(port).toHaveValue("70000");
  await expect(port).toHaveAttribute("aria-invalid", "true");
  await port.fill("143");
  await expect(port).not.toHaveAttribute("aria-invalid");
  await expect(port).toBeFocused();
  await expect(userName).toHaveAttribute("aria-invalid", "true");
});

test("Connect and Save say what they wait for after 10 seconds, until the answer", async ({
  page,
}) => {
  await start(page);
  await page.clock.install();
  /** Holds the next request to this address until the returned call. */
  const hold = async (url: string, method: string) => {
    let answer = () => {};
    const held = new Promise<void>((resolve) => (answer = resolve));
    await page.route(url, async (route) => {
      if (route.request().method() === method) await held;
      await route.continue();
    });
    return answer;
  };
  const waiting = page.getByText("Still waiting for the mail server.");
  const expectWaiting = async () => {
    // The clock runs on, so both jumps keep well away from the 10 seconds.
    await page.clock.fastForward(5_000);
    await expect(waiting).toHaveCount(0);
    await page.clock.fastForward(6_000);
    await expect(waiting).toBeVisible();
  };

  const answerConnect = await hold("**/api/sources/check", "POST");
  await page.goto(`${server.origin}/sources?add`);
  await connect(page, imap, { password: "not the mailbox password" });
  await expect(page.getByRole("button", { name: "Connecting…" })).toBeVisible();
  await expectWaiting();
  answerConnect();
  await expect(
    page.getByText("Sign-in rejected", { exact: true }),
  ).toBeVisible();
  await expect(waiting).toHaveCount(0);

  await connect(page, imap);
  const answerSave = await hold("**/api/sources", "POST");
  const save = page.getByRole("button", { name: "Save", exact: true });
  await save.click();
  const saving = page.getByRole("button", { name: "Saving…" });
  const before = await saving.boundingBox();
  await expectWaiting();
  expect(await saving.boundingBox()).toEqual(before);
  answerSave();
  await expect(page).toHaveURL(/\/sources\/\d+$/);
});

test("Save and add another starts the next mailbox with nothing but the server", async ({
  page,
}) => {
  const berta = { user: "berta@example.test", password: "Berta's 91c4" };
  const dir = await mkdtemp(join(tmpdir(), "mailarkiv-e2e-ca-"));
  imap = await startImap({
    ...MAILBOX,
    folders: [
      { name: "INBOX", messages: 1 },
      { name: "Projekte", messages: 1 },
      { name: "Papierkorb", messages: 1, specialUse: "trash" },
    ],
  });
  const second = await startImap({
    ...berta,
    folders: [
      { name: "INBOX", messages: 1 },
      { name: "Projekte", messages: 1 },
    ],
  });
  try {
    // Each test mail server has a CA of its own, and MailArkiv trusts one file.
    const caFile = join(dir, "ca.pem");
    const authorities = [imap.caFile, second.caFile].map((path) =>
      readFile(path, "utf8"),
    );
    await writeFile(caFile, (await Promise.all(authorities)).join("\n"));
    server = await startServer({ collection: { caFile } });
    await server.createAccount(EMAIL, PASSWORD);
    await signIn(page, server);
    await page.goto(`${server.origin}/sources`);
    await page.getByRole("link", { name: "Add a mailbox" }).click();

    const drawer = page.getByRole("dialog", { name: /^Add a mailbox/ });
    const footer = drawer.locator("footer");
    const field = (label: string) => drawer.getByLabel(label, { exact: true });
    const saveAnother = page.getByRole("button", {
      name: "Save and add another",
    });
    const journal = page.getByRole("checkbox", { name: "Journal mailbox" });
    const folders = folderChoice(page);
    const confirmation = page.getByRole("dialog", {
      name: "Discard this source?",
    });

    await test.step("a save that is refused keeps the form as it is", async () => {
      await connect(page, imap);
      await field("Name").fill("Anna");
      await journal.check();
      await folders.getByRole("button", { name: "Select all" }).click();
      await folders.getByRole("button", { name: "Clear all" }).click();
      await saveAnother.click();
      await expect(folders).toHaveAccessibleDescription(
        /^Choose at least one folder/,
      );
      await expect(field("Name")).toHaveValue("Anna");
      await expect(journal).toBeChecked();
      await folders.getByRole("checkbox", { name: "INBOX" }).check();
      await expect(folders).not.toContainText("Choose at least one folder");
    });

    await test.step("after the save, only the server is left", async () => {
      await saveAnother.click();
      await expect(
        drawer
          .getByRole("status")
          .filter({ hasText: "Added Anna. Its first sync has started." }),
      ).toBeVisible();
      await expect(field("User name")).toBeFocused();
      await expect(field("Server")).toHaveValue(imap.host);
      await expect(field("Port")).toHaveValue(String(imap.port));
      await expect(field("User name")).toHaveValue("");
      await expect(field("Password")).toHaveValue("");
      await expect(drawer.locator('[aria-invalid="true"]')).toHaveCount(0);
      await expect(page).toHaveURL(`${server.origin}/sources?add`);
    });

    await test.step("closing asks only once something is typed", async () => {
      await field("User name").fill("b");
      await page.keyboard.press("Escape");
      await expect(confirmation).toHaveAccessibleDescription(
        "The details you entered will be lost. Anna is already saved and stays.",
      );
      await confirmation.getByRole("button", { name: "Keep editing" }).click();
      await field("User name").fill("");
      await footer.getByRole("button", { name: "Close" }).click();
      await expect(drawer).toBeHidden();
      await expect(confirmation).toBeHidden();
      await expect(page).toHaveURL(`${server.origin}/sources`);
      await expect(page.getByRole("link", { name: "Anna" })).toBeVisible();
    });

    await test.step("two mailboxes in a row", async () => {
      await page.getByRole("link", { name: "Add a mailbox" }).click();
      // A new opening has nothing of the last one, not even the server.
      await expect(field("Server")).toBeFocused();
      await expect(field("Server")).toHaveValue("");
      await expect(field("Port")).toHaveValue("993");
      await expect(drawer).not.toContainText("Added Anna");
      await expect(
        footer.getByRole("button", { name: "Cancel" }),
      ).toBeVisible();

      await connect(page, second, berta);
      await expect(field("Name")).toHaveValue(berta.user);
      await expect(journal).not.toBeChecked();
      await expect(
        folders.getByRole("checkbox", { checked: true }),
      ).toHaveCount(2);
      await expect(folders).toContainText("Every folder is checked at first.");
      await field("Name").fill("Berta");
      await saveAnother.click();
      await expect(drawer).toContainText("Added Berta.");

      // The same mailbox again, so the kept server really is the one sent.
      await field("User name").fill(berta.user);
      await field("Password").fill(berta.password);
      await page.getByRole("button", { name: "Connect" }).click();
      await expect(
        page.getByText(
          "A source for this server and user name already exists.",
        ),
      ).toBeVisible();
      await page.keyboard.press("Escape");
      await confirmation
        .getByRole("button", { name: "Discard source" })
        .click();
      for (const name of ["Anna", "Berta"]) {
        await expect(page.getByRole("link", { name })).toBeVisible();
      }
    });
  } finally {
    await second.stop();
    await rm(dir, { recursive: true, force: true });
  }
});

/** Adds Anna with INBOX alone and waits for the first sync to end. */
async function addAnna(page: Page) {
  await addMailbox(page, server, imap, { name: "Anna" }, ["Projekte"]);
  await expectState(page, "Waiting", 20_000);
}

test("Sync now, Pause, and Resume change the state, and a second sync is refused", async ({
  page,
}) => {
  await start(page, 1);
  await addMailbox(page, server, imap, { name: "Anna" }, ["Projekte"]);
  const state = stateSection(page);
  const syncNow = state.getByRole("button", { name: "Sync now" });
  await expectState(page, "Syncing");

  // One sync at a time, said in words.
  await syncNow.click();
  await expect(state.getByText("A sync is already running.")).toBeVisible();

  // Pausing stops the sync, and the state shows it at once, while focus
  // stays on the button.
  await state.getByRole("button", { name: "Pause" }).click();
  await expectState(page, "Paused");
  await expect(state.getByText(/^Since /)).toBeVisible();
  const resume = state.getByRole("button", { name: "Resume" });
  await expect(resume).toBeFocused();
  await expect(syncNow).toBeDisabled();
  await expect(
    page.getByRole("status").filter({ hasText: "State: Paused" }),
  ).toHaveCount(1);

  // Resuming starts a sync at once, which finishes what pausing stopped.
  await resume.click();
  await expectState(page, "Syncing");
  imap.release();
  await expectState(page, "Waiting", 20_000);
  await expect(sourceSection(page)).toContainText(/\d+ new/);
  await expect(sourceSection(page)).toContainText(/Archived\s*3/);

  // With nothing new, the sync may end before the page shows it, so its
  // finish time, to the millisecond, is what shows it ran.
  const lastSync = sourceSection(page).locator("time");
  const before = await lastSync.getAttribute("datetime");
  await syncNow.click();
  await expect(lastSync).not.toHaveAttribute("datetime", before ?? "");
  await expectState(page, "Waiting");
  await expect(state.getByText("A sync is already running.")).toHaveCount(0);
});

test("an edit lists the server's folders as it opens, keeps the empty password, and warns first", async ({
  page,
}) => {
  await start(page);
  await addAnna(page);

  await test.step("a wrong password while editing shows why and changes nothing", async () => {
    await sourceAction(page, "Edit").click();
    await page
      .getByRole("textbox", { name: "Name", exact: true })
      .fill("Anna Büro");
    await page
      .getByLabel("Password", { exact: true })
      .fill("not the mailbox password");
    await page.getByRole("button", { name: "Save", exact: true }).click();

    await expect(
      page.getByText("Sign-in rejected", { exact: true }),
    ).toBeVisible();
    await expect(
      page.getByText("[AUTHENTICATIONFAILED] Authentication failed"),
    ).toBeVisible();
    await expect(page.getByText("Nothing was changed.")).toBeVisible();

    await page.getByRole("button", { name: "Cancel" }).click();
    await expect(
      page.getByRole("heading", { name: "Anna", level: 1 }),
    ).toBeVisible();
    await page.reload();
    await expect(
      page.getByRole("heading", { name: "Anna", level: 1 }),
    ).toBeVisible();
    await expectState(page, "Waiting");
  });

  await sourceAction(page, "Edit").click();
  // Listing doesn't take focus from the heading.
  await expect(
    page
      .getByRole("status")
      .filter({ hasText: "1 more folder listed, unchecked." }),
  ).toHaveCount(1);
  await expect(
    page.getByRole("heading", { name: "Edit mailbox" }),
  ).toBeFocused();

  // The edit form's password has no user name beside it, so a manager would
  // fill another login and replace the stored password with it.
  for (const label of ["Name", "Port", "Password"]) {
    await expectIgnoredByPasswordManagers(page, label);
  }

  const password = page.getByLabel("Password", { exact: true });
  await expect(password).toHaveValue("");
  await page
    .getByRole("textbox", { name: "Name", exact: true })
    .fill(" \u200BAnna Büro\uFEFF ");

  // The stored details sign in as the form opens, so no button is needed.
  const folders = page.getByRole("group", { name: "Folders" });
  await expect(page.getByRole("button", { name: "Add folders" })).toHaveCount(
    0,
  );
  const projekte = folders.getByRole("checkbox", {
    name: "Projekte",
    exact: true,
  });
  await expect(projekte).not.toBeChecked();
  await expect(
    folders.getByRole("checkbox", { name: "INBOX", exact: true }),
  ).toBeChecked();
  await expect(page.getByText(REMOVAL_WARNING)).toBeVisible();
  await projekte.check();
  await page.getByRole("button", { name: "Save", exact: true }).click();

  // The stored password signs in for the new folder's sync.
  await expect(
    page.getByRole("heading", { name: "Anna Büro", level: 1 }),
  ).toBeVisible();
  await expect(sourceAction(page, "Edit")).toBeFocused();
  await expect(foldersSection(page)).toContainText("Projekte");
  await expectState(page, "Waiting", 20_000);
  await expect(sourceSection(page)).toContainText(/Archived\s*5/);
});

test("Select all in an edit waits for the server's folders, and no folder moves", async ({
  page,
}) => {
  await start(page);
  await addAnna(page);
  let answer = () => {};
  const held = new Promise<void>((resolve) => (answer = resolve));
  await page.route(/\/api\/sources\/\d+\/check$/, async (route) => {
    await held;
    await route.continue();
  });
  await sourceAction(page, "Edit").click();
  const folders = folderChoice(page);
  const all = folders.getByRole("button", { name: "Select all" });
  const inbox = folders.getByRole("checkbox", { name: "INBOX" });
  await expect(all).toBeDisabled();
  await expect(inbox).toBeChecked();
  const before = await inbox.boundingBox();
  answer();
  await expect(all).toBeEnabled();
  await expect(folders).toContainText("1 of 2 folders chosen");
  expect(await inbox.boundingBox()).toEqual(before);

  await all.click();
  await folders.getByRole("button", { name: "Clear all" }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(folders).toContainText("Choose at least one folder");
  await expect(inbox).toBeFocused();
  // Another field's change leaves the line, and the folders' own takes it.
  await page.getByRole("textbox", { name: "Name", exact: true }).fill("Büro");
  await expect(folders).toContainText("Choose at least one folder");
  const refused = await inbox.boundingBox();
  await inbox.check();
  await expect(folders).not.toContainText("Choose at least one folder");
  expect(await inbox.boundingBox()).toEqual(refused);
});

test("after a rejected sign-in, opening the edit form doesn't sign in", async ({
  page,
}) => {
  await start(page);
  await addAnna(page);
  // The test server can't reject a stored password, so the page is told
  // that the last sync's sign-in was rejected.
  await page.route(/\/api\/sources\/\d+$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    const source = await response.json();
    await route.fulfill({
      response,
      json: {
        ...source,
        state: "needs_attention",
        next_sync_at: null,
        failure: {
          category: "sign_in_rejected",
          since: new Date().toISOString(),
          failed_attempts: 1,
          last_at: new Date().toISOString(),
          reply: null,
        },
      },
    });
  });
  const checks: string[] = [];
  page.on("request", (request) => {
    if (request.url().endsWith("/check")) checks.push(request.url());
  });
  await page.reload();
  await expectState(page, "Needs attention");

  await sourceAction(page, "Edit").click();
  const addFolders = page.getByRole("button", { name: "Add folders" });
  await expect(addFolders).toBeVisible();
  await expect(
    page.getByText("Enter the mailbox's current password first."),
  ).toBeVisible();
  const folders = page.getByRole("group", { name: "Folders" });
  await expect(folders.getByRole("checkbox")).toHaveCount(1);
  expect(checks).toEqual([]);

  // Pressed, it signs in with the form's details and stays for focus.
  await page.getByLabel("Password", { exact: true }).fill(MAILBOX.password);
  await addFolders.click();
  await expect(
    folders.getByRole("checkbox", { name: "Projekte", exact: true }),
  ).not.toBeChecked();
  await expect(addFolders).toBeFocused();
  await expect(page.getByText(REMOVAL_WARNING)).toBeVisible();
  expect(checks).toHaveLength(1);
});

test("removing asks first, naming the source, and its history stays", async ({
  page,
}) => {
  await start(page);
  await addAnna(page);

  await test.step("adding the same server and user name again links to the existing source", async () => {
    const existing = page.url();
    await page.goto(`${server.origin}/sources?add`);
    // The user name matches ignoring case.
    await connect(page, imap, { user: MAILBOX.user.toUpperCase() });
    await expect(
      page.getByText("A source for this server and user name already exists."),
    ).toBeVisible();
    await page.getByRole("link", { name: "Open the existing source" }).click();
    await page.getByRole("button", { name: "Discard source" }).click();
    await expect(page).toHaveURL(existing);
    await expect(
      page.getByRole("heading", { name: "Anna", level: 1 }),
    ).toBeVisible();
  });

  const remove = sourceAction(page, "Remove");
  await remove.click();
  const dialog = page.getByRole("dialog", { name: "Remove Anna?" });
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText("stay in the archive");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  await expect(remove).toBeFocused();

  await remove.click();
  await dialog.getByRole("button", { name: "Remove source" }).click();
  await expect(page).toHaveURL(/\/sources$/);
  await expect(
    page.getByRole("heading", { name: "No sources yet" }),
  ).toBeVisible();

  await page.goto(server.origin);
  const rows = page
    .getByRole("list", { name: "Messages" })
    .getByRole("listitem");
  await expect(rows).toHaveCount(3);
  const drawer = await openHistory(
    page,
    rows.first().getByRole("link", { name: /^Open / }),
  );
  await expect(drawer.locator("dl.collection dd").first()).toHaveText("Anna");
});
