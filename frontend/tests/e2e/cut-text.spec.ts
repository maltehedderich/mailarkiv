import { expect, test, type Locator, type Page } from "@playwright/test";

import { EMAIL, expectNoSidewaysScroll, PASSWORD, signIn } from "./support/app";
import { startServer, type TestServer } from "./support/server";
import { addMailServer } from "./support/smtp";

// A name cut in its middle is still on the page once and whole: in the name
// of the link it stands in, for the browser's own search, and when copied.
// Every name here breaks inside a word, where a space or a line break would
// show: 12 characters from its end, and at the "…".

/** Shows whole at 1280 px. */
const SHORT = "Quarterly report for accounting";
/** Too long at any width here. */
const LONG =
  "Quarterly report for accounting, controlling, and the tax office of the Berlin branch, final version";
/** An override that shows, and one in the part that is cut. */
const CODES =
  "Rechnung\u202Efdp.exe with a long tail for the auditors, and\u202E one more override before the ending";
const CODES_SHOWN = CODES.replaceAll("\u202E", "U+202E");

let server: TestServer;

test.beforeEach(async ({ context, page }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  server = await startServer({ smtp: true });
  await server.createAccount(EMAIL, PASSWORD);
  await signIn(page, server);
  for (const name of [SHORT, LONG, CODES]) {
    await addMailServer(page, server, name);
  }
});

test.afterEach(async () => {
  await server.stop();
});

/** A row's link, found by its text, so its name can be checked. */
function sourceLink(page: Page, text: string | RegExp): Locator {
  return page
    .getByRole("list", { name: "Sources" })
    .getByRole("link")
    .filter({ hasText: text });
}

/** The characters that take up room on screen, with the "…" where it shows. */
function shownText(link: Locator): Promise<string> {
  return link.evaluate((element) => {
    let shown = "";
    const walker = document.createTreeWalker(element);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      if (node instanceof Element) {
        const { content } = getComputedStyle(node, "::before");
        if (content === '"…"') shown += "…";
        continue;
      }
      const text = node.textContent ?? "";
      for (let index = 0; index < text.length; index++) {
        const range = document.createRange();
        range.setStart(node, index);
        range.setEnd(node, index + 1);
        if (range.getBoundingClientRect().width > 0) shown += text[index];
      }
    }
    return shown;
  });
}

/** The width of each match the browser's own search finds on the page. */
function find(page: Page, words: string): Promise<number[]> {
  return page.evaluate((words) => {
    const search = window as unknown as { find(words: string): boolean };
    const widths: number[] = [];
    getSelection()?.removeAllRanges();
    // It stops at the end of the page. The limit is for one that doesn't.
    while (widths.length < 10 && search.find(words)) {
      const match = getSelection()!.getRangeAt(0);
      widths.push(match.getBoundingClientRect().width);
    }
    getSelection()?.removeAllRanges();
    return widths;
  }, words);
}

async function copied(page: Page, link: Locator): Promise<string> {
  await page.evaluate(() => navigator.clipboard.writeText("nothing copied"));
  await link.evaluate((element) => getSelection()?.selectAllChildren(element));
  await page.keyboard.press("ControlOrMeta+C");
  await page.evaluate(() => getSelection()?.removeAllRanges());
  return page.evaluate(() => navigator.clipboard.readText());
}

for (const width of [1280, 360]) {
  test(`a cut name is read, found, and copied whole at ${width} px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(`${server.origin}/sources`);
    const short = sourceLink(page, /for accounting$/);
    const long = sourceLink(page, "tax office");
    const codes = sourceLink(page, "Rechnung");

    // Cut on screen, with the ending in view.
    await expect
      .poll(() => shownText(long))
      .toMatch(/^Quarterly report.*…inal version$/);
    expect(await shownText(long)).not.toContain("tax office");
    await expect
      .poll(() => shownText(codes))
      .toMatch(/^RechnungU\+202Efdp\.exe.*…e the ending$/);
    expect(await shownText(short)).toBe(SHORT);
    await expectNoSidewaysScroll(page, "Sources with cut names");

    for (const [link, name] of [
      [short, SHORT],
      [long, LONG],
      [codes, CODES_SHOWN],
    ] as const) {
      await expect(link).toHaveAccessibleName(name);
      expect(await copied(page, link)).toBe(name);
    }
    expect(await page.getByRole("main").textContent()).not.toContain("\u202E");

    // Once each: hidden words, words the cut runs through, and the whole name.
    expect(await find(page, "tax office")).toHaveLength(1);
    expect(await find(page, "override before")).toHaveLength(1);
    expect(await find(page, "andU+202E one")).toHaveLength(1);
    for (const words of ["final version", LONG]) {
      const matches = await find(page, words);
      expect(matches, words).toHaveLength(1);
      expect(matches[0], `${words} is highlighted`).toBeGreaterThan(0);
    }
    // In both names, whole in one and partly cut in the other.
    expect(await find(page, "for accounting")).toHaveLength(2);
  });
}

test("a right-to-left name that fits keeps its reading order", async ({
  page,
}) => {
  const name = "חשבונית לחודש נובמבר 2026 - סופי.eml";
  await addMailServer(page, server, name);
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`${server.origin}/sources`);
  const link = sourceLink(page, name);
  expect(await shownText(link)).toBe(name);

  // The extension ends the name, so it stands on the far left, after the last
  // word.
  const [firstWord, lastWord, extension] = await link.evaluate((element) => {
    const nodes: Text[] = [];
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) nodes.push(walker.currentNode as Text);
    return ["חשבונית", "סופי", "eml"].map((word) => {
      const node = nodes.find((text) => text.data.includes(word))!;
      const range = document.createRange();
      range.setStart(node, node.data.indexOf(word));
      range.setEnd(node, node.data.indexOf(word) + word.length);
      return range.getBoundingClientRect().left;
    });
  });
  expect(extension).toBeLessThan(lastWord);
  expect(lastWord).toBeLessThan(firstWord);
});
