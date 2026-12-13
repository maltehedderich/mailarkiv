<script lang="ts">
  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import type { Attachment } from "#lib/api.js";
  import UntrustedText from "#lib/components/UntrustedText.svelte";
  import { cleanFileName, fetchAttachment } from "#lib/download/attachment.js";
  import { saveFile } from "#lib/download/save.js";
  import { formatSize } from "#lib/format/size.js";
  import { KIND_NOTES } from "#lib/message/words.js";
  import { signInPath } from "#lib/session.js";
  import { failureWords } from "#lib/toasts/words.js";

  // A section of a message's parts, with a Save for each. Save fetches the
  // decoded bytes and saves them only once all have arrived, under the
  // cleaned name, never shown in the browser. Names and types show in full.

  let {
    title,
    messageId,
    attachments,
  }: {
    /** The section's heading, before the count. */
    title: string;
    messageId: number;
    attachments: Attachment[];
  } = $props();

  // Two views of a message can be on screen at once while the sheet steps.
  const id = $props.id();

  type Saving =
    | { kind: "saving"; percent: number }
    | { kind: "failed"; what: string; next: string };

  /** Saves by part number. A save that succeeds leaves no line. */
  let saving = $state<Record<string, Saving>>({});

  async function save(attachment: Attachment, name: string) {
    const { position } = attachment;
    if (saving[position]?.kind === "saving") return;
    saving[position] = { kind: "saving", percent: 0 };
    const result = await fetchAttachment(messageId, position, (fraction) => {
      saving[position] = {
        kind: "saving",
        percent: Math.floor(fraction * 100),
      };
    });
    switch (result.kind) {
      case "ok":
        delete saving[position];
        saveFile(result.file, name);
        return;
      case "session_ended":
        delete saving[position];
        await goto(signInPath(page.url));
        return;
      case "canceled":
        delete saving[position];
        return;
      case "failed":
        saving[position] = {
          kind: "failed",
          ...failureWords(result.reason, "This attachment wasn't saved."),
        };
    }
  }
</script>

