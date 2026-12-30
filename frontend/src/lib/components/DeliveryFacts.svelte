<script lang="ts">
  import type { SmtpSource } from "#lib/api.js";
  import Facts from "#lib/components/Facts.svelte";
  import { formatCount } from "#lib/format/count.js";
  import { formatTime } from "#lib/format/time.js";

  // What a mail server delivered, on the list and on its page.

  let {
    source,
    format = formatTime,
  }: {
    source: Pick<SmtpSource, "archived" | "createdAt" | "lastDeliveryAt">;
    /** Formats the time. The list drops today's date. */
    format?: (rfc3339: string) => string;
  } = $props();
</script>

<Facts>
  <div>
    <dt>Last delivery</dt>
    <dd>
      {#if source.lastDeliveryAt === null}
        Nothing delivered yet, waiting since
        <time datetime={source.createdAt}>{format(source.createdAt)}</time>
      {:else}
        <time datetime={source.lastDeliveryAt}>
          {format(source.lastDeliveryAt)}
        </time>
      {/if}
    </dd>
  </div>
  <div>
    <dt>Archived</dt>
    <dd>
      {formatCount(source.archived)}
      {source.archived === 1 ? "message" : "messages"}
    </dd>
  </div>
</Facts>

<style>
  /* A line breaks before a time, never inside it. */
  time {
    white-space: nowrap;
  }
</style>
