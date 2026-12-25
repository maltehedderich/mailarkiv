<script lang="ts">
  import { editSmtpSource, type SmtpSourceDetail } from "#lib/api.js";
  import { mailServerChange } from "#lib/sources/form.js";

  import MailServerDrawer from "./MailServerDrawer.svelte";

  // Changes a mail server's name, networks, or journal report setting, in a
  // drawer over its page. Only the page replaces its address.

  let {
    source,
    open,
    onsaved,
    onclose,
  }: {
    source: SmtpSourceDetail;
    open: boolean;
    /** Shows the saved source, then closes the drawer. */
    onsaved: () => Promise<void>;
    /** Called once the drawer has closed, saved or not. */
    onclose: () => void;
  } = $props();
</script>

<MailServerDrawer
  {open}
  {onclose}
  editing
  title="Edit mail server"
  start={source}
  save={(input, opened) =>
    editSmtpSource(String(source.id), mailServerChange(opened, input))}
  {onsaved}
>
  {#snippet failure()}
    <p class="problem">
      Save didn't finish, so the changes may or may not have been saved. Reload
      this page to see what's saved before you try again. If this repeats, check
      the server log.
    </p>
  {/snippet}
</MailServerDrawer>