<!-- Under the subject, which is the sheet's h2. -->
<section class="attachments" aria-labelledby="{id}-heading">
  <h3 id="{id}-heading">
    {title}
    <span class="count">{attachments.length.toLocaleString("en")}</span>
  </h3>
  <ul>
    {#each attachments as attachment (attachment.position)}
      {@const name = cleanFileName(
        attachment.name,
        attachment.position,
        attachment.kind,
      )}
      {@const state = saving[attachment.position]}
      {@const busy = state?.kind === "saving"}
      {@const note = KIND_NOTES[attachment.kind]}
      <!-- The cleaned name differs from the one shown when cleaning removed
           characters, or the part had no name. -->
      {@const renamed = name !== attachment.name}
      <li>
        <span class="name">
          {#if attachment.name === null}<span class="missing">
              (no name)
            </span>{:else}<UntrustedText value={attachment.name} full />{/if}
        </span>
        <span class="type">
          {#if attachment.declaredType === null}<span class="missing">
              (no type)
            </span>{:else}<UntrustedText
              value={attachment.declaredType}
              full
            />{/if}
        </span>
        <span class="size">{formatSize(attachment.size)}</span>
        <button
          class="button save"
          type="button"
          aria-label="{busy ? 'Saving' : 'Save'} {name}"
          aria-disabled={busy ? "true" : undefined}
          onclick={() => save(attachment, name)}
        >
          <span class:unused={busy}>Save</span><span class:unused={!busy}>
            Saving…
          </span>
        </button>
        {#if note !== null || attachment.damaged || renamed}
          <span class="notes">
            {#if note !== null}<span>
                {note}
              </span>{/if}{#if attachment.damaged}<span class="damaged">
                <span class="dot"></span>Damaged encoding. Save keeps the bytes
                that could be decoded.
              </span>{/if}{#if renamed}<span>
                Saves as <span class="file">
                  <UntrustedText value={name} full />
                </span>
              </span>{/if}
          </span>
        {/if}
        <span class="saving" role="status">
          {#if state?.kind === "saving"}Saving… {state.percent}%{:else if state?.kind === "failed"}<span
              class="what"
            >
              {state.what}
            </span> <span class="next">{state.next}</span>{/if}
        </span>
      </li>
    {/each}
  </ul>
</section>

<style>
  h3 {
    margin: 0 0 var(--space-8);
    color: var(--text-1);
    font-size: var(--size-section);
    font-weight: var(--weight-strong);
    letter-spacing: var(--tracking-section);
  }

  .count {
    color: var(--text-3);
    font-weight: var(--weight-regular);
    font-variant-numeric: tabular-nums;
  }

  .missing {
    color: var(--text-3);
    font-weight: var(--weight-regular);
  }

  /* The rows share the list's columns, so types, sizes, and Saves line up.
     The type column is as wide as the widest type, up to 14rem, and the name
     takes the rest. */
  ul {
    display: grid;
    grid-template-columns: minmax(0, 1fr) fit-content(14rem) auto auto;
    column-gap: var(--space-16);
    row-gap: var(--space-4);
    margin: 0;
    padding: 0;
    list-style: none;
  }

  /* Name, type, size, and Save on the first line, level with the name's
     first line when it wraps. Notes and a save's progress go below. */
  li {
    display: grid;
    grid-template-columns: subgrid;
    grid-column: 1 / -1;
    align-items: baseline;
    align-content: center;
    min-height: var(--row-height);
    padding-block: var(--space-4);
    border-radius: var(--radius-medium);
  }

  /* The fill reaches into the gutters as two flat shadows. They paint
     outside the row without adding to what the body can scroll, where
     negative margins pushed the list past its section's edge. */
  @media (hover: hover) {
    li:hover {
      background: var(--fill-1);
      box-shadow:
        calc(-1 * var(--space-10)) 0 0 var(--fill-1),
        var(--space-6) 0 0 var(--fill-1);
    }
  }

  .name {
    min-width: 0;
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  .type {
    min-width: 0;
    color: var(--text-2);
  }

  .size {
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
    text-align: right;
    white-space: nowrap;
  }

  /* Both labels share one cell and the unused one is hidden, so the button
     is always as wide as "Saving…" and the row doesn't move during a save. */
  .save {
    display: inline-grid;
    place-items: center;
  }

  .save > span {
    grid-area: 1 / 1;
  }

  .save > .unused {
    visibility: hidden;
  }

  .notes,
  .saving {
    grid-column: 1 / -1;
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  .notes {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-4) var(--space-12);
    min-width: 0;
  }

  .file {
    font-family: var(--font-mono);
    font-variant-ligatures: none;
  }

  .saving:empty {
    display: none;
  }

  .saving {
    font-variant-numeric: tabular-nums;
  }

  .saving .what {
    color: var(--state-bad-text);
  }

  .damaged {
    display: inline-flex;
    gap: var(--space-6);
    align-items: baseline;
  }

  .dot {
    flex: none;
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
    background: var(--state-warn);
    transform: translateY(-1px);
  }

  /* DESIGN.md: at 720 px and below the name takes the width, then the type,
     size, and notes, with Save beside them, and a line between rows. */
  @media (max-width: 720px) {
    ul {
      grid-template-columns: minmax(0, 1fr);
      row-gap: 0;
    }

    li {
      grid-template-columns: minmax(0, 1fr) auto;
      gap: var(--space-2) var(--space-12);
      align-items: center;
      padding-block: var(--space-8);
      border-radius: 0;
    }

    li:not(:last-child) {
      border-bottom: 1px solid var(--line);
    }

    .name {
      grid-column: 1 / -1;
    }

    .size {
      text-align: left;
    }

    .save {
      grid-row: 2 / span 2;
      grid-column: 2;
    }
  }
</style>
