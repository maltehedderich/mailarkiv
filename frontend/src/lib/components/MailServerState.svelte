<script lang="ts">
  import type { SmtpSource } from "#lib/api.js";
  import StateLine from "#lib/components/StateLine.svelte";
  import { formatTime } from "#lib/format/time.js";
  import { NO_DELIVERY_WORD } from "#lib/sources/standing.js";
  import { QUIET_WORDS } from "#lib/status/smtp.js";

  // A mail server's state word, on the list and on its page. It has one only
  // while deliveries are missing, because MailArkiv sees nothing else of it.

  let {
    source,
    format = formatTime,
    aligned = false,
  }: {
    source: Pick<SmtpSource, "createdAt" | "lastDeliveryAt" | "quiet">;
    /** Formats the time. The list drops today's date. */
    format?: (rfc3339: string) => string;
    /** Line the state up with the facts below it. */
    aligned?: boolean;
  } = $props();
</script>

<!-- After 24 hours a source that never delivered is quiet too. -->
{#if source.quiet}
  <StateLine tone="warn" word={QUIET_WORDS.name} {aligned}>
    {QUIET_WORDS.meaning}
  </StateLine>
{:else if source.lastDeliveryAt === null}
  <StateLine tone="neutral" word={NO_DELIVERY_WORD} {aligned}>
    Added <time datetime={source.createdAt}>{format(source.createdAt)}</time>
  </StateLine>
{/if}
