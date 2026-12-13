<script lang="ts">
  import ArchiveTimeIcon from "~icons/lucide/calendar-off";

  import type { Address, MessageContent, Observation } from "#lib/api.js";
  import Facts from "#lib/components/Facts.svelte";
  import FullHash from "#lib/components/FullHash.svelte";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { formatBytes } from "#lib/format/size.js";
  import { formatTime } from "#lib/format/time.js";
  import { foldAddresses } from "#lib/message/view.js";
  import {
    archiveTimeReason,
    PROBLEM_NAMES,
    problemPart,
    STATES,
  } from "#lib/message/words.js";

  // The message's subject, header fields, date, and state. Every value from
  // the mail shows in full through UntrustedText, so nothing it holds can
  // pass for MailArkiv's own text. A long recipient field folds behind a
  // button that shows the rest in place.

  let {
    content,
    entry,
    subjectId,
  }: {
    content: MessageContent;
    /** The newest entry, which names a message processing hasn't read. */
    entry: Observation | null;
    /** Names the dialog around the header, which focuses it on opening. */
    subjectId: string;
  } = $props();

  const parsed = $derived(content.parsed);
  const archiveTime = $derived(parsed === null || content.dateReason !== null);
  const processing = $derived(STATES[content.processing]);

  function sameAsAddress(address: Address): boolean {
    return (
      address.name !== null &&
      address.address !== null &&
      address.name.toLowerCase() === address.address.toLowerCase()
    );
  }

  const fields = $derived(
    parsed === null
      ? []
      : (
          [
            ["From", parsed.from],
            ["To", parsed.to],
            ["Cc", parsed.cc],
            ["Bcc", parsed.bcc],
          ] as const
        ).filter(([label, list]) => label === "From" || list.length > 0),
  );

  /** Recipient fields showing every address. */
  let expanded = $state<Record<string, boolean>>({});
</script>

