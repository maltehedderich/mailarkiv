<script lang="ts">
  import { goto, invalidate, invalidateAll } from "$app/navigation";
  import { page } from "$app/state";

  import { startIntegrityCheck, type IntegrityCheck } from "#lib/api.js";
  import { formatTime } from "#lib/format/time.js";
  import { signInPath } from "#lib/session.js";
  import {
    CHECK_REFRESH_MS,
    checkKey,
    checkProgress,
    checkWords,
    STATUS_DATA,
    STOP_CAUSE_WORDS,
  } from "#lib/status/integrity.js";

  // The integrity check's state, with its progress or its result, and the
  // button that starts one. The findings themselves are in Problems.

  let { check }: { check: IntegrityCheck } = $props();

  const words = $derived(checkWords(check));

  let starting = $state(false);
  let problem = $state("");
  const busy = $derived(starting || check.state === "running");

  async function start() {
    // Not disabled while busy, so the focused button keeps focus.
    if (busy) return;
    starting = true;
    // Clear first, so the same line is announced again after a second try.
    problem = "";
    const result = await startIntegrityCheck();
    if (result.kind === "session_ended") {
      await goto(signInPath(page.url));
      return;
    }
    if (result.kind === "ok") await invalidate(STATUS_DATA);
    else {
      problem =
        "The check didn't start. Try again. If this repeats, check the server log.";
    }
    starting = false;
  }

  // Each load gives a new check, so the next timer starts only once the last
  // load has finished.
  $effect(() => {
    if (check.state !== "running") return;
    const timer = setTimeout(
      () => void invalidate(STATUS_DATA),
      CHECK_REFRESH_MS,
    );
    return () => clearTimeout(timer);
  });

  /** Said by the hidden status each time the state changes. */
  let announcement = $state("");
  let lastKey: string | null = null;
  $effect(() => {
    const key = checkKey(check);
    if (lastKey !== null && key !== lastKey) {
      announcement = `Integrity check: ${words.word}`;
      // The findings change the problem count beside Status, which only a
      // full reload reads again.
      if (check.state !== "running") void invalidateAll();
    }
    lastKey = key;
  });
</script>

{#snippet at(label: string, value: string)}
  <p class="note">
    {label}
    <time datetime={value}>{formatTime(value)}</time>
  </p>
{/snippet}

<div class="check">
  <div class="lead">
    <p class="state">
      <span class="dot {words.tone}"></span><span class="word">
        {words.word}
      </span>
    </p>
    {#if check.state === "not_run"}
      <p class="note">
        A check reads every stored original and compares it with the catalog.
      </p>
    {:else if check.state === "running"}
      {const percent = $derived(
        check.total === 0 ? 0 : Math.floor((check.checked / check.total) * 100),
      )}
      <div class="note progress">
        <span>{checkProgress(check.checked, check.total)}</span>
        <div
          class="bar"
          role="progressbar"
          aria-label="Integrity check"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percent}
        >
          <div class="done" style:width="{percent}%"></div>
        </div>
      </div>
      {#if check.lastFinishedAt !== null}
        {@render at("Last finished at", check.lastFinishedAt)}
      {/if}
    {:else if check.state === "finished"}
      {@render at("Finished at", check.lastFinishedAt)}
    {:else}
      {const cause = $derived(STOP_CAUSE_WORDS[check.stopCause])}
      <p class="what">{cause.what}</p>
      <p class="next">{cause.next}</p>
      {@render at("Stopped at", check.stoppedAt)}
      {#if check.lastFinishedAt !== null}
        {@render at("Last finished at", check.lastFinishedAt)}
      {/if}
    {/if}
    <p class="problem" role="status">{problem}</p>
  </div>
  <!-- Beside the first line, so nothing the state shows moves it. -->
  <button
    class="button swap"
    type="button"
    aria-disabled={busy ? "true" : undefined}
    onclick={start}
  >
    <span class={{ unused: busy }}>Check integrity</span><span
      class={{ unused: !busy }}
    >
      Checking…
    </span>
  </button>
  <p class="visually-hidden" role="status">{announcement}</p>
</div>

<style>
  /* As wide as a line of text, so the button stays near what it acts on. */
  .check {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: start;
    gap: var(--space-16);
    max-width: 68ch;
  }

  .lead {
    display: grid;
    gap: var(--space-2);
  }

  /* Centred on the state's line. */
  button {
    margin-top: calc((var(--leading-body) - var(--control-height)) / 2);
  }

  /* As in the Search section: the word is the line's one emphasis, and its
     dot hangs in the gutter. */
  .state {
    position: relative;
    display: flex;
    align-items: baseline;
    gap: var(--space-8);
  }

  .word {
    color: var(--text-1);
    font-weight: var(--weight-medium);
    font-variant-numeric: tabular-nums;
  }

  .dot {
    position: absolute;
    top: calc((var(--leading-body) - var(--dot-size)) / 2);
    left: calc(-1 * (var(--dot-size) + var(--space-8)));
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
  }

  .dot.ok {
    background: var(--state-ok);
  }

  .dot.neutral {
    background: var(--text-4);
  }

  .dot.warn {
    background: var(--state-warn);
  }

  .dot.bad {
    background: var(--state-bad);
  }

  .what {
    color: var(--text-2);
  }

  .next {
    color: var(--text-3);
  }

  .note {
    color: var(--text-3);
    font-size: var(--size-label);
    font-variant-numeric: tabular-nums;
    line-height: var(--leading-label);
  }

  /* A line breaks before a time, never inside it. */
  time {
    white-space: nowrap;
  }

  /* The count keeps its line, and the bar takes what is left of it. */
  .progress {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-4) var(--space-8);
  }

  .bar {
    flex: 1;
    min-width: 96px;
    height: 4px;
    overflow: hidden;
    border-radius: 2px;
    background: var(--fill-3);
  }

  .done {
    height: 100%;
    background: var(--text-1);
  }

  .problem {
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  @media (max-width: 720px) {
    /* No gutter to hang it in, so the dot comes back into the line, and
       stays on the first when the words wrap. */
    .dot {
      position: static;
      flex: none;
      align-self: flex-start;
      margin-top: calc((var(--leading-body) - var(--dot-size)) / 2);
    }

    button {
      margin-top: 0;
    }
  }
</style>
