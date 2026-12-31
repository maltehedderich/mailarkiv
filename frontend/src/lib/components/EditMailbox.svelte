<script lang="ts">
  import { onDestroy } from "svelte";

  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import {
    checkImapSource,
    editImapSource,
    type ConnectionChange,
    type Security,
    type ImapSourceChange,
    type ImapSourceDetail,
    type ImapSourceField,
  } from "#lib/api.js";
  import { formatCount } from "#lib/format/count.js";
  import { signInPath } from "#lib/session.js";
  import {
    chosenNames,
    currentChoice,
    imapFieldProblem,
    isValidName,
    journalMailboxChange,
    listsFoldersOnOpen,
    NO_PASSWORD_MANAGER,
    parsePort,
    trimSourceField,
    widenChoice,
    type FolderOption,
    type FormOutcome as Outcome,
  } from "#lib/sources/form.js";

  import Facts from "./Facts.svelte";
  import FolderChoice from "./FolderChoice.svelte";
  import FormDrawer from "./FormDrawer.svelte";
  import FormField from "./FormField.svelte";
  import FormOutcome from "./FormOutcome.svelte";
  import JournalMailboxField from "./JournalMailboxField.svelte";
  import RemovalWarning from "./RemovalWarning.svelte";
  import SecurityField from "./SecurityField.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Changes a mailbox's name, connection, password, folders, or journal
  // mailbox setting, in a drawer over its page. The server and user name can't
  // change. Only the fields that differ are sent, and an empty password keeps
  // the stored one. The server's other folders are listed as the form opens,
  // unless signing in could lock the account; then Add folders lists them once
  // the administrator has entered a password. A Google mailbox has no
  // connection to change: its owner signs in at Google again instead.

  let {
    source,
    open,
    atPassword,
    onsaved,
    onclose,
  }: {
    source: ImapSourceDetail;
    open: boolean;
    /** Opens with focus on the password, if the mailbox has one. */
    atPassword: boolean;
    /** Shows the saved source, then closes the drawer. */
    onsaved: () => Promise<void>;
    /** Called once the drawer has closed, saved or not. */
    onclose: () => void;
  } = $props();

  interface Opened {
    id: string;
    name: string;
    port: string;
    security: Security;
    folders: string[];
    journalMailbox: boolean;
    google: boolean;
  }
  /**
   * The source as it was when the drawer opened, so a change to it since then
   * doesn't replace what's typed. Null, with an empty drawer, before the first
   * opening.
   */
  let before = $state.raw<Opened | null>(null);

  let name = $state("");
  let security: Security = $state("tls");
  let port = $state("");
  let password = $state("");
  let journalMailbox = $state(false);
  let folders: FolderOption[] = $state([]);
  /** Set once the server's folders are listed. */
  let listed = $state(false);
  /** How many folders the last listing added, or null before one. */
  let added: number | null = $state(null);
  /**
   * The listing as the form opens: `skipped` when it would sign in where it
   * mustn't, `failed` when it didn't finish. Add folders shows unless it
   * ran or runs.
   */
  let listing: "running" | "done" | "skipped" | "failed" = $state("done");

  let busy: "check" | "save" | null = $state(null);
  /** The save signs in first, because it changes how MailArkiv connects. */
  let signsIn = $state(false);
  let checkOutcome: Outcome | null = $state(null);
  /** What made the check that `checkOutcome` describes. */
  let checkAction = $state("Add folders");
  let saveOutcome: Outcome | null = $state(null);
  let refused: ImapSourceField[] = $state([]);

  /** Counts openings, so an answer to an earlier one is dropped. */
  let opening = 0;

  let drawer: FormDrawer;

  const dirty = $derived(
    before !== null &&
      (name !== before.name ||
        port !== before.port ||
        security !== before.security ||
        password !== "" ||
        journalMailbox !== before.journalMailbox ||
        chosenNames(folders).join("\n") !== before.folders.join("\n")),
  );

  function begin() {
    opening += 1;
    const now: Opened = {
      id: String(source.id),
      name: source.name,
      port: String(source.port),
      security: source.security,
      folders: source.folders.map((folder) => folder.name),
      journalMailbox: source.journalMailbox,
      google: source.signIn === "google",
    };
    before = now;
    ({ name, port, security, journalMailbox } = now);
    password = "";
    folders = currentChoice(now.folders);
    listed = false;
    busy = null;
    reset();
    listing = listsFoldersOnOpen(source.failure) ? "running" : "skipped";
    if (listing === "running") void listOnOpen(now.id);
  }

  function closed() {
    opening += 1;
    // The form stays in the page until the next opening, and this mustn't.
    password = "";
    onclose();
  }

  onDestroy(() => {
    opening += 1;
  });

  function problem(field: ImapSourceField): string | null {
    return refused.includes(field)
      ? imapFieldProblem(field, { password })
      : null;
  }

  /** Clears a field's line once someone changes the field. */
  function edited(field: ImapSourceField) {
    refused = refused.filter((name) => name !== field);
  }

  async function refuse(fields: ImapSourceField[]) {
    refused = fields;
    await drawer.focusRefused();
  }

  /** The connection fields that differ, which a sign-in checks. */
  function connectionChange(stored: Opened): ConnectionChange {
    port = trimSourceField(port);
    const change: ConnectionChange = {};
    if (parsePort(port) !== parsePort(stored.port)) {
      change.port = parsePort(port);
    }
    if (security !== stored.security) change.security = security;
    if (password !== "") change.password = password;
    return change;
  }

  function listedWords(added: number): string {
    return added === 1
      ? "1 more folder listed, unchecked."
      : `${formatCount(added)} more folders listed, unchecked.`;
  }

  function reset() {
    added = null;
    checkOutcome = null;
    saveOutcome = null;
    refused = [];
  }

  async function addFolders() {
    if (busy !== null || before === null) return;
    reset();
    checkAction = "Add folders";
    busy = "check";
    const asked = opening;
    const result = await checkImapSource(before.id, connectionChange(before));
    if (asked !== opening) return;
    busy = null;
    switch (result.kind) {
      case "ok": {
        const widened = widenChoice(folders, result.value);
        added = widened.length - folders.length;
        folders = widened;
        listed = true;
        return;
      }
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        if (result.fields.length === 0) checkOutcome = { kind: "unavailable" };
        else await refuse(result.fields);
        return;
      default:
        checkOutcome = result;
    }
  }

  // With the stored details, and without blocking Save, so a rename never
  // waits for the mail server. A refused field here means the stored
  // password didn't open, which the administrator didn't type, so the form
  // asks for one instead of marking the field.
  async function listOnOpen(id: string) {
    const asked = opening;
    const result = await checkImapSource(id, {});
    if (asked !== opening) return;
    switch (result.kind) {
      case "ok": {
        const widened = widenChoice(folders, result.value);
        added = widened.length - folders.length;
        folders = widened;
        listed = true;
        listing = "done";
        return;
      }
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        listing = "skipped";
        return;
      default:
        listing = "failed";
        checkAction = "Listing the server's folders";
        checkOutcome = result;
    }
  }

  async function save() {
    if (busy !== null || before === null) return;
    reset();
    name = trimSourceField(name);
    if (!isValidName(name)) {
      await refuse(["name"]);
      return;
    }
    const chosen = chosenNames(folders);
    if (chosen.length === 0) {
      await refuse(["folders"]);
      return;
    }

    const connection = connectionChange(before);
    const change: ImapSourceChange = {
      ...connection,
      ...journalMailboxChange(before.journalMailbox, journalMailbox),
    };
    if (name !== before.name) change.name = name;
    if (chosen.join("\n") !== before.folders.join("\n")) {
      change.folders = chosen;
    }
    signsIn = Object.keys(connection).length > 0;
    // The drawer can't close while it saves, so the answer always finds it.
    busy = "save";
    const result = await editImapSource(before.id, change);
    switch (result.kind) {
      case "ok":
        // Still busy until the page has the saved source.
        drawer.release();
        await onsaved();
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        busy = null;
        if (result.fields.length > 0) {
          await refuse(result.fields);
          return;
        }
        saveOutcome = { kind: "unavailable" };
        break;
      default:
        busy = null;
        saveOutcome = result;
    }
    await drawer.showResult();
  }
