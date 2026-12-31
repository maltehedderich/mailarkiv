<script lang="ts">
  import { tick } from "svelte";

  import { goto } from "$app/navigation";

  import { setUp, type SetupResult } from "#lib/api.js";
  import FormField from "#lib/components/FormField.svelte";
  import PublicPage from "#lib/components/PublicPage.svelte";

  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();

  const MIN_PASSWORD_LENGTH = 12;

  // Over plain HTTP the account would be created and the session lost, so
  // nothing is sent. The page's notice says why.
  const secure = window.isSecureContext;

  let code = $state("");
  let email = $state("");
  let password = $state("");
  let busy = $state(false);
  let refusal = $state<Exclude<SetupResult, { kind: "ok" }> | null>(null);
  /** The password was too short when it was refused, and not too long. */
  let short = $state(false);
  let form: HTMLFormElement | undefined = $state();

  const fields = $derived(
    refusal?.kind === "invalid_fields" ? refusal.fields : [],
  );

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (busy || !secure) return;
    busy = true;
    // Clear first, so the same line is announced again after a second try.
    refusal = null;
    const result = await setUp({ code, email, password });
    if (result.kind === "ok") {
      // Still busy until the page opens, so a second press can't send the
      // form again.
      try {
        await goto("/", { replace: true });
      } finally {
        busy = false;
      }
      return;
    }
    busy = false;
    // Counted in code points, as the server counts them.
    short = [...password].length < MIN_PASSWORD_LENGTH;
    refusal = result;
    await tick();
    form?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }
</script>

<PublicPage title="Create the first account">
  <p class="intro">
    This archive is new. Create the administrator account that opens it.
  </p>

  <form bind:this={form} onsubmit={submit} novalidate>
    {#if data.needsCode}
      <FormField
        label="Setup code"
        name="code"
        autocomplete="off"
        autocapitalize="none"
        spellcheck={false}
        hint="The server's MAILARKIV_SETUP_CODE."
        problem={refusal?.kind === "invalid_code"
          ? "That setup code isn't right."
          : null}
        bind:value={code}
      />
    {/if}
    <FormField
      label="Email address"
      type="email"
      name="email"
      autocomplete="username"
      spellcheck={false}
      hint="You sign in with it. MailArkiv sends no mail to it."
      problem={fields.includes("email")
        ? "That email address isn't valid."
        : null}
      bind:value={email}
    />
    <FormField
      label="Password"
      type="password"
      name="password"
      autocomplete="new-password"
      hint="At least {MIN_PASSWORD_LENGTH} characters."
      problem={!fields.includes("password")
        ? null
        : short
          ? `Passwords must have at least ${MIN_PASSWORD_LENGTH} characters.`
          : "Passwords must be at most 4096 bytes."}
      bind:value={password}
    />
    <!-- aria-disabled while busy, not disabled, so focus stays on it. -->
    <button
      class="button large primary"
      type="submit"
      disabled={!secure}
      aria-disabled={busy ? "true" : undefined}
    >
      {busy ? "Creating the account…" : "Create the account"}
    </button>
  </form>

  <p class="problem result" role="status">
    {#if refusal?.kind === "setup_blocked"}
      Too many wrong setup codes. Try again in 15 minutes.
    {:else if refusal?.kind === "setup_closed"}
      This archive already has an account, so none was created here.
      <a href="/sign-in">Sign in</a>
    {:else if refusal?.kind === "unavailable"}
      Setup didn't finish, so the account may or may not have been created. Try
      again. If this repeats, check the server log.
    {/if}
  </p>
</PublicPage>

<style>
  .intro {
    color: var(--text-2);
    text-wrap: pretty;
  }
</style>
