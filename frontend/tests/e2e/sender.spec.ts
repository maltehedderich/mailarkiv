import { createHash } from "node:crypto";
import { rm } from "node:fs/promises";
import { join } from "node:path";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { startServer, type TestServer } from "./support/server";
import { messageSheet } from "./support/view";
import { expectAccessible } from "./support/wcag";

// Above 1040 px, senders split into From and Address columns; a lone address
// spans both. At 1040 px and below and in the export toast, name and address
// share one line evenly, with the shorter part giving its spare room to the
// other. Hovering a sender shows its full name and address and clicking still
// opens the message. Cut addresses leave no gap between "…" and "@", and cut
// names drop any trailing space before "…".

const EMAIL = "admin@example.test";
const PASSWORD = "correct horse battery";

const SENDERS = {
  hideMyEmail: {
    from: "Example Shop <noreply_at_shop_example_com_k9m2p7x4q1@icloud.com>",
    subject: "Your order has shipped",
  },
  spaceName: {
    // At 1041 px wide, "Example Bill " fits with "…" while "Example Bill W"
    // doesn't, which used to leave a trailing space before "…".
    from: "Example Bill Workshop <news_digest_weekly@updates.example.org>, team@example.org, editor@example.org",
    subject: "Weekly summary",
  },
  shortBoth: {
    from: "Anna Berg <notifications@github.com>",
    subject: "Run failed",
  },
  longNameShortAddress: {
    from: `"${"Langername".repeat(50)}" <lang@example.com>`,
    subject: "Five hundred characters",
  },
  bothLong: {
    from: `"Dr. Maximiliane Alexandra von Hohenzollern-Sigmaringen, Leiterin Konzernfinanzen und Treasury" <noreply_at_treasury_holding_example_com_token99@finanz.example-holding.de>`,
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

const rawMessage = (from: string, subject: string) =>
  Buffer.from(`From: ${from}\r\nSubject: ${subject}\r\n\r\nHello.\r\n`);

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
      data: rawMessage(from, subject),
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

/** Measures a sender container's parts, cuts, ellipsis gaps, and trailing spaces. */
function measureSender(container: Locator) {
  return container.evaluate((root) => {
    const box = (element: Element | Range) => {
      const { left, right, top, width } = element.getBoundingClientRect();
      return { left, right, top, width };
    };
    const visibleText = (element: Element) => {
      let text = "";
      const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        const parent = node.parentElement;
        if (parent?.closest(".rest, .hidden")) continue;
        text += node.textContent ?? "";
      }
      return text;
    };

    const name = root.querySelector(".name");
    const tail = root.querySelector(".tail");
    const address = root.querySelector(".address") as HTMLElement;
    const more = root.querySelector(".more");
    const addrBdi = address.querySelector("bdi") as HTMLElement;
    const addrStart = address.querySelector(".start") as HTMLElement;
    const addrEnd = address.querySelector(".end") as HTMLElement;
    const addrEllipsis = addrBdi.querySelector(".ellipsis");
    const nameBdi = name?.querySelector("bdi") ?? null;
    const nameStart = name?.querySelector(".start") ?? null;
    const nameEllipsis = nameBdi?.querySelector(".ellipsis") ?? null;

    // The address's last visible character, wherever the cut left it.
    const ending = addrEnd.firstElementChild as HTMLElement;
    const walker = document.createTreeWalker(ending, NodeFilter.SHOW_TEXT);
    let lastText: Text | null = null;
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      if (node.parentElement?.closest(".rest")) continue;
      if ((node as Text).length > 0) lastText = node as Text;
    }
    const last = document.createRange();
    last.setStart(lastText!, lastText!.length - 1);
    last.setEnd(lastText!, lastText!.length);

    const startHidden = addrStart.classList.contains("hidden");
    const endCut = addrEnd.querySelector(".rest") !== null;
    const startCut = startHidden || addrStart.querySelector(".rest") !== null;
    const nameCut = nameStart?.querySelector(".rest") !== null;

    return {
      root: box(root),
      name: name === null ? null : box(name),
      nameVisible: nameStart === null ? null : visibleText(nameStart),
      nameCut,
      nameHasEllipsis: nameEllipsis !== null,
      tail: tail === null ? null : box(tail),
      address: box(address),
      more: more === null ? null : box(more),
      start: box(addrStart),
      end: box(addrEnd),
      ellipsis: addrEllipsis === null ? null : box(addrEllipsis),
      startHidden,
      startCut,
      endCut,
      endVisible: visibleText(addrEnd),
      last: box(last),
    };
  });
}

