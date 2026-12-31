<script lang="ts">
  import ChevronRightIcon from "~icons/lucide/chevron-right";
  import FolderIcon from "~icons/lucide/folder";
  import NetworkIcon from "~icons/lucide/network";

  import { goto, invalidate } from "$app/navigation";
  import { page } from "$app/state";

  import type { ImapSource, SmtpSource } from "#lib/api.js";
  import AddGoogleMailbox from "#lib/components/AddGoogleMailbox.svelte";
  import AddMailServer from "#lib/components/AddMailServer.svelte";
  import AddMailbox from "#lib/components/AddMailbox.svelte";
  import DeliveryFacts from "#lib/components/DeliveryFacts.svelte";
  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import IntakeOff from "#lib/components/IntakeOff.svelte";
  import MailboxFacts from "#lib/components/MailboxFacts.svelte";
  import MailboxState from "#lib/components/MailboxState.svelte";
  import StateLine from "#lib/components/StateLine.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { formatCount } from "#lib/format/count.js";
  import { formatTimeToday, untilMidnight } from "#lib/format/time.js";
  import {
    KEY_GUIDE_URL,
    REFRESH_MS,
    SOURCES_DATA,
  } from "#lib/sources/describe.js";
  import { QUIET_WORDS } from "#lib/status/smtp.js";
  import { isPlainClick } from "#lib/ui/click.js";
  import { focusHeadingOnRecovery } from "#lib/ui/focus.svelte.js";

  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();

  // Each source shows its times, nearly always today's, and their dates hid
  // the minutes that differ. So the list drops today's date, and a source's
  // page keeps it. At midnight the day changes, and today's times must take
  // their date back.
  let now = $state(new Date());
  $effect(() => {
    const timer = setTimeout(() => (now = new Date()), untilMidnight(now));
    return () => clearTimeout(timer);
  });
  const format = $derived((rfc3339: string) => formatTimeToday(rfc3339, now));

  const loaded = $derived(
    data.session.kind === "ok" && data.sources.kind === "ok",
  );

  /** What each add drawer's address has after `add=`. */
  type Kind = "" | "google" | "smtp";
  const ADDRESSES: Record<Kind, string> = {
    "": "/sources?add",
    google: "/sources?add=google",
    smtp: "/sources?add=smtp",
  };

  // Collection and SMTP intake are independent. When one is off, a notice says
  // why, and nothing offers to add its kind of source.
  const canCollect = $derived(
    data.sources.kind === "ok" && data.sources.value.collection === "available",
  );
  const canReceive = $derived(
    data.sources.kind === "ok" && data.sources.value.intake === "listening",
  );

  // The address opens an add drawer, so Back closes it and the address can be
  // shared.
  const asked = $derived(page.url.searchParams.get("add"));

  // A plain click keeps focus on the link, so the drawer gives it back there.
  // Other clicks open the address as the browser would.
  function openAdd(event: MouseEvent, kind: Kind) {
    if (!isPlainClick(event)) return;
    event.preventDefault();
    void goto(ADDRESSES[kind], { reset: false });
  }

  // The drawer has closed, by Escape, Close, Cancel, or Back.
  async function closeAdd(kind: Kind) {
    if (page.url.pathname !== "/sources") return;
    if (asked === kind) await goto("/sources", { reset: false });
    // Closing after a direct address or a scrim click may leave focus on
    // the document. Restore it after navigation has finished too.
    if (page.url.pathname === "/sources" && asked === null) {
      document
        .querySelector<HTMLElement>(`main a[href="${ADDRESSES[kind]}"]`)
        ?.focus();
    }
    // A save that didn't finish may still have added the source, or found that
    // intake is off. Either can take the focused link away.
    await invalidate(SOURCES_DATA);
    if (document.activeElement === document.body) heading?.focus();
  }

  /** How many networks a row names before it counts the rest. */
  const NETWORKS_SHOWN = 3;

  // While a source syncs, reload so its archived count climbs, and while a
  // mail server hasn't delivered yet, so its first delivery shows. Each load
  // gives a new result, so the next timer starts only once the last load
  // has finished. Not while something is being added: a failed load would take
  // the form. A failed reload shows the failed-load block, not the old
  // counts, which could show a sync that has already ended.
  $effect(() => {
    const result = data.sources;
    if (asked !== null) return;
    if (result.kind !== "ok") return;
    const { sources, intake } = result.value;
    const changing = sources.some((source) =>
      source.type === "imap"
        ? source.state === "syncing"
        : source.lastDeliveryAt === null && intake === "listening",
    );
    if (!changing) return;
    const timer = setTimeout(() => void invalidate(SOURCES_DATA), REFRESH_MS);
    return () => clearTimeout(timer);
  });

  // Try again went away with the failed-load block, so focus moves on purpose
  // instead of falling to the page.
  let heading: HTMLHeadingElement | undefined = $state();
  focusHeadingOnRecovery(
    () => loaded,
    () => heading,
  );
