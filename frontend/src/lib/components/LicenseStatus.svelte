<script lang="ts">
  import type { LicenseStatus } from "#lib/api.js";
  import { licenseWords } from "#lib/status/license.js";

  // Until when the program's license is valid, and what to do once that
  // matters. The server judges the state, so this never compares dates.

  let {
    license,
    providerConnected,
  }: { license: LicenseStatus; providerConnected: boolean } = $props();

  const words = $derived(licenseWords(license, providerConnected));
</script>

<div class="lead">
  <p class="state">
    <span class="dot {words.tone}"></span><span class="word">
      {words.word}
    </span>
  </p>
  {#if words.what !== null}
    <p class="what">{words.what}</p>
  {/if}
  {#if words.next !== null}
    <p class="next">{words.next}</p>
  {/if}
</div>

<style>
  .lead {
    display: grid;
    gap: var(--space-2);
    max-width: 68ch;
  }

  /* As in the Integrity section: the word is the line's one emphasis, and its
     dot hangs in the gutter. */
  .state {
    position: relative;
    display: flex;
    align-items: baseline;
    gap: var(--space-8);
  }

  .word {
    color: var(--text-1);
    font-weight: var(--weight-medium);
    font-variant-numeric: tabular-nums;
  }

  .dot {
    position: absolute;
    top: calc((var(--leading-body) - var(--dot-size)) / 2);
    left: calc(-1 * (var(--dot-size) + var(--space-8)));
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
  }

  .dot.ok {
    background: var(--state-ok);
  }

  .dot.neutral {
    background: var(--text-4);
  }

  .dot.warn {
    background: var(--state-warn);
  }

  .dot.bad {
    background: var(--state-bad);
  }

  .what {
    color: var(--text-2);
  }

  .next {
    color: var(--text-3);
  }

  @media (max-width: 720px) {
    /* No gutter to hang it in, so the dot comes back into the line, and
       stays on the first when the words wrap. */
    .dot {
      position: static;
      flex: none;
      align-self: flex-start;
      margin-top: calc((var(--leading-body) - var(--dot-size)) / 2);
    }
  }
</style>
