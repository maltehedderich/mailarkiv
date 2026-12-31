<script lang="ts">
  import type { Snippet } from "svelte";
  import ChevronIcon from "~icons/lucide/chevron-down";
  import RemoveIcon from "~icons/lucide/x";

  // A filter as a chip that edits its value in a popover. Unset, it reads
  // "From" in a dashed edge. Set, it reads "From: anna" on a fill, with a
  // second button that removes the filter. The popover sits in the top
  // layer, so no scrolling box clips it. Escape, a press outside it, or
  // focus leaving it closes it and drops what wasn't applied.

  let {
    label,
    value,
    onopen,
    onremove,
    children,
  }: {
    label: string;
    /** The filter's value as the chip says it, or null when unset. */
    value: string | null;
    /** Runs before the editor shows, to fill it from the form. */
    onopen: () => void;
    onremove: () => void;
    /** The editor. */
    children: Snippet;
  } = $props();

  const id = $props.id();
  let chip = $state<HTMLElement>();
  let button = $state<HTMLButtonElement>();
  let editor = $state<HTMLElement>();
  let open = $state(false);
  /** The field to focus once the editor shows, or null for its first. */
  let fieldToFocus: string | null = null;

  // Wide enough for two days side by side with their calendar icons, and
  // for From's hint in two lines. It keeps the page's narrowest gutter from
  // the window's edges.
  const WIDTH = 320;
  const EDGE = 16;
  const GAP = 6;

  /** Shows the editor with focus in the field with this id, or its first. */
  export function show(fieldId: string | null = null) {
    fieldToFocus = fieldId;
    if (editor?.matches(":popover-open")) focusField();
    else editor?.showPopover();
  }

  /** Closes the editor and gives focus back to the chip. */
  export function hide() {
    if (editor?.matches(":popover-open")) editor.hidePopover();
    button?.focus();
  }

  function remove() {
    onremove();
    // The remove button has gone, so focus stays with the chip.
    button?.focus();
  }

  // Under the chip, from its start edge, and inside the window. Placed
  // before it shows, so it never appears anywhere else first. In the top
  // layer an absolute box is placed on the page, so it scrolls with the chip.
  function place() {
    if (chip === undefined || editor === undefined) return;
    const room = document.documentElement.clientWidth;
    const width = Math.min(WIDTH, room - 2 * EDGE);
    const box = chip.getBoundingClientRect();
    const left = Math.max(EDGE, Math.min(box.left, room - EDGE - width));
    editor.style.width = `${width}px`;
    editor.style.left = `${left + window.scrollX}px`;
    editor.style.top = `${box.bottom + GAP + window.scrollY}px`;
  }

  function focusField() {
    const field =
      fieldToFocus === null
        ? editor?.querySelector<HTMLElement>("input, select")
        : document.getElementById(fieldToFocus);
    fieldToFocus = null;
    field?.focus();
    // A value already there is most often replaced, so it starts selected.
    if (field instanceof HTMLInputElement && field.type === "text") {
      field.select();
    }
  }

  function beforetoggle(event: ToggleEvent) {
    if (event.newState !== "open") return;
    onopen();
    place();
  }

  function toggled(event: ToggleEvent) {
    open = event.newState === "open";
    if (open) {
      focusField();
      return;
    }
    // Focus inside the editor fell to the page as it closed. Anything
    // focused since, such as a field that was clicked, keeps it.
    const focused = document.activeElement;
    if (focused === document.body || editor?.contains(focused)) {
      button?.focus();
    }
  }

  // Tab past the last control in the editor closes it, as a press outside
  // does. The chip opened it, so a move back to the chip doesn't.
  function leave(event: FocusEvent) {
    const next = event.relatedTarget;
    if (!(next instanceof Node) || editor?.contains(next)) return;
    if (next === button) return;
    if (editor?.matches(":popover-open")) editor.hidePopover();
  }

  $effect(() => {
    if (!open) return;
    window.addEventListener("resize", place);
    return () => window.removeEventListener("resize", place);
  });
