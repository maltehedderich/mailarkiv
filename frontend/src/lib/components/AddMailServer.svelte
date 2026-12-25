<script lang="ts">
  import CloseIcon from "~icons/lucide/x";
  import { tick } from "svelte";

  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import { addSmtpSource, type SmtpSourceField } from "#lib/api.js";
  import { signInPath } from "#lib/session.js";
  import { INTAKE_GUIDE_URL } from "#lib/sources/describe.js";
  import {
    isValidName,
    SMTP_FIELD_PROBLEMS,
    splitNetworks,
    trimSourceField,
  } from "#lib/sources/form.js";
  import { ModalDrawer } from "#lib/ui/modal-drawer.svelte.js";
  import { guardForm } from "#lib/ui/unsaved.js";

  import CheckField from "./CheckField.svelte";
  import DiscardSource from "./DiscardSource.svelte";
  import FormField from "./FormField.svelte";
  import Toasts from "./Toasts.svelte";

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

  let name = $state("");
  let networks = $state("");
  let journalReports = $state(false);

  let saving = $state(false);
  let outcome: "intake_off" | "unavailable" | null = $state(null);
  /** The fields the last attempt refused, each with a line under it. */
  let refused: SmtpSourceField[] = $state([]);

  const dirty = $derived(name !== "" || networks !== "" || journalReports);

  let dialog: HTMLDialogElement;
  let discardDialog: DiscardSource;
  let form: HTMLFormElement;
  let outcomeBox: HTMLDivElement;

  const guard = guardForm({
    dialog: () => dialog,
    dirty: () => dirty,
    saving: () => saving,
    ask: (discard) => discardDialog.open(discard),
  });

  // The address decides whether the drawer is open, so Back and a direct
  // address work.
  const modal = new ModalDrawer({
    dialog: () => dialog,
    place: "drawer",
    open: () => open,
    onOpen: () => {
      guard.hold();
      name = "";
      networks = "";
      journalReports = false;
      saving = false;
      outcome = null;
      refused = [];
    },
    afterOpen: () => {
      // showModal() would focus Close, the first control.
      void tick().then(() => {
        if (dialog.open) form.querySelector("input")?.focus();
      });
    },
    onClose: () => onclose(),
    onScrimClose: guard.close,
  });

  function problem(field: SmtpSourceField): string | null {
    return refused.includes(field) ? SMTP_FIELD_PROBLEMS[field] : null;
  }

  /** Marks the fields and moves focus to the first, so its line is heard. */
  async function refuse(fields: SmtpSourceField[]) {
    refused = fields;
    await tick();
    form.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }

  async function save(event: SubmitEvent) {
    event.preventDefault();
    // aria-disabled, not disabled, keeps focus on the button while it waits.
    if (saving) return;
    outcome = null;
    refused = [];
    name = trimSourceField(name);
    const entries = splitNetworks(networks);
    const missing: SmtpSourceField[] = [];
    if (!isValidName(name)) missing.push("name");
    if (entries.length === 0) missing.push("networks");
    if (missing.length > 0) {
      await refuse(missing);
      return;
    }

    // The drawer can't close while it saves, so the answer always finds it.
    saving = true;
    const result = await addSmtpSource({
      name,
      networks: entries,
      journalReports,
    });
    switch (result.kind) {
      case "ok":
        // Still saving until the source's page replaces the list.
        guard.release();
        await goto(`/sources/smtp/${result.value.id}`);
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        saving = false;
        await refuse(result.fields);
        return;
      default:
        saving = false;
        outcome = result.kind;
        await tick();
        outcomeBox.scrollIntoView({ block: "nearest" });
    }
  }
</script>

<dialog
  bind:this={dialog}
  class="drawer"
  aria-labelledby="{id}-title"
  onclose={modal.onclose}
  oncancel={guard.oncancel}
  onpointerdown={modal.onpointerdown}
  onclick={modal.onclick}
