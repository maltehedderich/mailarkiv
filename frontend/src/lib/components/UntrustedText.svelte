<script lang="ts">
  import {
    displayText,
    type DisplayText,
    type TextPart,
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
    class="cut"
    class:split={display.start.length > 0 && display.end.length > 0}
  >
    <span class="start">{@render parts(display.start)}</span><span class="end">
      <span>{@render parts(display.end)}</span>
    </span>
  </bdi>{/if}

<style>
  /* The start loses characters from its end, and the ending always shows, so
     a file name's extension stays visible. bdi's dir="auto" orders the halves
     for right-to-left text. Spaces show as typed: a flex item drops the space
     it ends with, so with nowrap "zum 1. Dezember.eml" read
     "zum 1.Dezember.eml" when the cut fell after the space.

     The ending comes first in a reversed row, so when the start has no room
     it wraps onto a second line, which the one-line height hides. A cut
     then never shows part of a character or part of a "…". */
  .cut {
    display: inline-flex;
    flex-flow: row-reverse wrap;
    align-content: flex-start;
    justify-content: flex-end;
    max-width: 100%;
    max-height: 1lh;
    min-width: 0;
    overflow: hidden;
    vertical-align: bottom;
    white-space: pre;
  }

  /* The start grows to its own width and gives way from its end. Beside an
     ending it stays only while it has 2em, or all of itself if that is
     shorter: Chromium always draws the first character before the "…", so
     1em showed "m" and a sliver of the "…". A start that goes leaves no mark.
     An address still shows its @, and a file name shows only its ending. */
  .start {
    flex: 1 1 0;
    order: 1;
    max-width: max-content;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .split > .start {
    flex-basis: 2em;
  }

  /* The ending gives way only once the start has gone, and then loses its
     front behind a "…", so the extension or the domain's end is the last
     thing to go. Its direction is flipped so the "…" falls at its front, and
     the text inside keeps the value's own direction. A column narrower than
     the ending showed "ement-29." for "statement-29.eml". */
  .end {
    flex: 0 1 auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .cut:dir(ltr) > .end {
    direction: rtl;
  }

  .cut:dir(rtl) > .end {
    direction: ltr;
  }

  .end > span {
    unicode-bidi: isolate;
  }

  .cut:dir(ltr) > .end > span {
    direction: ltr;
  }

  .cut:dir(rtl) > .end > span {
    direction: rtl;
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
