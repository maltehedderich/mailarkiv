import { tick } from "svelte";

/**
 * Moves focus to `heading` after the DOM settles when focus fell to
 * `document.body` (for example when Try again disappeared after recovery).
 */
export async function focusRecoveredHeading(
  heading: HTMLElement | undefined,
): Promise<void> {
  await tick();
  if (document.activeElement === document.body) heading?.focus();
}

/**
 * Watches a page's loaded state and focuses its heading when it transitions
 * from failed (`false`) to loaded (`true`), replacing the removed Try again
 * button. Call during component initialization.
 */
export function focusHeadingOnRecovery(
  loaded: () => boolean,
  heading: () => HTMLElement | undefined,
): void {
  let wasLoaded: boolean | null = null;
  $effect(() => {
    const now = loaded();
    if (wasLoaded === false && now) {
      if (document.activeElement === document.body) heading()?.focus();
    }
    wasLoaded = now;
  });
}
