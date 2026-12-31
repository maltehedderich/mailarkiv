<script lang="ts">
  import { onDestroy } from "svelte";

  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import {
    addImapSource,
    checkNewImapSource,
    type Connection,
    type Security,
    type ImapSourceField,
  } from "#lib/api.js";
  import { signInPath } from "#lib/session.js";
  import { SECURITY_WORDS } from "#lib/sources/describe.js";
  import {
    chosenNames,
    DEFAULT_PORTS,
    IMAP_FIELD_PROBLEMS,
    firstChoice,
    isValidName,
    NO_PASSWORD_MANAGER,
    parsePort,
    trimSourceField,
    type FolderOption,
    type FormOutcome as Outcome,
  } from "#lib/sources/form.js";

  import AddMailboxDrawer from "./AddMailboxDrawer.svelte";
  import FolderChoice from "./FolderChoice.svelte";
  import FormField from "./FormField.svelte";
  import JournalMailboxField from "./JournalMailboxField.svelte";
  import RemovalWarning from "./RemovalWarning.svelte";
  import SecurityField from "./SecurityField.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Adds a mailbox in two steps: sign in to it, then name it and choose its
  // folders. Each opening starts empty.

  let {
    open,
    onclose,
  }: {
    open: boolean;
    /** Called once the drawer has closed by Escape, Close, Cancel, or Back. */
    onclose: () => void;
  } = $props();

  const id = $props.id();

  let host = $state("");
  let security: Security = $state("tls");
  let port = $state(String(DEFAULT_PORTS.tls));
  let userName = $state("");
  let password = $state("");
  let name = $state("");
  let journalMailbox = $state(false);

  let step: "connect" | "folders" = $state("connect");
  /** The details Connect signed in with, which Save sends. */
  let connected: Connection | null = $state(null);
  let folders: FolderOption[] = $state([]);
  let busy: "connect" | "save" | null = $state(null);
  let outcome: Outcome | null = $state(null);
  /** The fields the last attempt refused, each with a line under it. */
  let refused: ImapSourceField[] = $state([]);

  /** The name Connect filled in, replaced on a later Connect unless edited. */
  let suggestedName = "";
  /** Counts openings, so an answer to an earlier one is dropped. */
  let opening = 0;
  const dirty = $derived(
    host !== "" ||
      userName !== "" ||
      password !== "" ||
      name !== "" ||
      security !== "tls" ||
      port !== String(DEFAULT_PORTS.tls) ||
      journalMailbox ||
      connected !== null,
  );

  let drawer: AddMailboxDrawer;

  function reset() {
    opening += 1;
    host = "";
    security = "tls";
    port = String(DEFAULT_PORTS.tls);
    userName = "";
    password = "";
    name = "";
    journalMailbox = false;
    suggestedName = "";
    step = "connect";
    connected = null;
    folders = [];
    busy = null;
    outcome = null;
    refused = [];
  }

  function closed() {
    opening += 1;
    onclose();
  }

  onDestroy(() => {
    opening += 1;
  });

  function problem(field: ImapSourceField): string | null {
    return refused.includes(field) ? IMAP_FIELD_PROBLEMS[field] : null;
  }

  async function refuse(fields: ImapSourceField[]) {
    refused = fields;
    await drawer.focusRefused();
  }

  async function show(next: Outcome) {
    outcome = next;
    await drawer.showOutcome();
  }

  async function connect(event: SubmitEvent) {
    event.preventDefault();
    // aria-disabled, not disabled, keeps focus on the button while it waits.
    if (busy !== null) return;
    outcome = null;
    refused = [];

    host = trimSourceField(host);
    port = trimSourceField(port);
    userName = trimSourceField(userName);
    const details: Connection = {
      host,
      port: parsePort(port),
      security,
      userName,
      password,
    };
    const asked = opening;
    busy = "connect";
    const result = await checkNewImapSource(details);
    if (asked !== opening) return;
    busy = null;
    switch (result.kind) {
      case "ok":
        connected = details;
        folders = firstChoice(result.value);
        if ((name === "" || name === suggestedName) && isValidName(userName)) {
          name = suggestedName = userName;
        }
        step = "folders";
        await drawer.startStep("title");
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        if (result.fields.length === 0) await show({ kind: "unavailable" });
        else await refuse(result.fields);
        return;
      default:
        await show(result);
    }
  }

  async function save(event: SubmitEvent) {
    event.preventDefault();
    if (busy !== null || connected === null) return;
    outcome = null;
    refused = [];
    name = trimSourceField(name);
    const nameRefused = !isValidName(name);
    const chosen = chosenNames(folders);
    if (nameRefused || chosen.length === 0) {
      await refuse([
        ...(nameRefused ? (["name"] as const) : []),
        ...(chosen.length === 0 ? (["folders"] as const) : []),
      ]);
      return;
    }

    busy = "save";
    const asked = opening;
    const result = await addImapSource({
      ...connected,
      name,
      folders: chosen,
      journalMailbox,
    });
    if (asked !== opening) return;
    switch (result.kind) {
      case "ok":
        // Still busy until the source's page replaces the list.
        drawer.release();
        await goto(`/sources/${result.value.id}`);
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        busy = null;
        if (result.fields.length === 0) {
          await show({ kind: "unavailable" });
        } else if (
          result.fields.every(
            (field) => field === "name" || field === "folders",
          )
        ) {
          await refuse(result.fields);
        } else {
          step = "connect";
          await refuse(result.fields);
        }
        return;
      default:
        busy = null;
        await show(result);
    }
  }

  async function changeDetails() {
    if (busy !== null) return;
    outcome = null;
    refused = [];
    step = "connect";
    await drawer.startStep();
  }
