<script lang="ts">
  import type { Snippet } from "svelte";

  // The box under a button that its popovertarget opens. It sits in the top
  // layer, so no scrolling box clips it. Escape, a press outside it, or focus
  // leaving it closes it, and focus goes back to the button.

  let {
    id,
    role,
    label,
    anchor,
    button,
    width,
    open = $bindable(false),
    onopen,
    onshown,
    onkeydown,
    children,
  }: {
    id: string;
    role: "dialog" | "menu";
    label: string;
    /** What the box opens under. */
    anchor: HTMLElement | undefined;
    /** What opens it, and has focus again once it has closed. */
    button: HTMLButtonElement | undefined;
    /** In px. It gets narrower where the window has less room. */
    width: number;
    /** Whether it shows. Only read it: show() and hide() change it. */
    open?: boolean;
    /** Runs before it shows. */
    onopen?: () => void;
    /** Runs once it shows, to move focus into it. */
    onshown: () => void;
    onkeydown?: (event: KeyboardEvent) => void;
    children: Snippet;
  } = $props();

  let box = $state<HTMLElement>();

  // The page's narrowest gutter.
  const EDGE = 16;
  const GAP = 6;

  /** Shows it, or only moves focus into it when it shows already. */
  export function show() {
    if (box?.matches(":popover-open")) onshown();
    else box?.showPopover();
  }

  /** Closes it and gives focus back to its button. */
  export function hide() {
    if (box?.matches(":popover-open")) box.hidePopover();
    button?.focus();
  }

  // Under its anchor, from its start edge, and inside the window. Placed
  // before it shows, so it never appears anywhere else first. In the top
  // layer an absolute box is placed on the page, so it scrolls with the
  // anchor.
  function place() {
    if (anchor === undefined || box === undefined) return;
    const room = document.documentElement.clientWidth;
    const fitting = Math.min(width, room - 2 * EDGE);
    const above = anchor.getBoundingClientRect();
    const left = Math.max(EDGE, Math.min(above.left, room - EDGE - fitting));
    box.style.width = `${fitting}px`;
    box.style.left = `${left + window.scrollX}px`;
    box.style.top = `${above.bottom + GAP + window.scrollY}px`;
  }

  function beforetoggle(event: ToggleEvent) {
    if (event.newState !== "open") return;
    onopen?.();
    place();
  }

  function toggled(event: ToggleEvent) {
    open = event.newState === "open";
    if (open) {
      onshown();
      return;
    }
    // Focus inside the box fell to the page as it closed. Anything focused
    // since, such as a field that was clicked, keeps it.
    const focused = document.activeElement;
    if (focused === document.body || box?.contains(focused)) button?.focus();
  }

  // Tab past the last control in it closes it, as a press outside does. The
  // button opened it, so a move back to the button doesn't.
  function leave(event: FocusEvent) {
    const next = event.relatedTarget;
    if (!(next instanceof Node) || box?.contains(next)) return;
    if (next === button) return;
    if (box?.matches(":popover-open")) box.hidePopover();
  }

  $effect(() => {
    if (!open) return;
    window.addEventListener("resize", place);
    return () => window.removeEventListener("resize", place);
  });
</script>

<div
  bind:this={box}
  {id}
  class="popover"
  popover="auto"
  {role}
  aria-label={label}
  onbeforetoggle={beforetoggle}
  ontoggle={toggled}
  onfocusout={leave}
  {onkeydown}
>
  {@render children()}
</div>

<style>
  /* The UA places a popover in the middle of the window. place() puts it
     under its anchor. The transparent edge shows in forced colours, where the
     shadow goes. */
  .popover {
    position: absolute;
    inset: auto;
    margin: 0;
    padding: 0;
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

  .popover:popover-open {
    opacity: 1;
    translate: 0 0;
    transition:
      opacity var(--motion-enter) var(--ease-enter),
      translate var(--motion-enter) var(--ease-enter),
      display var(--motion-enter) allow-discrete,
      overlay var(--motion-enter) allow-discrete;
  }

  @starting-style {
    .popover:popover-open {
      opacity: 0;
      translate: 0 calc(-1 * var(--space-4));
    }
  }
</style>
