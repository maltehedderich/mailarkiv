<script lang="ts">
  import type { Observation } from "#lib/api.js";
  import { deletionText } from "#lib/deletion/words.js";
  import { formatCount } from "#lib/format/count.js";
  import { entryName, NO_SENDER_GIVEN, REMOVED } from "#lib/format/row.js";
  import { formatSize } from "#lib/format/size.js";
  import { formatTime } from "#lib/format/time.js";
  import type { Identity } from "#lib/message/load.js";
  import {
    DELETION_REFUSED,
    DELETION_WAITING,
    problems,
    startDeletion,
  } from "#lib/problems.svelte.js";

  import ConfirmDialog from "./ConfirmDialog.svelte";
  import Facts from "./Facts.svelte";
  import FileName from "./FileName.svelte";
  import FullAddress from "./FullAddress.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Asks before deleting the message the sheet shows, naming it with what
  // could be read, as the sheet's own facts do. Cancel comes first and takes
  // focus, so Enter alone deletes nothing. The message ID is fixed when it
  // opens, so a step or a late load can't change what it deletes.

  let {
    ongone,
  }: {
    /**
     * MailArkiv answered that the message is no longer in the archive.
     * Called once, while the dialog still shows why.
     */
    ongone?: () => void;
  } = $props();

  const dom = $props.id();
  const [deletes, remains] = deletionText(1, "download");
  let dialog: ConfirmDialog;
  let target = $state.raw<{ id: number; identity: Identity } | null>(null);
  let busy = $state(false);
  let refusal = $state("");
  /** The message is no longer in the archive, so there's nothing to delete. */
  let gone = $state(false);

  // The tab runs one deletion or retry at a time. This dialog's own deletion
  // holds it too while it waits, which `busy` covers.
  const occupied = $derived(problems.busy && !busy);
  // Off but focusable, so focus stays on the button while it can't act.
  const off = $derived(busy || occupied || gone);
  // Says why Permanently delete is off from the start, and goes when the
  // other operation ends. Nothing was tried, so it isn't a refusal.
  const waiting = $derived(occupied && refusal === "");

  export function open(id: number, identity: Identity) {
    target = { id, identity };
    busy = false;
    refusal = "";
    gone = false;
    dialog.open();
  }

  /** The message it names is no longer the one shown. Nothing is sent. */
  export function dismiss() {
    dialog.close();
  }

  /** What the deletion's notification names the message by. */
  function nameOf(identity: Identity): string | null {
    if (identity.parsed) return identity.subject;
    return identity.entry === null ? null : entryName(identity.entry);
  }

  async function confirm() {
    if (off || target === null) return;
    busy = true;
    refusal = "";
    const outcome = await startDeletion(target.id, nameOf(target.identity));
    busy = false;
    if (outcome.kind === "refused") {
      // Only a confirmed refusal shows here, as Couldn't delete with its
      // reason.
      refusal = outcome.reason;
      if (outcome.reason === DELETION_REFUSED.stale) {
        gone = true;
        ongone?.();
      }
      return;
    }
    // Accepted closes the sheet too. An unknown outcome is followed in a
    // toast, so nothing here can claim it.
    dismiss();
  }

  const shown = $derived(target?.identity ?? null);

  /** Labels what names a message processing hasn't read. */
  const ORIGINS: Record<Observation["sourceType"], string> = {
    manual_import: "Imported from",
    imap_collection: "Collected from",
    archive_import: "Imported from",
    smtp_delivery: "Delivered by",
  };
</script>

