<script module lang="ts">
  import type { TextMeasure, TextPart } from "#lib/format/untrusted.js";

  // One offscreen probe shared by every UntrustedText on the page so fitting
  // measures in the element's own font and clears its DOM text right away.
  let probe: HTMLSpanElement | null = null;

  function ensureProbe(): HTMLSpanElement {
    if (probe === null || !probe.isConnected) {
      probe = document.createElement("span");
      probe.setAttribute("aria-hidden", "true");
      probe.style.cssText =
        "position:fixed;top:-9999px;left:0;visibility:hidden;pointer-events:none;white-space:pre;contain:layout style";
      document.body.appendChild(probe);
    }
    return probe;
  }

  function renderIntoProbe(target: HTMLElement, list: TextPart[]) {
    target.textContent = "";
    for (const part of list) {
      if (part.kind === "text") {
        target.appendChild(document.createTextNode(part.text));
      } else {
        const badge = document.createElement("span");
        badge.textContent = part.text;
        // Mirrors the .code rule below so badges measure at their rendered width.
        badge.style.cssText =
          "line-height:var(--leading-label);margin:0 1px;padding:0 var(--space-2);font-family:var(--font-mono);font-size:var(--size-label);font-variant-ligatures:none;font-weight:var(--weight-regular)";
        target.appendChild(badge);
      }
    }
  }

  function createMeasurer(root: HTMLElement): {
    measure: TextMeasure;
    clear: () => void;
  } {
    const element = ensureProbe();
    const style = getComputedStyle(root);
    element.style.fontFamily = style.fontFamily;
    element.style.fontSize = style.fontSize;
    element.style.fontWeight = style.fontWeight;
    element.style.fontStyle = style.fontStyle;
    element.style.fontVariantNumeric = style.fontVariantNumeric;
    element.style.fontFeatureSettings = style.fontFeatureSettings;
    element.style.letterSpacing = style.letterSpacing;
    element.style.wordSpacing = style.wordSpacing;
    element.style.lineHeight = style.lineHeight;
    element.style.direction = style.direction;

    let cachedEllipsis: number | null = null;
    return {
      measure: {
        ellipsis() {
          if (cachedEllipsis === null) {
            element.textContent = "…";
            cachedEllipsis = element.getBoundingClientRect().width;
          }
          return cachedEllipsis;
        },
        width(list: TextPart[]) {
          if (list.length === 0) return 0;
          renderIntoProbe(element, list);
          return element.getBoundingClientRect().width;
        },
      },
      clear() {
        element.textContent = "";
      },
    };
  }
</script>

<script lang="ts">
  import {
    displayText,
    fitDisplayText,
    type DisplayText,
    type FittedText,
  } from "#lib/format/untrusted.js";

  // Text from outside is plain text, always. This component never uses
  // {@html}, and it adds no whitespace between parts, so the visible text is
  // the value with its codes in place.

  let {
    value,
    split,
    full = false,
  }: (
    | { value: string; split?: never }
    | {
        value?: never;
        /** Cut where the caller chose, such as an address before its @. */
        split: DisplayText;
      }
  ) & {
    /** Wrap the whole text instead of cutting its middle, as in the history. */
    full?: boolean;
  } = $props();

  const display = $derived(split ?? displayText(value ?? ""));
  const hasSplit = $derived(display.start.length > 0 && display.end.length > 0);

  let root = $state<HTMLElement>();
  let fitted = $state<FittedText | null>(null);

  $effect(() => {
    if (full || root === undefined) {
      fitted = null;
      return;
    }
    const element = root;
    const current = display;
    let lastWidth = -1;

    const refit = (force = false) => {
      const available = element.getBoundingClientRect().width;
      if (available <= 0) return;
      if (!force && Math.abs(available - lastWidth) < 0.25) return;
      lastWidth = available;
      const { measure, clear } = createMeasurer(element);
      try {
        fitted = fitDisplayText(current, available, measure);
      } finally {
        clear();
      }
    };

    refit(true);

    const observer = new ResizeObserver(() => refit());
    observer.observe(element);

    let active = true;
    const onFonts = () => {
      if (active) refit(true);
    };
    const fonts = document.fonts;
    void fonts?.ready.then(onFonts);
    fonts?.addEventListener("loadingdone", onFonts);

    return () => {
      active = false;
      observer.disconnect();
      fonts?.removeEventListener("loadingdone", onFonts);
    };
  });
</script>

