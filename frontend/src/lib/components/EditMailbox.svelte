<script lang="ts">
  import { onMount, tick, untrack } from "svelte";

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
    IMAP_FIELD_PROBLEMS,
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
  import FormField from "./FormField.svelte";
  import FormOutcome from "./FormOutcome.svelte";
  import JournalMailboxField from "./JournalMailboxField.svelte";
  import RemovalWarning from "./RemovalWarning.svelte";
  import SecurityField from "./SecurityField.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // Changes a mailbox's name, connection, password, folders, or journal
  // mailbox setting. The server and user name can't change. Only the fields
  // that differ are sent, and an empty password keeps the stored one. The
  // server's other folders are listed as the form opens, unless signing in
  // could lock the account; then Add folders lists them once the
  // administrator has entered a password. A Google mailbox has no connection
  // to change: its owner signs in at Google again instead.

  let {
    source,
    onsaved,
    oncancel,
  }: {
    source: ImapSourceDetail;
    /** After the server saved the change. */
    onsaved: () => Promise<void>;
    oncancel: () => void;
  } = $props();

  // The form starts from the source as it was when Edit was pressed, so a
  // reload while editing doesn't replace what's typed.
  const before = untrack(() => ({
    id: String(source.id),
    name: source.name,
    port: source.port,
    security: source.security,
    folders: source.folders.map((folder) => folder.name),
    journalMailbox: source.journalMailbox,
    google: source.signIn === "google",
  }));

  let name = $state(before.name);
  let security: Security = $state(before.security);
  let port = $state(String(before.port));
  let password = $state("");
  let journalMailbox = $state(before.journalMailbox);
  let folders: FolderOption[] = $state(currentChoice(before.folders));
  /** Set once the server's folders are listed. */
  let listed = $state(false);
  /** How many folders the last listing added, or null before one. */
  let added: number | null = $state(null);
  /**
   * The listing as the form opens: `skipped` when it would sign in where it
   * mustn't, `failed` when it didn't finish. Add folders shows unless it
   * ran or runs.
   */
  let opening: "running" | "done" | "skipped" | "failed" = $state(
    untrack(() => (listsFoldersOnOpen(source.failure) ? "running" : "skipped")),
  );

  let busy: "check" | "save" | null = $state(null);
  let checkOutcome: Outcome | null = $state(null);
  /** What made the check that `checkOutcome` describes. */
  let checkAction = $state("Add folders");
  let saveOutcome: Outcome | null = $state(null);
  let refused: ImapSourceField[] = $state([]);

  let form: HTMLFormElement;
  let heading: HTMLHeadingElement;

  onMount(() => {
    heading.focus();
    // A late answer after Save or Cancel has nowhere to go.
    let open = true;
    if (opening === "running") void listOnOpen(() => open);
    return () => {
      open = false;
    };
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
    await tick();
    form
      .querySelector<HTMLElement>(
        '[aria-invalid="true"], fieldset[aria-describedby] input',
      )
      ?.focus();
  }

  /** The connection fields that differ, which a sign-in checks. */
  function connectionChange(): ConnectionChange {
    port = trimSourceField(port);
    const change: ConnectionChange = {};
    const portNumber = parsePort(port);
    if (portNumber !== before.port) change.port = portNumber;
    if (security !== before.security) change.security = security;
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
    if (busy !== null) return;
    reset();
    checkAction = "Add folders";
    busy = "check";
    const result = await checkImapSource(before.id, connectionChange());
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
  async function listOnOpen(isOpen: () => boolean) {
    const result = await checkImapSource(before.id, {});
    if (!isOpen()) return;
    switch (result.kind) {
      case "ok": {
        const widened = widenChoice(folders, result.value);
        added = widened.length - folders.length;
        folders = widened;
        listed = true;
        opening = "done";
        return;
      }
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        opening = "skipped";
        return;
      default:
        opening = "failed";
        checkAction = "Listing the server's folders";
        checkOutcome = result;
    }
  }

  async function save(event: SubmitEvent) {
    event.preventDefault();
    if (busy !== null) return;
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

    const change: ImapSourceChange = {
      ...connectionChange(),
      ...journalMailboxChange(before.journalMailbox, journalMailbox),
    };
    if (name !== before.name) change.name = name;
    if (chosen.join("\n") !== before.folders.join("\n")) {
      change.folders = chosen;
    }
    busy = "save";
    const result = await editImapSource(before.id, change);
    switch (result.kind) {
      case "ok":
        // Still busy until the page has the saved source.
        await onsaved();
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        busy = null;
        if (result.fields.length === 0) saveOutcome = { kind: "unavailable" };
        else await refuse(result.fields);
        return;
      default:
        busy = null;
        saveOutcome = result;
    }
  }

  function cancel() {
    if (busy === "save") return;
    oncancel();
  }
</script>

<form bind:this={form} aria-labelledby="edit-title" novalidate onsubmit={save}>
  <h2 id="edit-title" bind:this={heading} tabindex="-1">Edit mailbox</h2>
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
    <p class="note">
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
      listing={opening === "running" ||
        (busy === "check" && folders.length > 1)}
      problem={problem("folders")}
      onedit={() => edited("folders")}
    />
    {#if opening === "skipped" && before.google}
      <p class="note">
        The server's other folders can be listed once the mailbox is connected
        again, on the source's page.
      </p>
    {:else if opening === "skipped" || opening === "failed"}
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
      {#if opening === "skipped" && !listed}
        <p class="note">
          Add folders signs in to list the server's other folders. Enter the
          mailbox's current password first.
        </p>
      {/if}
    {/if}
    <!-- New folders show as unchecked rows, so only screen readers hear how
         many came, and the line leaves the layout. That none came isn't
         visible, so it's said. -->
    <p
      class={added !== null && added > 0 && opening !== "running"
        ? "visually-hidden"
        : "note"}
      role="status"
    >
      {#if opening === "running"}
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
  <!-- As in the add drawer: the warning, then Cancel, and the primary button
       at the end. -->
  <div class="footer">
    {#if listed}
      <RemovalWarning />
    {/if}
    <div class="buttons">
      <button
        class="button large"
        type="button"
        aria-disabled={busy === "save" ? "true" : undefined}
        onclick={cancel}
      >
        Cancel
      </button>
      <button
        class="button large primary"
        type="submit"
        aria-disabled={busy !== null ? "true" : undefined}
      >
        {busy === "save" ? "Saving…" : "Save"}
      </button>
    </div>
  </div>
  <FormOutcome
    outcome={saveOutcome}
    action="Save"
    ending="Nothing was changed."
    signIn={source.signIn}
    stored={before.google}
  />
</form>

<style>
  /* The page's sections put their headings in a 136 px label column, so the
     form does too, with its fields in a column as wide as the add form. */
  form {
    display: grid;
    grid-template-columns: 136px minmax(0, var(--form-width-wide));
    gap: var(--space-16);
  }

  form > :global(*) {
    grid-column: 2;
  }

  /* On the baseline of the Name label beside it. */
  h2 {
    grid-row: 1;
    grid-column: 1;
    align-self: baseline;
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  h2 + :global(*) {
    grid-row: 1;
    align-self: baseline;
  }

  .fixed,
  .folders {
    display: grid;
    gap: var(--space-8);
  }

  /* The form's column is narrow, so its facts take the narrow label column. */
  .fixed {
    --facts-label: 96px;
  }

  .folders > .button {
    justify-self: start;
  }

  .note {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  .footer {
    display: grid;
    gap: var(--space-12);
    padding-top: var(--space-16);
    border-top: 1px solid var(--line);
  }

  .buttons {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: var(--space-8);
  }

  /* Labels move above their content, as the page's sections do. */
  @media (max-width: 720px) {
    form {
      grid-template-columns: minmax(0, 1fr);
    }

    form > :global(*) {
      grid-column: 1;
    }

    h2,
    h2 + :global(*) {
      grid-row: auto;
    }
  }
</style>
