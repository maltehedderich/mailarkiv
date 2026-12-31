import { once } from "node:events";
import { createServer, type Server } from "node:net";

import { expect, test, type Page } from "@playwright/test";

import {
  EMAIL,
  expectNoSidewaysScroll,
  hold,
  PASSWORD,
  signIn,
  tabTo,
} from "./support/app";
import { startImap, type ImapServer } from "./support/imap";
import { startServer, type TestServer } from "./support/server";
import { addMailbox, expectState, MAILBOX } from "./support/sources";

// The states a first sync doesn't reach: no key, more than one source, a
// source that fails, a reload that fails, and a source's problem lists. And how
// the list behaves while it reloads by itself.

const FAILED_LOAD = "This page couldn't be loaded.";

let server: TestServer | undefined;
let imap: ImapServer | undefined;
let silent: Server | undefined;

test.afterEach(async () => {
  await server?.stop();
  await imap?.stop();
  silent?.close();
  server = undefined;
  imap = undefined;
  silent = undefined;
});

/** Starts a mail server, then a server with the key that trusts it, and signs in. */
async function start(
  page: Page,
  folders: { name: string; messages: number }[],
  holdFrom?: number,
): Promise<{ server: TestServer; imap: ImapServer }> {
  imap = await startImap({ ...MAILBOX, folders, holdFrom });
  server = await startServer({ collection: { caFile: imap.caFile } });
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
  return { server, imap };
}

type Listed = Record<string, unknown> & { id: number; name: string };

const NO_PROBLEMS = {
  unavailable_folders: 0,
  waiting_for_retry: 0,
  not_archived: 0,
};

/** A mailbox as the server lists it, waiting and with nothing wrong. */
function mailbox(
  id: number,
  name: string,
  changes: Record<string, unknown> = {},
): Listed {
  return {
    type: "imap",
    id,
    name,
    host: "imap.example.test",
    port: 993,
    security: "tls",
    user_name: `user${id}@example.test`,
    sign_in: "password",
    state: "waiting",
    journal_mailbox: false,
    folders: ["INBOX"],
    progress: null,
    last_success: { at: "2026-11-20T08:15:00.000Z", archived: 3 },
    collected: 1204,
    next_sync_at: null,
    paused_at: null,
    failure: null,
    problems: NO_PROBLEMS,
    ...changes,
  };
}

/** A failure and what comes with it. */
function failing(state: "retrying" | "needs_attention") {
  return {
    state,
    failure: {
      category:
        state === "retrying" ? "server_not_reachable" : "sign_in_rejected",
      since: "2026-11-20T08:15:00.000Z",
      failed_attempts: 3,
      last_at: "2026-11-20T09:15:00.000Z",
      reply: null,
    },
  };
}

/** The next attempt after a failure, which the server names until one works. */
function attempt(
  state: "retrying" | "needs_attention",
  progress = { archived: 0, found: 0 },
) {
  return { ...failing(state), state: "syncing", progress };
}

/** Starts a server with the key but no source, and signs in. */
async function startEmpty(page: Page): Promise<TestServer> {
  // It needs a CA to start with the key, and only a mail server makes one.
  return (await start(page, [{ name: "INBOX", messages: 0 }])).server;
}

/** Answers the list's reads with what `sources` gives, and counts them. */
async function answerWith(
  page: Page,
  sources: () => Listed[],
  rest: Record<string, unknown> = {},
): Promise<{ reads: number }> {
  const count = { reads: 0 };
  await page.route("**/api/sources", async (route) => {
    count.reads += 1;
    const response = await route.fetch();
    const answer = await response.json();
    await route.fulfill({
      response,
      json: { ...answer, ...rest, sources: sources() },
    });
  });
  return count;
}

function list(page: Page) {
  return page.getByRole("list", { name: "Sources" });
}

/** The names in the list, from the top. */
function names(page: Page) {
  return list(page).getByRole("link");
}

/** Reloads the list as a tab does when someone comes back to it. */
async function comeBack(page: Page, count: { reads: number }) {
  const before = count.reads;
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await expect.poll(() => count.reads).toBeGreaterThan(before);
}

