<script lang="ts">
  import { onDestroy } from "svelte";

  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import {
    addOAuthSource,
    readOAuthClient,
    saveOAuthClient,
    startOAuthSignIn,
    type ImapSourceField,
    type OAuthMailbox,
  } from "#lib/api.js";
  import { signInPath } from "#lib/session.js";
  import { GOOGLE_GUIDE_URL } from "#lib/sources/describe.js";
  import {
    chosenNames,
    firstChoice,
    IMAP_FIELD_PROBLEMS,
    isValidName,
    NO_PASSWORD_MANAGER,
    trimSourceField,
    type FolderOption,
    type FormOutcome as Outcome,
  } from "#lib/sources/form.js";
  import { googleAccepts, returnAddress } from "#lib/sources/google.js";

  import AddMailboxDrawer from "./AddMailboxDrawer.svelte";
  import CopyValue from "./CopyValue.svelte";
  import FolderChoice from "./FolderChoice.svelte";
  import FormField from "./FormField.svelte";
  import JournalMailboxField from "./JournalMailboxField.svelte";
  import RemovalWarning from "./RemovalWarning.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Adds a Google mailbox in two steps: its owner signs in at Google, then the
  // administrator names it and chooses its folders. Google sends the browser
  // back to a page of its own, which opens this drawer again with the mailbox.
  // The first time, the administrator enters the OAuth client before that.

  let {
    open,
    finished,
    connected,
    onclose,
  }: {
    open: boolean;
    /** The mailbox that a sign-in at Google opened, or null before one. */
    finished: OAuthMailbox | null;
    /** Whether a source signs in with the client already. */
    connected: boolean;
    /** Called once the drawer has closed by Escape, Close, Cancel, or Back. */
    onclose: () => void;
  } = $props();

  const id = $props.id();

  let step: "loading" | "client" | "sign-in" | "folders" = $state("loading");
  /** The saved client's ID, or null when there is none to sign in with. */
  let savedClient: string | null = $state(null);
  let clientId = $state("");
  let clientSecret = $state("");
  /** The mailbox to save. */
  let mailbox: OAuthMailbox | null = $state.raw(null);
  let name = $state("");
  let journalMailbox = $state(false);
  let folders: FolderOption[] = $state([]);

  let busy: "client" | "sign-in" | "save" | null = $state(null);
  let outcome: Outcome | null = $state(null);
  /** What made the attempt that `outcome` describes. */
  let action = $state("");
  /** The fields the last attempt refused, each with a line under it. */
  let refused: ImapSourceField[] = $state([]);

  /** Counts openings, so an answer to an earlier one is dropped. */
  let opening = 0;
  const dirty = $derived(
    mailbox !== null || clientSecret !== "" || clientId !== (savedClient ?? ""),
  );

  const TITLES = {
    loading: "Sign in at Google",
    client: "Set up the Google client",
    "sign-in": "Sign in at Google",
    folders: "Choose folders",
  };
  const STEPS = {
    loading: null,
    client: null,
    "sign-in": "Step 1 of 2",
    folders: "Step 2 of 2",
  };

  let drawer: AddMailboxDrawer;

  function reset() {
    opening += 1;
    savedClient = null;
    clientId = "";
    clientSecret = "";
    mailbox = finished;
    name = "";
    journalMailbox = false;
    folders = [];
    busy = null;
    outcome = null;
    refused = [];
    if (finished === null) {
      void loadClient();
      return;
    }
    if (isValidName(finished.userName)) name = finished.userName;
    folders = firstChoice(finished.folders);
    step = "folders";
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

  async function show(from: string, next: Outcome) {
    action = from;
    outcome = next;
    await drawer.showOutcome();
  }

  async function loadClient() {
    step = "loading";
    const asked = opening;
    const result = await readOAuthClient();
    if (asked !== opening) return;
    switch (result.kind) {
      case "ok":
        savedClient = result.value;
        clientId = result.value ?? "";
        step = result.value === null ? "client" : "sign-in";
        await drawer.startStep();
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      default:
        await show("Reading the Google client", result);
    }
  }

  async function saveClient(event: SubmitEvent) {
    event.preventDefault();
    // aria-disabled, not disabled, keeps focus on the button while it waits.
    if (busy !== null) return;
    outcome = null;
    refused = [];
    clientId = trimSourceField(clientId);
    clientSecret = trimSourceField(clientSecret);
    busy = "client";
    const asked = opening;
    const result = await saveOAuthClient({ clientId, clientSecret });
    if (asked !== opening) return;
    busy = null;
    switch (result.kind) {
      case "ok":
        savedClient = result.value;
        clientId = result.value ?? "";
        clientSecret = "";
        step = "sign-in";
        await drawer.startStep("title");
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        if (result.fields.length === 0) {
          await show("Save", { kind: "unavailable" });
        } else await refuse(result.fields);
        return;
      default:
        await show("Save", result);
    }
  }

  async function changeClient() {
    if (busy !== null) return;
    outcome = null;
    step = "client";
    await drawer.startStep();
  }

  async function keepClient() {
    if (busy !== null) return;
    outcome = null;
    refused = [];
    clientId = savedClient ?? "";
    clientSecret = "";
    step = "sign-in";
    await drawer.startStep("title");
  }

  async function signIn(event: SubmitEvent) {
    event.preventDefault();
    if (busy !== null) return;
    outcome = null;
    busy = "sign-in";
    const asked = opening;
    const result = await startOAuthSignIn(null);
    if (asked !== opening) return;
    switch (result.kind) {
      case "ok":
        // Still busy until Google's page replaces this one.
        window.location.assign(result.value);
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      default:
        busy = null;
        await show("Continue to Google", result);
    }
  }

  async function otherMailbox() {
    if (busy !== null) return;
    mailbox = null;
    outcome = null;
    refused = [];
    await loadClient();
  }

  async function save(event: SubmitEvent) {
    event.preventDefault();
    if (busy !== null || mailbox === null) return;
    outcome = null;
    refused = [];
    name = trimSourceField(name);
    const chosen = chosenNames(folders);
    const broken: ImapSourceField[] = [];
    if (!isValidName(name)) broken.push("name");
    if (chosen.length === 0) broken.push("folders");
    if (broken.length > 0) {
      await refuse(broken);
      return;
    }

    // The drawer can't close while it saves, so the answer always finds it.
    busy = "save";
    const result = await addOAuthSource({
      signInId: mailbox.signInId,
      name,
      folders: chosen,
      journalMailbox,
    });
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
          await show("Save", { kind: "unavailable" });
        } else await refuse(result.fields);
        return;
      default:
        busy = null;
        await show("Save", result);
    }
  }
