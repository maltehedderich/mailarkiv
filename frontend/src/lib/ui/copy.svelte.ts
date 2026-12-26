import { tick } from "svelte";

/** How long the result of a copy stays. The clipboard can change after that. */
const COPIED_MS = 2000;

/**
 * Copies a value shown in an element, and what to say about it. When the
 * browser refuses, the shown value is selected, so the person can copy it.
 */
export class CopyState {
  result: "copied" | "failed" | null = $state(null);
  /** The next step after a failure, which depends on the device. */
  byHand = $state("");
  #shown: () => HTMLElement | undefined;
  #timer: ReturnType<typeof setTimeout> | undefined;

  constructor(shown: () => HTMLElement | undefined) {
    this.#shown = shown;
    $effect(() => () => clearTimeout(this.#timer));
  }

  async copy(value: string): Promise<void> {
    clearTimeout(this.#timer);
    // Clear first, so the same line is announced again after a second try.
    this.result = null;
    await tick();
    try {
      await navigator.clipboard.writeText(value);
    } catch {
      this.#select();
      this.byHand = matchMedia("(pointer: coarse)").matches
        ? "Touch and hold it, then choose Copy."
        : `It's selected, so press ${/Mac|iPhone|iPad/.test(navigator.userAgent) ? "⌘C" : "Ctrl+C"}.`;
      this.result = "failed";
      return;
    }
    this.result = "copied";
    this.#timer = setTimeout(() => (this.result = null), COPIED_MS);
  }

  #select(): void {
    const shown = this.#shown();
    if (shown !== undefined) getSelection()?.selectAllChildren(shown);
  }
}
