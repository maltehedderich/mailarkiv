<script lang="ts">
  import { invalidateAll } from "$app/navigation";

  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import FullHash from "#lib/components/FullHash.svelte";
  import IntakeStatus from "#lib/components/IntakeStatus.svelte";
  import IntegrityStatus from "#lib/components/IntegrityStatus.svelte";
  import LicenseStatus from "#lib/components/LicenseStatus.svelte";
  import RebuildConfirm from "#lib/components/RebuildConfirm.svelte";
  import SearchStatus from "#lib/components/SearchStatus.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { formatCount } from "#lib/format/count.js";
  import { formatBytes } from "#lib/format/size.js";
  import { formatTime } from "#lib/format/time.js";
  import { problemTone } from "#lib/sources/describe.js";
  import { CATEGORY_WORDS } from "#lib/sources/words.js";
  import {
    CATEGORIES,
    RESTORED_NOTE,
    UNREFERENCED_MEANING,
    UNREFERENCED_NEXT_STEP,
  } from "#lib/status/categories.js";
  import { detailFacts } from "#lib/status/detail.js";
  import { groupCount, groupFailures } from "#lib/status/groups.js";
  import { findingsNote } from "#lib/status/integrity.js";
  import {
    CERTIFICATE_WORDS,
    EXPIRED_WORDS,
    EXPIRES_SOON_WORDS,
    groupRefusals,
    QUIET_WORDS,
    REFUSAL_WORDS,
  } from "#lib/status/smtp.js";
  import { focusHeadingOnRecovery } from "#lib/ui/focus.svelte.js";

  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();

  // This screen states what the server recorded. Its two actions never change
  // the archive: a rebuild changes only the search index, and an integrity
  // check only reads. It never sums the facts up as healthy.

  const loaded = $derived(
    data.session.kind === "ok" && data.status.kind === "ok",
  );

  // Try again went away with the failed-load block, so focus moves on purpose
  // instead of falling to the page.
  let heading: HTMLHeadingElement;
  focusHeadingOnRecovery(
    () => loaded,
    () => heading,
  );

  let confirm = $state<RebuildConfirm>();
  let searchHeading = $state<HTMLHeadingElement>();

  // The Rebuild button goes away once the running rebuild shows, so focus
  // goes to the section that shows it.
  async function rebuildStarted() {
    await invalidateAll();
    searchHeading?.focus();
  }
</script>

<svelte:head>
  <title>Status · MailArkiv</title>
</svelte:head>