{#snippet address(entry: Address)}
  <span class="address">
    {#if entry.address === null || sameAsAddress(entry)}<span class="name">
        <UntrustedText value={entry.address ?? entry.name ?? ""} full />
      </span>{:else}{#if entry.name !== null}<span class="name">
          <UntrustedText value={entry.name} full />
        </span>{/if}<span class="mailbox">
        <UntrustedText value={entry.address} full />
      </span>{/if}
  </span>
{/snippet}

<div class="header">
  <h2 class="subject" id={subjectId} tabindex="-1">
    {#if parsed === null}
      <!-- Processing hasn't read the subject, so the capture data names the
           message, as its row does. -->
      {#if entry === null}
        {processing.word}
      {:else if entry.sourceType === "manual_import"}
        {#if entry.fileName === null}<span class="missing">
            (no name)
          </span>{:else}<UntrustedText value={entry.fileName} full />{/if}
      {:else if entry.sourceType === "imap_collection"}
        <span class="pair">
          <UntrustedText value={entry.source.name} full /><span class="second">
            <UntrustedText value={entry.folder} full />
          </span>
        </span>
      {:else if entry.sourceType === "archive_import"}
        <span class="pair">
          <UntrustedText value={entry.sourceLabel} full /><span class="second">
            <UntrustedText value={entry.entryPath} full />
          </span>
        </span>
      {/if}
    {:else if parsed.subject === null}
      <span class="missing">(no subject)</span>
    {:else}
      <UntrustedText value={parsed.subject} full />
    {/if}
  </h2>

  <Facts fit>
    {#each fields as [label, list] (label)}
      {@const open = expanded[label] === true}
      {@const fold =
        label === "From" ? { shown: list, more: 0 } : foldAddresses(list, open)}
      <div>
        <dt>{label}</dt>
        <dd class="list">
          {#each fold.shown as entry, index (index)}
            {@render address(entry)}
          {:else}
            <span class="missing">(no sender)</span>
          {/each}
          {#if fold.more > 0}
            <button
              class="button ghost more"
              type="button"
              aria-expanded={open}
              onclick={() => (expanded[label] = !open)}
            >
              {open
                ? "Show fewer"
                : `Show ${fold.more.toLocaleString("en")} more`}
            </button>
          {/if}
        </dd>
      </div>
    {/each}
    <div>
      <dt>Date</dt>
      <dd>
        <span class="date">
          {#if archiveTime}<span class="mark" title="Archive time">
              <ArchiveTimeIcon /><span class="visually-hidden">
                Archive time
              </span>
            </span>{/if}<time datetime={content.listDate}>
            {formatTime(content.listDate)}
          </time>
        </span>
        {#if archiveTime}
          <span class="note">
            {archiveTimeReason(content.processing, content.dateReason)}
          </span>
        {/if}
      </dd>
    </div>
    {#if archiveTime && content.dateHeader !== null}
      <div>
        <dt>Date header</dt>
        <dd><UntrustedText value={content.dateHeader} full /></dd>
      </div>
    {/if}
    {#if content.processing !== "processed"}
      <div>
        <dt>State</dt>
        <dd class="list">
          <span class="state">
            <span class="dot {processing.tone}"></span>{processing.word}
          </span>
          {#each content.problems as problem, index (index)}
            <span class="problem">
              <span class="place">
                {problemPart(problem)}{#if problem.declaredType !== null},
                  <UntrustedText value={problem.declaredType} />{/if}
              </span>
              <span class="kind">{PROBLEM_NAMES[problem.kind]}</span>
            </span>
          {/each}
        </dd>
      </div>
    {/if}
    {#if parsed === null}
      <div>
        <dt>Size</dt>
        <dd class="numbers">{formatBytes(content.size)}</dd>
      </div>
      <div>
        <dt>Content hash</dt>
        <dd><FullHash hash={content.contentHash} /></dd>
      </div>
    {/if}
  </Facts>
</div>

<style>
  .header {
    display: grid;
    gap: var(--space-16);
  }

  /* Values read at body size, beside labels at label size. Each row lines
     its label up with its value's first line. */
  div:has(> dt) {
    align-items: baseline;
  }

  dd {
    font-size: var(--size-body);
    line-height: var(--leading-body);
  }

  /* Focused by the sheet so a screen reader hears what opened, not to be
     acted on, so it shows no ring. */
  .subject:focus {
    outline: none;
  }

  .subject {
    margin: 0;
    color: var(--text-1);
    font-size: var(--size-title);
    font-weight: var(--weight-strong);
    line-height: var(--leading-title);
    letter-spacing: var(--tracking-title);
    overflow-wrap: anywhere;
  }

  .missing {
    color: var(--text-3);
    font-weight: var(--weight-regular);
  }

  /* As a row's entry name: weight and colour, which the names can't fake,
     mark where the source name or label ends. */
  .pair {
    display: flex;
    flex-wrap: wrap;
    column-gap: var(--space-8);
  }

  .second {
    color: var(--text-2);
    font-weight: var(--weight-regular);
  }

  .list {
    display: grid;
    gap: var(--space-4);
  }

  /* Its label starts on the addresses' edge. */
  .more {
    justify-self: start;
    margin-inline-start: calc(-1 * var(--space-10));
  }

  /* As a row shows a sender, but whole: the name in medium --text-1, then
     the address in --text-2, each its own bdi. */
  .address {
    display: flex;
    flex-wrap: wrap;
    column-gap: var(--space-6);
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .name {
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  .mailbox {
    color: var(--text-2);
  }

  /* The text, not the mark or dot before it, gives the value its baseline,
     so it lines up with its label. */
  .date {
    display: inline-flex;
    gap: var(--space-4);
    align-items: baseline;
    color: var(--text-1);
  }

  .mark {
    display: inline-flex;
    align-self: center;
    color: var(--text-3);
  }

  .mark :global(svg) {
    width: var(--icon-size-small);
    height: var(--icon-size-small);
  }

  .note {
    display: block;
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  .state {
    display: inline-flex;
    gap: var(--space-6);
    align-items: baseline;
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  .dot {
    flex: none;
    align-self: center;
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
    background: var(--text-4);
  }

  .dot.ok {
    background: var(--state-ok);
  }

  .dot.warn {
    background: var(--state-warn);
  }

  .problem {
    display: flex;
    flex-wrap: wrap;
    column-gap: var(--space-6);
  }

  .place {
    color: var(--text-2);
  }

  .kind {
    color: var(--text-1);
  }

  .numbers {
    font-variant-numeric: tabular-nums;
  }
</style>
