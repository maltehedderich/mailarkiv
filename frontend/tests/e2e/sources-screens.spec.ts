import { expect, test, type Page, type Route } from "@playwright/test";

import { EMAIL, PASSWORD, signIn, tabTo } from "./support/app";
import { startImap, type ImapServer } from "./support/imap";
import { startServer, type TestServer } from "./support/server";
import {
  answerWithQuietSources,
  deliver,
  expectEncryptionRequired,
  expectRefused,
} from "./support/smtp";
import {
  connect,
  expectState,
  folderChoice,
  MAILBOX,
  REMOVAL_WARNING,
} from "./support/sources";
import { expectAccessible } from "./support/wcag";

// Every sources screen has no sideways scroll at 360 px and meets WCAG 2.2 AA
// in both themes.

let server: TestServer;
let imap: ImapServer;

test.beforeEach(async () => {
  imap = await startImap({
    ...MAILBOX,
    folders: [
      { name: "INBOX", messages: 2 },
      { name: "Gesendete Objekte", messages: 1 },
    ],
  });
  server = await startServer({
    collection: { caFile: imap.caFile },
    smtp: true,
  });
  await server.createAccount(EMAIL, PASSWORD);
});

test.afterEach(async () => {
  await server.stop();
  await imap.stop();
});

/** Answers as if each source were there six times, once with each trouble. */
async function answerWithManySources(route: Route) {
  const response = await route.fetch();
  const answer = await response.json();
  const failure = {
    category: "sign_in_rejected",
    since: "2026-11-20T08:15:00.000Z",
    failed_attempts: 3,
    last_at: "2026-11-20T09:15:00.000Z",
    reply: null,
  };
  const troubles = [
    {},
    { state: "needs_attention", failure },
    { state: "retrying", failure },
    {
      problems: {
        unavailable_folders: 1,
        waiting_for_retry: 2,
        not_archived: 3,
      },
    },
    { state: "paused", quiet: true },
    { state: "syncing", last_delivery_at: null },
  ];
  answer.sources = answer.sources.flatMap((source: { id: number }) =>
    troubles.map((trouble, index) => ({
      ...source,
      ...trouble,
      id: source.id + 100 * index,
    })),
  );
  await route.fulfill({ response, json: answer });
}

/** Checks or unchecks Journal mailbox by keyboard alone. */
async function toggleJournalMailbox(page: Page, checked: boolean) {
  const box = page.getByRole("checkbox", { name: "Journal mailbox" });
  await expect(box).toBeChecked({ checked: !checked });
  await tabTo(page, box);
  await page.keyboard.press("Space");
  await expect(box).toBeChecked({ checked });
}

/**
 * Opens each sources screen in turn and runs check on each: the empty
 * list, the add form plain, with field problems, and with a failed check,
 * the folder choice, a source, its edit form, its remove confirmation, and
 * the list with the source and its menu. Both forms are checked with Journal mailbox on.
 * Then the form for a mail server, plain and with field problems, its page
 * before and after a delivery, its edit form, the confirmations to replace its
 * address and to remove it, and the list with both kinds, with many sources and
 * its filter, while the mail server is quiet and while SMTP intake is off. Its own page is checked in both, too.
 * Last, a source for Microsoft 365 with its steps, while it waits for its first
 * report and deliveries were refused.
 */
