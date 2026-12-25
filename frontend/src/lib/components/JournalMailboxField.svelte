<script lang="ts">
  import CheckField from "./CheckField.svelte";

  // Marks a source as a journal mailbox. The hint says when, because a mark
  // on any other mailbox lets a forged report pass as archived mail.

  let { checked = $bindable() }: { checked: boolean } = $props();
</script>

<CheckField label="Journal mailbox" bind:checked>
  Mark this only if the mailbox receives nothing but journal reports from your
  own mail server. MailArkiv then shows the message inside each report. In any
  other mailbox, anyone could send a forged report.
</CheckField>