test("without the key, Sources says why and offers no way to add one", async ({
  page,
}) => {
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
  await page.goto(`${server.origin}/sources`);

  await expect(
    page.getByText("Collection needs the server's key"),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "section on the key" }),
  ).toHaveAttribute("href", "https://docs.mailarkiv.com/key");
  // The notice already says why the list is empty, so the empty state
  // keeps only its heading.
  await expect(
    page.getByRole("heading", { name: "No sources yet" }),
  ).toBeVisible();
  await expect(page.getByText(/collects from an IMAP mailbox/)).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Add a mailbox" })).toHaveCount(
    0,
  );

  // The add form's own address opens nothing either.
  await page.goto(`${server.origin}/sources?add`);
  await expect(
    page.getByRole("heading", { name: "No sources yet" }),
  ).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("Status lists a source that can't reach its server, and leads to it", async ({
  page,
}) => {
  const { server, imap } = await start(page, [
    { name: "INBOX", messages: 1 },
    { name: "Projekte", messages: 1 },
  ]);
  await addMailbox(page, server, imap, { name: "Anna" });
  await expectState(page, "Waiting", 20_000);
  const sourcePage = page.url();

  await test.step("a source's page notes changed folders and shows the newest 100 messages of a list", async () => {
    // The test server can't drop or renumber a folder while it runs, or fail
    // 101 messages, so the page is given those states. The server's own tests
    // check that it reports them.
    const unavailableSince = "2026-11-20T08:15:00.000Z";
    const renumberedAt = "2026-11-21T09:30:00.000Z";
    const messages = (count: number, category: string) =>
      Array.from({ length: count }, (_, index) => {
        const at = new Date(Date.UTC(2026, 10, 22, 12, 0) - index * 60_000);
        return {
          folder: "INBOX",
          size: 48_211,
          received_at: at.toISOString(),
          recorded_at: at.toISOString(),
          category,
        };
      });
    const source = /\/api\/sources\/\d+$/;
    await page.route(source, async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const response = await route.fetch();
      const stored = await response.json();
      await route.fulfill({
        response,
        json: {
          ...stored,
          folders: [
            {
              name: "INBOX",
              unavailable_since: null,
              renumbered_at: renumberedAt,
            },
            {
              name: "Projekte",
              unavailable_since: unavailableSince,
              renumbered_at: null,
            },
          ],
          problems: {
            unavailable_folders: 1,
            waiting_for_retry: 101,
            not_archived: 100,
          },
          messages: {
            waiting_for_retry: {
              total: 101,
              items: messages(100, "message_unavailable"),
            },
            not_archived: {
              total: 100,
              items: messages(100, "message_too_large"),
            },
          },
        },
      });
    });
    await page.reload();

    const folders = page.getByRole("region", { name: "Folders" });
    const projekte = folders
      .getByRole("listitem")
      .filter({ hasText: "Projekte" });
    await expect(projekte.getByText(/^Unavailable since /)).toBeVisible();
    await expect(projekte.locator("time")).toHaveAttribute(
      "datetime",
      unavailableSince,
    );
    const inbox = folders.getByRole("listitem").filter({ hasText: "INBOX" });
    await expect(
      inbox.getByText(
        /^Renumbered by the server .+, so MailArkiv collected it again$/,
      ),
    ).toBeVisible();
    await expect(inbox.locator("time")).toHaveAttribute(
      "datetime",
      renumberedAt,
    );
    await expect(
      folders.getByRole("heading", { name: "Folder unavailable" }),
    ).toHaveCount(1);
    // The folders can be many, so what may be missing comes before them.
    await expect(
      page.getByRole("main").getByRole("heading", { level: 2 }),
    ).toHaveText([
      "State",
      "Source",
      /^Waiting for retry/,
      /^Not archived/,
      "Folders",
    ]);

    // Only a list with more messages than it shows says so.
    const waiting = page.getByRole("region", { name: /^Waiting for retry/ });
    await expect(waiting.getByRole("listitem")).toHaveCount(100);
    await expect(
      waiting.getByText("Showing the newest 100 of 101.", { exact: true }),
    ).toBeVisible();
    const notArchived = page.getByRole("region", { name: /^Not archived/ });
    await expect(notArchived.getByRole("listitem")).toHaveCount(100);
    await expect(notArchived.getByText(/^Showing the newest/)).toHaveCount(0);
    await page.unroute(source);
  });

  await test.step("the list counts its sources from the second one on", async () => {
    const count = page.getByText(/^\d+ sources$/);
    await page.goto(`${server.origin}/sources`);
    await expect(page.getByRole("link", { name: "Anna" })).toBeVisible();
    await expect(count).toHaveCount(0);

    // Sources are told apart by host as typed, so the same mailbox under the
    // certificate's other name is a second source.
    await addMailbox(
      page,
      server,
      { ...imap, host: "localhost" },
      { name: "Office" },
    );
    // Its first sync ends while the mail server still runs.
    await expectState(page, "Waiting", 20_000);
    await page.goto(`${server.origin}/sources`);
    await expect(page.getByRole("link", { name: "Office" })).toBeVisible();
    await expect(count).toHaveText("2 sources");
  });

  const problems = page.getByRole("region", { name: "Problems" });
  const lasts = page.getByText(
    "A source stays listed until a sync clears its problem",
  );
  await page.goto(`${server.origin}/status`);
  await expect(
    problems.getByText(
      "No failures and no unreferenced originals since the latest start.",
    ),
  ).toBeVisible();
  await expect(lasts).toHaveCount(0);

  await imap.stop();
  await page.goto(sourcePage);
  await page.getByRole("button", { name: "Sync now" }).click();
  await expectState(page, "Retrying", 10_000);

  // The next retry is a minute away, so the attempt count holds still.
  await page.goto(`${server.origin}/status`);
  const anna = problems
    .getByRole("listitem")
    .filter({ has: page.getByRole("link", { name: "Anna" }) });
  await expect(
    anna.getByText("Server not reachable", { exact: true }),
  ).toBeVisible();
  await expect(anna.getByText(/^Since /)).toBeVisible();
  await expect(
    anna.getByText("1 failed attempt", { exact: true }),
  ).toBeVisible();
  await expect(lasts).toBeVisible();

  await anna.getByRole("link", { name: "Anna" }).click();
  await expect(page).toHaveURL(sourcePage);

  // Something answers at the port now but says nothing, so the next attempt
  // lasts until MailArkiv gives up on it.
  silent = createServer().listen(imap.port, "127.0.0.1");
  await once(silent, "listening");
  await page.getByRole("button", { name: "Sync now" }).click();
  await expectState(page, "Syncing");
  const why = "Checking for new messages. Last attempt: Server not reachable.";
  await expect(page.getByRole("main")).toContainText(why);
  await page.goto(`${server.origin}/sources`);
  await expect(
    list(page)
      .getByRole("listitem")
      .filter({ has: page.getByRole("link", { name: "Anna" }) }),
  ).toContainText(`Syncing ${why}`);
});

