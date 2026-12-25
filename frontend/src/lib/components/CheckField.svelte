<script lang="ts">
  import type { Snippet } from "svelte";

  // A checkbox in a form, with a hint that says when to check it.

  let {
    label,
    checked = $bindable(),
    children,
  }: {
    label: string;
    checked: boolean;
    /** The hint's text. */
    children: Snippet;
  } = $props();

  const id = $props.id();
</script>

<div class="block">
  <label>
    <input type="checkbox" bind:checked aria-describedby="{id}-hint" />
    <span>{label}</span>
  </label>
  <p id="{id}-hint" class="hint">{@render children()}</p>
</div>

<style>
  .block {
    --box-size: 16px;
    display: grid;
  }

  label {
    display: flex;
    align-items: center;
    gap: var(--space-8);
    min-height: var(--control-height-large);
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  input {
    flex: none;
    width: var(--box-size);
    height: var(--box-size);
    margin: 0;
    accent-color: var(--text-1);
  }

  /* Under the label's text, so the box hangs. */
  .hint {
    padding-inline-start: calc(var(--box-size) + var(--space-8));
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    text-wrap: pretty;
  }

  @media (max-width: 720px) {
    label {
      min-height: var(--control-height-touch);
    }
  }
</style>