</script>

<span bind:this={chip} class={["chip", { set: value !== null }]}>
  <button
    bind:this={button}
    type="button"
    class="button ghost open"
    popovertarget="{id}-editor"
    aria-haspopup="dialog"
    aria-expanded={open}
  >
    {#if value === null}
      {label}<ChevronIcon />
    {:else}
      <span class="name">{label}:</span>
      <bdi class="value">{value}</bdi>
    {/if}
  </button>
  {#if value !== null}
    <button
      type="button"
      class="button ghost remove"
      aria-label="Remove {label}"
      onclick={remove}
    >
      <RemoveIcon />
    </button>
  {/if}
</span>

<!-- Named apart from its field, whose label is the filter's name. -->
<div
  bind:this={editor}
  id="{id}-editor"
  class="editor"
  popover="auto"
  role="dialog"
  aria-label="{label} filter"
  onbeforetoggle={beforetoggle}
  ontoggle={toggled}
  onfocusout={leave}
>
  {@render children()}
</div>

<style>
  .chip {
    max-width: 100%;
  }

  /* The chip draws the edge and the fill, so its buttons fill it edge to
     edge, and their hover fill shows on top of the chip's own. */
  .chip > .button {
    height: 100%;
    border: 0;
    border-radius: calc(var(--radius-medium) - 1px);
  }

  .open {
    min-width: 0;
  }

  /* Marked while its editor shows, as a row that opened a drawer is. */
  .open[aria-expanded="true"] {
    background: var(--fill-2);
  }

  .open > :global(.icon) {
    width: var(--icon-size-small);
    height: var(--icon-size-small);
    color: var(--text-3);
  }

  /* The two buttons meet square, so a hover fill on either fills its own
     half of the chip without a notch between them. */
  .set > .open {
    padding-inline-end: var(--space-8);
    border-start-end-radius: 0;
    border-end-end-radius: 0;
  }

  .name {
    color: var(--text-2);
    font-weight: var(--weight-regular);
  }

  /* A long value is cut at its end. The chip's name for screen readers, and
     the editor, hold all of it. */
  .value {
    overflow: hidden;
    min-width: 0;
    max-width: 18em;
    color: var(--text-1);
    text-overflow: ellipsis;
  }

  .remove {
    flex: none;
    aspect-ratio: 1;
    padding: 0;
    border-start-start-radius: 0;
    border-end-start-radius: 0;
    color: var(--text-3);
  }

  .remove > :global(.icon) {
    width: var(--icon-size-small);
    height: var(--icon-size-small);
  }

  /* The ring sits inside the chip, so it doesn't cross the other button. */
  .chip > .button:focus-visible {
    outline-offset: -2px;
  }

  /* The UA places a popover in the middle of the window. place() puts it
     under its chip. The transparent edge shows in forced colours, where the
     shadow goes. */
  .editor {
    position: absolute;
    inset: auto;
    margin: 0;
    padding: var(--space-16);
    overflow: visible;
    border: 1px solid transparent;
    border-radius: var(--radius-large);
    background: var(--raised);
    box-shadow: var(--shadow-pop);
    color: var(--text-1);
    opacity: 0;
    translate: 0 calc(-1 * var(--space-4));
    transition:
      opacity var(--motion-exit) var(--ease-exit),
      translate var(--motion-exit) var(--ease-exit),
      display var(--motion-exit) allow-discrete,
      overlay var(--motion-exit) allow-discrete;
  }

  .editor:popover-open {
    opacity: 1;
    translate: 0 0;
    transition:
      opacity var(--motion-enter) var(--ease-enter),
      translate var(--motion-enter) var(--ease-enter),
      display var(--motion-enter) allow-discrete,
      overlay var(--motion-enter) allow-discrete;
  }

  @starting-style {
    .editor:popover-open {
      opacity: 0;
      translate: 0 calc(-1 * var(--space-4));
    }
  }
</style>
