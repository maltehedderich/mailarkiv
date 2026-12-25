<script lang="ts">
  import { goto } from "$app/navigation";

  import { addSmtpSource } from "#lib/api.js";
  import { INTAKE_GUIDE_URL } from "#lib/sources/describe.js";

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
      <p class="what">
        SMTP intake is off, because the server started without an SMTP listen
        address. Nothing was saved.
      </p>
      <p class="next">
        To turn it on, follow the operator guide's
        <a href={INTAKE_GUIDE_URL}>section on SMTP</a>.
      </p>
    {:else}
      <p class="problem">
        Save didn't finish, so the mail server may or may not have been added.
        Reload this page and look for it in the list before you try again. If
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

  .what {
    color: var(--text-2);
  }

  .next {
    color: var(--text-3);
  }
</style>
