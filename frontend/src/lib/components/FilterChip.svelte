<script lang="ts">
  import type { Snippet } from "svelte";
  import ChevronIcon from "~icons/lucide/chevron-down";
  import RemoveIcon from "~icons/lucide/x";

  import Popover from "./Popover.svelte";

  // A filter as a chip that edits its value in a popover. Unset, it reads
  // "From" in a dashed edge. Set, it reads "From: anna" on a fill, with a
  // second button that removes the filter. Closing the popover drops what
  // wasn't applied.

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
  let popover: Popover;
  let editor: HTMLElement;
  let open = $state(false);
  /** The field to focus once the editor shows, or null for its first. */
  let fieldToFocus: string | null = null;

  // Wide enough for two days side by side with their calendar icons, and
  // for From's hint in two lines.
  const WIDTH = 320;

  /** Shows the editor with focus in the field with this id, or its first. */
  export function show(fieldId: string | null = null) {
    fieldToFocus = fieldId;
    popover.show();
  }

  /** Closes the editor and gives focus back to the chip. */
  export function hide() {
    popover.hide();
  }

  function remove() {
    onremove();
    // The remove button has gone, so focus stays with the chip.
    button?.focus();
  }

  function focusField() {
    const field =
      fieldToFocus === null
        ? editor.querySelector<HTMLElement>("input, select")
        : document.getElementById(fieldToFocus);
    fieldToFocus = null;
    field?.focus();
    // A value already there is most often replaced, so it starts selected.
    if (field instanceof HTMLInputElement && field.type === "text") {
      field.select();
    }
  }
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
<Popover
  bind:this={popover}
  bind:open
  id="{id}-editor"
  role="dialog"
  label="{label} filter"
  anchor={chip}
  {button}
  width={WIDTH}
  {onopen}
  onshown={focusField}
>
  <div bind:this={editor} class="editor">{@render children()}</div>
</Popover>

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

  .editor {
    padding: var(--space-16);
  }
</style>