</script>

<svelte:head>
  <title>Sources · MailArkiv</title>
</svelte:head>

{#snippet addLinks()}
  {#if canCollect}
    <a
      class="button primary"
      href={ADDRESSES[""]}
      onclick={(event) => openAdd(event, "")}
    >
      Add a mailbox
    </a>
    <a
      class="button"
      href={ADDRESSES.google}
      onclick={(event) => openAdd(event, "google")}
    >
      Add a Google mailbox
    </a>
  {/if}
  {#if canReceive}
    <!-- The view's main action when it's the only one. -->
    <a
      class={["button", { primary: !canCollect }]}
      href={ADDRESSES.smtp}
      onclick={(event) => openAdd(event, "smtp")}
    >
      Add a mail server
    </a>
  {/if}
{/snippet}

<!-- Its ::after stretches over the row, so the whole row opens the source. -->
{#snippet nameLink(name: string, href: string)}
  <h2 class="name"><a {href}><UntrustedText value={name} /></a></h2>
{/snippet}

{#snippet mailbox(source: ImapSource)}
  <div class="identity">
    {@render nameLink(source.name, `/sources/${source.id}`)}
    <!-- Port and security rarely matter while scanning, so they wait on the
         source's page. -->
    <p class="mailbox">
      <UntrustedText value={source.userName} /> on
      <span class="unit">
        <UntrustedText value={source.host} />
      </span>
    </p>
    <p class="folders">
      <FolderIcon />
      <span class="visually-hidden">Folders</span>
      <!-- A comma stays on its folder's line. The space after it is an
           expression, so formatting can't drop it. -->
      <span class="names">
        {#each source.folders as folder, index (index)}<span class="unit">
            <UntrustedText
              value={folder}
            />{#if index < source.folders.length - 1},{/if}
          </span>{" "}{/each}
      </span>
    </p>
  </div>
  <div class="evidence">
    <MailboxState {source} {format} aligned />
    <MailboxFacts {source} {format} problems mailbox={false} />
  </div>
{/snippet}

{#snippet mailServer(source: SmtpSource)}
  {const shown = $derived(source.networks.slice(0, NETWORKS_SHOWN))}
  {const more = $derived(source.networks.length - shown.length)}
  <div class="identity">
    {@render nameLink(source.name, `/sources/smtp/${source.id}`)}
    <p class="mailbox">Mail server, delivers over SMTP</p>
    <p class="folders">
      <NetworkIcon />
      <span class="visually-hidden">Networks</span>
      <span class="names">
        {shown.join(", ")}{#if more > 0}{" "}<span class="more">
            and {formatCount(more)} more
          </span>{/if}
      </span>
    </p>
  </div>
  <div class="evidence">
    {#if source.quiet}
      <StateLine tone="warn" word={QUIET_WORDS.name} aligned>
        {QUIET_WORDS.meaning}
      </StateLine>
    {/if}
    <DeliveryFacts {source} {format} />
  </div>
{/snippet}

<main>
  <header class="view-header">
    <h1 bind:this={heading} tabindex="-1">Sources</h1>
    <!-- With no sources, the empty state carries the buttons. -->
    {#if data.sources.kind === "ok" && data.sources.value.sources.length > 0}
      {const { sources } = $derived(data.sources.value)}
      <div class="actions">
        <!-- A single row needs no count. -->
        {#if sources.length > 1}
          <p class="count">{formatCount(sources.length)} sources</p>
        {/if}
        {@render addLinks()}
      </div>
    {/if}
  </header>

  <div class="view-body">
    {#if data.session.kind === "ok" && data.sources.kind === "ok"}
      {const { sources } = $derived(data.sources.value)}
      {#if !canCollect}
        <div class="notice">
          <p class="what">
            Collection needs the server's key, and the server started without
            one. No mailbox syncs, and none can be added.
          </p>
          <p class="next">
            Start the server with its key file, as the documentation's
            <a href={KEY_GUIDE_URL}>section on the key</a> explains.
          </p>
        </div>
      {/if}
      {#if !canReceive}
        <div class="notice">
          <IntakeOff
            consequence="No mail server can deliver to MailArkiv, and none can be added."
          />
        </div>
      {/if}
      {#if sources.length === 0}
        <!-- With both off, the notices above already say why the list is empty
             and nothing can be added. -->
        {#if !canCollect && !canReceive}
          <h2 class="none">No sources yet</h2>
        {:else}
          <div class="empty">
            <h2>No sources yet</h2>
            {#if canCollect}
              <p class="what">
                MailArkiv can collect from an IMAP mailbox. It first archives
                every message in the folders you choose, then checks for new
                mail every 5&nbsp;minutes. It only reads the mailbox and never
                changes it.
              </p>
              <p class="next">
                You'll need the server's address, a user name, and a password.
                For Gmail or Google Workspace, the mailbox's owner signs in at
                Google instead.
              </p>
            {/if}
            {#if canReceive}
              <p class="what">
                A mail server can send MailArkiv a copy of every message it
                handles.
              </p>
              <p class="next">You'll need the IP addresses it connects from.</p>
            {/if}
            <div class="buttons">{@render addLinks()}</div>
          </div>
        {/if}
      {:else}
        <ul class="sources" aria-label="Sources">
          <!-- A mailbox and a mail server can have the same ID. -->
          {#each sources as source (`${source.type}-${source.id}`)}
            <li>
              {#if source.type === "imap"}
                {@render mailbox(source)}
              {:else}
                {@render mailServer(source)}
              {/if}
              <ChevronRightIcon />
            </li>
          {/each}
        </ul>
      {/if}
    {:else}
      <FailedLoad />
    {/if}
  </div>
</main>

<AddMailbox open={asked === "" && canCollect} onclose={() => closeAdd("")} />
<AddGoogleMailbox
  open={asked === "google" && canCollect}
  finished={page.state.oauthMailbox ?? null}
  connected={data.sources.kind === "ok" &&
    data.sources.value.sources.some(
      (source) => source.type === "imap" && source.signIn === "google",
    )}
  onclose={() => closeAdd("google")}
/>
<AddMailServer
  open={asked === "smtp" && canReceive}
  onclose={() => closeAdd("smtp")}
/>

<style>
  /* Three buttons don't fit beside the title on a narrow screen, so they wrap
     under it. */
  .view-header {
    flex-wrap: wrap;
    height: auto;
    min-height: var(--header-height);
    padding-block: var(--space-8);
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-8);
  }

  .count {
    margin-right: var(--space-4);
    color: var(--text-3);
    font-size: var(--size-label);
    font-variant-numeric: tabular-nums;
    line-height: var(--leading-label);
  }

  .notice {
    margin-bottom: var(--space-16);
  }

  .what {
    color: var(--text-2);
  }

  .next {
    color: var(--text-3);
  }

  /* As quiet as the empty Messages list. */
  .none {
    color: var(--text-3);
    font-weight: var(--weight-regular);
  }

  /* Shaped like the Import drop zone, the other way mail comes in. */
  .empty {
    display: grid;
    justify-items: start;
    gap: var(--space-4);
    padding: var(--space-20) var(--space-24) var(--space-24);
    border: 1px solid var(--line);
    border-radius: var(--radius-large);
    background: var(--fill-1);
  }

  .empty h2 {
    margin-bottom: var(--space-2);
    font-size: var(--size-section);
    font-weight: var(--weight-strong);
    letter-spacing: var(--tracking-section);
  }

  .empty p {
    max-width: 64ch;
    text-wrap: pretty;
  }

  /* The second kind of source, apart from the first. */
  .empty .next + .what {
    margin-top: var(--space-8);
  }

  .empty .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-8);
    margin-top: var(--space-12);
  }

  /* The rows' own padding already clears the header's line. Their side
     padding reaches into the gutter, so the text starts on the header's
     edges and only the hover fill extends past them. */
  .sources {
    display: grid;
    margin: calc(-1 * var(--space-8)) calc(-1 * var(--space-6))
      calc(-1 * var(--space-8)) calc(-1 * var(--space-10));
    padding: 0;
    list-style: none;
  }

  /* Who the source is beside its state and the evidence, so the states of
     every source sit in one column, and the one that needs attention is
     found by reading down it. The evidence column fits the label
     column and the widest value, a dated time with "1,204 new". */
  .sources > li {
    position: relative;
    display: grid;
    grid-template-columns: minmax(0, 1fr) 440px var(--icon-size);
    column-gap: var(--space-16);
    padding: var(--space-12) var(--space-6) var(--space-12) var(--space-10);
    border-radius: var(--radius-medium);
    transition: background-color var(--motion-fade);
  }

  /* A fill appears at once and fades out, only where the pointer
     can hover, and for keyboard focus too. */
  @media (hover: hover) {
    .sources > li:hover {
      background: var(--fill-1);
      transition: none;
    }
  }

  .sources > li:has(:focus-visible) {
    background: var(--fill-1);
    transition: none;
  }

  .sources > li:has(.name a:active) {
    background: var(--fill-2);
    transition: none;
  }

  /* A line between sources, inset to the text and hidden beside a lit row,
     whose fill already bounds it. */
  .sources > li + li::before {
    content: "";
    position: absolute;
    top: 0;
    right: var(--space-6);
    left: var(--space-10);
    border-top: 1px solid var(--line);
  }

  .sources > li + li {
    margin-top: 1px;
  }

  .sources > li:has(:focus-visible)::before,
  .sources > li:has(:focus-visible) + li::before {
    border-color: transparent;
  }

  @media (hover: hover) {
    .sources > li:hover::before,
    .sources > li:hover + li::before {
      border-color: transparent;
    }
  }

  .identity {
    display: grid;
    align-content: start;
    min-width: 0;
  }

  .name {
    min-width: 0;
    font-weight: var(--weight-medium);
  }

  /* A cut name has its baseline at its top, so aligned to the baseline it
     would hang a line below the chevron. */
  .name a {
    display: inline-flex;
    max-width: 100%;
    min-width: 0;
    vertical-align: bottom;
    color: inherit;
    text-decoration: none;
  }

  .name a::after {
    content: "";
    position: absolute;
    inset: 0;
    border-radius: var(--radius-medium);
  }

  .name a:focus-visible {
    outline: none;
  }

  .name a:focus-visible::after {
    outline: 2px solid var(--focus);
    outline-offset: -2px;
  }

  /* Server, user name, folders, and networks rarely change, so they stay
     quiet. */
  .mailbox,
  .folders {
    min-width: 0;
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  .mailbox {
    margin-top: var(--space-4);
    overflow-wrap: anywhere;
    text-wrap: balance;
  }

  /* The icon hangs beside the first line of names. */
  .folders {
    display: grid;
    grid-template-columns: var(--icon-size-small) minmax(0, 1fr);
    column-gap: var(--space-6);
    margin-top: var(--space-4);
  }

  .folders :global(.icon) {
    width: var(--icon-size-small);
    height: var(--icon-size-small);
    margin-top: 1px;
  }

  .more {
    white-space: nowrap;
  }

  /* A name and its comma break together, and a long name still cuts in its
     middle. */
  .unit {
    display: inline-flex;
    max-width: 100%;
    min-width: 0;
    vertical-align: bottom;
  }

  /* Lines sit 4 px apart on both sides, so the mailbox is level with the
     first fact and the folders with the second. */
  .evidence {
    display: grid;
    align-content: start;
    gap: var(--space-4);
    min-width: 0;
  }

  @media (min-width: 1041px) {
    /* A state's dot hangs in the gap beside the name, so a long name ends
       before it. */
    .name {
      padding-right: var(--space-8);
    }

    /* A mail server has a state only while it's quiet. Otherwise its first
       fact takes a line as tall as the name's. */
    .evidence > :global(.facts:first-child > div:first-child) {
      padding-block: var(--space-2);
    }
  }

  /* Level with the name, and quiet until its row is lit. Lucide's chevron
     ends 3/8 of its box short of the edge, so it moves into the row's
     padding to put its tip on the header button's edge. */
  .sources > li > :global(.icon) {
    margin-top: var(--space-2);
    color: var(--text-4);
    translate: calc(var(--icon-size) * 3 / 8) 0;
  }

  .sources > li:is(:hover, :has(:focus-visible)) > :global(.icon) {
    color: var(--text-2);
  }

  /* Beside the sidebar the two columns have too little room, so a source
     takes one. The state moves up under the name, because it's what a
     reader looks for first. */
  @media (max-width: 1040px) {
    .sources > li {
      grid-template-columns: minmax(0, 1fr) var(--icon-size);
      column-gap: var(--space-12);
    }

    .identity,
    .evidence {
      display: contents;
    }

    .name {
      order: 1;
    }

    .sources > li > :global(.icon) {
      order: 2;
    }

    .evidence > :global(*),
    .mailbox,
    .folders {
      grid-column: 1 / -1;
    }

    .evidence > :global(.state) {
      order: 3;
      margin-top: var(--space-2);
    }

    .mailbox {
      order: 4;
      margin-top: var(--space-8);
    }

    .folders {
      order: 5;
    }

    .evidence > :global(.facts) {
      order: 6;
      margin-top: var(--space-8);
    }
  }

  @media (max-width: 720px) {
    /* The buttons fill the header of a phone. */
    .count {
      display: none;
    }

    /* As in the drop zone, the button takes the full width below the text. */
    .empty {
      justify-items: stretch;
      padding: var(--space-16);
    }

    .sources {
      margin-inline: calc(-1 * var(--space-8)) calc(-1 * var(--space-4));
    }

    .sources > li {
      padding-inline: var(--space-8) var(--space-4);
    }

    .sources > li + li::before {
      right: 0;
      left: 0;
    }
  }
</style>
