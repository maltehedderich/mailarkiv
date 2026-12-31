<script lang="ts">
  import ChevronIcon from "~icons/lucide/chevron-down";

  import Popover from "./Popover.svelte";

  // A button that opens a short menu of links, each with a line that helps to
  // choose. For a screen reader it's a menu: arrows move in it, and Tab leaves
  // it.

  interface Item {
    name: string;
    /** One short line. */
    hint: string;
    href: string;
    onclick: (event: MouseEvent) => void;
  }

  let {
    label,
    items,
    width,
    primary = false,
  }: {
    label: string;
    /** Two at least: a single choice is a link or a button of its own. */
    items: readonly [Item, Item, ...Item[]];
    /** In px. */
    width: number;
    primary?: boolean;
  } = $props();

  const id = $props.id();

  let button = $state<HTMLButtonElement>();
  let popover: Popover;
  let links: HTMLAnchorElement[] = $state([]);
  let open = $state(false);

  /** For a form that one of the links opened, since they hide with the menu. */
  export function focus() {
    button?.focus();
  }

  function opens(event: KeyboardEvent) {
    if (event.key !== "ArrowDown") return;
    event.preventDefault();
    popover.show();
  }

  function moves(event: KeyboardEvent) {
    const last = items.length - 1;
    const at = links.findIndex((link) => link === document.activeElement);
    switch (event.key) {
      case "ArrowDown":
        links[at === last ? 0 : at + 1]?.focus();
        break;
      case "ArrowUp":
        links[at <= 0 ? last : at - 1]?.focus();
        break;
      case "Home":
        links[0]?.focus();
        break;
      case "End":
        links[last]?.focus();
        break;
      // Enter presses a link by itself.
      case " ":
        links[at]?.click();
        break;
      case "Tab":
        popover.hide();
        // From the button, the browser goes on to what comes after it.
        if (!event.shiftKey) return;
        break;
      default:
        return;
    }
    event.preventDefault();
  }

  function choose(event: MouseEvent, item: Item) {
    item.onclick(event);
    // The button has focus before a form opens, so it gets it back from there.
    popover.hide();
  }
</script>

<button
  bind:this={button}
  type="button"
  class={["button", { primary }]}
  popovertarget="{id}-menu"
  aria-haspopup="menu"
  aria-expanded={open}
  onkeydown={opens}
>
  {label}<ChevronIcon />
</button>
<Popover
  bind:this={popover}
  bind:open
  id="{id}-menu"
  role="menu"
  {label}
  anchor={button}
  {button}
  {width}
  onshown={() => links[0]?.focus()}
  onkeydown={moves}
>
  <div class="items" role="none">
    <!-- A screen reader reads both lines as the item's name. -->
    {#each items as item, index (item.href)}
      <a
        bind:this={links[index]}
        role="menuitem"
        tabindex="-1"
        href={item.href}
        onclick={(event) => choose(event, item)}
      >
        <span class="name">{item.name}</span>
        <span class="hint">{item.hint}</span>
      </a>
    {/each}
  </div>
</Popover>

<style>
  .button > :global(.icon) {
    width: var(--icon-size-small);
    height: var(--icon-size-small);
  }

  /* Marked while its menu shows, as a filter chip is. */
  .button[aria-expanded="true"]:not(.primary) {
    background: var(--fill-2);
  }

  .button.primary[aria-expanded="true"] {
    opacity: 0.86;
  }

  .items {
    display: grid;
    padding: var(--space-6);
  }

  a {
    display: grid;
    padding: var(--space-8) var(--space-10);
    border-radius: var(--radius-medium);
    color: var(--text-1);
    text-decoration: none;
    transition: background-color var(--motion-fade);
  }

  a:hover,
  a:focus-visible {
    background: var(--fill-2);
    transition: none;
  }

  a:active {
    background: var(--fill-3);
  }

  /* Inside its item, so it doesn't cross the next one. */
  a:focus-visible {
    outline-offset: -2px;
  }

  .name {
    font-weight: var(--weight-medium);
  }

  .hint {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    text-wrap: pretty;
  }
</style>
