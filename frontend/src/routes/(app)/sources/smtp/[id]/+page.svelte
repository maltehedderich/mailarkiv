<script lang="ts">
  import { goto, invalidate } from "$app/navigation";
  import { page } from "$app/state";

  import { removeSmtpSource, type SmtpSourceDetail } from "#lib/api.js";
  import CopyValue from "#lib/components/CopyValue.svelte";
  import DeliveryFacts from "#lib/components/DeliveryFacts.svelte";
  import EditMailServer from "#lib/components/EditMailServer.svelte";
  import Facts from "#lib/components/Facts.svelte";
  import IntakeOff from "#lib/components/IntakeOff.svelte";
  import RemoveSource from "#lib/components/RemoveSource.svelte";
  import ReplaceAddress from "#lib/components/ReplaceAddress.svelte";
  import MailServerState from "#lib/components/MailServerState.svelte";
  import Microsoft365Steps from "#lib/components/Microsoft365Steps.svelte";
  import SourcePage from "#lib/components/SourcePage.svelte";
  import StateLine from "#lib/components/StateLine.svelte";
  import Time from "#lib/components/Time.svelte";
  import { REFRESH_MS, SOURCES_DATA } from "#lib/sources/describe.js";
  import { QUIET_WORDS, REFUSAL_WORDS } from "#lib/status/smtp.js";

  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();

  const loaded = $derived(
    data.session.kind === "ok" &&
      data.source.kind === "ok" &&
      data.sources.kind === "ok",
  );

  let removal: RemoveSource | undefined = $state();
  let replacement: ReplaceAddress | undefined = $state();
  let replaced = $state(false);

  // The address opens the edit drawer, so Back closes it and a reload opens it
  // again.
  const editing = $derived(page.url.searchParams.has("edit"));
  let editLink: HTMLAnchorElement | undefined = $state();

  /** The domain typed into the steps for Microsoft 365. */
  let domain = $state("");

  // Until the first delivery, reload so it shows by itself, and so does what
  // was refused. Not while editing: a failed load would take the form.
  const reloads = $derived(
    !editing &&
      data.sources.kind === "ok" &&
      data.sources.value.intake === "listening" &&
      data.source.kind === "ok" &&
      data.source.value.lastDeliveryAt === null,
  );

  // Each load gives a new result, so the next timer starts only once the last
  // load has finished.
  $effect(() => {
    void data.source;
    if (!reloads) return;
    const timer = setTimeout(() => void invalidate(SOURCES_DATA), REFRESH_MS);
    return () => clearTimeout(timer);
  });

  // A reload that is on its way when the network comes back is about to fail.
  function online() {
    if (reloads) void invalidate(SOURCES_DATA);
  }

  /** Said by the hidden status when a reload brings something new. */
  let announcement = $state("");
  let before: SmtpSourceDetail | null = null;
  $effect(() => {
    if (data.source.kind !== "ok") return;
    const now = data.source.value;
    if (before !== null) {
      const known = before.refused.map(({ reason }) => reason);
      const added = now.refused.filter(({ reason }) => !known.includes(reason));
      if (before.lastDeliveryAt === null && now.lastDeliveryAt !== null) {
        announcement = "The first delivery has arrived.";
      } else if (added.length > 0) {
        const names = added.map(({ reason }) => REFUSAL_WORDS[reason].name);
        announcement = `Delivery refused: ${names.join(", ")}.`;
      }
    }
    before = now;
  });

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

  async function showNewAddress() {
    await invalidate(SOURCES_DATA);
    replaced = true;
  }
</script>