test("a reload that fails during a sync shows the failed-load block on the source page and the list", async ({
  page,
}) => {
  // The first message is held, so the sync lasts as long as the test.
  const { server, imap } = await start(
    page,
    [{ name: "INBOX", messages: 1 }],
    1,
  );
  await addMailbox(page, server, imap, { name: "Anna" });
  const syncing = page.getByRole("main").getByText("Syncing", { exact: true });

  for (const { screen, api } of [
    { screen: "the source page", api: /\/api\/sources\/\d+$/ },
    { screen: "the list", api: /\/api\/sources$/ },
  ]) {
    await test.step(screen, async () => {
      if (screen === "the list") await page.goto(`${server.origin}/sources`);
      await expect(syncing).toBeVisible();
      await page.route(api, (route) => route.abort());
      // Reloads come every 3 seconds while a source syncs.
      const failed = page.getByText(FAILED_LOAD);
      await expect(failed).toBeVisible();
      await expect(syncing).toHaveCount(0);

      // Nobody pressed anything, so it recovers by itself. The first try finds
      // no network yet, as on a computer that has just woken up.
      const tried = page.waitForRequest(api, { timeout: 5_000 });
      await page.evaluate(() =>
        document.dispatchEvent(new Event("visibilitychange")),
      );
      await tried;
      await expect(failed).toBeVisible();
      await page.unroute(api);
      await page.evaluate(() => window.dispatchEvent(new Event("online")));
      await expect(syncing).toBeVisible();
      await expect(failed).toHaveCount(0);
    });
  }
});