{#snippet parts(
  list: TextPart[],
)}{#each list as part, index (index)}{#if part.kind === "code"}<span
        class="code"
      >
        {part.text}
      </span>{:else}{part.text}{/if}{/each}{/snippet}

{#if full}<bdi class="full">
    {@render parts(display.start)}{@render parts(display.end)}
  </bdi>{:else}<bdi
    bind:this={root}
    class="cut"
    class:split={hasSplit}
    class:fitted={fitted !== null}
  >
    {#if fitted !== null}<span
        class="sizer"
        style:width="{Math.ceil(fitted.naturalWidth)}px"
        aria-hidden="true"
      ></span><span class="line">
        {#if fitted.startHidden}<span class="start hidden">
            {@render parts(display.start)}
          </span>{:else}<span class="start">
            {@render parts(
              fitted.shownStart,
            )}{#if fitted.hiddenStart.length > 0}<span class="rest">
                {@render parts(fitted.hiddenStart)}
              </span>{/if}
          </span>{#if fitted.hiddenStart.length > 0}<span
              class="ellipsis"
              aria-hidden="true"

            ></span>{/if}{/if}{#if display.end.length > 0}{#if fitted.hiddenEnd.length > 0}<span
              class="ellipsis"
              aria-hidden="true"
            ></span>{/if}<span class="end">
            <span>
              {#if fitted.hiddenEnd.length > 0}<span class="rest">
                  {@render parts(fitted.hiddenEnd)}
                </span>{/if}{@render parts(fitted.shownEnd)}
            </span>
          </span>{/if}
      </span>{:else}<span class="line">
        <span class="start">
          {@render parts(display.start)}
        </span>{#if display.end.length > 0}<span class="end">
            <span>{@render parts(display.end)}</span>
          </span>{/if}
      </span>{/if}
  </bdi>{/if}

<style>
  /* An inline grid lets the invisible sizer keep the text's full max-content
     width after a cut, so a flex layout around it still knows how much room
     the text wants and expands it again when the window widens. */
  .cut {
    position: relative;
    display: inline-grid;
    grid-template-columns: minmax(0, auto);
    max-width: 100%;
    max-height: 1lh;
    min-width: 0;
    overflow: hidden;
    vertical-align: bottom;
    white-space: pre;
  }

  .sizer {
    grid-area: 1 / 1;
    max-width: 100%;
    height: 0;
    overflow: hidden;
    pointer-events: none;
  }

  /* Before measurement, CSS cuts the start first and hides it onto a second
     line when it has less than 2em, so there is no overflow before hydration.
     Spaces show as typed: a flex item drops a trailing space with nowrap, so
     "zum 1. Dezember.eml" lost the space before "Dezember.eml". */
  .line {
    grid-area: 1 / 1;
    display: flex;
    flex-flow: row-reverse wrap;
    align-content: flex-start;
    justify-content: flex-end;
    max-width: 100%;
    max-height: 1lh;
    min-width: 0;
    overflow: hidden;
  }

  .start {
    flex: 1 1 0;
    order: 1;
    max-width: max-content;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .split > .line > .start {
    flex-basis: 2em;
  }

  .end {
    flex: 0 1 auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .cut:not(.fitted):dir(ltr) > .line > .end {
    direction: rtl;
  }

  .cut:not(.fitted):dir(rtl) > .line > .end {
    direction: ltr;
  }

  .end > span {
    unicode-bidi: isolate;
  }

  .cut:not(.fitted):dir(ltr) > .line > .end > span {
    direction: ltr;
  }

  .cut:not(.fitted):dir(rtl) > .line > .end > span {
    direction: rtl;
  }

  /* Once fitted, only whole grapheme clusters and whole code badges sit on
     the line beside a CSS "…", so there is no gap between "…" and "@" and no
     trailing space before "…". The cut text stays in the DOM at zero size so
     screen readers and WCAG 2.5.3 label checks still see the whole text
     without a synthetic "…". */
  .fitted > .line {
    flex-flow: row nowrap;
    justify-content: flex-start;
  }

  .fitted > .line > .start,
  .fitted > .line > .end,
  .ellipsis {
    flex: none;
    order: 0;
    overflow: visible;
    text-overflow: clip;
  }

  .ellipsis {
    user-select: none;
  }

  .ellipsis::before {
    content: "…";
  }

  .rest,
  .start.hidden {
    font-size: 0;
    line-height: 0;
  }

  .rest .code,
  .start.hidden .code {
    margin: 0;
    padding: 0;
    background: transparent;
    font-size: 0;
    line-height: 0;
  }

  /* Spaces show as typed here too, so the history and the row agree on text
     with two spaces in a row. */
  .full {
    overflow-wrap: anywhere;
    white-space: pre-wrap;
  }

  /* A neutralized character, such as U+202E. The label leading keeps the
     mono font's line box inside the line around it, so text with a code is
     as tall as text without. */
  .code {
    line-height: var(--leading-label);
    margin: 0 1px;
    padding: 0 var(--space-2);
    border-radius: var(--radius-small);
    background: var(--fill-2);
    color: var(--text-2);
    font-family: var(--font-mono);
    font-size: var(--size-label);
    font-variant-ligatures: none;
    font-weight: var(--weight-regular);
  }
</style>
