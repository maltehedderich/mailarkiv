<script lang="ts">
  import { goto } from "$app/navigation";

  import { addSmtpSource } from "#lib/api.js";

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
</script>

<MailServerDrawer
  {open}
  {onclose}
  title="Add a mail server"
  start={{ name: "", networks: [], journalReports: false }}
  save={(input) => addSmtpSource(input)}
  onsaved={(source) => goto(`/sources/smtp/${source.id}`)}
>
  {#snippet intro()}
    <p class="intro">
      The mail server sends MailArkiv a copy of each message over SMTP. When you
      save, MailArkiv makes up the address for those copies.
    </p>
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
</style>