test("a failed reload tries again by itself, calmly and without a word", async ({
  page,
}) => {
  const server = await startEmpty(page);
  await page.clock.install();
  const count = await answerWith(page, () => [
    mailbox(1, "Anna", {
      state: "syncing",
      progress: { archived: 0, found: 0 },
    }),
  ]);
  await page.goto(`${server.origin}/sources`);
  await expect(names(page)).toHaveText(["Anna"]);

  // The server restarts, which outlasts the first try.
  let failures = 0;
  await page.route("**/api/sources", async (route) => {
    failures += 1;
    await route.abort();
  });
  await page.clock.runFor(3_000);
  await expect(page.getByText(FAILED_LOAD)).toBeVisible();
  const tried = page.getByRole("status").filter({ hasText: "Last tried" });
  const first = await tried.textContent();
  const before = failures;
  await page.clock.runFor(25_000);
  expect(failures).toBe(before);
  await page.clock.runFor(5_000);
  await expect(tried).not.toHaveText(first!);
  expect(failures).toBe(before + 1);
  await expect(tried).toHaveAttribute("aria-live", "off");

  // What someone asks for is said.
  await page.getByRole("button", { name: "Try again" }).click();
  await expect.poll(() => failures).toBe(before + 2);
  await expect(tried).toHaveAttribute("aria-live", "polite");
  await page.unroute("**/api/sources");
  await answerWith(page, () => [mailbox(1, "Anna")]);
  expect(count.reads).toBe(1);
  await page.clock.runFor(30_000);
  await expect(names(page)).toHaveText(["Anna"]);
});

test("a first sync's count is said once, and earlier attempts' beside it", async ({
  page,
}) => {
  const server = await startEmpty(page);
  const first = {
    state: "syncing",
    progress: { archived: 120, found: 4500 },
    last_success: null,
  };
  await answerWith(page, () => [
    mailbox(1, "Anna", { ...first, collected: 120 }),
    mailbox(2, "Ben", { ...first, collected: 12345 }),
    mailbox(3, "Clara", { state: "paused", last_success: null, collected: 7 }),
  ]);
  await page.goto(`${server.origin}/sources`);
  const row = (name: string) =>
    list(page).getByRole("listitem").filter({ hasText: name });
  await expect(row("Anna")).toContainText("Archived 120 of 4,500 found");
  await expect(row("Anna").getByRole("definition")).toHaveText(["None yet"]);
  await expect(row("Ben")).toContainText("Archived 120 of 4,500 found");
  await expect(row("Ben").getByRole("definition")).toHaveText([
    "12,345 messages",
  ]);
  await expect(row("Clara").getByRole("definition")).toHaveText(["7 messages"]);
});

test("an empty list offers each kind of source that can be added", async ({
  page,
}) => {
  const server = await startEmpty(page);
  const kinds = [
    { heading: "Mailbox", button: "Add a mailbox" },
    { heading: "Google mailbox", button: "Add a Google mailbox" },
    { heading: "Mail server", button: "Add a mail server" },
  ];
  for (const { collection, intake, offered } of [
    { collection: "available", intake: "listening", offered: kinds },
    { collection: "available", intake: "off", offered: kinds.slice(0, 2) },
    { collection: "no_key", intake: "listening", offered: kinds.slice(2) },
    { collection: "no_key", intake: "off", offered: [] },
  ]) {
    await test.step(`collection ${collection}, intake ${intake}`, async () => {
      await answerWith(page, () => [], { collection, intake });
      await page.goto(`${server.origin}/sources`);
      const main = page.getByRole("main");
      await expect(
        main.getByRole("heading", { name: "No sources yet" }),
      ).toBeVisible();
      await expect(main.getByRole("heading", { level: 3 })).toHaveText(
        offered.map(({ heading }) => heading),
      );
      await expect(main.getByRole("link", { name: /^Add a / })).toHaveText(
        offered.map(({ button }) => button),
      );
      await expect(main.locator("a.primary")).toHaveText(
        offered.slice(0, 1).map(({ button }) => button),
      );
      await expect(
        main.getByText("MailArkiv only reads a mailbox and never changes it."),
      ).toHaveCount(collection === "available" ? 1 : 0);
      await expect(main.getByText(/^Collection needs/)).toHaveCount(
        collection === "available" ? 0 : 1,
      );
      await expect(main.getByText(/^SMTP intake is off/)).toHaveCount(
        intake === "listening" ? 0 : 1,
      );
      await page.unroute("**/api/sources");
    });
  }
});

