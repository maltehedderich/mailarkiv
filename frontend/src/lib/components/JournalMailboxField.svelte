<script lang="ts">
  // Marks a source as a journal mailbox. The hint says when, because a mark
  // on any other mailbox lets a forged report pass as archived mail.

  let { checked = $bindable() }: { checked: boolean } = $props();

  const id = $props.id();
</script>

<div class="block">
  <label>
    <input type="checkbox" bind:checked aria-describedby="{id}-hint" />
    <span>Journal mailbox</span>
  </label>
  <p id="{id}-hint" class="hint">
    Mark this only if the mailbox receives nothing but journal reports from your
    own mail server. MailArkiv then shows the message inside each report. In any
    other mailbox, anyone could send a forged report.
  </p>
</div>

<style>
  .block {
    --box-size: 16px;
    display: grid;
  }

  label {
    display: flex;
    align-items: center;
    gap: var(--space-8);
    min-height: var(--control-height-large);
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  input {
    flex: none;
    width: var(--box-size);
    height: var(--box-size);
    margin: 0;
    accent-color: var(--text-1);
  }

  /* Under the label's text, so the box hangs. */
  .hint {
    padding-inline-start: calc(var(--box-size) + var(--space-8));
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    text-wrap: pretty;
  }

  @media (max-width: 720px) {
    label {
      min-height: var(--control-height-touch);
    }
  }
</style>
