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
    type ServerFolder,
  } from "#lib/api.js";
  import { signInPath } from "#lib/session.js";
  import {
    IMAP_GUIDE_URL,
    MICROSOFT_365_GUIDE_URL,
    SECURITY_WORDS,
  } from "#lib/sources/describe.js";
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
  import { refusesPasswords } from "#lib/sources/hosts.js";

  import AddMailboxDrawer from "./AddMailboxDrawer.svelte";
  import DocsLink from "./DocsLink.svelte";
  import FolderChoice from "./FolderChoice.svelte";
  import FolderNote from "./FolderNote.svelte";
  import FormField from "./FormField.svelte";
  import JournalMailboxField from "./JournalMailboxField.svelte";
  import RemovalWarning from "./RemovalWarning.svelte";
  import SecurityField from "./SecurityField.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Adds a mailbox in two steps: sign in to it, then name it and choose its
  // folders. Each opening starts empty, and "Save and add another" goes back to
  // step one with only the server kept.

  let {
    open,
    canReceive,
    onclose,
  }: {
    open: boolean;
    /** Whether a mail server can be added in place of the mailbox. */
    canReceive: boolean;
    /** Called once the drawer has closed by Escape, Close, Cancel, or Back. */
    onclose: () => void;
  } = $props();

  const id = $props.id();

  /** The one host where MailArkiv keeps to Google's daily limit. */
  const LIMITED_HOST = "imap.gmail.com";
  /** How long Connect or Save may take before the form says what it waits for. */
  const SLOW_MS = 10_000;

  type Server = Pick<Connection, "host" | "security"> & { port: string };
  const NO_SERVER: Server = {
    host: "",
    security: "tls",
    port: String(DEFAULT_PORTS.tls),
  };

  /** What step one started with, so closing asks only about what's new. */
  let start: Server = $state.raw(NO_SERVER);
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
  /** The server's folders, as Connect listed them. */
  let listed: ServerFolder[] = $state.raw([]);
  let folders: FolderOption[] = $state([]);
  let busy: "connect" | "save" | "save another" | null = $state(null);
  /** Connect or Save, which both sign in, has taken a while. */
  let slow = $state(false);
  /** The mailbox that this opening added last. */
  let added: string | null = $state(null);
  let outcome: Outcome | null = $state(null);
  /** The button that `outcome` came from. */
  let action = $state("Connect");
  /** The fields the last attempt refused, each with a line under it. */
  let refused: ImapSourceField[] = $state([]);

  /** The name Connect filled in, replaced on a later Connect unless edited. */
  let suggestedName = "";
  /** Counts openings, so an answer to an earlier one is dropped. */
  let opening = 0;
  const dirty = $derived(
    host !== start.host ||
      security !== start.security ||
      port !== start.port ||
      userName !== "" ||
      password !== "" ||
      name !== "" ||
      journalMailbox ||
      connected !== null,
  );
  const saving = $derived(busy === "save" || busy === "save another");
  const refusing = $derived(refusesPasswords(host));

  let drawer: AddMailboxDrawer;

  $effect(() => {
    if (busy === null) return;
    const timer = setTimeout(() => (slow = true), SLOW_MS);
    return () => {
      clearTimeout(timer);
      slow = false;
    };
  });

  function reset() {
    added = null;
    begin(NO_SERVER);
  }

  /** Starts a mailbox from nothing but its server. */
  function begin(server: Server) {
    opening += 1;
    start = server;
    ({ host, security, port } = server);
    userName = "";
    password = "";
    name = "";
    journalMailbox = false;
    suggestedName = "";
    step = "connect";
    connected = null;
    listed = [];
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

  /** Clears a field's line once someone changes the field. */
  function edited(field: ImapSourceField) {
    refused = refused.filter((name) => name !== field);
  }

  async function refuse(fields: ImapSourceField[]) {
    refused = fields;
    await drawer.focusRefused();
  }

  async function show(from: string, next: Outcome) {
    action = from;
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
        listed = result.value;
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
        if (result.fields.length === 0) {
          await show("Connect", { kind: "unavailable" });
        } else await refuse(result.fields);
        return;
      default:
        await show("Connect", result);
    }
  }

  async function save(another: boolean) {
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

    const pressed = another ? "Save and add another" : "Save";
    busy = another ? "save another" : "save";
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
        if (another) {
          added = result.value.name;
          // As sent, not as in step one, which could be edited meanwhile.
          begin({
            host: connected.host,
            security: connected.security,
            port: String(connected.port),
          });
          await drawer.startStep("user name");
          return;
        }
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
          await show(pressed, { kind: "unavailable" });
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
        await show(pressed, result);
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
  {saving}
  {outcome}
  {action}
  {added}
  onopen={reset}
  onclose={closed}
>
  <!-- Until the next mailbox connects, and always there, so it's announced. -->
  <div role="status">
    {#if step === "connect" && connected === null && added !== null}
      <p class="added">
        Added <UntrustedText value={added} full />. Its first sync has started.
      </p>
    {/if}
  </div>
  {#if step === "connect" || connected === null}
    <form
      id="{id}-connect"
      aria-labelledby="{id}-title"
      novalidate
      onsubmit={connect}
    >
      <p class="intro">
        Connect signs in and lists the mailbox's folders. Nothing is saved until
        you choose them. The documentation's
        <DocsLink href={IMAP_GUIDE_URL}>page on IMAP</DocsLink> covers certificates
        and sign-in problems.
      </p>
      <FormField
        label="Server"
        bind:value={host}
        problem={problem("host")}
        onedit={() => edited("host")}
        {...NO_PASSWORD_MANAGER}
        autocapitalize="none"
        spellcheck="false"
      />
      <SecurityField
        bind:security
        bind:port
        securityProblem={problem("security")}
        portProblem={problem("port")}
        onedit={edited}
      />
      <!-- The mailbox's own sign-in, so a password manager may fill it. -->
      <FormField
        label="User name"
        bind:value={userName}
        problem={problem("user_name")}
        onedit={() => edited("user_name")}
        autocomplete="username"
        autocapitalize="none"
        spellcheck="false"
      />
      <FormField
        label="Password"
        type="password"
        bind:value={password}
        hint="Stored encrypted, and never shown again."
        problem={problem("password")}
        onedit={() => edited("password")}
        autocomplete="current-password"
      />
    </form>
  {:else}
    <form
      id="{id}-folders"
      aria-labelledby="{id}-title"
      novalidate
      onsubmit={(event) => {
        event.preventDefault();
        void save(false);
      }}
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
        onedit={() => edited("name")}
        autocomplete="off"
      />
      <FolderChoice
        bind:options={folders}
        problem={problem("folders")}
        onedit={() => edited("folders")}
      >
        <FolderNote
          folders={listed}
          google={connected.host.toLowerCase() === LIMITED_HOST}
          again="Change details, then Connect"
        />
      </FolderChoice>
      <!-- After the folders, so a small screen shows more than one of them. -->
      <div class="apart">
        <JournalMailboxField bind:checked={journalMailbox} />
        <RemovalWarning />
      </div>
    </form>
  {/if}

  {#snippet note()}
    <!-- Always there, so a line is announced when it comes, and only that
         line. Above the buttons, where it pushes no field aside. -->
    <div class="advice" role="status" aria-atomic="false">
      {#if step === "connect"}
        {#if refusing === "google"}
          <div class="notice">
            <p class="what">Google refuses a mailbox's own password.</p>
            <p class="next">
              Close this form and use
              <a href="/sources?add=google" data-sveltekit-reset="false">
                Add a Google mailbox
              </a>, where the owner signs in at Google. Or use the server
              imap.gmail.com with an app password that the owner created at
              Google.
            </p>
          </div>
        {:else if refusing === "microsoft"}
          <div class="notice">
            <p class="what">
              Microsoft doesn't accept passwords over IMAP, so MailArkiv can't
              sign in to this mailbox.
            </p>
            <p class="next">
              Microsoft 365 can send its mail to MailArkiv instead.
              {#if canReceive}
                Close this form and use
                <a href="/sources?add=smtp" data-sveltekit-reset="false">
                  Add a mail server
                </a>.
              {/if}
              The documentation's
              <DocsLink href={MICROSOFT_365_GUIDE_URL}>
                page on Microsoft 365
              </DocsLink> has all the steps.
            </p>
          </div>
        {/if}
      {/if}
      {#if slow}
        <p>
          Still waiting for the mail server. MailArkiv gives up after 120
          seconds.
        </p>
      {/if}
    </div>
  {/snippet}

  {#snippet submit()}
    {#if step === "connect"}
      <button
        class="button large primary swap"
        type="submit"
        form="{id}-connect"
        aria-disabled={busy !== null ? "true" : undefined}
      >
        <span class={{ unused: busy === "connect" }}>Connect</span><span
          class={{ unused: busy !== "connect" }}
        >
          Connecting…
        </span>
      </button>
    {:else}
      <!-- Not a submit button, or Enter in Name would press it. -->
      <button
        class="button large swap"
        type="button"
        aria-disabled={busy !== null ? "true" : undefined}
        onclick={() => save(true)}
      >
        <span class={{ unused: busy === "save another" }}>
          Save and add another
        </span><span class={{ unused: busy !== "save another" }}>Saving…</span>
      </button>
      <button
        class="button large primary swap"
        type="submit"
        form="{id}-folders"
        aria-disabled={busy !== null ? "true" : undefined}
      >
        <span class={{ unused: busy === "save" }}>Save</span><span
          class={{ unused: busy !== "save" }}
        >
          Saving…
        </span>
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

  .added {
    margin-bottom: var(--space-16);
    color: var(--text-1);
  }

  .advice {
    display: grid;
    gap: var(--space-8);
    color: var(--text-2);
    text-wrap: pretty;
  }

  /* Empty, it takes no gap in the footer. */
  .advice:not(:has(p)) {
    position: absolute;
  }
</style>
