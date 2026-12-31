<script lang="ts">
  import { goto } from "$app/navigation";
  import { page as current } from "$app/state";

  import {
    filterHref,
    isFiltered,
    type AccessFilter,
  } from "#lib/access-log/filter.js";
  import {
    actionWords,
    ACTORS,
    CLOSED,
    matchWords,
    OFF,
    OUTCOMES,
  } from "#lib/access-log/words.js";
  import { accessLogFileAddress } from "#lib/api.js";
  import AccessFilters from "#lib/components/AccessFilters.svelte";
  import AccessLogDownload from "#lib/components/AccessLogDownload.svelte";
  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import ListHeader from "#lib/components/ListHeader.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { REMOVED } from "#lib/format/row.js";
  import { formatListDate, formatTime } from "#lib/format/time.js";
  import { focusHeadingOnRecovery } from "#lib/ui/focus.svelte.js";

  import type { PageProps } from "./$types";

  // Who did what, a page at a time, narrowed by the filter in the address. The
  // pointer on a time shows its seconds and offset, for comparing with other
  // systems' logs.

  let { data }: PageProps = $props();

  const page = $derived(
    data.session.kind === "ok" && data.log.kind === "ok"
      ? data.log.value
      : null,
  );
  const title = $derived(
    page !== null && page.page > 1
      ? `Access log, page ${page.page}`
      : "Access log",
  );
  const notes = $derived(
    Object.entries(OUTCOMES).flatMap(([outcome, { note }]) =>
      note !== undefined &&
      page?.items.some((record) => record.outcome === outcome)
        ? [note]
        : [],
    ),
  );

  let downloadFailure = $state<{ what: string; next: string } | null>(null);

  // Focus stays on the chip, whose editor has just closed.
  function applyFilter(changes: Partial<AccessFilter>) {
    downloadFailure = null;
    void goto(filterHref(current.url, changes), { reset: false });
  }

  let heading = $state<HTMLHeadingElement>();
  focusHeadingOnRecovery(
    () => page !== null,
    () => heading,
  );
</script>

<svelte:head>
  <title>{title} · MailArkiv</title>
</svelte:head>

