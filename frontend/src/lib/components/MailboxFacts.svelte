<script lang="ts">
  import type { ImapSource } from "#lib/api.js";
  import Facts from "#lib/components/Facts.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { formatCount } from "#lib/format/count.js";
  import { formatTime } from "#lib/format/time.js";
  import { problemSummary, SECURITY_WORDS } from "#lib/sources/describe.js";

  // The facts the list and a mailbox's page share. The page lists folders in
  // their own section, so it passes none. The list names the mailbox under
  // the source's name, so it leaves out Server and User name, and with them
  // Journal mailbox, which only the page needs.

  let {
    source,
    folders = null,
    problems = false,
    mailbox = true,
    format = formatTime,
  }: {
    source: Omit<ImapSource, "folders">;
    folders?: string[] | null;
    /** Add a row naming the problem counts, if any. */
    problems?: boolean;
    /** Show the Server, User name, and Journal mailbox rows. */
    mailbox?: boolean;
    /** Formats each time. The list drops today's date. */
    format?: (rfc3339: string) => string;
  } = $props();

  const summary = $derived(problems ? problemSummary(source.problems) : null);
</script>

<Facts>
  {#if mailbox}
    <div>
      <dt>Server</dt>
      <dd>
        <UntrustedText value={source.host} />, port {source.port},
        {SECURITY_WORDS[source.security]}
      </dd>
    </div>
    <div>
      <dt>User name</dt>
      <dd><UntrustedText value={source.userName} /></dd>
    </div>
    {#if source.signIn === "google"}
      <div>
        <dt>Sign-in</dt>
        <dd>With Google</dd>
      </div>
    {/if}
    <div>
      <dt>Journal mailbox</dt>
      <dd>{source.journalMailbox ? "Yes" : "No"}</dd>
    </div>
  {/if}
  {#if folders !== null}
    <div>
      <dt>Folders</dt>
      <dd>
        <!-- The separator is an expression, so formatting can't drop its
             space. -->
        {#each folders as folder, index (index)}{#if index > 0}{", "}{/if}<UntrustedText
            value={folder}
          />{/each}
      </dd>
    </div>
  {/if}
  <div>
    <dt>Last successful sync</dt>
    <dd>
      {#if source.lastSuccess === null}
        None yet
      {:else}
        <time datetime={source.lastSuccess.at}>
          {format(source.lastSuccess.at)}
        </time>, {formatCount(source.lastSuccess.archived)} new
      {/if}
    </dd>
  </div>
  <div>
    <!-- The syncing state's verb, as in "Archived 120 of 4,500 found", so
         one act has one word. -->
    <dt>Archived</dt>
    <dd>
      {formatCount(source.collected)}
      {source.collected === 1 ? "message" : "messages"}
    </dd>
  </div>
  {#if summary !== null}
    <div>
      <dt>Problems</dt>
      <!-- Warn, as on Status: the rest of the source still collects. -->
      <dd class="problems"><span class="dot"></span>{summary}</dd>
    </div>
  {/if}
</Facts>

<style>
  /* A line breaks before a time, never inside it. */
  time {
    white-space: nowrap;
  }

  .problems {
    display: flex;
    gap: var(--space-8);
  }

  /* Centred on the first line, as in the state line, so a summary that
     wraps starts under its first word. */
  .dot {
    flex: none;
    margin-top: calc((var(--leading-label) - var(--dot-size)) / 2);
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
    background: var(--state-warn);
  }
</style>