test("a click anywhere on a row opens its source, and the row shows that it's loading", async ({
  page,
}) => {
  const server = await startEmpty(page);
  await answerWith(page, () => [mailbox(7, "Anna")]);
  const row = list(page).getByRole("listitem");

  for (const part of [
    { name: "the state", target: row.getByText("Waiting", { exact: true }) },
    { name: "the user name", target: row.getByText("user7@example.test") },
    { name: "the chevron", target: row.locator("svg").last() },
  ]) {
    await test.step(part.name, async () => {
      await page.goto(`${server.origin}/sources`);
      // The mouse alone, because the row's link lies over its text, which a
      // click on that text's element would refuse.
      const box = await part.target.boundingBox();
      expect(box).not.toBeNull();
      await page.mouse.click(box!.x + box!.width / 2, box!.y + box!.height / 2);
      await expect(page).toHaveURL(`${server.origin}/sources/7`);
    });
  }

  await test.step("a slow source", async () => {
    await page.goto(`${server.origin}/sources`);
    await expect(row).toBeVisible();
    // The fill fades in and out, so read it once it has arrived.
    const fill = () =>
      row.evaluate(async (element) => {
        await Promise.allSettled(
          element.getAnimations().map((animation) => animation.finished),
        );
        return getComputedStyle(element).backgroundColor;
      });
    await names(page).hover();
    const hovered = await fill();
    const slow = await hold(page, "**/api/sources/7");
    await names(page).click();
    await expect.poll(fill).not.toBe(hovered);
    await expect(page).toHaveURL(`${server.origin}/sources`);
    slow.release();
    await expect(page).toHaveURL(`${server.origin}/sources/7`);
  });
});

test("the list reloads once a sync is due, and not under an open form", async ({
  page,
}) => {
  const server = await startEmpty(page);
  await page.clock.install();
  const start = await page.evaluate(() => Date.now());
  const minutes = (count: number) =>
    new Date(start + count * 60_000).toISOString();
  let anna = mailbox(1, "Anna", { next_sync_at: minutes(5) });
  const count = await answerWith(page, () => [
    anna,
    mailbox(2, "Ben", { state: "paused", paused_at: minutes(-60) }),
    mailbox(3, "Clara", { next_sync_at: minutes(9) }),
  ]);
  await page.goto(`${server.origin}/sources`);
  await expect(list(page)).toBeVisible();
  expect(count.reads).toBe(1);

  /** Every read that the page has sent by now has reached the count. */
  const settled = () => page.evaluate(() => fetch("/api/session"));

  await test.step("nothing until then, and one read after", async () => {
    await page.clock.fastForward("04:55");
    await settled();
    expect(count.reads).toBe(1);
    anna = mailbox(1, "Anna", { next_sync_at: minutes(10), collected: 9 });
    await page.clock.fastForward(8_000);
    await expect.poll(() => count.reads).toBe(2);
    // Now Clara's sync is the next one, four minutes away.
    await page.clock.fastForward("03:00");
    await settled();
    expect(count.reads).toBe(2);
  });

  await test.step("a tab that is shown again reloads at once", async () => {
    await comeBack(page, count);
  });

  await test.step("no read while a form is open", async () => {
    await page.getByRole("link", { name: "Add a mailbox" }).click();
    await page.getByLabel("Server", { exact: true }).fill("imap.example.test");
    const before = count.reads;
    await page.clock.fastForward("10:00");
    await page.evaluate(() =>
      document.dispatchEvent(new Event("visibilitychange")),
    );
    await settled();
    expect(count.reads).toBe(before);
    await expect(page.getByLabel("Server", { exact: true })).toHaveValue(
      "imap.example.test",
    );
  });
});

