<script lang="ts">
  import { onDestroy, tick } from "svelte";

  import { refreshAll } from "$app/navigation";
  import { RetryState } from "#lib/ui/retry.svelte.js";

  // Data that didn't arrive leaves this block in place of the content, never
  // an empty list.

  let {
    retry = refreshAll,
    what = "This page couldn't be loaded.",
    next = "Try again. If this repeats, check the server log.",
  }: {
    /**
     * Loads the data again, and settles once it has arrived or failed. A list
     * that streams settles later than the load, so its page passes its own.
     * Null leaves Try again out, for a failure another try can't change.
     */
    retry?: (() => Promise<unknown>) | null;
    /** What happened, when the page knows more than that it didn't load. */
    what?: string;
    next?: string;
  } = $props();

  const retryState = new RetryState();

  let gone = false;
  onDestroy(() => {
    gone = true;
  });

  function tryAgain() {
    // Not disabled while busy, so the focused button keeps focus.
    if (retry === null) return;
    void retryState.attempt(
      async () => {
        await retry();
        await tick();
      },
      () => !gone,
    );
  }
</script>

<div class="failed">
  <div class="message" role="status">
    <p class="what">{what}</p>
    <p class="next">{next}</p>
  </div>
  {#if retry !== null}
    <button
      class="button"
      type="button"
      aria-disabled={retryState.slow ? "true" : undefined}
      onclick={tryAgain}
    >
      {retryState.slow ? "Trying again…" : "Try again"}
    </button>
  {/if}
  <!-- Its own status, so a failed try is announced by its new time. A new
       span for each try, so the same second is heard again too. -->
  <p class="tried" role="status" aria-atomic="true">
    Last tried
    {#key retryState.tries}
      <span class={{ fresh: retryState.tries > 0 }}>{retryState.triedAt}</span>
    {/key}
  </p>
</div>

<style>
  /* Where the content it replaces would start, so nothing moves when the data
     arrives. */
  .failed {
    display: grid;
    justify-items: start;
    padding-bottom: var(--space-24);
  }

  .message {
    display: grid;
    gap: var(--space-4);
    margin-bottom: var(--space-12);
  }

  .what {
    color: var(--text-2);
  }

  .next {
    color: var(--text-3);
  }

  .tried {
    margin-top: var(--space-8);
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    font-variant-numeric: tabular-nums;
  }

  /* A failed try fades the new time in, so a quick one is seen to happen. */
  .fresh {
    animation: arrive var(--motion-enter) var(--ease-enter);
  }

  @keyframes arrive {
    from {
      opacity: 0;
    }
  }
</style>