</script>

<AddMailboxDrawer
  bind:this={drawer}
  {id}
  {open}
  kind="Add a mailbox"
  step="Step {step === 'connect' ? 1 : 2} of 2"
  title={step === "connect" ? "Connect to the mailbox" : "Choose folders"}
  {dirty}
  saving={busy === "save"}
  {outcome}
  action={step === "connect" ? "Connect" : "Save"}
  onopen={reset}
  onclose={closed}
>
  {#if step === "connect" || connected === null}
    <form
      id="{id}-connect"
      aria-labelledby="{id}-title"
      novalidate
      onsubmit={connect}
    >
      <p class="intro">
        Connect signs in and lists the mailbox's folders. Nothing is saved until
        you choose them.
      </p>
      <FormField
        label="Server"
        bind:value={host}
        problem={problem("host")}
        {...NO_PASSWORD_MANAGER}
        autocapitalize="none"
        spellcheck="false"
      />
      <SecurityField
        bind:security
        bind:port
        securityProblem={problem("security")}
        portProblem={problem("port")}
      />
      <!-- The mailbox's own sign-in, so a password manager may fill it. -->
      <FormField
        label="User name"
        bind:value={userName}
        problem={problem("user_name")}
        autocomplete="username"
        autocapitalize="none"
        spellcheck="false"
      />
      <FormField
        label="Password"
        type="password"
        bind:value={password}
        problem={problem("password")}
        autocomplete="current-password"
      />
    </form>
  {:else}
    <form
      id="{id}-folders"
      aria-labelledby="{id}-title"
      novalidate
      onsubmit={save}
    >
      <div class="settled">
        <p>
          <UntrustedText value={connected.userName} /> on
          <span class="unit">
            <UntrustedText value={connected.host} />,
          </span>
          port {connected.port}, {SECURITY_WORDS[connected.security]}
        </p>
        <button
          class="button"
          type="button"
          aria-disabled={busy !== null ? "true" : undefined}
          onclick={changeDetails}
        >
          Change details
        </button>
      </div>
      <!-- Name belongs here, not in step one, because Connect doesn't
           send it. Step one holds only what the check signs in with. -->
      <FormField
        label="Name"
        bind:value={name}
        hint="Shown in the source list and in each message's history."
        problem={problem("name")}
        autocomplete="off"
      />
      <!-- Above the folders, so a long list can't push it out of view. -->
      <JournalMailboxField bind:checked={journalMailbox} />
      <FolderChoice bind:options={folders} problem={problem("folders")} />
    </form>
  {/if}

  {#snippet note()}
    {#if step === "folders"}
      <RemovalWarning />
    {/if}
  {/snippet}

  {#snippet submit()}
    {#if step === "connect"}
      <button
        class="button large primary"
        type="submit"
        form="{id}-connect"
        aria-disabled={busy !== null ? "true" : undefined}
      >
        {busy === "connect" ? "Connecting…" : "Connect"}
      </button>
    {:else}
      <button
        class="button large primary"
        type="submit"
        form="{id}-folders"
        aria-disabled={busy !== null ? "true" : undefined}
      >
        {busy === "save" ? "Saving…" : "Save"}
      </button>
    {/if}
  {/snippet}
</AddMailboxDrawer>

<style>
  /* The server and its comma break together, and a long name still cuts in
     its middle. */
  .unit {
    display: inline-flex;
    max-width: 100%;
    min-width: 0;
    vertical-align: bottom;
  }
</style>
