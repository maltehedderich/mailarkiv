<script lang="ts">
  import { tick } from "svelte";

  import { goto, invalidate } from "$app/navigation";
  import { page } from "$app/state";

  import {
    pauseImapSource,
    removeImapSource,
    resumeImapSource,
    syncImapSource,
    type ImapSourceState,
  } from "#lib/api.js";
  import CategoryFacts from "#lib/components/CategoryFacts.svelte";
  import EditMailbox from "#lib/components/EditMailbox.svelte";
  import Facts from "#lib/components/Facts.svelte";
  import ProblemMessages from "#lib/components/ProblemMessages.svelte";
  import RemoveSource from "#lib/components/RemoveSource.svelte";
  import MailboxFacts from "#lib/components/MailboxFacts.svelte";
  import SourcePage from "#lib/components/SourcePage.svelte";
  import MailboxState from "#lib/components/MailboxState.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { formatCount } from "#lib/format/count.js";
  import { formatTime } from "#lib/format/time.js";
  import { signInPath } from "#lib/session.js";
  import { REFRESH_MS, SOURCES_DATA } from "#lib/sources/describe.js";
  import { CATEGORY_WORDS, STATE_WORDS } from "#lib/sources/words.js";

  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();

  const loaded = $derived(
    data.session.kind === "ok" && data.source.kind === "ok",
  );

  let editing = $state(false);

  // While the source syncs, reload so its archived count climbs. Each load
  // gives a new result, so the next timer starts only once the last load
  // has finished. Not while editing: a failed load would take the form.
  // A failed reload shows the failed-load block, not the old counts, which
  // could show a sync that has already ended.
  $effect(() => {
    const result = data.source;
    if (editing) return;
    if (result.kind !== "ok" || result.value.state !== "syncing") return;
    const timer = setTimeout(() => void invalidate(SOURCES_DATA), REFRESH_MS);
    return () => clearTimeout(timer);
  });

  type Action = "sync" | "pause" | "resume";
  const ACTION_NAMES: Record<Action, string> = {
    sync: "Sync now",
    pause: "Pause",
    resume: "Resume",
  };

  let busy: Action | null = $state(null);
  /** A refusal or failure of the last action, until the state changes. */
  let actionLine: string | null = $state(null);
  /** Said by the hidden status each time the state changes. */
  let announcement = $state("");
  let lastState: ImapSourceState | null = null;
  $effect(() => {
    const state = data.source.kind === "ok" ? data.source.value.state : null;
    if (state !== null && lastState !== null && state !== lastState) {
      announcement = `State: ${STATE_WORDS[state]}`;
      actionLine = null;
    }
    lastState = state;
  });

  // The answer carries the new state, but a reload already in flight may
  // still bring the old one. A reload started now supersedes it.
  async function act(action: Action, id: number) {
    if (busy !== null) return;
    busy = action;
    actionLine = null;
    const run = {
      sync: syncImapSource,
      pause: pauseImapSource,
      resume: resumeImapSource,
    };
    const result = await run[action](String(id));
    switch (result.kind) {
      case "ok":
        await invalidate(SOURCES_DATA);
        break;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "already_syncing":
        actionLine = "A sync is already running.";
        break;
      case "paused":
        actionLine = "The source is paused. Resume it to sync.";
        break;
      case "no_key":
        actionLine =
          "Collection needs the server's key, and the server started without one.";
        break;
      case "unavailable":
        actionLine = `${ACTION_NAMES[action]} didn't finish. Try again. If this repeats, check the server log.`;
    }
    busy = null;
  }

  let editButton: HTMLButtonElement | undefined = $state();
  let removal: RemoveSource | undefined = $state();

  async function stopEditing() {
    editing = false;
    await tick();
    editButton?.focus();
  }

  async function saved() {
    await invalidate(SOURCES_DATA);
    await stopEditing();
  }
</script>