</script>

<FormDrawer
  bind:this={drawer}
  {open}
  title="Edit mailbox"
  editing
  {dirty}
  saving={busy === "save"}
  waiting={busy === "check" || (busy === "save" && signsIn)
    ? "mail server"
    : busy}
  start={atPassword ? 'input[type="password"]' : "input"}
  onopen={begin}
  onsubmit={save}
  onclose={closed}
>
  {#if before !== null}
    <FormField
      label="Name"
      bind:value={name}
      problem={problem("name")}
      onedit={() => edited("name")}
      {...NO_PASSWORD_MANAGER}
    />
    <div class="fixed">
      <Facts>
        <div>
          <dt>Server</dt>
          <dd><UntrustedText value={source.host} /></dd>
        </div>
        <div>
          <dt>User name</dt>
          <dd><UntrustedText value={source.userName} /></dd>
        </div>
      </Facts>
      <p class="hint">
        These can't change. To collect another mailbox, add it under Sources.
      </p>
    </div>
    {#if !before.google}
      <SecurityField
        bind:security
        bind:port
        securityProblem={problem("security")}
        portProblem={problem("port")}
        onedit={edited}
      />
      <FormField
        label="Password"
        type="password"
        bind:value={password}
        hint="Leave empty to keep the stored password."
        problem={problem("password")}
        onedit={() => edited("password")}
        {...NO_PASSWORD_MANAGER}
      />
    {/if}
    <JournalMailboxField bind:checked={journalMailbox} />
    <div class="folders">
      <!-- Add folders doesn't add the line with Select all, or the press would
           push its own button down. -->
      <FolderChoice
        bind:options={folders}
        listing={listing === "running" ||
          (busy === "check" && folders.length > 1)}
        problem={problem("folders")}
        onedit={() => edited("folders")}
      />
      {#if listing === "skipped" && before.google}
        <p class="hint">
          The server's other folders can be listed once the mailbox is connected
          again, on the source's page.
        </p>
      {:else if listing === "skipped" || listing === "failed"}
        <!-- Stays once the folders are listed, so focus stays on it. Another
             press lists them again. -->
        <button
          class="button large"
          type="button"
          aria-disabled={busy !== null ? "true" : undefined}
          onclick={addFolders}
        >
          {busy === "check" ? "Listing folders…" : "Add folders"}
        </button>
        {#if listing === "skipped" && !listed}
          <p class="hint">
            Add folders signs in to list the server's other folders. Enter the
            mailbox's current password first.
          </p>
        {/if}
      {/if}
      <!-- New folders show as unchecked rows, so only screen readers hear how
           many came, and the line leaves the layout. That none came isn't
           visible, so it's said. -->
      <p
        class={added !== null && added > 0 && listing !== "running"
          ? "visually-hidden"
          : "hint"}
        role="status"
      >
        {#if listing === "running"}
          Listing the server's other folders…
        {:else if added === 0}
          The server has no other folders.
        {:else if added !== null}
          {listedWords(added)}
        {/if}
      </p>
      <FormOutcome
        outcome={checkOutcome}
        action={checkAction}
        ending={checkAction === "Add folders" ? "Nothing was changed." : ""}
        signIn={source.signIn}
        stored={before.google}
      />
    </div>
    {#if listed}
      <RemovalWarning />
    {/if}
  {/if}

  {#snippet result()}
    <FormOutcome
      outcome={saveOutcome}
      action="Save"
      ending="Nothing was changed."
      signIn={source.signIn}
      stored={before?.google}
    />
  {/snippet}
</FormDrawer>

<style>
  .fixed,
  .folders {
    display: grid;
    gap: var(--space-8);
  }

  /* The drawer is narrow, so its facts take the narrow label column. */
  .fixed {
    --facts-label: 96px;
  }

  .folders > .button {
    justify-self: start;
  }

  .hint {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
    text-wrap: pretty;
  }
</style>