>
  <header>
    <h2 id="{id}-title">Add a mail server</h2>
    <button
      class="button ghost icon-only"
      type="button"
      aria-label="Close"
      aria-disabled={saving ? "true" : undefined}
      onclick={guard.close}
    >
      <CloseIcon />
    </button>
  </header>

  <div class="main">
    <div class="body">
      <form
        id="{id}-form"
        bind:this={form}
        aria-labelledby="{id}-title"
        novalidate
        onsubmit={save}
      >
        <p class="intro">
          The mail server sends MailArkiv a copy of each message over SMTP. When
          you save, MailArkiv makes up the address for those copies.
        </p>
        <FormField
          label="Name"
          bind:value={name}
          hint="Shown in the source list and in each message's history."
          problem={problem("name")}
          autocomplete="off"
        />
        <FormField
          label="Networks"
          bind:value={networks}
          rows={3}
          hint="The IP addresses the mail server connects from, one per line. A range such as 192.0.2.0/24 or 2001:db8::/64 works too. MailArkiv accepts nothing from other addresses."
          problem={problem("networks")}
        />
        <!-- A mark on a server that sends plain copies lets a forged report
             from anyone pass as archived mail. -->
        <CheckField label="Sends journal reports" bind:checked={journalReports}>
          Turn this on only for a mail server that wraps every message in a
          journal report. MailArkiv then shows the message inside each report.
          Leave it off for Postfix or Google Workspace. They send plain copies,
          and anyone could send a forged report through them.
        </CheckField>
      </form>
      <div class="result" bind:this={outcomeBox} role="status">
        {#if outcome === "intake_off"}
          <p class="what">
            SMTP intake is off, because the server started without an SMTP
            listen address. Nothing was saved.
          </p>
          <p class="next">
            To turn it on, follow the operator guide's
            <a href={INTAKE_GUIDE_URL}>section on SMTP</a>.
          </p>
        {:else if outcome === "unavailable"}
          <p class="problem">
            Save didn't finish, so the mail server may or may not have been
            added. Reload this page and look for it in the list before you try
            again. If this repeats, check the server log.
          </p>
        {/if}
      </div>
    </div>
    <!-- The page's toasts are inert behind this modal, so the drawer has its
         own. -->
    <Toasts place="drawer" />
  </div>

  <footer>
    <div class="buttons">
      <button
        class="button large"
        type="button"
        aria-disabled={saving ? "true" : undefined}
        onclick={guard.close}
      >
        Cancel
      </button>
      <button
        class="button large primary"
        type="submit"
        form="{id}-form"
        aria-disabled={saving ? "true" : undefined}
      >
        {saving ? "Saving…" : "Save"}
      </button>
    </div>
  </footer>
</dialog>

<DiscardSource bind:this={discardDialog} />

<style>
  dialog {
    grid-template-rows: auto minmax(0, 1fr) auto;
  }

  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-12);
    min-height: var(--header-height);
    padding: var(--space-8) var(--space-12) var(--space-8) var(--space-16);
    border-bottom: 1px solid var(--line);
  }

  h2 {
    font-size: var(--size-section);
    font-weight: var(--weight-strong);
    letter-spacing: var(--tracking-section);
  }

  /* Holds the scrolling body and the toasts over its end. */
  .main {
    position: relative;
    display: grid;
    min-height: 0;
  }

  /* --toast-room is set by the toasts, so their stack never hides the end of
     the form or a focused control in it. */
  .body {
    padding: var(--space-16);
    padding-bottom: calc(var(--space-16) + var(--toast-room, 0px));
    overflow-y: auto;
    overscroll-behavior: contain;
    scroll-padding-bottom: var(--toast-room, 0px);
  }

  form {
    display: grid;
    gap: var(--space-16);
    min-width: 0;
  }

  .intro {
    color: var(--text-3);
    text-wrap: pretty;
  }

  /* Empty until an attempt fails, and only then apart from the fields. */
  .result:has(p) {
    margin-top: var(--space-20);
  }

  .what {
    color: var(--text-2);
  }

  .next {
    color: var(--text-3);
  }

  footer {
    padding: var(--space-12) var(--space-16);
    border-top: 1px solid var(--line);
  }

  .buttons {
    display: flex;
    justify-content: flex-end;
    gap: var(--space-8);
  }
</style>