<main>
  <header class="view-header">
    <h1 bind:this={heading} tabindex="-1">Status</h1>
  </header>

  <div class="view-body">
    {#if data.session.kind === "ok" && data.status.kind === "ok"}
      {const {
        startedAt,
        license,
        archive,
        processing,
        search,
        integrity,
        recovery,
        unreferenced,
        unreferencedTotal,
        failures,
        sources,
        smtp,
      } = $derived(data.status.value)}
      {const groups = $derived(groupFailures(failures))}
      {const refusals = $derived(groupRefusals(smtp.refused))}
      {const leftOut = $derived(findingsNote(data.status.value))}
      <!-- Three counts to compare, and no verdict on them. -->
      <section aria-labelledby="archive">
        <h2 id="archive">Archive</h2>
        <div class="content">
          <dl class="facts">
            <div>
              <dt>Captured</dt>
              <dd>{formatCount(archive.captured)}</dd>
            </div>
            <div>
              <dt>Indexed</dt>
              <dd>
                {archive.indexed === null
                  ? "Unknown"
                  : formatCount(archive.indexed)}
              </dd>
            </div>
            <div>
              <dt>Couldn't be read</dt>
              <dd>{formatCount(archive.unreadable)}</dd>
            </div>
          </dl>
        </div>
      </section>

      <!-- What the Status item counts comes next, because that count is why
           most people open this screen. -->
      <section aria-labelledby="problems">
        <h2 id="problems">Problems</h2>
        <div class="content">
          {#if groups.length > 0 || unreferencedTotal > 0 || sources.length > 0 || smtp.quiet.length > 0 || refusals.length > 0 || smtp.certificateProblem !== null || smtp.certificateExpiry !== null}
            <ul class="groups">
              <!-- A source's problem lasts until a sync clears it, so these
                   come before what happened since the start. The name links
                   to the source's page, which has the folder and the reply. -->
              {#each sources as source (source.id)}
                <li class="group">
                  <h3 class="state">
                    <span
                      class={[
                        "dot",
                        { warn: problemTone(source.category) === "warn" },
                      ]}
                    ></span>
                    <a class="name" href="/sources/{source.id}">
                      <UntrustedText value={source.name} />
                    </a>
                  </h3>
                  <p class="what">{CATEGORY_WORDS[source.category].label}</p>
                  <p class="when">
                    <span>
                      Since <time datetime={source.since}>
                        {formatTime(source.since)}
                      </time>
                    </span>
                    {#if source.failedAttempts !== null}
                      <span>
                        {formatCount(source.failedAttempts)}
                        {source.failedAttempts === 1
                          ? "failed attempt"
                          : "failed attempts"}
                      </span>
                    {/if}
                  </p>
                </li>
              {/each}
              {#if smtp.quiet.length > 0}
                <li class="group">
                  <h3 class="state">
                    <span class="dot warn"></span>
                    <span class="name">{QUIET_WORDS.name}</span>
                    {#if smtp.quiet.length > 1}
                      <span class="count">
                        {formatCount(smtp.quiet.length)} sources
                      </span>
                    {/if}
                  </h3>
                  <p class="what">{QUIET_WORDS.meaning}</p>
                  <p class="next">{QUIET_WORDS.nextStep}</p>
                  <ul class="events">
                    {#each smtp.quiet as source (source.id)}
                      <li>
                        <p class="when">
                          <a class="source" href="/sources/smtp/{source.id}">
                            <UntrustedText value={source.name} />
                          </a>
                          <span>
                            {source.lastDeliveryAt === null
                              ? "Nothing delivered yet, added"
                              : "Last delivery"}
                            <time datetime={source.since}>
                              {formatTime(source.since)}
                            </time>
                          </span>
                        </p>
                      </li>
                    {/each}
                  </ul>
                </li>
              {/if}
              {#if smtp.certificateProblem !== null}
                {const { since } = $derived(smtp.certificateProblem)}
                <li class="group">
                  <h3 class="state">
                    <span class="dot warn"></span>
                    <span class="name">{CERTIFICATE_WORDS.name}</span>
                  </h3>
                  <p class="what">{CERTIFICATE_WORDS.meaning}</p>
                  <p class="next">{CERTIFICATE_WORDS.nextStep}</p>
                  <p class="when">
                    <span>
                      Since <time datetime={since}>{formatTime(since)}</time>
                    </span>
                  </p>
                </li>
              {/if}
              {#if smtp.certificateExpiry !== null}
                {const { expiresAt, expired } = $derived(
                  smtp.certificateExpiry,
                )}
                {const words = $derived(
                  expired ? EXPIRED_WORDS : EXPIRES_SOON_WORDS,
                )}
                <li class="group">
                  <h3 class="state">
                    <span class={["dot", { warn: !expired }]}></span>
                    <span class="name">{words.name}</span>
                  </h3>
                  <p class="what">{words.meaning}</p>
                  <p class="next">{words.nextStep}</p>
                  <p class="when">
                    <span>
                      {expired ? "Expired" : "Expires"}
                      <time datetime={expiresAt}>{formatTime(expiresAt)}</time>
                    </span>
                  </p>
                </li>
              {/if}
              {#each refusals as { reason, entries } (reason)}
                {const words = $derived(REFUSAL_WORDS[reason])}
                <li class="group">
                  <h3 class="state">
                    <span class="dot"></span>
                    <span class="name">{words.name}</span>
                  </h3>
                  <p class="what">{words.meaning}</p>
                  <p class="next">{words.nextStep}</p>
                  <ul class="events">
                    {#each entries as entry (entry.source?.id)}
                      <li>
                        <p class="when">
                          {#if entry.source !== null}
                            <!-- Not a link, because the source may have been
                                 removed since. -->
                            <span class="source">
                              <span class="visually-hidden">
                                {"Source "}
                              </span><UntrustedText value={entry.source.name} />
                            </span>
                          {/if}
                          <span>
                            {#if entry.count > 1}
                              {formatCount(entry.count)} times, last
                            {/if}
                            <time datetime={entry.lastAt}>
                              {formatTime(entry.lastAt)}
                            </time>
                          </span>
                        </p>
                      </li>
                    {/each}
                  </ul>
                </li>
              {/each}
              {#each groups as group (group.key)}
                {const words = $derived(CATEGORIES[group.category])}
                {const count = $derived(groupCount(group, data.status.value))}
                <li class="group">
                  <h3 class="state">
                    <span class={["dot", { warn: group.restored }]}></span>
                    <span class="name">
                      {words.name}{group.restored ? ", restored" : ""}
                    </span>
                    {#if count !== null}
                      <span class="count">{count}</span>
                    {/if}
                  </h3>
                  <p class="what">{words.meaning}</p>
                  <p class="next">
                    {group.restored ? RESTORED_NOTE : words.nextStep}
                  </p>
                  <!-- A failure that names a message links to the message
                       view, which has Delete and History. The hash names the
                       original's file, so it shows in full. -->
                  <ol class="events">
                    {#each group.events as event, index (index)}
                      <li class={{ full: event.contentHash !== null }}>
                        <p class="when">
                          <time datetime={event.at}>
                            {formatTime(event.at)}
                          </time>
                          {#if event.repeats > 1}
                            <!-- The server keeps a run of one failure as one
                                 event, from its first time to its last. -->
                            <span>
                              {formatCount(event.repeats)} times, last
                              <time datetime={event.lastAt}>
                                {formatTime(event.lastAt)}
                              </time>
                            </span>
                          {/if}
                          {#each detailFacts(event.detail) as fact (fact)}
                            <span>{fact}</span>
                          {/each}
                          {#if event.source !== null}
                            <!-- A message event names its source, never the
                                 folder or the message. -->
                            <span class="source">
                              <span class="visually-hidden">
                                {"Source "}
                              </span><UntrustedText value={event.source.name} />
                            </span>
                          {/if}
                          {#if event.messageId !== null}
                            <a href="/?open={event.messageId}">
                              Message {event.messageId}
                            </a>
                          {/if}
                          {#if event.capturedAt !== null}
                            <span>
                              Captured <time datetime={event.capturedAt}>
                                {formatTime(event.capturedAt)}
                              </time>
                            </span>
                          {/if}
                          {#if event.size !== null}
                            <span>{formatBytes(event.size)}</span>
                          {/if}
                        </p>
                        {#if event.contentHash !== null}
                          <FullHash hash={event.contentHash} />
                        {/if}
                      </li>
                    {/each}
                  </ol>
                </li>
              {/each}
              {#if unreferencedTotal > 0}
                <li class="group">
                  <h3 class="state">
                    <span class="dot warn"></span>
                    <span class="name">
                      {unreferencedTotal === 1
                        ? "Unreferenced original"
                        : "Unreferenced originals"}
                    </span>
                    {#if unreferencedTotal > 1}
                      <span class="count">
                        {formatCount(unreferencedTotal)}
                      </span>
                    {/if}
                  </h3>
                  <p class="what">{UNREFERENCED_MEANING}</p>
                  <p class="next">{UNREFERENCED_NEXT_STEP}</p>
                  <ul class="events">
                    {#each unreferenced as original (original.contentHash)}
                      <li class="full">
                        <p class="when">{formatBytes(original.size)}</p>
                        <FullHash hash={original.contentHash} />
                      </li>
                    {/each}
                  </ul>
                </li>
              {/if}
            </ul>
          {:else if leftOut === null}
            <p class="value">
              No failures and no unreferenced originals since the latest start.
            </p>
          {/if}
          {#if leftOut !== null}
            <p class="note">{leftOut}</p>
          {/if}
        </div>
      </section>

      <!-- Right after Problems, because the Status item counts a license that
           needs someone to act, and Problems doesn't list it. -->
      {#if license !== null}
        <section aria-labelledby="license">
          <h2 id="license">License</h2>
          <div class="content">
            <LicenseStatus
              {license}
              licensed={{
                provider: data.session.value.signIn !== undefined,
                accessLog: data.session.value.accessLog !== undefined,
              }}
            />
          </div>
        </section>
      {/if}

      <section aria-labelledby="integrity">
        <h2 id="integrity">Integrity</h2>
        <div class="content">
          <IntegrityStatus check={integrity} />
        </div>
      </section>

      <section aria-labelledby="search">
        <h2 id="search" bind:this={searchHeading} tabindex="-1">Search</h2>
        <div class="content">
          <SearchStatus {search} onrebuild={() => confirm?.open()} />
        </div>
      </section>

      <!-- Messages processing read in part or couldn't read have their own
           list, and aren't counted as problems. -->
      <section aria-labelledby="processing">
        <h2 id="processing">Processing</h2>
        <div class="content">
          <dl class="facts">
            <div>
              <dt>Not processed yet</dt>
              <dd>{formatCount(processing.notProcessed)}</dd>
            </div>
            <div>
              <dt>Processed with problems</dt>
              <dd>{formatCount(processing.processedWithProblems)}</dd>
            </div>
            <!-- Last, because it isn't another state: these messages already
                 have a result, and count by it meanwhile. -->
            <div>
              <dt>Waiting to be read again</dt>
              <dd>{formatCount(processing.rereads)}</dd>
            </div>
          </dl>
          {#if processing.pendingDeletions}<p role="status">
              {formatCount(processing.pendingDeletions)} pending deletion{processing.pendingDeletions ===
              1
                ? ""
                : "s"}.
              {#if processing.cleanupFailures}MailArkiv couldn't remove {formatCount(
                  processing.cleanupFailures,
                )} stored original{processing.cleanupFailures === 1 ? "" : "s"}.
                Check storage permissions. Cleanup retries automatically.{:else}Check
                search and indexing if progress stops.{/if}
            </p>{/if}
          {#if processing.processedWithProblems > 0 || archive.unreadable > 0}
            <p><a href="/problems">Processing problems</a></p>
          {/if}
        </div>
      </section>

      <section aria-labelledby="intake">
        <h2 id="intake">SMTP intake</h2>
        <div class="content">
          <IntakeStatus {smtp} />
        </div>
      </section>

      <section aria-labelledby="recovery">
        <h2 id="recovery">Recovery</h2>
        <div class="content">
          {#if recovery.tempFilesRemoved === 0 && recovery.tempFilesNotRemoved === 0 && recovery.unreferencedFound === 0}
            <p class="value">
              Found no leftover temporary files and no unreferenced originals.
            </p>
          {:else}
            <dl class="facts">
              <div>
                <dt>Temporary files removed</dt>
                <dd>{formatCount(recovery.tempFilesRemoved)}</dd>
              </div>
              <div>
                <dt>Temporary files not removed</dt>
                <dd>{formatCount(recovery.tempFilesNotRemoved)}</dd>
              </div>
              <div>
                <dt>Unreferenced originals found</dt>
                <dd>{formatCount(recovery.unreferencedFound)}</dd>
              </div>
            </dl>
          {/if}
          <p class="note">
            Finished at
            <time datetime={recovery.finishedAt}>
              {formatTime(recovery.finishedAt)}
            </time>
          </p>
        </div>
      </section>

      <!-- Scope and start time belong in a footnote: they qualify
           everything above rather than leading it. -->
      <p class="scope">
        This screen covers only the time since the server started at
        <time datetime={startedAt}>{formatTime(startedAt)}</time>. Older
        failures are in the server log.
        {#if sources.length > 0}
          A source stays listed until a sync clears its problem, even one that
          began before the start.
        {/if}
        {#if smtp.quiet.length > 0}
          A quiet source stays listed until its next delivery or its removal.
        {/if}
      </p>

      <RebuildConfirm bind:this={confirm} onstarted={rebuildStarted} />
    {:else}
      <FailedLoad />
    {/if}
  </div>
</main>

<style>
  /* One label column for the whole screen, with a line between sections.
     Section headings and fact labels share it, so every state word, value,
     and line of text starts on one edge, and every state dot hangs in the
     gutter before that edge. 200 px fits the longest label, "Unreferenced
     originals found". */
  section {
    display: grid;
    grid-template-columns: 200px minmax(0, 1fr);
    align-items: baseline;
    gap: var(--space-8) var(--space-16);
    padding: var(--space-16) 0;
  }

  /* The view header's line already sits above the first section. */
  section:first-child {
    padding-top: 0;
  }

  section + section {
    border-top: 1px solid var(--line);
  }

  h2 {
    grid-column: 1;
    color: var(--text-2);
    font-weight: var(--weight-medium);
  }

  /* A section's content sits in the value column, beside its heading or
     below it. Facts span both columns, so their labels line up under the
     heading. The Search section's parts come from SearchStatus, so these
     rules reach into it. */
  .content {
    display: contents;
  }

  .content > :global(*) {
    grid-column: 2;
    min-width: 0;
  }

  .content > :global(.facts) {
    grid-column: 1 / -1;
  }

  .value {
    color: var(--text-1);
  }

  time,
  dd,
  .count {
    font-variant-numeric: tabular-nums;
  }

  /* A line breaks before a time, never inside it. */
  time {
    white-space: nowrap;
  }

  .note {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  ul,
  ol {
    display: grid;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .groups {
    gap: var(--space-24);
  }

  /* One track that may shrink, so a long source name is cut, not widening
     the page. */
  .group {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-4);
  }

  /* The name, with how many times it happened. Its dot hangs in the gutter,
     so the name and the lines under it start on one edge. */
  .state {
    position: relative;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0 var(--space-8);
  }

  .name {
    font-weight: var(--weight-medium);
  }

  /* A source name, cut in its middle when the line is too narrow. */
  a.name {
    display: inline-flex;
    min-width: 0;
    max-width: 100%;
  }

  .count {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  /* Centred on the name's line. */
  .dot {
    position: absolute;
    top: calc((var(--leading-body) - var(--dot-size)) / 2);
    left: calc(-1 * (var(--dot-size) + var(--space-8)));
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
    background: var(--state-bad);
  }

  .dot.warn {
    background: var(--state-warn);
  }

  .what,
  .next {
    max-width: 68ch;
    text-wrap: pretty;
  }

  .what {
    color: var(--text-2);
  }

  .next {
    color: var(--text-3);
  }

  /* As far below the text as a list of events. */
  .next + .when {
    margin-top: var(--space-8);
  }

  /* Each time it happened, one line each, so a long run of the same failure
     stays short. A full hash takes more room, so it gets some around it. */
  .events {
    gap: var(--space-4);
    margin-top: var(--space-8);
  }

  .events li {
    display: grid;
    gap: var(--space-4);
  }

  .events li.full:not(:first-child),
  .events li.full + li {
    margin-top: var(--space-8);
  }

  /* A source name is untrusted text in --text-1, cut in its middle when the
     line is too narrow. */
  .source {
    min-width: 0;
    max-width: 100%;
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  /* A quiet source's name links to its page. */
  a.source {
    display: inline-flex;
    color: var(--accent);
  }

  /* 24 px from one link to the next, so each can be hit (WCAG 2.5.8). */
  .events:has(a.source) {
    gap: var(--space-8);
  }

  .when {
    display: flex;
    flex-wrap: wrap;
    gap: 0 var(--space-12);
    color: var(--text-3);
    font-size: var(--size-label);
    font-variant-numeric: tabular-nums;
    line-height: var(--leading-label);
  }

  /* Each row takes the section's two columns. */
  dl {
    display: grid;
    grid-template-columns: subgrid;
    row-gap: var(--space-4);
    margin: 0;
  }

  .facts > div {
    grid-column: 1 / -1;
    display: grid;
    grid-template-columns: subgrid;
  }

  dt {
    color: var(--text-3);
  }

  dd {
    margin: 0;
    color: var(--text-1);
  }

  /* Small, under a line, because it qualifies the sections above. */
  .scope {
    padding-top: var(--space-16);
    border-top: 1px solid var(--line);
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  /* 16 px gutters, and each label moves above its content. */
  @media (max-width: 720px) {
    section {
      grid-template-columns: minmax(0, 1fr);
    }

    .content > :global(*) {
      grid-column: 1;
    }

    /* No gutter to hang it in, so the dot comes back into the line. */
    .dot {
      position: static;
      flex: none;
    }

    a.name {
      max-width: calc(100% - var(--dot-size) - var(--space-8));
    }

    /* An event's facts wrap here, so each run needs room from the next. */
    .events {
      gap: var(--space-8);
    }

    dl {
      grid-template-columns: minmax(0, 1fr);
    }

    .facts > div {
      grid-template-columns: minmax(0, 1fr) auto;
    }

    .facts dd {
      text-align: right;
    }
  }
</style>
