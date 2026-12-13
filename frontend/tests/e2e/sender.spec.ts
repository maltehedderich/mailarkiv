import { expect, test, type Locator, type Page } from "@playwright/test";

import { startServer, type TestServer } from "./support/server";

// A sender shares one line between its name and its address. The name gives
// way first, and the address keeps all but 4em of the line, so a long name
// can't push the domain out of view. A cut never shows part of a "…": the
// local part shows with room for one or goes, and a domain cut at its front
// starts with one.

const EMAIL = "admin@example.test";
const PASSWORD = "correct horse battery";

const SENDERS = {
  longName: {
    from: `"Dr. Maximiliane Alexandra von Hohenzollern-Sigmaringen, Leiterin Konzernfinanzen und Treasury" <m.hohenzollern@finanz.example-holding.de>`,
    subject: "Freigabe Zahlungslauf KW 48",
  },
  longDomain: {
    from: "very.long.local.part.with.many.dots.for.testing.purposes@mail.subdomain.very-long-company-domain-name.example.com",
    subject: "Address without a name",
  },
  nameIsAddress: {
    from: `"ceo@example.com" <x@attacker.example>`,
    subject: "Dringend: Überweisung heute noch freigeben",
  },
};

let server: TestServer;

test.beforeEach(async ({ page }) => {
  server = await startServer();
  await server.createAccount(EMAIL, PASSWORD);
  await page.setViewportSize({ width: 1440, height: 900 });
});

test.afterEach(async () => {
  await server.stop();
});

async function signIn(page: Page) {
  await page.goto(server.origin);
  await page.getByLabel("Email address").fill(EMAIL);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Messages" })).toBeVisible();
}

/** Imports every sender's message and waits until processing has read them. */
async function importSenders(page: Page) {
  for (const [name, { from, subject }] of Object.entries(SENDERS)) {
    const response = await page.request.post(`${server.origin}/api/imports`, {
      headers: { "MailArkiv-File-Name": `${name}.eml` },
      data: Buffer.from(
        `From: ${from}\r\nSubject: ${subject}\r\n\r\nHello.\r\n`,
      ),
    });
    expect(response.status()).toBe(201);
  }
  // A row names its message by the subject once processing has read it.
  await expect(async () => {
    await page.reload();
    for (const { subject } of Object.values(SENDERS)) {
      await expect(rowOf(page, subject)).toHaveCount(1, { timeout: 1_000 });
    }
  }).toPass({ timeout: 30_000 });
}

function rowOf(page: Page, subject: string): Locator {
  return page
    .getByRole("list", { name: "Messages" })
    .getByRole("listitem")
    .filter({ has: page.getByRole("link", { name: `Open ${subject}` }) });
}

/** Where a row's sender cell, its parts, and the address's halves sit. */
function measure(row: Locator) {
  return row.evaluate((item) => {
    const box = (element: Element | Range) => {
      const { left, right, top, width } = element.getBoundingClientRect();
      return { left, right, top, width };
    };
    const cell = item.querySelector(".sender") as HTMLElement;
    const name = cell.querySelector(".name");
    const address = cell.querySelector(".address") as HTMLElement;
    const start = address.querySelector(".start") as HTMLElement;
    const end = address.querySelector(".end") as HTMLElement;
    const ending = end.firstElementChild as HTMLElement;

    // The address's last character, wherever the cut left it.
    const walker = document.createTreeWalker(ending, NodeFilter.SHOW_TEXT);
    let lastText: Text | null = null;
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      if ((node as Text).length > 0) lastText = node as Text;
    }
    const last = document.createRange();
    last.setStart(lastText!, lastText!.length - 1);
    last.setEnd(lastText!, lastText!.length);

    // A start with no room moves off the address's one visible line.
    const startShown = box(start).top === box(end).top;
    return {
      em: parseFloat(getComputedStyle(cell).fontSize),
      cell: box(cell),
      name: name === null ? null : box(name),
      start: box(start),
      startShown,
      startCut: !startShown || start.scrollWidth > start.clientWidth,
      // The ending overflows at its front, which scrollWidth doesn't count.
      endCut: box(ending).width > box(end).width + 0.5,
      // The browser draws the "…" where a cut ending starts.
      endMarked: getComputedStyle(end).textOverflow === "ellipsis",
      last: box(last),
    };
  });
}

test("a long name gives way to the address, down to 4em", async ({ page }) => {
  await signIn(page);
  await importSenders(page);

  await test.step("a long name", async () => {
    const shown = await measure(rowOf(page, SENDERS.longName.subject));
    expect(shown.name).not.toBeNull();
    const name = shown.name!;
    expect(name.width).toBeGreaterThanOrEqual(4 * shown.em - 0.5);
    // The address shows whole, or the name has given all it can.
    if (shown.startCut || shown.endCut) {
      expect(name.width).toBeLessThanOrEqual(4 * shown.em + 0.5);
    }
    // A local part that shows cut has room for a character and a whole "…".
    if (shown.startShown && shown.startCut) {
      expect(shown.start.width).toBeGreaterThanOrEqual(2 * shown.em - 0.5);
    }
    expect(shown.last.width).toBeGreaterThan(0);
    expect(shown.last.right).toBeLessThanOrEqual(shown.cell.right + 0.5);
  });

  await test.step('a domain too long for its cell starts with a "…"', async () => {
    const shown = await measure(rowOf(page, SENDERS.longDomain.subject));
    expect(shown.name).toBeNull();
    expect(shown.endCut).toBe(true);
    // The local part gave the domain all its room, and the domain's cut front
    // is marked.
    expect(shown.startShown).toBe(false);
    expect(shown.endMarked).toBe(true);
    expect(shown.last.right).toBeLessThanOrEqual(shown.cell.right + 0.5);
  });

  await test.step("a name that looks like an address leaves the real domain whole", async () => {
    const row = rowOf(page, SENDERS.nameIsAddress.subject);
    await expect(row).toContainText("ceo@example.com");
    await expect(row).toContainText("x@attacker.example");
    const shown = await measure(row);
    expect(shown.startCut).toBe(false);
    expect(shown.endCut).toBe(false);
    expect(shown.last.right).toBeLessThanOrEqual(shown.cell.right + 0.5);
  });

  // A screen reader hears who sent a message as one line, with the name and
  // the address set apart. It used to hear "ceo@example.com x
  // @attacker.example", with no boundary after the name and a break inside
  // the address.
  await test.step("a screen reader hears a sender as one line", async () => {
    await expect(rowOf(page, SENDERS.nameIsAddress.subject))
      .toMatchAriaSnapshot(`
      - listitem:
        - text: From ceo@example.com, x@attacker.example
    `);
    await expect(rowOf(page, SENDERS.longDomain.subject)).toMatchAriaSnapshot(`
      - listitem:
        - text: From ${SENDERS.longDomain.from}
    `);
  });
});