<svelte:window ononline={online} />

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
      remove={() => removeSmtpSource(String(source.id))}
    >
      <p>
        Its address stops working at once. MailArkiv refuses new mail to it and
        copies already queued for it. The messages it delivered stay in the
        archive, and their history still names this source.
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
    {#if data.sources.kind === "ok" && data.sources.value.intake === "off"}
      <div class="notice">
        <IntakeOff consequence="This mail server can't deliver to MailArkiv." />
      </div>
    {/if}
    <section aria-labelledby="address">
      <h2 id="address">Address</h2>
      <div class="content">
        <CopyValue name="address" value={source.address} />
        <p class="note">
          Have your mail server send a copy of each message to this address. Add
          an @ and any domain that leads to this server. Keep the address
          secret, because it works like a password.
        </p>
        <div class="replace">
          <button
            class="button"
            type="button"
            onclick={() => {
              replaced = false;
              replacement?.open();
            }}
          >
            Replace address
          </button>
          <p role="status">
            {#if replaced}
              Address replaced. Enter the new one in your mail server now.
            {/if}
          </p>
        </div>
        <ReplaceAddress
          bind:this={replacement}
          id={source.id}
          name={source.name}
          onreplaced={showNewAddress}
        />
      </div>
    </section>

    {#if source.journalReports}
      <section aria-labelledby="microsoft-365">
        <h2 id="microsoft-365">Microsoft 365</h2>
        <div class="content">
          <Microsoft365Steps
            address={source.address}
            networks={source.networks}
            waiting={source.lastDeliveryAt === null}
            bind:domain
          />
        </div>
      </section>
    {/if}

    <section aria-labelledby="deliveries">
      <h2 id="deliveries">Deliveries</h2>
      <div class="content">
        <MailServerState {source} />
        {#if source.quiet}
          <p class="note">{QUIET_WORDS.nextStep}</p>
        {/if}
        <!-- Before the first delivery the state line has said it all. -->
        {#if source.quiet || source.lastDeliveryAt !== null}
          <DeliveryFacts {source} />
        {/if}
        {#if source.refused.length > 0}
          <h3 id="refused">Refused deliveries</h3>
          <p class="note">
            Since this source was added or MailArkiv last started. If you have
            several mail servers, another one may have sent them. They stay
            listed after you fix the cause, until the first delivery.
          </p>
          <ul class="refused" aria-labelledby="refused">
            {#each source.refused as { reason, lastAt } (reason)}
              {const words = $derived(REFUSAL_WORDS[reason])}
              <li>
                <StateLine tone="bad" word={words.name}>
                  {words.meaning}
                </StateLine>
                <p class="note">{words.nextStep}</p>
                <p class="note">
                  Latest at <Time at={lastAt} />
                </p>
              </li>
            {/each}
          </ul>
        {/if}
        <p class="visually-hidden" role="status">{announcement}</p>
      </div>
    </section>

    <section aria-labelledby="mail-server">
      <h2 id="mail-server">Mail server</h2>
      <div class="content">
        <Facts>
          <div>
            <dt>Networks</dt>
            <dd>
              <ul>
                {#each source.networks as network (network)}
                  <li>{network}</li>
                {/each}
              </ul>
            </dd>
          </div>
          <div>
            <dt>Sends journal reports</dt>
            <dd>{source.journalReports ? "Yes" : "No"}</dd>
          </div>
        </Facts>
      </div>
    </section>
  {/if}
</SourcePage>

{#if loaded && data.source.kind === "ok"}
  <EditMailServer
    source={data.source.value}
    open={editing}
    onsaved={saved}
    onclose={closed}
  />
{/if}

<style>
  .note {
    max-width: 64ch;
    color: var(--text-3);
    text-wrap: pretty;
  }

  /* The facts are evidence, apart from the advice above them. */
  .note + :global(.facts) {
    margin-top: var(--space-4);
  }

  .replace {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-8) var(--space-12);
    margin-top: var(--space-4);
    color: var(--text-2);
  }

  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    overflow-wrap: anywhere;
  }

  h3 {
    margin-top: var(--space-8);
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  .refused {
    display: grid;
    gap: var(--space-12);
  }

  .refused li {
    display: grid;
    gap: var(--space-4);
  }
</style>
