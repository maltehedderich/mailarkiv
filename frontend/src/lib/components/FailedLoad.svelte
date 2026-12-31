<script lang="ts">
  import { onDestroy, tick } from "svelte";

  import { refreshAll } from "$app/navigation";
  import Time from "#lib/components/Time.svelte";
  import { RetryState } from "#lib/ui/retry.svelte.js";

  // Data that didn't arrive leaves this block in place of the content, never
  // an empty list.

  let {
    retry = refreshAll,
    recovers = false,
    what = "This page couldn't be loaded.",
    next = "Try again. If this repeats, check the server log.",
  }: {
    /**
     * Loads the data again, and settles once it has arrived or failed. A list
     * that streams settles later than the load, so its page passes its own.
     * Null leaves Try again out, for a failure another try can't change.
     */
    retry?: (() => Promise<unknown>) | null;
    /**
     * Also try again by itself: every 30 seconds while the page is visible,
     * and when it's shown again or the network is back. For a page that
     * reloads by itself, so nobody pressed anything before this.
     */
    recovers?: boolean;
    /** What happened, when the page knows more than that it didn't load. */
    what?: string;
    next?: string;
  } = $props();

  /** Slow enough for a server that is down for longer. */
  const RECOVER_MS = 30_000;

  const retryState = new RetryState();
  /** Nobody asked for the last try, so its time isn't announced. */
  let quiet = $state(false);

  let gone = false;
  onDestroy(() => {
    gone = true;
  });

  function pressed() {
    quiet = false;
    void tryAgain();
  }

  async function tryAgain() {
    // Not disabled while busy, so the focused button keeps focus.
    if (retry === null) return;
    const result = await retryState.attempt(
      async () => {
        await retry();
        await tick();
      },
      () => !gone,
    );
    if (result === "failed" && tooEarly) await recover();
  }

  /** The network came back while a try ran, which may have begun without it. */
  let tooEarly = false;

  async function recover() {
    if (!recovers || document.visibilityState !== "visible") return;
    tooEarly = retryState.busy;
    if (tooEarly) return;
    quiet = true;
    await tryAgain();
  }

  // Each failed try starts the wait again. A hidden page waits until it's
  // shown, and a try that is on its way needs no second one.
  $effect(() => {
    void retryState.tries;
    if (!recovers) return;
    const timer = setTimeout(() => {
      if (!retryState.busy) void recover();
    }, RECOVER_MS);
    return () => clearTimeout(timer);
  });
</script>

<svelte:document onvisibilitychange={recover} />
<svelte:window ononline={recover} />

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
      onclick={pressed}
    >
      {retryState.slow ? "Trying again…" : "Try again"}
    </button>
  {/if}
  <!-- Its own status, so a failed try is announced by its new time. A new
       span for each try, so the same second is heard again too. -->
  <p
    class="tried"
    role="status"
    aria-live={quiet ? "off" : "polite"}
    aria-atomic="true"
  >
    Last tried
    {#key retryState.tries}
      <span class={{ fresh: retryState.tries > 0 }}>
        <Time at={retryState.triedAt} />
      </span>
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
