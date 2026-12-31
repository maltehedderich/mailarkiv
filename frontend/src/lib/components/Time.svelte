<script lang="ts">
  import {
    formatLocalTime,
    formatTime,
    type TimeStyle,
  } from "#lib/format/time.js";

  // A time in the viewer's time zone. Its UTC offset shows only while a
  // pointer rests on it. Touch and the keyboard have no hover, so they get the
  // local time alone, which is the one their own clock shows.

  let {
    at,
    href,
    ...style
  }: TimeStyle & {
    /** An RFC 3339 time from the server. */
    at: string;
    /** Where the row's link leads, in a row that a link covers. */
    href?: string;
  } = $props();

  const shown = $derived(formatLocalTime(at, style));
</script>

{#snippet time(title?: string)}
  <time datetime={at} {title}>{shown}</time>
{/snippet}

{#if href === undefined}
  {@render time(formatTime(at))}
{:else}
  <!-- A second link above the row's, so a pointer resting on the time shows its
       offset, and a click still opens what the row opens. The keyboard and
       screen readers have the row's link already, so this one is out of
       both. --><a
    {href}
    title={formatTime(at)}
    tabindex="-1"
    aria-hidden="true"
  >
    {@render time()}
  </a><span class="visually-hidden">{shown}</span>
{/if}

<style>
  /* A line breaks before a time, never inside it. */
  time {
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }

  a {
    position: relative;
    z-index: 2;
    color: inherit;
    text-decoration: none;
  }
</style>
