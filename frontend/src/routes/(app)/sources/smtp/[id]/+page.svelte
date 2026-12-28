<script lang="ts">
  import { goto, invalidate } from "$app/navigation";
  import { page } from "$app/state";

  import { removeSmtpSource } from "#lib/api.js";
  import DeliveryFacts from "#lib/components/DeliveryFacts.svelte";
  import EditMailServer from "#lib/components/EditMailServer.svelte";
  import Facts from "#lib/components/Facts.svelte";
  import IntakeOff from "#lib/components/IntakeOff.svelte";
  import RemoveSource from "#lib/components/RemoveSource.svelte";
  import ReplaceAddress from "#lib/components/ReplaceAddress.svelte";
  import MailServerAddress from "#lib/components/MailServerAddress.svelte";
  import SourcePage from "#lib/components/SourcePage.svelte";
  import StateLine from "#lib/components/StateLine.svelte";
  import { SOURCES_DATA } from "#lib/sources/describe.js";
  import { QUIET_WORDS } from "#lib/status/smtp.js";
  import { isPlainClick } from "#lib/ui/click.js";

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

  // A plain click keeps focus on the link, so the drawer gives it back there.
  function openEdit(event: MouseEvent) {
    if (!isPlainClick(event)) return;
    event.preventDefault();
    void goto("?edit", { reset: false });
  }

  // Leaves the drawer's address, which closes the drawer if it's still open.
  async function stopEditing() {
    if (editing) await goto(page.url.pathname, { reset: false });
  }

  async function closed() {
    const path = page.url.pathname;
    await stopEditing();
    // After a direct address, focus has no link to return to by itself.
    if (page.url.pathname === path) editLink?.focus();
  }

  async function saved() {
    await invalidate(SOURCES_DATA);
    await stopEditing();
  }

  async function showNewAddress() {
    await invalidate(SOURCES_DATA);
    replaced = true;
  }
</script>

{#snippet actions()}
  {#if data.source.kind === "ok"}
    {const source = $derived(data.source.value)}
    <a bind:this={editLink} class="button" href="?edit" onclick={openEdit}>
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
        <MailServerAddress address={source.address} />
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

    <section aria-labelledby="deliveries">
      <h2 id="deliveries">Deliveries</h2>
      <div class="content">
        {#if source.quiet}
          <StateLine tone="warn" word={QUIET_WORDS.name}>
            {QUIET_WORDS.meaning}
          </StateLine>
          <p class="note">{QUIET_WORDS.nextStep}</p>
        {/if}
        <DeliveryFacts {source} />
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
</style>