{#snippet pair(first: string, second: string | null, removed = false)}<span
    class="pair"
  >
    <span class="first">
      <UntrustedText value={first} full />
    </span>{#if removed}<span class="missing">
        {REMOVED}
      </span>{/if}{#if second === null}<span class="missing">
        {NO_SENDER_GIVEN}
      </span>{:else}<span class="second">
        <UntrustedText value={second} full />
      </span>{/if}
  </span>{/snippet}

<!-- The description names the message, so a screen reader hears which one
     before the consequences. -->
<ConfirmDialog
  bind:this={dialog}
  {busy}
  top
  cancelLabel={gone ? "Close" : "Cancel"}
  describedBy="{dom}-facts {dom}-text {dom}-problem"
  problem={waiting ? DELETION_WAITING : refusal}
  problemWaiting={waiting}
  problemId="{dom}-problem"
>
  {#snippet title()}Permanently delete this message?{/snippet}
  {#if shown !== null}
    <div id="{dom}-facts">
      <Facts fit>
        {#if shown.parsed}
          <div>
            <dt>Subject</dt>
            <dd>
              {#if shown.subject === null}<span class="missing">
                  (no subject)
                </span>{:else}<span class="value">
                  <UntrustedText value={shown.subject} full />
                </span>{/if}
            </dd>
          </div>
        {:else if shown.entry !== null}
          {const entry = $derived(shown.entry)}
          <div>
            <dt>{ORIGINS[entry.sourceType]}</dt>
            <dd>
              {#if entry.sourceType === "manual_import"}<span class="value">
                  <FileName name={entry.fileName} full />
                </span>{:else if entry.sourceType === "imap_collection"}{@render pair(
                  entry.source.name,
                  entry.folder,
                )}{:else if entry.sourceType === "archive_import"}{@render pair(
                  entry.sourceLabel,
                  entry.entryPath,
                )}{:else if entry.sourceType === "smtp_delivery"}{@render pair(
                  entry.source.name,
                  entry.envelopeSender,
                  entry.source.removed,
                )}{/if}
            </dd>
          </div>
        {/if}
        {#if shown.parsed || shown.sender !== null}
          {const sender = $derived(shown.sender)}
          <!-- Whole, as the sheet shows it. The label already says From, so
               the address isn't spoken with a second one. -->
          <div>
            <dt>From</dt>
            <dd>
              {#if sender === null || (sender.name === null && sender.address === null)}<span
                  class="missing"
                >
                  (no sender)
                </span>{:else}<span class="sender">
                  <FullAddress
                    name={sender.name}
                    address={sender.address}
                  />{#if sender.more > 0}<span class="more">
                      and {formatCount(sender.more)} more
                    </span>{/if}
                </span>{/if}
            </dd>
          </div>
        {/if}
        {#if shown.date !== null}
          <div>
            <dt>{shown.dateIsArchiveTime ? "Archived" : "Date"}</dt>
            <dd>
              <time class="value" datetime={shown.date}>
                {formatTime(shown.date)}
              </time>
            </dd>
          </div>
        {/if}
        {#if shown.size !== null}
          <div>
            <dt>Size</dt>
            <dd>{formatSize(shown.size)}</dd>
          </div>
        {/if}
      </Facts>
    </div>
  {/if}
  <div id="{dom}-text" class="text">
    <p>{deletes}</p>
    <p>{remains}</p>
  </div>
  {#snippet action()}
    <button
      class="button large primary swap"
      type="button"
      aria-disabled={off ? "true" : undefined}
      onclick={confirm}
    >
      <span class={{ unused: busy }}>Permanently delete</span>
      <span class={{ unused: !busy }} aria-hidden={!busy}>Deleting…</span>
    </button>
  {/snippet}
</ConfirmDialog>

<style>
  /* As the sheet's facts: values at body size beside labels at label size,
     each label on its value's first line. */
  div:has(> dt) {
    align-items: baseline;
  }

  dd {
    font-size: var(--size-body);
    line-height: var(--leading-body);
    overflow-wrap: anywhere;
  }

  .value {
    color: var(--text-1);
  }

  .pair,
  .sender {
    display: flex;
    flex-wrap: wrap;
    column-gap: var(--space-6);
    min-width: 0;
  }

  /* As a row's entry name: weight and colour, which the names can't fake,
     mark where the source name or label ends. */
  .first {
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  .second {
    color: var(--text-2);
  }

  .missing,
  .more {
    color: var(--text-3);
    font-weight: var(--weight-regular);
  }

  .text {
    display: grid;
    gap: var(--space-12);
  }

  .text p {
    text-wrap: pretty;
  }
</style>
