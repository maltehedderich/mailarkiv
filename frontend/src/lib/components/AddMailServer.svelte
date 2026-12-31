<script lang="ts">
  import { goto } from "$app/navigation";

  import { addSmtpSource } from "#lib/api.js";
  import {
    MICROSOFT_365_LISTED_ON,
    MICROSOFT_365_SOURCE,
  } from "#lib/sources/microsoft-365.js";

  import IntakeOff from "./IntakeOff.svelte";
  import MailServerDrawer from "./MailServerDrawer.svelte";

  // Adds a mail server that may deliver over SMTP, in a drawer over the
  // Sources list as for a mailbox. MailArkiv makes the address up when it
  // saves, so saving opens the page that shows it.

  let {
    open,
    onclose,
  }: {
    open: boolean;
    /** Called once the drawer has closed by Escape, Close, Cancel, or Back. */
    onclose: () => void;
  } = $props();

  const id = $props.id();
</script>

<MailServerDrawer
  {open}
  {onclose}
  title="Add a mail server"
  start={{ name: "", networks: [], journalReports: false }}
  save={(input) => addSmtpSource(input)}
  onsaved={(source) =>
    goto(`/sources/smtp/${source.id}`, {
      state: { news: "Mail server added." },
    })}
>
  {#snippet intro(fill)}
    <p class="intro">
      The mail server sends MailArkiv a copy of each message over SMTP. When you
      save, MailArkiv makes up the address for those copies.
    </p>
    <div class="microsoft">
      <button
        class="button"
        type="button"
        aria-describedby="{id}-microsoft"
        onclick={() => fill(MICROSOFT_365_SOURCE)}
      >
        Fill in for Microsoft 365
      </button>
      <p id="{id}-microsoft" class="hint">
        Enters the networks that Microsoft listed on {MICROSOFT_365_LISTED_ON},
        and turns on Sends journal reports. Once you save, the source's page
        shows the other steps.
      </p>
    </div>
  {/snippet}
  {#snippet failure(kind)}
    {#if kind === "intake_off"}
      <IntakeOff consequence="Nothing was saved." />
    {:else}
      <p class="problem">
        Save didn't finish, so the mail server may or may not have been added.
        Close this form and look for it in the list before you try again. If
        this repeats, check the server log.
      </p>
    {/if}
  {/snippet}
</MailServerDrawer>

<style>
  .intro {
    color: var(--text-3);
    text-wrap: pretty;
  }

  .microsoft {
    display: grid;
    justify-items: start;
    gap: var(--space-4);
  }

  .hint {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    text-wrap: pretty;
  }
</style>
