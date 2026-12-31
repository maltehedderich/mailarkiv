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
  import { formatCount } from "#lib/format/count.js";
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
  import {
    forgetMailbox,
    keptMailbox,
    rememberSource,
  } from "#lib/sources/google-sign-in.js";

  import AddMailboxDrawer from "./AddMailboxDrawer.svelte";
  import ConfirmDialog from "./ConfirmDialog.svelte";
  import CopyValue from "./CopyValue.svelte";
  import DocsLink from "./DocsLink.svelte";
  import FolderChoice from "./FolderChoice.svelte";
  import FolderNote from "./FolderNote.svelte";
  import FormField from "./FormField.svelte";
  import GoogleAddressNotice from "./GoogleAddressNotice.svelte";
  import JournalMailboxField from "./JournalMailboxField.svelte";
  import RemovalWarning from "./RemovalWarning.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Adds a Google mailbox in two steps: its owner signs in at Google, then the
  // administrator names it and chooses its folders. Google sends the browser
  // back to a page of its own, which opens this drawer again with the mailbox.
  // The first time, the administrator enters the OAuth client before that. The
  // form for the client can also be opened alone, to change it.

  let {
    open,
    clientOnly,
    finished,
    connected,
    onclientsaved,
    onclose,
  }: {
    open: boolean;
    /**
     * Ask only for the Google client. Saving it goes back to Sources. It doesn't
     * change while the drawer exists.
     */
    clientOnly: boolean;
    /**
     * The mailbox that a sign-in at Google opened, or null to take the one that
     * this tab kept, if any.
     */
    finished: OAuthMailbox | null;
    /** How many sources sign in at Google. */
    connected: number;
    /**
     * Called once the drawer has closed after a `clientOnly` save, so what the
     * page says about it isn't said behind the drawer.
     */
    onclientsaved: () => void;
    /** Called once the drawer has closed by Escape, Close, Cancel, or Back. */
    onclose: () => void;
  } = $props();

  const id = $props.id();

  type Step = "loading" | "client" | "sign-in" | "folders";

  let step: Step = $state("loading");
  /** The saved client's ID, or null when there is none to sign in with. */
  let savedClient: string | null = $state(null);
  let clientId = $state("");
  let clientSecret = $state("");
  /** The mailbox to save. */
  let mailbox: OAuthMailbox | null = $state.raw(null);
  let name = $state("");
  let journalMailbox = $state(false);
  let folders: FolderOption[] = $state([]);

  let busy: "load" | "client" | "sign-in" | "save" | null = $state(null);
  /** The client couldn't be read, so the drawer has nothing but Try again. */
  let loadFailed = $state(false);
  let outcome: Outcome | null = $state(null);
  /** What made the attempt that `outcome` describes. */
  let action = $state("");
  /** The fields the last attempt refused, each with a line under it. */
  let refused: ImapSourceField[] = $state([]);

  /** This opening saved the client, which `clientOnly` tells once it closes. */
  let clientSaved = false;

  /** Counts openings, so an answer to an earlier one is dropped. */
  let opening = 0;
  const dirty = $derived(
    mailbox !== null || clientSecret !== "" || clientId !== (savedClient ?? ""),
  );

  const accepted = $derived(googleAccepts(page.url.origin));

  const STEPS: Record<Step, string | null> = {
    loading: null,
    client: null,
    "sign-in": "Step 1 of 2",
    folders: "Step 2 of 2",
  };
  const title = $derived.by(() => {
    switch (step) {
      case "loading":
        return clientOnly ? "Change the Google client" : "Sign in at Google";
      case "client":
        return savedClient === null
          ? "Set up the Google client"
          : "Change the Google client";
      case "sign-in":
        return "Sign in at Google";
      case "folders":
        return "Choose folders";
    }
  });

  let drawer: AddMailboxDrawer;
  let clientQuestion: ConfirmDialog;

  function reset() {
    opening += 1;
    clientSaved = false;
    savedClient = null;
    clientId = "";
    clientSecret = "";
    const opened = clientOnly ? null : (finished ?? keptMailbox());
    mailbox = opened;
    name = "";
    journalMailbox = false;
    folders = [];
    busy = null;
    loadFailed = false;
    outcome = null;
    refused = [];
    if (opened === null) {
      void loadClient();
      return;
    }
    if (isValidName(opened.userName)) name = opened.userName;
    folders = firstChoice(opened.folders);
    step = "folders";
  }

  function closed() {
    opening += 1;
    if (!clientOnly) forgetMailbox();
    onclose();
    if (clientOnly && clientSaved) onclientsaved();
  }

  // Leaving the page gives the mailbox up too. A reload doesn't run this.
  onDestroy(() => {
    opening += 1;
    forgetMailbox();
  });

  function problem(field: ImapSourceField): string | null {
    return refused.includes(field) ? IMAP_FIELD_PROBLEMS[field] : null;
  }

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

  async function loadClient() {
    step = "loading";
    outcome = null;
    busy = "load";
    const asked = opening;
    const result = await readOAuthClient();
    if (asked !== opening) return;
    busy = null;
    switch (result.kind) {
      case "ok":
        loadFailed = false;
        savedClient = result.value;
        clientId = result.value ?? "";
        step = clientOnly || result.value === null ? "client" : "sign-in";
        await drawer.startStep();
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      default:
        loadFailed = true;
        await show("Reading the Google client", result);
    }
  }

  async function readClientAgain() {
    if (busy !== null) return;
    await loadClient();
  }

  async function submitClient(event: SubmitEvent) {
    event.preventDefault();
    // aria-disabled, not disabled, keeps focus on the button while it waits.
    if (busy !== null) return;
    clientId = trimSourceField(clientId);
    clientSecret = trimSourceField(clientSecret);
    // The server refuses an empty field, so there would be nothing to confirm.
    const complete = clientId !== "" && clientSecret !== "";
    const another = savedClient !== null && clientId !== savedClient;
    if (complete && another && connected > 0) {
      clientQuestion.open();
      return;
    }
    await saveClient();
  }

  function clientConfirmed() {
    clientQuestion.close();
    void saveClient();
  }

  async function saveClient() {
    outcome = null;
    refused = [];
    busy = "client";
    const asked = opening;
    const result = await saveOAuthClient({ clientId, clientSecret });
    if (asked !== opening) return;
    switch (result.kind) {
      case "ok":
        savedClient = result.value;
        clientId = result.value ?? "";
        clientSecret = "";
        // Google gave a kept mailbox's access to the client before.
        forgetMailbox();
        if (clientOnly) {
          // Still busy until the list is back.
          clientSaved = true;
          drawer.release();
          await goto("/sources", { reset: false });
          return;
        }
        busy = null;
        step = "sign-in";
        await drawer.startStep("title");
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        busy = null;
        if (result.fields.length === 0) {
          await show("Save client", { kind: "unavailable" });
        } else await refuse(result.fields);
        return;
      default:
        busy = null;
        await show("Save client", result);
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
    if (busy !== null || !accepted) return;
    outcome = null;
    busy = "sign-in";
    const asked = opening;
    const result = await startOAuthSignIn(null);
    if (asked !== opening) return;
    switch (result.kind) {
      case "ok":
        rememberSource(null);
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
    forgetMailbox();
    mailbox = null;
    refused = [];
    const loaded = loadClient();
    // The button that was pressed goes away with its step.
    await drawer.startStep("title");
    await loaded;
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
        forgetMailbox();
        // Still busy until the source's page replaces the list.
        drawer.release();
        await goto(`/sources/${result.value.id}`, {
          state: { news: "Mailbox added." },
        });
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
      case "sign_in_over":
        forgetMailbox();
        busy = null;
        await show("Save", result);
        return;
      default:
        busy = null;
        await show("Save", result);
    }
  }
</script>

<AddMailboxDrawer
  bind:this={drawer}
  {id}
  {open}
  kind={clientOnly ? "Google client" : "Add a Google mailbox"}
  step={STEPS[step]}
  {title}
  {dirty}
  saving={busy === "save" || busy === "client"}
  editing={step === "client"}
  {outcome}
  {action}
  signIn="google"
  onopen={reset}
  onclose={closed}
>
  {#if step === "loading"}
    <p class="intro" role="status">
      {busy === "load" ? "Reading the Google client…" : ""}
    </p>
  {:else if step === "client"}
    <form
      id="{id}-client"
      aria-labelledby="{id}-title"
      novalidate
      onsubmit={submitClient}
    >
      <p class="intro">
        Google lets MailArkiv in only through an OAuth client that belongs to
        you. You create it once in the Google Cloud console, as the
        documentation's
        <DocsLink href={GOOGLE_GUIDE_URL}>page on Google mailboxes</DocsLink> explains.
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
      {#if !accepted}<GoogleAddressNotice id="{id}-address" />{/if}
      <FormField
        label="Client ID"
        bind:value={clientId}
        problem={problem("client_id")}
        onedit={() => edited("client_id")}
        {...NO_PASSWORD_MANAGER}
        autocapitalize="none"
        spellcheck="false"
      />
      <FormField
        label="Client secret"
        type="password"
        bind:value={clientSecret}
        hint="Stored encrypted, and never shown again. MailArkiv can't check it until someone signs in."
        problem={problem("client_secret")}
        onedit={() => edited("client_secret")}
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
        The mailbox's owner signs in at Google in this browser and allows
        access. You have 15 minutes for that, then 15 more to choose the folders
        here.
      </p>
      <p class="intro">
        Google may warn that it hasn't verified the app, because the client is
        your own. The owner goes on under Advanced. The documentation's
        <DocsLink href={GOOGLE_GUIDE_URL}>page on Google mailboxes</DocsLink> explains
        what Google asks for.
      </p>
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
        onedit={() => edited("name")}
        autocomplete="off"
      />
      <FolderChoice
        bind:options={folders}
        problem={problem("folders")}
        onedit={() => edited("folders")}
      >
        <FolderNote folders={mailbox.folders} google again="Sign in again" />
      </FolderChoice>
      <!-- After the folders, so a small screen shows more than one of them. -->
      <div class="apart">
        <JournalMailboxField bind:checked={journalMailbox} />
        <RemovalWarning />
      </div>
    </form>
  {/if}

  {#snippet note()}
    {#if step === "client" && connected > 0}
      <div class="notice">
        <p class="what">
          With another client ID, every Google mailbox stops until its owner has
          signed in again.
        </p>
        <p class="next">
          A new secret for the same client needs no new sign-ins.
        </p>
      </div>
    {:else if step === "sign-in" && !accepted}
      <!-- Above the button that it turns off, so nobody has to scroll to it. -->
      <GoogleAddressNotice id="{id}-address" />
    {/if}
  {/snippet}

  {#snippet submit()}
    {#if step === "loading" && loadFailed}
      <button
        class="button large primary"
        type="button"
        aria-disabled={busy !== null ? "true" : undefined}
        onclick={readClientAgain}
      >
        Try again
      </button>
    {:else if step === "client"}
      {#if savedClient !== null && !clientOnly}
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
      <!-- aria-disabled also at an address that Google won't accept, so the
           keyboard reaches the button and a screen reader says why it's off. -->
      <button
        class="button large primary"
        type="submit"
        form="{id}-sign-in"
        aria-disabled={busy !== null || !accepted ? "true" : undefined}
        aria-describedby={accepted ? undefined : `${id}-address`}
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

<ConfirmDialog bind:this={clientQuestion}>
  {#snippet title()}Change to another Google client?{/snippet}
  <p>
    {#if connected === 1}
      1 Google mailbox stops at its next sync. Its owner has to sign in at
      Google again.
    {:else}
      {formatCount(connected)} Google mailboxes stop at their next sync. Each one's
      owner has to sign in at Google again.
    {/if}
  </p>
  {#snippet action()}
    <button
      class="button large primary"
      type="button"
      onclick={clientConfirmed}
    >
      Change client
    </button>
  {/snippet}
</ConfirmDialog>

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
