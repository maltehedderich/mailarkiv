<script lang="ts">
  import type { SmtpSource } from "#lib/api.js";
  import Facts from "#lib/components/Facts.svelte";
  import { formatCount } from "#lib/format/count.js";
  import { formatTime } from "#lib/format/time.js";

  // What a mail server delivered, on the list and on its page.

  let {
    source,
    brief = false,
    format = formatTime,
  }: {
    source: Pick<SmtpSource, "archived" | "lastDeliveryAt">;
    /** Only the last delivery, for a row with nothing to look into. */
    brief?: boolean;
    /** Formats the time. The list drops today's date. */
    format?: (rfc3339: string) => string;
  } = $props();
</script>

<Facts>
  <div>
    <dt>Last delivery</dt>
    <dd>
      {#if source.lastDeliveryAt === null}
        None yet
      {:else}
        <time datetime={source.lastDeliveryAt}>
          {format(source.lastDeliveryAt)}
        </time>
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

<style>
  /* A line breaks before a time, never inside it. */
  time {
    white-space: nowrap;
  }
</style>
