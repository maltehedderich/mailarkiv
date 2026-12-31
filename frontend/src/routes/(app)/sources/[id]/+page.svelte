<script lang="ts">
  import { goto, invalidate } from "$app/navigation";
  import { page } from "$app/state";

  import {
    pauseImapSource,
    removeImapSource,
    resumeImapSource,
    startOAuthSignIn,
    syncImapSource,
    type ImapSourceDetail,
    type ImapSourceState,
  } from "#lib/api.js";
  import CategoryFacts from "#lib/components/CategoryFacts.svelte";
  import EditMailbox from "#lib/components/EditMailbox.svelte";
  import Facts from "#lib/components/Facts.svelte";
  import GoogleAddressNotice from "#lib/components/GoogleAddressNotice.svelte";
  import ProblemMessages from "#lib/components/ProblemMessages.svelte";
  import RemoveSource from "#lib/components/RemoveSource.svelte";
  import MailboxFacts from "#lib/components/MailboxFacts.svelte";
  import SourcePage from "#lib/components/SourcePage.svelte";
  import MailboxState from "#lib/components/MailboxState.svelte";
  import Time from "#lib/components/Time.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { formatCount } from "#lib/format/count.js";
  import { signInPath } from "#lib/session.js";
  import { reloadDelay, SOURCES_DATA } from "#lib/sources/describe.js";
  import { googleAccepts } from "#lib/sources/google.js";
  import { needsNewPassword } from "#lib/sources/form.js";
  import { rememberSource } from "#lib/sources/google-sign-in.js";
  import {
    CATEGORY_WORDS,
    clientRefused,
    STATE_WORDS,
  } from "#lib/sources/words.js";

  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();

  const loaded = $derived(
    data.session.kind === "ok" && data.source.kind === "ok",
  );

  // The address opens the edit drawer, so Back closes it and a reload opens it
  // again. ?edit=password opens it at the password.
  const edit = $derived(page.url.searchParams.get("edit"));
  const editing = $derived(edit !== null);
  let editLink: HTMLAnchorElement | undefined = $state();

  // The page shows a failed reload, such as the one after Pause, but the open
  // form keeps the source as it last loaded, and with it what was typed.
  let kept: ImapSourceDetail | null = null;
  const edited = $derived.by(() => {
    if (loaded && data.source.kind === "ok") kept = data.source.value;
    else if (!editing || String(kept?.id) !== page.params.id) kept = null;
    return kept;
  });

  // While the source syncs, reload so its archived count climbs, and once its
  // next sync is due, so a page left open doesn't show old times. Each load
  // gives a new result, so the next timer starts only once the last load
  // has finished. Not while editing: a failed load would take the form.
  // A failed reload shows the failed-load block, not the old counts, which
  // could show a sync that has already ended.
  $effect(() => {
    const result = data.source;
    if (editing || result.kind !== "ok") return;
    const delay = reloadDelay(result.value, Date.now());
    if (delay === null) return;
    const timer = setTimeout(() => void invalidate(SOURCES_DATA), delay);
    return () => clearTimeout(timer);
  });

  // Browsers delay timers in a hidden tab and stop them during sleep. The
  // network can come back after the page, when a first reload is already on its
  // way and about to fail.
  function shownAgain() {
    if (document.visibilityState !== "visible") return;
    if (editing || data.source.kind !== "ok") return;
    void invalidate(SOURCES_DATA);
  }

  type Action = "sync" | "pause" | "resume";
  const ACTION_NAMES: Record<Action, string> = {
    sync: "Sync now",
    pause: "Pause",
    resume: "Resume",
  };

  let busy: Action | "connect" | null = $state(null);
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

  const accepted = $derived(googleAccepts(page.url.origin));

  // The mailbox's owner signs in at Google again, and the page Google sends the
  // browser back to opens this one once the source has its new access.
  async function connectAgain(id: number) {
    if (busy !== null || !accepted) return;
    busy = "connect";
    actionLine = null;
    const result = await startOAuthSignIn(id);
    switch (result.kind) {
      case "ok":
        rememberSource(id);
        // Still busy until Google's page replaces this one.
        window.location.assign(result.value);
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "no_oauth_client":
        actionLine =
          "No Google client is set up, or its secret can't be decrypted with the server's key. Enter it under Sources, with Change Google client.";
        break;
      case "no_key":
        actionLine =
          "Collection needs the server's key, and the server started without one.";
        break;
      case "unavailable":
        actionLine =
          "Connect again didn't finish. Try again. If this repeats, check the server log.";
    }
    busy = null;
  }

  let removal: RemoveSource | undefined = $state();

  // Leaves the drawer's address, which closes the drawer if it's still open.
  async function closed() {
    const path = page.url.pathname;
    if (editing) await goto(path, { reset: false });
    // Or the form was opened again meanwhile.
    if (editing || page.url.pathname !== path) return;
    // Closing gave focus back to the link that opened the drawer. After a
    // direct address there is none.
    if (document.activeElement === document.body) editLink?.focus();
    // Nothing was loaded meanwhile, and a save without an answer may have
    // changed the source.
    await invalidate(SOURCES_DATA);
  }

  async function saved() {
    await invalidate(SOURCES_DATA);
    await goto(page.url.pathname, {
      reset: false,
      state: { news: "Changes saved." },
    });
  }