test("a reload moves no row, keeps focus, and says only what changed", async ({
  page,
}) => {
  const server = await startEmpty(page);
  // Stopped, so the list reloads only when the test says so.
  await page.clock.install();
  await page.clock.pauseAt(Date.now() + 60_000);
  const anna = mailbox(1, "Anna");
  const ben = mailbox(2, "Ben", {
    ...failing("retrying"),
    next_sync_at: new Date(Date.now() + 5 * 60_000).toISOString(),
  });
  const clara = mailbox(3, "Clara");
  const dora = mailbox(4, "Dora");
  let sources = [anna, ben, clara, dora];
  const count = await answerWith(page, () =>
    // Shows on the page that an answer has arrived.
    sources.map((source) =>
      source.name === "Dora"
        ? {
            ...source,
            last_success: {
              at: "2026-11-20T08:15:00.000Z",
              archived: count.reads,
            },
          }
        : source,
    ),
  );

  /** Reloads and returns once the answer shows. */
  const reload = async (next: Listed[]) => {
    sources = next;
    await comeBack(page, count);
    await expect(list(page)).toContainText(`${count.reads} new`);
  };
  const tops = () =>
    list(page)
      .getByRole("listitem")
      .evaluateAll((rows) =>
        rows.map((row) => row.getBoundingClientRect().top),
      );
  /** Everything the page has said since it opened. */
  const heard = () =>
    page.evaluate(() => (window as unknown as { heard: string[] }).heard);

  await page.goto(`${server.origin}/sources`);
  await expect(names(page)).toHaveText(["Ben", "Anna", "Clara", "Dora"]);
  await page.evaluate(() => {
    const said: string[] = [];
    Object.assign(window, { heard: said });
    const status = document.querySelector("main [role=status]")!;
    new MutationObserver(() => said.push(status.textContent!.trim())).observe(
      status,
      { childList: true, characterData: true, subtree: true },
    );
  });
  const link = names(page).filter({ hasText: "Clara" });
  await tabTo(page, link);
  const before = await tops();

  await test.step("a sync, and an attempt that fails again, change nothing", async () => {
    const syncing = { state: "syncing", progress: { archived: 0, found: 0 } };
    await reload([
      { ...anna, ...syncing },
      { ...ben, ...syncing },
      clara,
      dora,
    ]);
    await expect(list(page).getByText("Syncing", { exact: true })).toHaveCount(
      2,
    );
    expect(await tops()).toEqual(before);
    await reload([anna, ben, clara, dora]);
    await expect(
      list(page).getByText("Retrying", { exact: true }),
    ).toBeVisible();
    expect(await tops()).toEqual(before);
    expect(await heard()).toEqual([]);
    await expect(link).toBeFocused();
  });

  await test.step("the focused source fails where it is, and is named once", async () => {
    const failed = mailbox(3, "Clara", failing("needs_attention"));
    await reload([anna, ben, failed, dora]);
    await expect(
      list(page).getByText("Needs attention", { exact: true }),
    ).toBeVisible();
    await expect(names(page)).toHaveText(["Ben", "Anna", "Clara", "Dora"]);
    expect((await tops()).slice(0, 3)).toEqual(before.slice(0, 3));
    await expect(link).toBeFocused();
    await reload([anna, ben, failed, dora]);
    expect(await heard()).toEqual(["Clara: Needs attention"]);
  });

  await test.step("the next visit puts it first", async () => {
    await page.clock.resume();
    const nav = page.getByRole("navigation", { name: "Main" });
    await nav.getByRole("link", { name: "Import" }).click();
    await expect(page.getByRole("heading", { name: "Import" })).toBeVisible();
    await nav.getByRole("link", { name: "Sources" }).click();
    await expect(names(page)).toHaveText(["Clara", "Ben", "Anna", "Dora"]);
  });

  await test.step("focus on a source that is gone goes to the heading", async () => {
    await tabTo(page, link);
    await reload([anna, ben, dora]);
    await expect(names(page)).toHaveText(["Ben", "Anna", "Dora"]);
    await expect(
      page.getByRole("heading", { name: "Sources", level: 1 }),
    ).toBeFocused();
  });
});

