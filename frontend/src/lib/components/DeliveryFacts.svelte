<script lang="ts">
  import type { ComponentProps } from "svelte";

  import type { SmtpSource } from "#lib/api.js";
  import Facts from "#lib/components/Facts.svelte";
  import Time from "#lib/components/Time.svelte";
  import { formatCount } from "#lib/format/count.js";

  // What a mail server delivered, on the list and on its page.

  let {
    source,
    brief = false,
    times = {},
  }: {
    source: Pick<SmtpSource, "archived" | "lastDeliveryAt">;
    /** Only the last delivery, for a row with nothing to look into. */
    brief?: boolean;
    /** How the list shows its times. */
    times?: Omit<ComponentProps<typeof Time>, "at">;
  } = $props();
</script>

<Facts>
  <div>
    <dt>Last delivery</dt>
    <dd>
      {#if source.lastDeliveryAt === null}
        None yet
      {:else}
        <Time at={source.lastDeliveryAt} {...times} />
      {/if}
    </dd>
  </div>
  {#if !brief}
    <div>
      <dt>Archived</dt>
      <dd>
        {formatCount(source.archived)}
        {source.archived === 1 ? "message" : "messages"}
      </dd>
    </div>
  {/if}
</Facts>