</script>

{#snippet addressNotice()}
  {#if !googleAccepts(page.url.origin)}
    <div class="notice">
      <p class="what">
        Google won't accept this address. It takes only HTTPS with a public
        domain name, or localhost.
      </p>
      <p class="next">
        Open MailArkiv at such an address, then come back to this form.
      </p>
    </div>
  {/if}
{/snippet}

<AddMailboxDrawer
  bind:this={drawer}
  {id}
  {open}
  kind="Add a Google mailbox"
  step={STEPS[step]}
  title={TITLES[step]}
  {dirty}
  saving={busy === "save"}
  {outcome}
  {action}
  signIn="google"
  onopen={reset}
  onclose={closed}
>
  {#if step === "client"}
    <form
      id="{id}-client"
      aria-labelledby="{id}-title"
      novalidate
      onsubmit={saveClient}
    >
      <p class="intro">
        Google lets MailArkiv in only through an OAuth client that belongs to
        you. You create it once in the Google Cloud console, as the
        documentation's <a href={GOOGLE_GUIDE_URL}>page on Google mailboxes</a>
        explains.
      </p>
      <div class="address">
        <p class="label">Authorized redirect URI</p>
        <p class="hint">Add it to the client at Google, exactly like this.</p>
        <CopyValue
          value={returnAddress(page.url.origin)}
          name="redirect URI"
          block
        />
      </div>
      {@render addressNotice()}
      <FormField
        label="Client ID"
        bind:value={clientId}
        problem={problem("client_id")}
        {...NO_PASSWORD_MANAGER}
        autocapitalize="none"
        spellcheck="false"
      />
      <FormField
        label="Client secret"
        type="password"
        bind:value={clientSecret}
        hint="Stored encrypted, and never shown again."
        problem={problem("client_secret")}
        {...NO_PASSWORD_MANAGER}
      />
    </form>
  {:else if step === "sign-in"}
    <form
      id="{id}-sign-in"
      aria-labelledby="{id}-title"
      novalidate
      onsubmit={signIn}
    >
      <div class="settled">
        <p>Google client {savedClient}</p>
        <button
          class="button"
          type="button"
          aria-disabled={busy !== null ? "true" : undefined}
          onclick={changeClient}
        >
          Change client
        </button>
      </div>
      <p class="intro">
        The mailbox's owner signs in at Google in this browser and allows access
        to the mailbox. Google then sends you back here to choose the folders.
        MailArkiv never sees the password.
      </p>
      <p class="intro">
        Google's page says that MailArkiv may read, write, and delete mail,
        because Google offers nothing narrower for IMAP. MailArkiv only reads
        the mailbox and never changes it.
      </p>
      {@render addressNotice()}
    </form>
  {:else if step === "folders" && mailbox !== null}
    <form
      id="{id}-folders"
      aria-labelledby="{id}-title"
      novalidate
      onsubmit={save}
    >
      <div class="settled">
        <p><UntrustedText value={mailbox.userName} /> at Google</p>
        <button
          class="button"
          type="button"
          aria-disabled={busy !== null ? "true" : undefined}
          onclick={otherMailbox}
        >
          Sign in again
        </button>
      </div>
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
    {#if step === "client" && connected}
      <div class="notice">
        <p class="what">
          With another client ID, every Google mailbox stops until its owner has
          signed in again.
        </p>
        <p class="next">
          A new secret for the same client needs no new sign-ins.
        </p>
      </div>
    {:else if step === "folders"}
      <RemovalWarning />
    {/if}
  {/snippet}

  {#snippet submit()}
    {#if step === "client"}
      {#if savedClient !== null}
        <button
          class="button large"
          type="button"
          aria-disabled={busy !== null ? "true" : undefined}
          onclick={keepClient}
        >
          Keep client
        </button>
      {/if}
      <button
        class="button large primary"
        type="submit"
        form="{id}-client"
        aria-disabled={busy !== null ? "true" : undefined}
      >
        {busy === "client" ? "Saving…" : "Save client"}
      </button>
    {:else if step === "sign-in"}
      <button
        class="button large primary"
        type="submit"
        form="{id}-sign-in"
        aria-disabled={busy !== null ? "true" : undefined}
      >
        {busy === "sign-in" ? "Opening Google…" : "Continue to Google"}
      </button>
    {:else if step === "folders"}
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
  .address {
    display: grid;
    gap: var(--space-6);
    min-width: 0;
  }

  /* As a field's label and hint, though nothing can be typed here. */
  .label {
    color: var(--text-2);
    font-size: var(--size-label);
    font-weight: var(--weight-medium);
    line-height: var(--leading-label);
  }

  .hint {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }
</style>
