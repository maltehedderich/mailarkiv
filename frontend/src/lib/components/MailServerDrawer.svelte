<script lang="ts" module>
  /** Why a save failed without naming a field. */
  export type Failure = "intake_off" | "unavailable";
</script>

<script lang="ts">
  import type { Snippet } from "svelte";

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
    widenedNetworks,
    type WidenedNetworks,
  } from "#lib/sources/form.js";

  import CheckField from "./CheckField.svelte";
  import DocsLink from "./DocsLink.svelte";
  import FormDrawer from "./FormDrawer.svelte";
  import FormField from "./FormField.svelte";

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

  let drawer: FormDrawer;

  /**
   * How long after the last change the form looks for ranges, because "/2" on
   * the way to "/24" would name another one.
   */
  const TYPING_MS = 400;
  let widened: WidenedNetworks | null = $state.raw(null);
  $effect(() => {
    const entries = splitNetworks(networks);
    const timer = setTimeout(
      () => (widened = widenedNetworks(entries)),
      TYPING_MS,
    );
    return () => clearTimeout(timer);
  });

  function begin() {
    opened = start;
    ({ name, journalReports } = start);
    networks = start.networks.join("\n");
    widened = null;
    saving = false;
    outcome = null;
    refused = [];
  }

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
    await drawer.focusRefused();
  }

  async function submit() {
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
        drawer.release();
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
        await drawer.showResult();
    }
  }
</script>

<FormDrawer
  bind:this={drawer}
  {open}
  {title}
  {editing}
  {dirty}
  {saving}
  waiting={saving ? "save" : null}
  onopen={begin}
  onsubmit={submit}
  {onclose}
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
    Turn this on only for a mail server that wraps every message in a journal
    report. MailArkiv then shows the message inside each report. Leave it off
    for Postfix or Google Workspace. They send plain copies, and anyone could
    send a forged report through them.
  </CheckField>
  <p class="docs">
    The documentation's
    <DocsLink href={INTAKE_GUIDE_URL}>page on mail servers</DocsLink>
    explains the networks and what to set up on the other side.
  </p>

  {#snippet note()}
    {#if widened !== null}
      {#each widened.lines as line, index (index)}
        <p class="widened">{line}</p>
      {/each}
      <p class="next">{widened.nextStep}</p>
    {/if}
  {/snippet}

  {#snippet result()}
    <div class="failure" role="status">
      {#if outcome !== null}
        {@render failure(outcome)}
      {/if}
    </div>
  {/snippet}
</FormDrawer>

<style>
  .docs,
  .next {
    color: var(--text-3);
    text-wrap: pretty;
  }

  .failure {
    display: grid;
    gap: var(--space-4);
  }

  /* An IPv6 range has no spaces to break at. */
  .widened {
    overflow-wrap: anywhere;
  }
</style>