{#snippet actions()}
  {#if data.source.kind === "ok" && !editing}
    {const source = $derived(data.source.value)}
    <button
      bind:this={editButton}
      class="button"
      type="button"
      onclick={() => (editing = true)}
    >
      Edit
    </button>
    <button class="button" type="button" onclick={() => removal?.open()}>
      Remove
    </button>
    <RemoveSource
      bind:this={removal}
      name={source.name}
      remove={() => removeImapSource(String(source.id))}
    >
      <p>
        Collection from this mailbox stops, and its stored password is deleted.
        The messages it collected stay in the archive, and their history still
        names this source.
      </p>
    </RemoveSource>
  {/if}
{/snippet}

<SourcePage
  name={data.source.kind === "ok" ? data.source.value.name : null}
  {loaded}
  {actions}
>
  {#if data.source.kind === "ok"}
    {const source = $derived(data.source.value)}
    {const unavailable = $derived(
      source.folders.some((folder) => folder.unavailableSince !== null),
    )}
    {#if editing}
      <EditMailbox {source} onsaved={saved} oncancel={stopEditing} />
    {:else}
      <section aria-labelledby="state">
        <h2 id="state">State</h2>
        <div class="content">
          <MailboxState {source} />
          {#if source.failure !== null}
            {const failure = $derived(source.failure)}
            <!-- The state line already names the category, so the failure
                   adds only facts: what it means, then the evidence. -->
            <div class="failure">
              <Facts>
                <CategoryFacts category={failure.category} />
              </Facts>
              <Facts>
                <div>
                  <dt>Failing since</dt>
                  <dd>
                    <time datetime={failure.since}>
                      {formatTime(failure.since)}
                    </time>
                  </dd>
                </div>
                {#if failure.failedAttempts !== null}
                  <div>
                    <dt>Failed attempts</dt>
                    <dd>{formatCount(failure.failedAttempts)}</dd>
                  </div>
                {/if}
                {#if failure.lastAt !== null}
                  <div>
                    <dt>Last attempt</dt>
                    <dd>
                      <time datetime={failure.lastAt}>
                        {formatTime(failure.lastAt)}
                      </time>
                    </dd>
                  </div>
                {/if}
                {#if failure.reply !== null}
                  <div>
                    <dt>Server's reply</dt>
                    <dd class="reply">
                      <UntrustedText value={failure.reply} full />
                    </dd>
                  </div>
                {/if}
              </Facts>
            </div>
          {/if}
          <!-- Pause and Resume are one button, so focus stays on it when
               the state changes its label. -->
          <div class="actions">
            <button
              class="button"
              type="button"
              disabled={source.state === "paused"}
              aria-disabled={busy !== null ? "true" : undefined}
              onclick={() => act("sync", source.id)}
            >
              Sync now
            </button>
            <button
              class="button"
              type="button"
              aria-disabled={busy !== null ? "true" : undefined}
              onclick={() =>
                act(source.state === "paused" ? "resume" : "pause", source.id)}
            >
              {source.state === "paused" ? "Resume" : "Pause"}
            </button>
          </div>
          <p class="action-line" role="status">{actionLine ?? ""}</p>
          <p class="visually-hidden" role="status">{announcement}</p>
        </div>
      </section>

      <section aria-labelledby="source">
        <h2 id="source">Source</h2>
        <div class="content">
          <MailboxFacts {source} />
        </div>
      </section>

      <section aria-labelledby="folders">
        <h2 id="folders">Folders</h2>
        <div class="content">
          <ul class="folders">
            {#each source.folders as folder (folder.name)}
              <li>
                <p class="folder">
                  {#if folder.unavailableSince !== null}
                    <span class="dot warn"></span>
                  {/if}
                  <span class="name">
                    <UntrustedText value={folder.name} />
                  </span>
                </p>
                {#if folder.unavailableSince !== null}
                  <p class="note">
                    Unavailable since
                    <time datetime={folder.unavailableSince}>
                      {formatTime(folder.unavailableSince)}
                    </time>
                  </p>
                {/if}
                {#if folder.renumberedAt !== null}
                  <p class="note">
                    Renumbered by the server
                    <time datetime={folder.renumberedAt}>
                      {formatTime(folder.renumberedAt)}
                    </time>, so MailArkiv collected it again
                  </p>
                {/if}
              </li>
            {/each}
          </ul>
          {#if unavailable}
            <div class="failure">
              <h3>{CATEGORY_WORDS.folder_unavailable.label}</h3>
              <Facts><CategoryFacts category="folder_unavailable" /></Facts>
            </div>
          {/if}
        </div>
      </section>

      <ProblemMessages
        id="waiting"
        title="Waiting for retry"
        list={source.messages.waitingForRetry}
      />
      <ProblemMessages
        id="not-archived"
        title="Not archived"
        list={source.messages.notArchived}
      />
    {/if}
  {/if}
</SourcePage>

<style>
  .failure {
    display: grid;
    gap: var(--space-12);
  }

  /* The failure's facts belong to the state line above them. */
  .content > .failure:nth-child(2) {
    margin-top: var(--space-4);
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-8);
    margin-top: var(--space-4);
  }

  .action-line {
    color: var(--text-2);
  }

  h3 {
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  /* A category's facts after a list sit apart from the last item, under
     their heading, as after a message list. */
  .folders + .failure {
    gap: var(--space-4);
    margin-top: var(--space-8);
  }

  /* Evidence an administrator reads in full, so it keeps the body colour.
     Mono marks it as the mail server's words, not MailArkiv's. */
  .reply {
    color: var(--text-1);
    font-family: var(--font-mono);
    font-variant-ligatures: none;
  }

  /* One track that may shrink, so a long folder name is cut, not widening
     the page. Folders sit 8 px apart, so each note stays with its own
     folder. */
  .folders {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-8);
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .folder {
    position: relative;
    display: flex;
    min-width: 0;
  }

  .name {
    display: inline-flex;
    min-width: 0;
    max-width: 100%;
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  /* The dot hangs in the gutter, so every folder name starts on one edge. */
  .dot {
    position: absolute;
    top: calc((var(--leading-body) - var(--dot-size)) / 2);
    left: calc(-1 * (var(--dot-size) + var(--space-8)));
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
  }

  .dot.warn {
    background: var(--state-warn);
  }

  .note {
    color: var(--text-3);
    font-size: var(--size-label);
    font-variant-numeric: tabular-nums;
    line-height: var(--leading-label);
  }

  @media (max-width: 720px) {
    /* A 16 px gutter is too narrow to hang the dot in. */
    .folder {
      align-items: center;
      gap: var(--space-8);
    }

    .dot {
      position: static;
      flex: none;
    }
  }
</style>
