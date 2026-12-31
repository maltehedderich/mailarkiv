<script lang="ts">
  import ChevronRightIcon from "~icons/lucide/chevron-right";
  import FolderIcon from "~icons/lucide/folder";
  import NetworkIcon from "~icons/lucide/network";
  import { untrack, type Snippet } from "svelte";

  import { goto, invalidate, snapshot } from "$app/navigation";
  import { navigating, page } from "$app/state";

  import type { ImapSource, SmtpSource } from "#lib/api.js";
  import AddGoogleMailbox from "#lib/components/AddGoogleMailbox.svelte";
  import AddMailServer from "#lib/components/AddMailServer.svelte";
  import AddMailbox from "#lib/components/AddMailbox.svelte";
  import DeliveryFacts from "#lib/components/DeliveryFacts.svelte";
  import DocsLink from "#lib/components/DocsLink.svelte";
  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import FormField from "#lib/components/FormField.svelte";
  import IntakeOff from "#lib/components/IntakeOff.svelte";
  import MailServerState from "#lib/components/MailServerState.svelte";
  import MailboxFacts from "#lib/components/MailboxFacts.svelte";
  import MailboxState from "#lib/components/MailboxState.svelte";
  import MenuButton from "#lib/components/MenuButton.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { formatCount } from "#lib/format/count.js";
  import { untilMidnight } from "#lib/format/time.js";
  import {
    INTAKE_GUIDE_URL,
    KEY_GUIDE_URL,
    REFRESH_MS,
    reloadDelay,
    SOURCES_DATA,
  } from "#lib/sources/describe.js";
  import {
    arrange,
    countStandings,
    describeChanges,
    inTrouble,
    matchesFilter,
    settle,
    sourceKey,
    type Place,
    type Standing,
  } from "#lib/sources/standing.js";
  import { isPlainClick } from "#lib/ui/click.js";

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
  /** How a row's times read. A click on one opens the source, as in its row. */
  const timesOf = (source: ImapSource | SmtpSource) => ({
    minute: true,
    now,
    href: pageOf(source),
  });

  const loaded = $derived(
    data.session.kind === "ok" && data.sources.kind === "ok",
  );

  /** What each add drawer's address has after `add=`. */
  type Kind = "" | "google" | "google-client" | "smtp";
  const ADDRESSES: Record<Kind, string> = {
    "": "/sources?add",
    google: "/sources?add=google",
    "google-client": "/sources?add=google-client",
    smtp: "/sources?add=smtp",
  };

  // The address opens an add drawer, so Back closes it and the address can be
  // shared.
  const asked = $derived(page.url.searchParams.get("add"));

  // Collection and SMTP intake are independent. When one is off, nothing
  // offers to add its kind of source.
  const canCollect = $derived(
    data.sources.kind === "ok" && data.sources.value.collection === "available",
  );
  const canReceive = $derived(
    data.sources.kind === "ok" && data.sources.value.intake === "listening",
  );

  const sources = $derived(
    data.sources.kind === "ok" ? data.sources.value.sources : [],
  );

  // Many archives only collect from mailboxes and never turn SMTP intake on.
  // So the notice waits for a mail server that can't deliver, or for someone
  // who follows a link to the form that adds one.
  const missesIntake = $derived(
    !canReceive &&
      (asked === "smtp" || sources.some((source) => source.type === "smtp")),
  );

  /** How many sources sign in at Google. */
  const connected = $derived(
    sources.filter(
      (source) => source.type === "imap" && source.signIn === "google",
    ).length,
  );

  /** From this many sources on, the list has a filter and counts. */
  const FILTER_FROM = 10;

  // What the list keeps from one answer to the next: how each source stood,
  // where its row is, and whether there's a filter, which someone may be using
  // when the list gets shorter. It's set before the rows are drawn, so they
  // never show in another order first.
  let standings: ReadonlyMap<string, Standing> = $state.raw(new Map());
  let places: Place[] = $state.raw([]);
  let filterable = $state(false);
  $effect.pre(() => {
    if (data.sources.kind !== "ok") return;
    const { sources } = data.sources.value;
    untrack(() => {
      const settled = settle(standings, sources);
      const changes = describeChanges(standings, settled, sources);
      if (changes !== null) say(changes);
      places = arrange(places, sources, settled);
      standings = settled;
      if (sources.length >= FILTER_FROM) filterable = true;
    });
  });

  const FILTER_ID = "source-filter";
  let filter = $state("");
  const filtering = $derived(filter.trim() !== "");
  // Back from a source shows the rows that were there when it was opened.
  snapshot({
    id: FILTER_ID,
    capture: () => filter,
    restore: (before) => {
      filter = before;
      // The list may have got too short for a filter meanwhile.
      if (filtering) filterable = true;
    },
  });
  const shown = $derived.by(() => {
    const byKey = new Map(sources.map((source) => [sourceKey(source), source]));
    return places
      .map(({ key }) => byKey.get(key))
      .filter((source) => source !== undefined)
      .filter((source) => matchesFilter(source, filter));
  });

  const total = $derived(`${formatCount(sources.length)} sources`);
  const outcome = $derived(
    filtering
      ? `${formatCount(shown.length)} of ${total}`
      : // A line doesn't end between a number and what it counts.
        countStandings(standings.values()).replaceAll(/(\d) /g, "$1\u00a0"),
  );

  /** What the hidden status says. Each number is said, also with equal text. */
  let said = $state.raw({ number: 0, text: "" });
  function say(text: string) {
    said = { number: said.number + 1, text };
  }

  function sayMatches() {
    const text = !filtering
      ? total
      : shown.length === 0
        ? "No source matches."
        : outcome;
    if (text !== said.text) say(text);
  }

  function clearFilter() {
    filter = "";
    sayMatches();
    document.getElementById(FILTER_ID)?.focus();
  }

  /** The address of a source's page. */
  function pageOf(source: ImapSource | SmtpSource): string {
    return source.type === "imap"
      ? `/sources/${source.id}`
      : `/sources/smtp/${source.id}`;
  }

  // A plain click keeps focus on the link, so the drawer gives it back there.
  // Other clicks open the address as the browser would.
  function openAdd(event: MouseEvent, kind: Kind) {
    if (!isPlainClick(event)) return;
    event.preventDefault();
    void goto(ADDRESSES[kind], { reset: false });
  }

  /** Holds the links to both forms for a mailbox once there is a source. */
  let addMenu: MenuButton | undefined = $state();

  // The drawer has closed, by Escape, Close, Cancel, or Back.
  async function closeAdd(kind: Kind) {
    if (page.url.pathname !== "/sources") return;
    if (asked === kind) await goto("/sources", { reset: false });
    // Closing after a direct address or a scrim click may leave focus on
    // the document. Restore it after navigation has finished too.
    if (page.url.pathname === "/sources" && asked === null) {
      if (addMenu && (kind === "" || kind === "google")) addMenu.focus();
      else {
        document
          .querySelector<HTMLElement>(`main a[href="${ADDRESSES[kind]}"]`)
          ?.focus();
      }
    }
    // This form led to another one. A reload that fails would take that one,
    // and the list reloads when it closes.
    if (asked !== null) return;
    // A save that didn't finish may still have added the source, or found that
    // intake is off. Either can take the focused link away.
    await invalidate(SOURCES_DATA);
    if (document.activeElement === document.body) heading?.focus();
  }

  /** Whether the Google client was saved, until the next drawer opens. */
  let clientSaved = $state(false);
  $effect(() => {
    if (asked !== null) clientSaved = false;
  });

  // The link to the client is under the list, and what a save says is above it.
  function sayClientSaved() {
    clientSaved = true;
    heading?.focus();
  }

  /** How many folders or networks a row names before it counts the rest. */
  const NAMES_SHOWN = 3;

  // Not while a drawer is open: a failed load would take the form. And not
  // after one failed, whose block has its own Try again.
  const reloads = $derived(loaded && asked === null);

  // Reload while a source syncs, so its archived count climbs, once the next
  // sync is due, and until a mail server's first delivery. Each load gives a
  // new result, so the next timer starts only once the last load has finished.
  // A failed reload shows the failed-load block, not the old rows, which could
  // show a sync that has already ended.
  $effect(() => {
    if (!reloads) return;
    const now = Date.now();
    const delays = sources
      .map((source) =>
        source.type === "imap"
          ? reloadDelay(source, now)
          : source.lastDeliveryAt === null && canReceive
            ? REFRESH_MS
            : null,
      )
      .filter((delay) => delay !== null);
    if (delays.length === 0) return;
    const timer = setTimeout(
      () => void invalidate(SOURCES_DATA),
      Math.min(...delays),
    );
    return () => clearTimeout(timer);
  });

  // Browsers hold timers back in a tab that nobody sees and during sleep. The
  // network can come back after the page, when a first reload is already on its
  // way and about to fail.
  function shownAgain() {
    if (reloads && document.visibilityState === "visible") {
      void invalidate(SOURCES_DATA);
    }
  }

  // A reload can take away what has focus: the row of a source that someone
  // else removed, the whole list when it fails, or Try again when it works.
  // Focus then goes to the heading instead of falling to the page.
  let heading: HTMLHeadingElement | undefined = $state();
  let main: HTMLElement | undefined = $state();
  let focusInside = false;
  $effect.pre(() => {
    void data.sources;
    focusInside = main?.contains(document.activeElement) ?? false;
  });
  $effect(() => {
    void data.sources;
    if (focusInside && document.activeElement === document.body) {
      heading?.focus();
    }
  });
