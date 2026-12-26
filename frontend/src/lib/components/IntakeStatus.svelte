<script lang="ts">
  import type { SmtpStatus } from "#lib/api.js";
  import { formatCount } from "#lib/format/count.js";
  import { formatTime } from "#lib/format/time.js";
  import { INTAKE_WORDS, TURNED_AWAY_NOTE } from "#lib/status/smtp.js";

  // Whether mail servers can deliver, and the connections from networks that
  // no source allows. What went wrong with a delivery is in Problems.

  let { smtp }: { smtp: SmtpStatus } = $props();

  const words = $derived(INTAKE_WORDS[smtp.intake]);
</script>

<p class="state">
  <span class="dot {words.tone}"></span><span class="word">{words.word}</span>
</p>

<!-- While intake is off, nothing can connect, so a count of 0 would only
     suggest that nobody tried. -->
{#if smtp.intake === "listening"}
  <dl class="facts">
    <div>
      <dt>Connections turned away</dt>
      <dd>{formatCount(smtp.turnedAway?.count ?? 0)}</dd>
    </div>
    {#if smtp.turnedAway !== null}
      <div>
        <dt>Latest at</dt>
        <dd>
          <time datetime={smtp.turnedAway.lastAt}>
            {formatTime(smtp.turnedAway.lastAt)}
          </time>
        </dd>
      </div>
      <div>
        <dt>Latest from</dt>
        <dd class="address">{smtp.turnedAway.lastAddress}</dd>
      </div>
    {/if}
  </dl>
  {#if smtp.turnedAway !== null}
    <p class="note">{TURNED_AWAY_NOTE}</p>
  {/if}
{/if}

<style>
  /* As in the Search section: the dot hangs in the gutter, so the state word
     starts on the values' edge. */
  .state {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-8);
  }

  .word {
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  .dot {
    position: absolute;
    top: calc((var(--leading-body) - var(--dot-size)) / 2);
    left: calc(-1 * (var(--dot-size) + var(--space-8)));
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
    background: var(--text-4);
  }

  .dot.ok {
    background: var(--state-ok);
  }

  /* The page spans this list across its label and value columns. */
  dl {
    display: grid;
    grid-template-columns: subgrid;
    row-gap: var(--space-4);
    margin: 0;
  }

  .facts > div {
    grid-column: 1 / -1;
    display: grid;
    grid-template-columns: subgrid;
  }

  dt {
    color: var(--text-3);
  }

  dd {
    min-width: 0;
    margin: 0;
    color: var(--text-1);
    font-variant-numeric: tabular-nums;
  }

  /* An IPv6 address has up to 39 characters and no space. */
  .address {
    overflow-wrap: anywhere;
  }

  /* A line breaks before a time, never inside it. */
  time {
    white-space: nowrap;
  }

  .note {
    max-width: 68ch;
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    text-wrap: pretty;
  }

  @media (max-width: 720px) {
    dl {
      grid-template-columns: minmax(0, 1fr);
    }

    /* An address too long to sit beside its label takes the next line whole,
       so it can be compared with the mail server's. */
    .facts > div {
      display: flex;
      flex-wrap: wrap;
      column-gap: var(--space-16);
    }

    dd {
      margin-left: auto;
      text-align: right;
    }

    .dot {
      position: static;
      flex: none;
    }
  }
</style>
