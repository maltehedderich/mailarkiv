<script lang="ts">
  import type { ServerFolder } from "#lib/api.js";
  import { formatCount } from "#lib/format/count.js";
  import { leftOut, ownAllMail } from "#lib/sources/form.js";

  import UntrustedText from "./UntrustedText.svelte";

  // Why a new mailbox's folders start out as they do: which ones were left
  // unchecked, and what that costs at Google. It goes by the server's list,
  // so it stays the same while the choice below it changes.

  let {
    folders,
    google,
    again,
  }: {
    /** The server's list as received. */
    folders: ServerFolder[];
    /** Whether Google holds the mailbox. */
    google: boolean;
    /** What to press to list the folders again, such as Sign in again. */
    again: string;
  } = $props();

  /** How many folders of a kind the note names before it counts the rest. */
  const NAMES_SHOWN = 3;

  const allMail = $derived(ownAllMail(folders) !== undefined);
  const { shared, trashOrSpam } = $derived(leftOut(folders));
  const own = $derived(folders.filter((folder) => !folder.shared).length);
  const onlyTrashOrSpam = $derived(
    folders.every((folder) => !folder.shared && (folder.trash || folder.spam)),
  );
</script>

{#snippet list(names: string[])}
  {const named = $derived(names.slice(0, NAMES_SHOWN))}
  {const more = $derived(names.length - named.length)}
  <!-- A comma or period stays on its folder's line. The space after a comma is
       an expression, so formatting can't drop it. -->
  {#each named as name, index (index)}<span class="unit">
      <UntrustedText value={name} />{#if index < named.length - 1},
      {:else if more === 0}.{/if}
    </span>{" "}{/each}{#if more > 0}<span class="more">
      and {formatCount(more)} more.
    </span>{" "}{/if}
{/snippet}

{#snippet check()}Check any that you want to archive.{/snippet}

{#if google || folders.length > 1 || trashOrSpam.length > 0}
  <div class="note">
    {#if allMail}
      <p>
        {#if google}
          Only the folder with all mail is checked at first. It has everything
          except spam and trash.
        {:else}
          Only the folder with all mail is checked at first, because the others
          hold the same messages.
        {/if}
      </p>
    {:else}
      {#if google}
        <div class="notice">
          <p class="what">
            Gmail doesn't show MailArkiv the All Mail folder. A message with
            several labels is downloaded once for each and counts toward the
            daily limit every time. Mail without a label isn't archived.
          </p>
          <p class="next">
            To fix this, open Gmail's settings, choose Labels, and turn on Show
            in IMAP for All Mail. Then press {again}.
          </p>
        </div>
      {/if}
      {#if onlyTrashOrSpam}
        <p>
          The server lists only folders for trash and spam, so none is checked.
        </p>
      {:else if trashOrSpam.length > 0}
        <p>
          Not checked at first, because they look like trash or spam:
          {@render list(
            trashOrSpam,
          )}{#if shared.length === 0}{@render check()}{/if}
        </p>
      {/if}
    {/if}
    {#if shared.length > 0}
      <p>
        Not checked at first, because others share them with this mailbox:
        {@render list(shared)}{@render check()}
      </p>
    {/if}
    {#if !allMail && trashOrSpam.length === 0 && own > 1}
      <p>
        Every {shared.length === 0 ? "" : "other "}folder is checked at first.
        Uncheck any that hold trash or spam.
      </p>
    {/if}
    {#if google}
      <p>
        MailArkiv downloads at most 2,000 MB a day from a Google mailbox, so a
        large one takes several days. Nobody should delete mail there before the
        source shows Waiting.
      </p>
    {/if}
  </div>
{/if}

<style>
  .note {
    display: grid;
    gap: var(--space-8);
    min-width: 0;
  }

  /* As a field's hint, under the label it explains. */
  .note > p {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  .note p {
    text-wrap: pretty;
  }

  .unit {
    display: inline-flex;
    max-width: 100%;
    min-width: 0;
    vertical-align: bottom;
  }

  /* A folder's name can hold any words, so its colour sets it apart from
     MailArkiv's own. */
  .unit > :global(bdi) {
    color: var(--text-2);
  }

  .more {
    white-space: nowrap;
  }
</style>