async function visitSourceScreens(
  page: Page,
  check: (screen: string) => Promise<void>,
) {
  await signIn(page, server);
  await page.goto(`${server.origin}/sources`);
  await expect(
    page.getByRole("heading", { name: "No sources yet" }),
  ).toBeVisible();
  await check("the empty sources list");

  await page.getByRole("link", { name: "Add a mailbox" }).click();
  await expect(
    page.getByRole("heading", { name: "Connect to the mailbox" }),
  ).toBeVisible();
  await check("the add form");

  await page.getByRole("button", { name: "Connect" }).click();
  await expect(page.getByLabel("Server", { exact: true })).toHaveAttribute(
    "aria-invalid",
    "true",
  );
  await check("the add form with field problems");

  await connect(page, imap, { password: "not the mailbox password" });
  await expect(
    page.getByText("Sign-in rejected", { exact: true }),
  ).toBeVisible();
  await check("the add form with a failed check");

  await connect(page, imap);
  await expect(folderChoice(page).getByRole("checkbox")).toHaveCount(2);
  await toggleJournalMailbox(page, true);
  await check("the folder choice");
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(
    page.getByRole("dialog", { name: "Discard this source?" }),
  ).toBeVisible();
  await check("the discard confirmation");
  await page.getByRole("button", { name: "Keep editing" }).click();
  // Saved unmarked, so the edit form has a box to check.
  await toggleJournalMailbox(page, false);
  await page.getByRole("textbox", { name: "Name", exact: true }).fill("Anna");

  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expectState(page, "Waiting", 20_000);
  await check("a source");

  await page.getByRole("link", { name: "Edit" }).click();
  await expect(page.getByText(REMOVAL_WARNING)).toBeVisible();
  await toggleJournalMailbox(page, true);
  await check("the edit form");
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.getByRole("button", { name: "Discard changes" }).click();

  await page.getByRole("button", { name: "Remove", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Remove Anna?" });
  await expect(dialog).toBeVisible();
  await check("the remove confirmation");
  await dialog.getByRole("button", { name: "Cancel" }).click();

  await page.goto(`${server.origin}/sources`);
  await expect(page.getByRole("link", { name: "Anna" })).toBeVisible();
  await check("the sources list");

  // By keyboard, so its focused item shows its fill and its ring.
  await page.getByRole("button", { name: "Add a mailbox" }).press("ArrowDown");
  await expect(
    page.getByRole("menuitem", { name: "IMAP mailbox" }),
  ).toBeFocused();
  await check("the menu that adds a mailbox");
  await page.keyboard.press("Escape");

  await page.getByRole("link", { name: "Add a mail server" }).click();
  const adding = page.getByRole("dialog", { name: "Add a mail server" });
  await expect(adding).toBeVisible();
  await check("the form for a mail server");
  await adding.getByRole("button", { name: "Save" }).click();
  await expect(adding.getByLabel("Name", { exact: true })).toBeFocused();
  await check("the form for a mail server with field problems");
  await adding
    .getByLabel("Name", { exact: true })
    .fill("Postfix in the main office, behind the second gateway");
  await adding
    .getByLabel("Networks", { exact: true })
    .fill(
      "127.0.0.1\n2001:db8:1234:5678:9abc:def0:1234:5678\n192.0.2.0/24\n198.51.100.0/24",
    );
  await adding.getByRole("button", { name: "Save" }).click();
  await expect(page).toHaveURL(/\/sources\/smtp\/\d+$/);
  await expect(page.getByText("No delivery yet")).toBeVisible();
  await expect(
    page.getByRole("status").getByText("Mail server added."),
  ).toBeVisible();
  await check("a mail server");

  const address = await page
    .getByRole("region", { name: "Address" })
    .getByRole("code")
    .innerText();
  await deliver(server, {
    address,
    sender: "anna@example.test",
    message: "Subject: Lieferschein\r\n\r\nHallo.\r\n",
  });
  await page.reload();
  await expect(page.getByText("1 message", { exact: true })).toBeVisible();
  await check("a mail server after a delivery");

  await page.getByRole("link", { name: "Edit" }).click();
  const editing = page.getByRole("dialog", { name: "Edit mail server" });
  await expect(editing).toBeVisible();
  await check("the edit form for a mail server");
  await editing.getByRole("button", { name: "Cancel" }).click();
  await expect(editing).toBeHidden();

  await page.getByRole("button", { name: "Remove", exact: true }).click();
  const removing = page.getByRole("dialog", { name: /^Remove Postfix/ });
  await expect(removing).toBeVisible();
  await check("the remove confirmation for a mail server");
  await removing.getByRole("button", { name: "Cancel" }).click();

  await page.getByRole("button", { name: "Replace address" }).click();
  const replacing = page.getByRole("dialog", { name: /^Replace the address/ });
  await expect(replacing).toBeVisible();
  await check("the replace confirmation");
  await replacing.getByRole("button", { name: "Replace address" }).click();
  await expect(page.getByText(/^Address replaced\./)).toBeVisible();
  await check("a mail server after its address was replaced");

  await page.goto(`${server.origin}/sources`);
  const sources = page.getByRole("list", { name: "Sources" });
  await expect(sources.getByRole("listitem")).toHaveCount(2);
  await check("the sources list with both kinds");

  await page.route("**/api/sources", answerWithManySources);
  await page.reload();
  await expect(sources.getByRole("listitem")).toHaveCount(12);
  await check("a long sources list");
  await page.getByLabel(/^Filter by name/).fill("nobody");
  await expect(page.getByText("No source matches.").last()).toBeVisible();
  await check("a sources list whose filter finds nothing");
  // A reload would keep it.
  await page.getByRole("button", { name: "Clear filter" }).click();
  await page.unroute("**/api/sources");

  await page.route("**/api/sources", answerWithQuietSources);
  await page.route("**/api/sources/smtp/*", answerWithQuietSources);
  await page.reload();
  await expect(sources.getByText("Quiet", { exact: true })).toBeVisible();
  await expect(sources).toContainText("and 1 more");
  await check("the sources list with a quiet mail server");
  await sources.getByRole("link").filter({ hasText: "Postfix" }).click();
  await expect(page.getByText("Quiet", { exact: true })).toBeVisible();
  await check("a quiet mail server");
  await page.unrouteAll();
  await page.goto(`${server.origin}/sources`);

  await page.getByRole("link", { name: "Add a mail server" }).click();
  await adding.getByRole("button", { name: /Microsoft 365/ }).click();
  await adding
    .getByLabel("Networks", { exact: true })
    .fill("40.92.0.0/15\n127.0.0.1");
  await check("the form for a mail server filled in for Microsoft 365");
  await adding.getByRole("button", { name: "Save" }).click();
  await expectRefused(server, "a".repeat(26));
  await expectEncryptionRequired(server);
  const refused = page.getByRole("list", { name: "Refused deliveries" });
  await expect(refused.getByRole("listitem")).toHaveCount(2, {
    timeout: 10_000,
  });
  await check("the steps for Microsoft 365 while deliveries are refused");
  await page.goto(`${server.origin}/sources`);

  await server.restart({ smtp: false });
  await page.reload();
  await expect(page.getByText(/^SMTP intake is off/)).toBeVisible();
  await check("the sources list while SMTP intake is off");
  await sources.getByRole("link").filter({ hasText: "Postfix" }).click();
  await expect(page.getByText(/^SMTP intake is off/)).toBeVisible();
  await check("a mail server while SMTP intake is off");
}

for (const width of [1280, 360]) {
  test(`the sources screens meet WCAG 2.2 AA in both themes at ${width} px`, async ({
    page,
  }) => {
    // Each screen is scanned twice.
    test.slow();
    await page.setViewportSize({ width, height: 800 });
    await visitSourceScreens(page, (screen) => expectAccessible(page, screen));
  });
}

// 1280x1024 at 400 %, which WCAG 1.4.10 asks for.
test("the form that adds a mailbox works on the lowest screen", async ({
  page,
}) => {
  await signIn(page, server);
  await page.setViewportSize({ width: 320, height: 256 });
  await page.goto(`${server.origin}/sources?add`);
  const drawer = page.getByRole("dialog", { name: /^Add a mailbox/ });
  const whole = { ratio: 1 };

  const host = drawer.getByLabel("Server", { exact: true });
  await expect(host).toBeFocused();
  // The warning about Google makes the footer as tall as the screen.
  await host.fill("imap.gmail.com");
  await expect(drawer.getByText("Google refuses")).toBeAttached();
  await expect(host).toBeInViewport(whole);
  for (const label of ["User name", "Password"]) {
    const field = drawer.getByLabel(label, { exact: true });
    await tabTo(page, field);
    await expect(field).toBeInViewport(whole);
  }
  const button = drawer.getByRole("button", { name: "Connect", exact: true });
  await tabTo(page, button);
  await expect(button).toBeInViewport(whole);
  await expectAccessible(page, "the form for a mailbox at 400 % zoom");

  await connect(page, imap);
  const title = drawer.getByRole("heading", { name: "Choose folders" });
  await expect(title).toBeFocused();
  await expect(title).toBeInViewport(whole);
  for (const control of [
    drawer.getByRole("textbox", { name: "Name", exact: true }),
    drawer.getByRole("checkbox", { name: "INBOX", exact: true }),
    drawer.getByRole("button", { name: "Save", exact: true }),
  ]) {
    await tabTo(page, control);
    await expect(control).toBeInViewport(whole);
  }
  await expectAccessible(page, "the folder choice at 400 % zoom");
});