test("a source that tries again says so and why, and holds its row still", async ({
  page,
}) => {
  const server = await startEmpty(page);
  await page.clock.install();
  await page.clock.pauseAt(Date.now() + 60_000);
  const soon = new Date(Date.now() + 5 * 60_000).toISOString();
  const waiting = [
    mailbox(1, "Anna"),
    mailbox(2, "Ben", { ...failing("retrying"), next_sync_at: soon }),
    mailbox(3, "Clara", failing("needs_attention")),
    mailbox(4, "Dora"),
  ];
  const trying = (progress?: { archived: number; found: number }) => [
    mailbox(1, "Anna"),
    mailbox(2, "Ben", attempt("retrying", progress)),
    mailbox(3, "Clara", attempt("needs_attention", progress)),
    mailbox(4, "Dora"),
  ];
  let sources = trying();
  const count = await answerWith(page, () => sources);
  const row = (name: string) =>
    list(page).getByRole("listitem").filter({ hasText: name });
  const heights = () =>
    list(page)
      .getByRole("listitem")
      .evaluateAll((rows) =>
        rows.map((row) => row.getBoundingClientRect().height),
      );

  await test.step("also to someone who comes during the attempt", async () => {
    await page.goto(`${server.origin}/sources`);
    await expect(names(page)).toHaveText(["Clara", "Ben", "Anna", "Dora"]);
    await expect(row("Ben")).toContainText(
      "Syncing Checking for new messages. Last attempt: Server not reachable.",
    );
    await expect(row("Clara")).toContainText("Last attempt: Sign-in rejected.");
  });

  for (const width of [1280, 800, 360]) {
    await test.step(`at ${width} px`, async () => {
      await page.setViewportSize({ width, height: 800 });
      sources = trying();
      await comeBack(page, count);
      await expect(row("Ben")).toContainText("Checking for new messages");
      const before = await heights();
      sources = trying({ archived: 1204, found: 14500 });
      await comeBack(page, count);
      await expect(row("Ben")).toContainText(
        "Syncing Archived 1,204 of 14,500 found. Last attempt: Server not reachable.",
      );
      expect(await heights()).toEqual(before);
      sources = waiting;
      await comeBack(page, count);
      await expect(row("Ben")).toContainText(
        "Retrying Server not reachable. Next attempt",
      );
      await expect(row("Clara")).toContainText("Needs attention");
      expect(await heights()).toEqual(before);
    });
  }

  await expect(page.getByRole("main").getByRole("status").first()).toHaveText(
    "",
  );
});

test("problems show whatever a mailbox does, and only a paused one waits below", async ({
  page,
}) => {
  const server = await startEmpty(page);
  const problems = { ...NO_PROBLEMS, unavailable_folders: 1, not_archived: 2 };
  await answerWith(page, () => [
    mailbox(1, "Anna"),
    mailbox(2, "Ben", { state: "limit_reached", problems }),
    mailbox(3, "Clara", { state: "paused", problems }),
    mailbox(4, "Dora", {
      state: "syncing",
      progress: { archived: 3, found: 12 },
      problems,
    }),
    mailbox(5, "Emil", { problems }),
    mailbox(6, "Frida", { state: "paused" }),
  ]);
  await page.goto(`${server.origin}/sources`);
  await expect(names(page)).toHaveText([
    "Ben",
    "Dora",
    "Emil",
    "Anna",
    "Clara",
    "Frida",
  ]);
  for (const name of ["Ben", "Clara", "Dora", "Emil"]) {
    await expect(
      list(page)
        .getByRole("listitem")
        .filter({ hasText: name })
        .getByRole("definition")
        .last(),
    ).toHaveText("1 folder unavailable, 2 messages not archived");
  }
  await expect(list(page).getByText("Problems", { exact: true })).toHaveCount(
    4,
  );
});

test("a list whose network comes back during a reload doesn't fail", async ({
  page,
}) => {
  const server = await startEmpty(page);
  const count = await answerWith(page, () => [mailbox(1, "Anna")]);
  await page.goto(`${server.origin}/sources`);
  await expect(names(page)).toHaveText(["Anna"]);

  // This reload began without a network, and finds that out too late.
  let giveUp = () => {};
  const given = new Promise<void>((resolve) => (giveUp = resolve));
  let stuck = 0;
  await page.route(
    "**/api/sources",
    async (route) => {
      stuck += 1;
      await given;
      await route.abort();
    },
    { times: 1 },
  );
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await expect.poll(() => stuck).toBe(1);
  const before = count.reads;
  await page.evaluate(() => window.dispatchEvent(new Event("online")));
  await expect.poll(() => count.reads).toBe(before + 1);
  giveUp();
  await page.evaluate(() => fetch("/api/session"));
  await expect(names(page)).toHaveText(["Anna"]);
  await expect(page.getByText(FAILED_LOAD)).toHaveCount(0);
});

