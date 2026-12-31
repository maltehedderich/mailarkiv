<script lang="ts" module>
  /** Why a save failed without naming a field. */
  export type Failure = "intake_off" | "unavailable";
</script>

<script lang="ts">
  import CloseIcon from "~icons/lucide/x";
  import { tick, type Snippet } from "svelte";

  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import type {
    SmtpSourceDetail,
    SmtpSourceField,
    SmtpSourceInput,
  } from "#lib/api.js";
  import { signInPath } from "#lib/session.js";
  import { INTAKE_GUIDE_URL } from "#lib/sources/describe.js";
  import {
    isValidName,
    networksProblem,
    SMTP_FIELD_PROBLEMS,
    splitNetworks,
    trimSourceField,
  } from "#lib/sources/form.js";
  import { ModalDrawer } from "#lib/ui/modal-drawer.svelte.js";
  import { guardForm } from "#lib/ui/unsaved.js";

  import CheckField from "./CheckField.svelte";
  import DiscardSource from "./DiscardSource.svelte";
  import DocsLink from "./DocsLink.svelte";
  import FormField from "./FormField.svelte";
  import Toasts from "./Toasts.svelte";

  // The form for a mail server that may deliver over SMTP, in a drawer. Adding
  // and editing one share it, and differ in what saving does.

  type Saved =
    | { kind: "ok"; value: SmtpSourceDetail }
    | { kind: "session_ended" }
    | { kind: "invalid_fields"; fields: SmtpSourceField[] }
    | { kind: Failure };

  let {
    open,
    title,
    start,
    editing = false,
    intro,
    save,
    onsaved,
    failure,
    onclose,
  }: {
    open: boolean;
    title: string;
    /** What the fields hold when the drawer opens. */
    start: SmtpSourceInput;
    /** The source exists, so closing discards changes and not a source. */
    editing?: boolean;
    /** Stands above the fields. Gets a function that fills them in. */
    intro?: Snippet<[(values: SmtpSourceInput) => void]>;
    /** Gets what the fields held when the drawer opened, too. */
    save: (input: SmtpSourceInput, opened: SmtpSourceInput) => Promise<Saved>;
    /** Leaves the drawer, which counts as saving until then. */
    onsaved: (source: SmtpSourceDetail) => Promise<void>;
    /** Says what a save that failed means, and what to do next. */
    failure: Snippet<[Failure]>;
    /** Called once the drawer has closed by Escape, Close, Cancel, or Back. */
    onclose: () => void;
  } = $props();

  const id = $props.id();

  let name = $state("");
  let networks = $state("");
  let journalReports = $state(false);
  /** `start` as the drawer opened. A reload since then doesn't change it. */
  let opened: SmtpSourceInput = $state.raw({
    name: "",
    networks: [],
    journalReports: false,
  });

  let saving = $state(false);
  let outcome: Failure | null = $state(null);
  /** The fields the last attempt refused, each with a line under it. */
  let refused: SmtpSourceField[] = $state([]);
  /** Networks' line, about the entries that were sent. */
  let networksLine = $state("");

  const dirty = $derived(
    name !== opened.name ||
      networks !== opened.networks.join("\n") ||
      journalReports !== opened.journalReports,
  );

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
      opened = start;
      ({ name, journalReports } = start);
      networks = start.networks.join("\n");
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

  /** Fills in the fields. A name that was typed stays. */
  function fill(values: SmtpSourceInput) {
    if (trimSourceField(name) === "") {
      name = values.name;
      edited("name");
    }
    networks = values.networks.join("\n");
    edited("networks");
    journalReports = values.journalReports;
  }

  function problem(field: SmtpSourceField): string | null {
    if (!refused.includes(field)) return null;
    return field === "networks" ? networksLine : SMTP_FIELD_PROBLEMS[field];
  }

  /** Clears a field's line once someone changes the field. */
  function edited(field: SmtpSourceField) {
    refused = refused.filter((name) => name !== field);
  }

  /** Marks the fields and moves focus to the first, so its line is heard. */
  async function refuse(fields: SmtpSourceField[], entries: string[]) {
    refused = fields;
    networksLine = networksProblem(entries);
    await tick();
    form.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }

  async function submit(event: SubmitEvent) {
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
      await refuse(missing, entries);
      return;
    }

    // The drawer can't close while it saves, so the answer always finds it.
    saving = true;
    const result = await save(
      { name, networks: entries, journalReports },
      opened,
    );
    switch (result.kind) {
      case "ok":
        guard.release();
        await onsaved(result.value);
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        saving = false;
        await refuse(result.fields, entries);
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
    <h2 id="{id}-title">{title}</h2>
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
        onsubmit={submit}
      >
        {@render intro?.(fill)}
        <FormField
          label="Name"
          bind:value={name}
          hint="Shown in the source list and in each message's history."
          problem={problem("name")}
          onedit={() => edited("name")}
          autocomplete="off"
        />
        <FormField
          label="Networks"
          bind:value={networks}
          rows={3}
          hint="The IP addresses the mail server connects from, one per line. A range such as 192.0.2.0/24 or 2001:db8::/64 works too. MailArkiv accepts nothing from other addresses."
          problem={problem("networks")}
          onedit={() => edited("networks")}
        />
        <!-- A mark on a server that sends plain copies lets a forged report
             from anyone pass as archived mail. -->
        <CheckField label="Sends journal reports" bind:checked={journalReports}>
          Turn this on only for a mail server that wraps every message in a
          journal report. MailArkiv then shows the message inside each report.
          Leave it off for Postfix or Google Workspace. They send plain copies,
          and anyone could send a forged report through them.
        </CheckField>
        <p class="docs">
          The documentation's
          <DocsLink href={INTAKE_GUIDE_URL}>page on mail servers</DocsLink>
          explains the networks and what to set up on the other side.
        </p>
      </form>
      <div class="result" bind:this={outcomeBox} role="status">
        {#if outcome !== null}
          {@render failure(outcome)}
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
        class="button large primary swap"
        type="submit"
        form="{id}-form"
        aria-disabled={saving ? "true" : undefined}
      >
        <span class={{ unused: saving }}>Save</span><span
          class={{ unused: !saving }}
        >
          Saving…
        </span>
      </button>
    </div>
  </footer>
</dialog>

<DiscardSource bind:this={discardDialog} {editing} />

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

  .docs {
    color: var(--text-3);
    text-wrap: pretty;
  }

  /* Empty until an attempt fails, and only then apart from the fields. */
  .result {
    display: grid;
    gap: var(--space-4);
    /* Scrolled into view, it keeps off the footer's line. */
    scroll-margin-bottom: var(--space-16);
  }

  .result:has(:global(p)) {
    margin-top: var(--space-20);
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
