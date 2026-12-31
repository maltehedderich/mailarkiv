<script lang="ts">
  import type { ImapSource } from "#lib/api.js";
  import StateLine from "#lib/components/StateLine.svelte";
  import { formatCount } from "#lib/format/count.js";
  import { formatTime } from "#lib/format/time.js";
  import { stateTone } from "#lib/sources/describe.js";
  import { categoryWords, STATE_WORDS } from "#lib/sources/words.js";

  // A mailbox's state word, and what the state is shown with: the next sync, the
  // progress, the failure, or when it was paused. While it tries again after a
  // failure, the progress and the failure.

  let {
    source,
    format = formatTime,
    aligned = false,
  }: {
    source: Omit<ImapSource, "folders">;
    /** Formats each time. The list drops today's date. */
    format?: (rfc3339: string) => string;
    /** In the list, where the state lines up with the facts below it. */
    aligned?: boolean;
  } = $props();

  const failure = $derived(
    source.failure === null
      ? null
      : categoryWords(
          source.failure.category,
          source.signIn,
          source.failure.reply,
          aligned,
        ),
  );

  const detail = $derived.by(() => {
    switch (source.state) {
      case "syncing":
        return failure !== null
          ? tryingAgain
          : source.progress === null
            ? undefined
            : progress;
      case "waiting":
        return source.nextSyncAt === null ? undefined : nextSync;
      case "retrying":
        return failure === null ? undefined : retrying;
      case "limit_reached":
        return source.nextSyncAt === null ? undefined : goesOn;
      case "needs_attention":
        return failure === null ? undefined : attention;
      case "paused":
        return source.pausedAt === null ? undefined : paused;
    }
  });
</script>

{#snippet progress()}
  <!-- Before the sync finds anything, a count of 0 of 0 says nothing. -->
  <span class="progress">
    {#if source.progress === null || source.progress.found === 0}Checking for
      new messages{:else}Archived {formatCount(source.progress.archived)} of
      {formatCount(source.progress.found)} found{/if}
  </span>
{/snippet}

{#snippet nextSync()}
  {#if source.nextSyncAt !== null}
    Next sync
    <time datetime={source.nextSyncAt}>{format(source.nextSyncAt)}</time>
  {/if}
{/snippet}

<!-- On the list, these three take two lines, so a row keeps its height when an
     attempt starts and when it fails. Only a long next step takes more. -->
{#snippet retrying()}
  <span class={{ line: aligned }}>{failure?.label}.</span>
  {#if source.nextSyncAt !== null}
    <span class={{ line: aligned }}>
      Next attempt
      <time datetime={source.nextSyncAt}>{format(source.nextSyncAt)}</time>
    </span>
  {/if}
{/snippet}

{#snippet tryingAgain()}
  <span class={{ line: aligned }}>{@render progress()}.</span>
  <span class={{ line: aligned }}>Last attempt: {failure?.label}.</span>
{/snippet}

{#snippet goesOn()}
  {#if source.nextSyncAt !== null}
    Goes on
    <time datetime={source.nextSyncAt}>{format(source.nextSyncAt)}</time>
  {/if}
{/snippet}

{#snippet attention()}
  <span class={{ line: aligned }}>{failure?.label}.</span>
  <span class={{ line: aligned }}>{failure?.nextStep}.</span>
{/snippet}

{#snippet paused()}
  {#if source.pausedAt !== null}
    Since
    <time datetime={source.pausedAt}>{format(source.pausedAt)}</time>
  {/if}
{/snippet}

<StateLine
  tone={stateTone(source.state)}
  word={STATE_WORDS[source.state]}
  {aligned}
  children={detail}
/>

<style>
  /* Not the whole line: tabular figures widen the hyphen in "Sign-in". */
  .progress {
    font-variant-numeric: tabular-nums;
  }

  .line {
    display: block;
  }
</style>
