<script lang="ts">
  import DeliveryFacts from "#lib/components/DeliveryFacts.svelte";
  import Facts from "#lib/components/Facts.svelte";
  import SourceAddress from "#lib/components/SourceAddress.svelte";
  import SourcePage from "#lib/components/SourcePage.svelte";

  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();

  const loaded = $derived(
    data.session.kind === "ok" && data.source.kind === "ok",
  );
</script>

<SourcePage
  name={data.source.kind === "ok" ? data.source.value.name : null}
  {loaded}
>
  {#if data.source.kind === "ok"}
    {@const source = data.source.value}
    <section aria-labelledby="address">
      <h2 id="address">Address</h2>
      <div class="content">
        <SourceAddress address={source.address} />
        <p class="note">
          Have your mail server send a copy of each message to this address. Add
          an @ and any domain that leads to this server. Keep the address
          secret, because it works like a password.
        </p>
      </div>
    </section>

    <section aria-labelledby="deliveries">
      <h2 id="deliveries">Deliveries</h2>
      <div class="content"><DeliveryFacts {source} /></div>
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

<style>
  .note {
    max-width: 64ch;
    color: var(--text-3);
    text-wrap: pretty;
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
