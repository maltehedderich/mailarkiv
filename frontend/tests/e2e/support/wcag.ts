import AxeBuilder from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";

import { expectNoSidewaysScroll } from "./sources";

const WCAG_22_AA = [
  "wcag2a",
  "wcag2aa",
  "wcag21a",
  "wcag21aa",
  "wcag22a",
  "wcag22aa",
];

/**
 * The screen as it is now has no sideways scroll and meets WCAG 2.2 AA in the
 * light and the dark theme. The theme is one media query over the colour
 * tokens, so the page changes theme in place.
 */
export async function expectAccessible(
  page: Page,
  screen: string,
): Promise<void> {
  await expectNoSidewaysScroll(page, screen);
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    await expectNoAxeViolations(page, `${screen}, ${colorScheme} theme`);
  }
}

async function expectNoAxeViolations(page: Page, screen: string) {
  // A toast fades in and the drawer slides in. Mid-way, colours are lighter
  // than they rest at, so measure once they've arrived. A cancelled animation
  // belongs to an element that has gone, so it has nothing to wait for.
  await page.evaluate(() =>
    Promise.allSettled(
      document.getAnimations().map((animation) => animation.finished),
    ),
  );
  // The only frame is the message preview. It holds the sender's HTML, which
  // isn't the interface's to fix, and its sandbox stops axe's timers, so a
  // run inside it never ends. Legacy mode is the one that passes iframes:
  // false to axe, which then checks the frame element but not its contents.
  // options replaces what withTags set, so it comes first.
  const { violations } = await new AxeBuilder({ page })
    .options({ iframes: false })
    .withTags(WCAG_22_AA)
    .setLegacyMode()
    .analyze();
  expect(
    violations.map(({ id, nodes }) => ({
      id,
      targets: nodes.map((node) => node.target.join(" ")),
    })),
    screen,
  ).toEqual([]);
}