<main>
  <ListHeader
    title="Access log"
    pager={page !== null && page.total > 0 ? page : null}
    bind:heading
  >
    {#snippet actions()}
      {#if page !== null}
        <AccessLogDownload
          address={accessLogFileAddress(data.query)}
          onfailure={(words) => (downloadFailure = words)}
        />
      {/if}
    {/snippet}
  </ListHeader>

  <div class="view-body body">
    {#if data.session.kind === "ok" && data.log.kind === "closed"}
      <div class="notice">
        <p class="what">{CLOSED.what}</p>
        <p class="next">{CLOSED.next}</p>
      </div>
    {:else if data.session.kind === "ok" && data.log.kind === "off"}
      <p class="intro">{OFF}</p>
    {:else if page === null}
      <FailedLoad />
    {:else}
      <p class="intro">Who did what in this archive, newest first.</p>
      <AccessFilters
        filter={data.filter}
        accounts={page.accounts}
        onapply={applyFilter}
      />
      {#if downloadFailure !== null}
        <p role="status">
          <span class="problem">{downloadFailure.what}</span>
          <span class="next">{downloadFailure.next}</span>
        </p>
      {/if}
      {#if isFiltered(data.filter)}
        <p class="intro" role="status">{matchWords(page.total)}</p>
      {/if}
      <div class={["table", { empty: page.total === 0 }]}>
        <!-- Screen readers get no column names, since the values name
             themselves. -->
        <div class="heads" aria-hidden="true">
          <span>Time</span>
          <span>Person</span>
          <span>Action</span>
          <span>Outcome</span>
        </div>
        <ul aria-label="Access log">
          {#each page.items as record (record.id)}
            {const outcome = $derived(OUTCOMES[record.outcome])}
            {const action = $derived(actionWords(record))}
            <li>
              <time
                datetime={record.recordedAt}
                title={formatTime(record.recordedAt)}
              >
                {formatListDate(record.recordedAt)}
              </time>
              <!-- In full, however long, because it says who. -->
              <span class="person">
                {#if record.actor === "person"}<bdi>
                    {record.accountEmail}
                  </bdi>{:else}{ACTORS[record.actor]}{/if}
              </span>
              <span class="action">
                {action.verb}
                {#if action.about.kind === "words"}
                  {action.about.text}
                {:else if action.about.kind === "message"}
                  <a class="message" href="/?open={action.about.id}">
                    message {action.about.id}
                  </a>
                {:else if action.about.kind === "account"}
                  {action.about.what}
                  <bdi class="name">{action.about.email}</bdi>
                {:else if action.about.kind === "source"}
                  {action.about.what}
                  {#if action.about.href === null}
                    <span class="name">
                      <UntrustedText value={action.about.name} full />
                    </span>
                  {:else}
                    <a href={action.about.href}>
                      <UntrustedText value={action.about.name} full />
                    </a>
                  {/if}
                  {#if action.about.removed}{REMOVED}{/if}
                {/if}
              </span>
              <span class="outcome">
                <span class="dot {outcome.tone}"></span>{outcome.word}
              </span>
            </li>
          {/each}
        </ul>
      </div>
      {#if notes.length > 0}
        <div class="notes">
          {#each notes as note (note)}
            <p>{note}</p>
          {/each}
        </div>
      {/if}
    {/if}
  </div>
</main>

<style>
  .body {
    display: grid;
    gap: var(--space-16);
  }

  .intro {
    color: var(--text-3);
    text-wrap: pretty;
  }

  /* The time is as wide as the Messages list's date, and the widest outcome
     takes 60 px beside its dot. */
  .table {
    display: grid;
    grid-template-columns:
      120px minmax(0, 2fr) minmax(0, 3fr)
      calc(var(--dot-size) + var(--space-8) + 60px);
    column-gap: var(--space-16);
  }

  /* The line above says that no record matches. */
  .table.empty {
    display: none;
  }

  .next {
    color: var(--text-3);
  }

  .heads,
  ul,
  li {
    display: grid;
    grid-template-columns: subgrid;
    grid-column: 1 / -1;
  }

  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .heads {
    align-items: center;
    height: var(--space-32);
    color: var(--text-3);
    font-size: var(--size-label);
    font-weight: var(--weight-medium);
    line-height: var(--leading-label);
  }

  /* An address that wraps makes its row taller, and the others stay on its
     first line. */
  li {
    align-items: baseline;
    align-content: center;
    min-height: var(--row-height);
    padding-block: var(--space-8);
  }

  time {
    color: var(--text-3);
    font-size: var(--size-label);
    white-space: nowrap;
  }

  .person {
    font-weight: var(--weight-medium);
    overflow-wrap: anywhere;
  }

  .action {
    min-width: 0;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }

  .message {
    white-space: nowrap;
  }

  /* Names can hold any character, so their colour marks where they end. */
  .name {
    color: var(--text-1);
  }

  .outcome {
    display: flex;
    align-items: baseline;
    gap: var(--space-8);
    color: var(--text-2);
    white-space: nowrap;
  }

  .dot {
    flex: none;
    align-self: center;
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
    background: var(--text-4);
  }

  .dot.ok {
    background: var(--state-ok);
  }

  .dot.warn {
    background: var(--state-warn);
  }

  .dot.bad {
    background: var(--state-bad);
  }

  .notes {
    display: grid;
    gap: var(--space-4);
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    text-wrap: pretty;
  }

  /* Two lines: what happened and how it ended, then who and when. */
  @media (max-width: 1040px) {
    .table {
      grid-template-columns: minmax(0, 1fr) auto;
    }

    .heads {
      display: none;
    }

    li {
      row-gap: var(--space-2);
    }

    li:not(:last-child) {
      border-bottom: 1px solid var(--line);
    }

    .action {
      grid-area: 1 / 1;
    }

    .outcome {
      grid-area: 1 / 2;
      justify-self: end;
    }

    .person {
      grid-area: 2 / 1;
    }

    time {
      grid-area: 2 / 2;
      justify-self: end;
    }
  }

  /* The time under the person, so a long address keeps the whole width. */
  @media (max-width: 720px) {
    .person {
      grid-column: 1 / -1;
    }

    time {
      grid-area: 3 / 1 / auto / -1;
      justify-self: start;
    }
  }
</style>