</script>

<svelte:head>
  <title>Sources · MailArkiv</title>
</svelte:head>

<svelte:document onvisibilitychange={shownAgain} />
<svelte:window ononline={shownAgain} />

{#snippet addMailbox()}
  <a
    class="button primary"
    href={ADDRESSES[""]}
    onclick={(event) => openAdd(event, "")}
  >
    Add a mailbox
  </a>
{/snippet}

{#snippet addGoogleMailbox()}
  <a
    class="button"
    href={ADDRESSES.google}
    onclick={(event) => openAdd(event, "google")}
  >
    Add a Google mailbox
  </a>
{/snippet}

{#snippet addMailServer()}
  <!-- The view's main action when it's the only one. -->
  <a
    class={["button", { primary: !canCollect }]}
    href={ADDRESSES.smtp}
    onclick={(event) => openAdd(event, "smtp")}
  >
    Add a mail server
  </a>
{/snippet}

<!-- One way for mail to come in, while there is no source yet. -->
{#snippet kind(name: string, text: string, add: Snippet)}
  <div class="kind">
    <h3>{name}</h3>
    <p>{text}</p>
    {@render add()}
  </div>
{/snippet}

<!-- Why the other way in isn't offered. Nothing is wrong, so it stays quiet. -->
{#snippet intakeHint()}
  <p class="next">
    A mail server can send MailArkiv its mail once SMTP intake is on. The
    documentation's <DocsLink href={INTAKE_GUIDE_URL}>section on SMTP</DocsLink> says
    how to turn it on.
  </p>
{/snippet}

<!-- Its ::after stretches over the row, so the whole row opens the source. -->
{#snippet nameLink(source: ImapSource | SmtpSource)}
  <h2 class="name">
    <a href={pageOf(source)}><UntrustedText value={source.name} /></a>
  </h2>
{/snippet}

{#snippet more(count: number)}
  {#if count > 0}<span class="more">and {formatCount(count)} more</span>{/if}
{/snippet}

<!-- A source in trouble says all that the list knows of it. Any other takes
     two lines, so a tall row is one to look at. -->
{#snippet mailbox(source: ImapSource, trouble: boolean)}
  {const folders = $derived(source.folders.slice(0, NAMES_SHOWN))}
  <div class="identity">
    {@render nameLink(source)}
    <!-- Port and security rarely matter while scanning, so they wait on the
         source's page. -->
    <p class="account">
      <UntrustedText value={source.userName} />{" on "}<UntrustedText
        value={source.host}
      />
    </p>
    {#if trouble}
      <p class="folders">
        <FolderIcon />
        <span class="visually-hidden">Folders</span>
        <!-- A comma stays on its folder's line. The space after it is an
             expression, so formatting can't drop it. -->
        <span class="names">
          {#each folders as folder, index (index)}<span class="unit">
              <UntrustedText
                value={folder}
              />{#if index < folders.length - 1},{/if}
            </span>{" "}{/each}{@render more(
            source.folders.length - folders.length,
          )}
        </span>
      </p>
    {/if}
  </div>
  <div class="evidence">
    <MailboxState {source} times={timesOf(source)} aligned />
    <MailboxFacts
      {source}
      times={timesOf(source)}
      problems
      mailbox={false}
      brief={!trouble}
    />
  </div>
{/snippet}

{#snippet mailServer(source: SmtpSource, trouble: boolean)}
  {const networks = $derived(source.networks.slice(0, NAMES_SHOWN))}
  <div class="identity">
    {@render nameLink(source)}
    <p class="account">Mail server, delivers over SMTP</p>
    {#if trouble}
      <p class="folders">
        <NetworkIcon />
        <span class="visually-hidden">Networks</span>
        <span class="names">
          {networks.join(", ")}{" "}{@render more(
            source.networks.length - networks.length,
          )}
        </span>
      </p>
    {/if}
  </div>
  <div class="evidence">
    <MailServerState {source} times={timesOf(source)} aligned />
    <!-- Before the first delivery the state line has said it all. -->
    {#if trouble || source.lastDeliveryAt !== null}
      <DeliveryFacts {source} times={timesOf(source)} brief={!trouble} />
    {/if}
  </div>
{/snippet}

<main bind:this={main}>
  <header class="view-header">
    <h1 bind:this={heading} tabindex="-1">Sources</h1>
    <!-- With no sources, the empty state carries the buttons. -->
    {#if sources.length > 0}
      <div class="actions">
        <!-- A single row needs no count. -->
        {#if sources.length > 1}
          <p class="count">{total}</p>
        {/if}
        {#if canCollect}
          <!-- As wide as both buttons, so it ends where they do. -->
          <MenuButton
            bind:this={addMenu}
            label="Add a mailbox"
            primary
            width={268}
            items={[
              {
                name: "IMAP mailbox",
                hint: "Signs in with a user name and password.",
                href: ADDRESSES[""],
                onclick: (event) => openAdd(event, ""),
              },
              {
                name: "Google mailbox",
                hint: "For Gmail or Google Workspace.",
                href: ADDRESSES.google,
                onclick: (event) => openAdd(event, "google"),
              },
            ]}
          />
        {/if}
        {#if canReceive}{@render addMailServer()}{/if}
      </div>
    {/if}
  </header>

  <div class="view-body">
    <!-- Always there, so what a reload or the filter changes is heard. -->
    <p class="visually-hidden" role="status">
      {#key said.number}<span>{said.text}</span>{/key}
    </p>
    <div role="status">
      {#if clientSaved}
        <div class="notice">
          <p class="what">Google client saved.</p>
          <p class="next">
            Google checks its secret only when a mailbox signs in or syncs.
          </p>
        </div>
      {/if}
    </div>
    {#if loaded}
      {#if !canCollect}
        <div class="notice">
          <p class="what">
            Collection needs the server's key, and the server started without
            one. No mailbox syncs, and none can be added.
          </p>
          <p class="next">
            Start the server with its key file, as the documentation's
            <DocsLink href={KEY_GUIDE_URL}>section on the key</DocsLink> explains.
          </p>
        </div>
      {/if}
      {#if missesIntake}
        <div class="notice">
          <IntakeOff
            consequence="No mail server can deliver to MailArkiv, and none can be added."
          />
        </div>
      {/if}
      {#if sources.length > 0}
        {#if filterable}
          <div class="narrow" role="search">
            <FormField
              id={FILTER_ID}
              label="Filter by name, user name, or server"
              bind:value={filter}
              autocomplete="off"
              autocapitalize="none"
              spellcheck="false"
              onedit={sayMatches}
            />
            <p class="outcome">{outcome}</p>
          </div>
        {/if}
        {#if shown.length === 0}
          <div class="unmatched">
            <p>No source matches.</p>
            <button class="button" type="button" onclick={clearFilter}>
              Clear filter
            </button>
          </div>
        {:else}
          <ul class="sources" aria-label="Sources">
            {#each shown as source (sourceKey(source))}
              {const key = $derived(sourceKey(source))}
              {const standing = $derived(standings.get(key) ?? "steady")}
              {const trouble = $derived(inTrouble(standing))}
              <li
                class={{
                  trouble,
                  problems: standing === "problems",
                  opening: navigating.to?.url.pathname === pageOf(source),
                }}
              >
                {#if source.type === "imap"}
                  {@render mailbox(source, trouble)}
                {:else}
                  {@render mailServer(source, trouble)}
                {/if}
                <ChevronRightIcon />
              </li>
            {/each}
          </ul>
        {/if}
      {:else if canCollect || canReceive}
        <div class="empty">
          <h2>No sources yet</h2>
          {#if canCollect}
            {@render kind(
              "IMAP mailbox",
              "MailArkiv collects from an IMAP mailbox: first every message in the folders you choose, then new mail every 5\u00a0minutes. You'll need the server's address, a user name, and a password.",
              addMailbox,
            )}
            {@render kind(
              "Google mailbox",
              "For Gmail or Google Workspace. The mailbox's owner signs in at Google in this browser. The first time, you'll need an OAuth client that you create at Google.",
              addGoogleMailbox,
            )}
            <p class="next">
              MailArkiv only reads a mailbox and never changes it.
            </p>
          {/if}
          {#if canReceive}
            {@render kind(
              "Mail server",
              "For Microsoft 365, Exchange Server, Postfix, or another mail server that can send MailArkiv a copy of every message. You'll need the IP addresses it connects from. For Microsoft 365, the form can fill them in.",
              addMailServer,
            )}
          {:else if !missesIntake}
            {@render intakeHint()}
          {/if}
        </div>
      {:else}
        <h2 class="none">No sources yet</h2>
        {#if !missesIntake}{@render intakeHint()}{/if}
      {/if}
      {#if canCollect && connected > 0}
        <p class="client">
          Your Google mailboxes sign in through one Google client.
          <a
            href={ADDRESSES["google-client"]}
            onclick={(event) => openAdd(event, "google-client")}
          >
            Change Google client
          </a>
        </p>
      {/if}
    {:else}
      <FailedLoad recovers />
    {/if}
  </div>
</main>

<AddMailbox
  open={asked === "" && canCollect}
  {canReceive}
  onclose={() => closeAdd("")}
/>
<AddGoogleMailbox
  open={asked === "google" && canCollect}
  clientOnly={false}
  finished={page.state.oauthMailbox ?? null}
  {connected}
  onclientsaved={() => {}}
  onclose={() => closeAdd("google")}
/>
<!-- A drawer of its own, so its content holds while it slides out. -->
<AddGoogleMailbox
  open={asked === "google-client" && canCollect}
  clientOnly
  finished={null}
  {connected}
  onclientsaved={sayClientSaved}
  onclose={() => closeAdd("google-client")}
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

  /* Shaped like the Import drop zone, the other way mail comes in. The buttons
     share a column, so each kind's text starts and ends on the same edges. */
  .empty {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    column-gap: var(--space-32);
    padding: var(--space-20) var(--space-24) var(--space-8);
    border: 1px solid var(--line);
    border-radius: var(--radius-large);
    background: var(--fill-1);
  }

  .empty > * {
    grid-column: 1 / -1;
  }

  .empty h2 {
    margin-bottom: var(--space-16);
    font-size: var(--size-section);
    font-weight: var(--weight-strong);
    letter-spacing: var(--tracking-section);
  }

  .kind {
    display: grid;
    grid-template-columns: subgrid;
    align-items: start;
    row-gap: var(--space-2);
    padding-block: var(--space-16);
    border-top: 1px solid var(--line);
  }

  .kind h3 {
    font-weight: var(--weight-medium);
  }

  .kind p {
    grid-column: 1;
    color: var(--text-2);
  }

  .kind > :global(.button) {
    grid-area: 1 / 2 / span 2;
  }

  .empty p {
    max-width: 64ch;
    text-wrap: pretty;
  }

  /* About both mailboxes above it. */
  .empty > .next {
    padding-bottom: var(--space-16);
  }

  /* The filter and its outcome line sit right above the list. */
  .narrow {
    display: grid;
    gap: var(--space-8);
    margin-bottom: var(--space-16);
  }

  .narrow > :global(.block) {
    max-width: var(--form-width);
  }

  .outcome {
    color: var(--text-2);
    font-size: var(--size-label);
    font-variant-numeric: tabular-nums;
    line-height: var(--leading-label);
  }

  .unmatched {
    display: grid;
    justify-items: start;
    gap: var(--space-12);
    color: var(--text-3);
  }

  /* About every Google mailbox in the list, so it closes the list. */
  .client {
    margin-top: var(--space-24);
    color: var(--text-3);
    text-wrap: pretty;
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
     column and a line of about 48 characters, which is more than a dated time
     with "1,204 new" takes. */
  .sources > li {
    position: relative;
    isolation: isolate;
    display: grid;
    grid-template-columns: minmax(0, 1fr) 440px var(--icon-size);
    column-gap: var(--space-16);
    padding: var(--space-8) var(--space-6) var(--space-8) var(--space-10);
    border-radius: var(--radius-medium);
    transition: background-color var(--motion-fade);
  }

  .sources > li.trouble {
    padding-block: var(--space-12);
  }

  /* The state word stands out only where someone may have to act. Where
     that's because of problems, they stand out instead, further down. */
  .sources > li:is(:not(.trouble), .problems) :global(.word) {
    color: var(--text-2);
    font-weight: var(--weight-regular);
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

  /* Pressed, until the source's page has arrived. */
  .sources > li:is(:has(a:active), .opening) {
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

  /* Above the row's own positioned parts, such as a cut name, so a click on
     them opens the source too. */
  .name a::after {
    content: "";
    position: absolute;
    z-index: 1;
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
  .account,
  .folders {
    min-width: 0;
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  .account {
    margin-top: var(--space-4);
    overflow-wrap: anywhere;
    text-wrap: balance;
  }

  /* One line, which cuts a long user name and server in their middle. */
  .sources > li:not(.trouble) .account {
    display: flex;
    white-space: pre;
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
    .account,
    .folders {
      grid-column: 1 / -1;
    }

    .evidence > :global(.state) {
      order: 3;
      margin-top: var(--space-2);
    }

    .account {
      order: 4;
    }

    .folders {
      order: 5;
    }

    .evidence > :global(.facts) {
      order: 6;
      margin-top: var(--space-4);
    }

    /* What a troubled source is shown with starts below its state, however
       short it is, so an attempt keeps the row's height here too. */
    .trouble:not(.problems) :global(.detail) {
      flex-basis: 100%;
    }

    /* Room between the parts of a row that says more. */
    .trouble :is(.account, .evidence > :global(.facts)) {
      margin-top: var(--space-8);
    }
  }

  @media (max-width: 720px) {
    /* The buttons fill the header of a phone. */
    .count {
      display: none;
    }

    /* As in the drop zone, a button takes the full width below its text. */
    .empty {
      grid-template-columns: minmax(0, 1fr);
      padding: var(--space-16) var(--space-16) 0;
    }

    .empty h2 {
      margin-bottom: var(--space-12);
    }

    .kind > :global(.button) {
      grid-area: auto;
      margin-top: var(--space-10);
    }

    .narrow > :global(.block) {
      max-width: none;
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