test("a long list has a filter and counts, which a reload keeps", async ({
  page,
}) => {
  const server = await startEmpty(page);
  const steady = Array.from({ length: 8 }, (_, index) =>
    mailbox(index + 1, `Mailbox ${index + 1}`),
  );
  const last = mailbox(9, "Zoe", failing("needs_attention"));
  let sources = [...steady, last];
  const count = await answerWith(page, () => sources);
  const main = page.getByRole("main");
  const status = main.getByRole("status").first();
  const field = page.getByLabel("Filter by name, user name, or server", {
    exact: true,
  });

  await test.step("nine sources need none", async () => {
    await page.goto(`${server.origin}/sources`);
    await expect(names(page)).toHaveCount(9);
    await expect(names(page).first()).toHaveText("Zoe");
    await expect(field).toHaveCount(0);
    await expect(main).not.toContainText("needs attention, ");
  });

  await test.step("from ten on, the counts say what to look for", async () => {
    sources = [...steady, mailbox(10, "Yann", failing("retrying")), last];
    await page.reload();
    await expect(field).toBeVisible();
    await expect(names(page).first()).toHaveText("Zoe");
    await expect(names(page).nth(1)).toHaveText("Yann");
    await expect(
      main.getByText("1 needs attention, 1 retrying, 8 others"),
    ).toBeVisible();
    // Nothing changed yet, so nothing is said.
    await expect(status).toHaveText("");
  });

  await test.step("it finds a source by its user name", async () => {
    await field.fill(" USER9@ ");
    await expect(names(page)).toHaveText(["Zoe"]);
    await expect(main.getByText("1 of 10 sources").last()).toBeVisible();
    await expect(status).toHaveText("1 of 10 sources");
  });

  await test.step("a reload keeps the filter, its focus, and its caret", async () => {
    await field.press("ArrowLeft");
    await field.press("ArrowLeft");
    const caret = () =>
      field.evaluate((input: HTMLInputElement) => input.selectionStart);
    const before = await caret();
    // One source fewer than a list needs to get a filter.
    sources = [...steady, { ...last, name: "Zoe Berg" }];
    await comeBack(page, count);
    await expect(names(page)).toHaveText(["Zoe Berg"]);
    await expect(main.getByText("1 of 9 sources")).toBeVisible();
    await expect(field).toBeFocused();
    await expect(field).toHaveValue(" USER9@ ");
    expect(await caret()).toBe(before);
    // Someone is using the filter, so it stays without its text too.
    await field.fill("");
    await expect(names(page)).toHaveCount(9);
    await expect(field).toBeFocused();
    await field.fill(" USER9@ ");
  });

  await test.step("a reload that fails keeps the filter too", async () => {
    await page.route("**/api/sources", (route) => route.abort());
    await page.evaluate(() =>
      document.dispatchEvent(new Event("visibilitychange")),
    );
    await expect(page.getByText(FAILED_LOAD)).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Sources", level: 1 }),
    ).toBeFocused();
    await page.unroute("**/api/sources");
    sources = [...steady, mailbox(10, "Yann"), last];
    await answerWith(page, () => sources);
    await page.getByRole("button", { name: "Try again" }).click();
    await expect(names(page)).toHaveText(["Zoe"]);
    await expect(
      page.getByRole("heading", { name: "Sources", level: 1 }),
    ).toBeFocused();
    await expect(field).toHaveValue(" USER9@ ");
  });

  await test.step("Back from a source brings the filter back, a new visit doesn't", async () => {
    const heading = page.getByRole("heading", { name: "Sources", level: 1 });
    await names(page).click();
    await expect(page).toHaveURL(/\/sources\/9$/);
    await expect(heading).toHaveCount(0);
    // Too short a list for a filter, but one is set.
    sources = [...steady, last];
    await page.goBack();
    await expect(field).toHaveValue(" USER9@ ");
    await expect(names(page)).toHaveText(["Zoe"]);
    await expect(main.getByText("1 of 9 sources")).toBeVisible();

    sources = [...steady, mailbox(10, "Yann"), last];
    await names(page).click();
    await expect(heading).toHaveCount(0);
    await main.getByRole("link", { name: "Sources", exact: true }).click();
    await expect(names(page)).toHaveCount(10);
    await expect(field).toHaveValue("");
  });

  await test.step("no match says so, and Clear filter goes back to the field", async () => {
    await field.fill("nobody");
    await expect(list(page)).toHaveCount(0);
    await expect(main.getByText("No source matches.").last()).toBeVisible();
    await expect(status).toHaveText("No source matches.");
    await page.setViewportSize({ width: 360, height: 800 });
    await expectNoSidewaysScroll(page, "a filter that finds nothing");
    await page.getByRole("button", { name: "Clear filter" }).click();
    await expect(field).toHaveValue("");
    await expect(field).toBeFocused();
    await expect(names(page)).toHaveCount(10);
    await expect(status).toHaveText("10 sources");
    await expectNoSidewaysScroll(page, "a long sources list");
  });
});
