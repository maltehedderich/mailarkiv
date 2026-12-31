<script lang="ts">
  import type { HTMLInputAttributes } from "svelte/elements";

  // A labelled input with a hint and a problem line below it, each tied to
  // the input by aria-describedby. They sit outside the label, so the label
  // alone names the input. With `rows` it takes several lines.

  let {
    label,
    value = $bindable(""),
    hint = null,
    problem = null,
    rows = null,
    onedit,
    ...input
  }: {
    label: string;
    value?: string;
    hint?: string | null;
    /** What the last attempt refused in this field. */
    problem?: string | null;
    /** Called when someone changes the value, not when the form does. */
    onedit?: () => void;
  } & (
    | {
        /** The fewest lines a field for several values shows. */
        rows: number;
      }
    | ({ rows?: null } & Omit<
        HTMLInputAttributes,
        "value" | "oninput" | "aria-invalid" | "aria-describedby"
      >)
  ) = $props();

  const id = $props.id();

  const describedBy = $derived(
    [
      hint === null ? null : `${id}-hint`,
      problem === null ? null : `${id}-problem`,
    ]
      .filter((part) => part !== null)
      .join(" ") || undefined,
  );
</script>

<div class="block">
  <label class="field">
    <span>{label}</span>
    {#if rows === null}
      <input
        {...input}
        bind:value
        oninput={() => onedit?.()}
        aria-invalid={problem === null ? undefined : "true"}
        aria-describedby={describedBy}
      />
    {:else}
      <textarea
        {rows}
        style:--rows={rows}
        bind:value
        oninput={() => onedit?.()}
        autocomplete="off"
        autocapitalize="none"
        spellcheck="false"
        aria-invalid={problem === null ? undefined : "true"}
        aria-describedby={describedBy}></textarea>
    {/if}
  </label>
  {#if hint !== null}
    <p id="{id}-hint" class="hint">{hint}</p>
  {/if}
  {#if problem !== null}
    <p id="{id}-problem" class="problem">{problem}</p>
  {/if}
</div>

<style>
  .block {
    display: grid;
    gap: var(--space-4);
  }

  .hint,
  .problem {
    font-size: var(--size-label);
    line-height: var(--leading-label);
    text-wrap: pretty;
  }

  .hint {
    color: var(--text-3);
  }

  /* It can quote what was typed, such as a long entry with no spaces. */
  .problem {
    overflow-wrap: anywhere;
  }
</style>