test("senders split into From and Address above 1040 px, share one line below, and cut cleanly", async ({
  page,
}) => {
  await signIn(page);
  await importSenders(page);

  await test.step("wide layout aligns From, Address, Subject, and skeleton columns", async () => {
    await page.setViewportSize({ width: 1280, height: 800 });

    const heads = await page.evaluate(() => {
      const find = (text: string) => {
        const el = [...document.querySelectorAll(".heads .name")].find(
          (node) => node.textContent === text,
        )!;
        return el.getBoundingClientRect().left;
      };
      return {
        from: find("From"),
        address: find("Address"),
        subject: find("Subject"),
      };
    });

    // Every name and lone address starts on the From edge; every separate
    // address starts on the Address edge.
    const hme = await measureSender(
      rowOf(page, SENDERS.hideMyEmail.subject).locator(".sender").first(),
    );
    const short = await measureSender(
      rowOf(page, SENDERS.shortBoth.subject).locator(".sender").first(),
    );
    const alone = await measureSender(
      rowOf(page, SENDERS.longDomain.subject).locator(".sender").first(),
    );
    expect(hme.name!.left).toBeCloseTo(heads.from, 0);
    expect(short.name!.left).toBeCloseTo(heads.from, 0);
    expect(alone.address.left).toBeCloseTo(heads.from, 0);
    expect(hme.address.left).toBeCloseTo(heads.address, 0);
    expect(short.address.left).toBeCloseTo(heads.address, 0);

    // Hide My Email leaves a fitting name whole and has zero gap between "…"
    // and "@".
    expect(hme.nameCut).toBe(false);
    expect(hme.nameVisible).toBe("Example Shop");
    expect(hme.startCut).toBe(true);
    expect(hme.startHidden).toBe(false);
    expect(hme.endCut).toBe(false);
    expect(hme.ellipsis).not.toBeNull();
    expect(Math.abs(hme.ellipsis!.left - hme.start.right)).toBeLessThan(0.5);
    expect(Math.abs(hme.end.left - hme.ellipsis!.right)).toBeLessThan(0.5);

    // A lone address spans both columns and front-cuts its domain behind "…".
    expect(alone.name).toBeNull();
    expect(alone.startHidden).toBe(true);
    expect(alone.endCut).toBe(true);
    expect(alone.ellipsis).not.toBeNull();
    expect(alone.ellipsis!.left).toBeCloseTo(heads.from, 0);
    expect(alone.last.right).toBeLessThanOrEqual(alone.root.right + 0.5);

    // A 500-character name never hides the domain, and a further-address count
    // stays whole in the Address column.
    const longName = await measureSender(
      rowOf(page, SENDERS.longNameShortAddress.subject)
        .locator(".sender")
        .first(),
    );
    expect(longName.nameCut).toBe(true);
    expect(longName.endCut).toBe(false);
    expect(longName.endVisible).toBe("@example.com");

    const more = await measureSender(
      rowOf(page, SENDERS.spaceName.subject).locator(".sender").first(),
    );
    expect(more.more).not.toBeNull();
    expect(more.more!.right).toBeLessThanOrEqual(more.tail!.right + 0.5);

    // Skeleton rows line up with From, Address, and Subject when loading.
    let release!: () => void;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route(
      "**/api/messages*",
      async (route) => {
        await held;
        await route.continue();
      },
      { times: 1 },
    );
    const reload = page.reload();
    await expect(page.locator(".skeleton li").first()).toBeVisible();
    const bones = await page.evaluate(() => {
      const li = document.querySelector(".skeleton li")!;
      return {
        from: li.querySelector(".bone.sender")!.getBoundingClientRect().left,
        address: li.querySelector(".bone.address")!.getBoundingClientRect()
          .left,
        subject: li.querySelector(".bone.subject")!.getBoundingClientRect()
          .left,
      };
    });
    expect(bones.from).toBeCloseTo(heads.from, 0);
    expect(bones.address).toBeCloseTo(heads.address, 0);
    expect(bones.subject).toBeCloseTo(heads.subject, 0);
    release();
    await reload;
    await expect(rowOf(page, SENDERS.hideMyEmail.subject)).toBeVisible();
  });

  await test.step("cut names drop any trailing space before the ellipsis", async () => {
    await page.setViewportSize({ width: 1041, height: 800 });
    const cell = rowOf(page, SENDERS.spaceName.subject)
      .locator(".sender")
      .first();
    await expect
      .poll(async () => {
        const cut = await measureSender(cell);
        return { cut: cut.nameCut, visible: cut.nameVisible };
      })
      .toEqual({ cut: true, visible: "Example Bill" });
    await expectAccessible(page, "Messages at 1041 px");
  });

  await test.step("hovering a sender shows its full name and address, clicking opens the message, and screen readers hear it once", async () => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const hmeRow = rowOf(page, SENDERS.hideMyEmail.subject);
    const senderLink = hmeRow.locator("a.sender");
    await expect(senderLink).toHaveAttribute(
      "title",
      "Example Shop\nnoreply_at_shop_example_com_k9m2p7x4q1@icloud.com",
    );
    await expect(
      rowOf(page, SENDERS.longDomain.subject).locator("a.sender"),
    ).toHaveAttribute("title", SENDERS.longDomain.from);

    // Clicking the sender opens the message sheet.
    await senderLink.click();
    await expect(
      messageSheet(page).getByRole("heading", {
        name: SENDERS.hideMyEmail.subject,
      }),
    ).toBeVisible();
    await messageSheet(page).getByRole("button", { name: "Close" }).click();
    await expect(messageSheet(page)).toBeHidden();

    // Screen readers still hear each sender once as one line.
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

  await test.step("at 1040 px and 360 px, name and address share one line evenly", async () => {
    for (const viewport of [
      { width: 1040, height: 820 },
      { width: 360, height: 820 },
    ]) {
      await page.setViewportSize(viewport);
      // Wait for ResizeObserver to refit after the viewport change.
      const bothCell = rowOf(page, SENDERS.bothLong.subject)
        .locator(".sender")
        .first();
      await expect
        .poll(async () => {
          const both = await measureSender(bothCell);
          return (
            both.nameCut &&
            (both.startCut || both.endCut) &&
            Math.abs(both.name!.width - both.tail!.width) < 2
          );
        })
        .toBe(true);

      // Both fit -> both whole.
      const short = await measureSender(
        rowOf(page, SENDERS.shortBoth.subject).locator(".sender").first(),
      );
      expect(short.nameCut).toBe(false);
      expect(short.startCut).toBe(false);
      expect(short.endCut).toBe(false);

      // Short name + long Hide My Email address -> name stays whole, address
      // takes the rest with zero gap before "@".
      const hme = await measureSender(
        rowOf(page, SENDERS.hideMyEmail.subject).locator(".sender").first(),
      );
      expect(hme.nameCut).toBe(false);
      expect(hme.nameVisible).toBe("Example Shop");
      if (hme.startCut && !hme.startHidden) {
        expect(Math.abs(hme.ellipsis!.left - hme.start.right)).toBeLessThan(
          0.5,
        );
        expect(Math.abs(hme.end.left - hme.ellipsis!.right)).toBeLessThan(0.5);
      }

      // 500-char name + short address -> domain stays whole.
      const longName = await measureSender(
        rowOf(page, SENDERS.longNameShortAddress.subject)
          .locator(".sender")
          .first(),
      );
      expect(longName.nameCut).toBe(true);
      expect(longName.endCut).toBe(false);
      expect(longName.endVisible).toBe("@example.com");

      await expectAccessible(page, `Messages at ${viewport.width} px`);
    }
  });

  await test.step("export toast failed messages share one line evenly too", async () => {
    await page.setViewportSize({ width: 1280, height: 800 });
    for (const sender of [SENDERS.hideMyEmail, SENDERS.bothLong]) {
      const hash = createHash("sha256")
        .update(rawMessage(sender.from, sender.subject))
        .digest("hex");
      await rm(
        join(server.dataDir, "blobs", hash.slice(0, 2), hash.slice(2, 4), hash),
      );
    }
    await page.getByRole("checkbox", { name: "Select this page" }).check();
    await page.getByRole("button", { name: "Export", exact: true }).click();
    const failed = page
      .getByRole("list", { name: "Messages not exported" })
      .getByRole("listitem");
    await expect(failed).toHaveCount(2);

    const hmeItem = failed.filter({ hasText: SENDERS.hideMyEmail.subject });
    const hme = await measureSender(hmeItem.locator(".sender"));
    expect(hme.nameCut).toBe(false);
    expect(hme.nameVisible).toBe("Example Shop");
    expect(hme.startCut).toBe(true);
    expect(Math.abs(hme.ellipsis!.left - hme.start.right)).toBeLessThan(0.5);
    expect(Math.abs(hme.end.left - hme.ellipsis!.right)).toBeLessThan(0.5);

    const bothItem = failed.filter({ hasText: SENDERS.bothLong.subject });
    const both = await measureSender(bothItem.locator(".sender"));
    expect(both.nameCut).toBe(true);
    expect(both.startCut || both.endCut).toBe(true);
    expect(Math.abs(both.name!.width - both.tail!.width)).toBeLessThan(2);

    await expectAccessible(page, "Export failed toast");
  });
});