</script>

<svelte:document onvisibilitychange={shownAgain} />
<svelte:window ononline={shownAgain} />

{#snippet actions()}
  {#if data.source.kind === "ok"}
    {const source = $derived(data.source.value)}
    <!-- Focus stays on the link, so the drawer gives it back there. -->
    <a
      bind:this={editLink}
      class="button"
      href="?edit"
      data-sveltekit-reset="false"
    >
      Edit
    </a>
    <button class="button" type="button" onclick={() => removal?.open()}>
      Remove
    </button>
    <RemoveSource
      bind:this={removal}
      name={source.name}
      remove={() => removeImapSource(String(source.id))}
    >
      <p>
        Collection from this mailbox stops, and its stored
        {source.signIn === "google" ? "access" : "password"} is deleted. The messages
        it collected stay in the archive, and their history still names this source.
      </p>
      {#if source.signIn === "google"}
        <p>
          Google goes on listing MailArkiv among the owner's connected apps
          until the owner removes it there.
        </p>
      {/if}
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
    {const reconnects = $derived(
      source.signIn === "google" && source.state === "needs_attention",
    )}
    <!-- Connecting again would fail the same way until the client works. -->
    {const badClient = $derived(
      reconnects && clientRefused(source.failure?.reply ?? null),
    )}
    <section aria-labelledby="state">
      <h2 id="state">State</h2>
      <div class="content">
        <MailboxState {source} />
        {#if source.state === "limit_reached"}
          <div class="limit">
            <p>
              Google locks the owner out of an account that downloads too much
              mail in a day, so MailArkiv stopped before that. It goes on where
              it stopped, with the oldest mail first.
            </p>
            <p class="next">
              Keep new mail in the mailbox until MailArkiv has caught up.
            </p>
          </div>
        {/if}
        {#if source.failure !== null}
          {const failure = $derived(source.failure)}
          <!-- The state line already names the category, so the failure
                 adds only facts: what it means, then the evidence. -->
          <div class="failure">
            <Facts>
              <CategoryFacts
                category={failure.category}
                signIn={source.signIn}
                reply={failure.reply}
              />
            </Facts>
            <Facts>
              <div>
                <dt>Failing since</dt>
                <dd>
                  <Time at={failure.since} />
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
                    <Time at={failure.lastAt} />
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
        {#if reconnects && !accepted}
          <GoogleAddressNotice id="address" />
        {/if}
        <!-- Pause and Resume are one button, so focus stays on it when
             the state changes its label. -->
        <div class="actions">
          <button
            class="button"
            type="button"
            disabled={source.state === "paused" ||
              source.state === "limit_reached"}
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
          {#if needsNewPassword(source, data.hasKey)}
            <a
              class="button primary"
              href="?edit=password"
              data-sveltekit-reset="false"
            >
              Enter new password
            </a>
          {/if}
          {#if badClient}
            <a class="button primary" href="/sources?add=google-client">
              Change Google client
            </a>
          {/if}
          {#if reconnects}
            <!-- aria-disabled also at an address that Google won't accept, so
                 the keyboard reaches the button and a screen reader says why
                 it's off. -->
            <button
              class={["button", { primary: !badClient }]}
              type="button"
              aria-disabled={busy !== null || !accepted ? "true" : undefined}
              aria-describedby={accepted ? undefined : "address"}
              onclick={() => connectAgain(source.id)}
            >
              {busy === "connect" ? "Opening Google…" : "Connect again"}
            </button>
          {/if}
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

    <!-- Before the folders, whose list can be long. -->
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
                  <Time at={folder.unavailableSince} />
                </p>
              {/if}
              {#if folder.renumberedAt !== null}
                <p class="note">
                  Renumbered by the server
                  <Time at={folder.renumberedAt} />, so MailArkiv collected it
                  again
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
  {/if}
</SourcePage>

{#if edited !== null}
  <EditMailbox
    source={edited}
    open={editing}
    atPassword={edit === "password"}
    onsaved={saved}
    onclose={closed}
  />
{/if}

<style>
  .failure {
    display: grid;
    gap: var(--space-12);
  }

  /* The failure's facts belong to the state line above them. */
  .content > .failure:nth-child(2) {
    margin-top: var(--space-4);
  }

  .limit {
    display: grid;
    gap: var(--space-4);
    color: var(--text-2);
  }

  .limit .next {
    color: var(--text-3);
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
