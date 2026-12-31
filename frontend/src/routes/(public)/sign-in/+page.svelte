<script lang="ts">
  import { onMount } from "svelte";

  import { goto, refreshAll } from "$app/navigation";
  import { page } from "$app/state";

  import { signIn, type SignInResult } from "#lib/api.js";
  import PublicPage from "#lib/components/PublicPage.svelte";
  import {
    type ProviderNotice,
    safeNext,
    showsSessionEnded,
  } from "#lib/session.js";
  import { forgetGoogleSignIn } from "#lib/sources/google-sign-in.js";
  import { focusRecoveredHeading } from "#lib/ui/focus.svelte.js";

  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
  const { passwords, provider, notice } = $derived(data.plan);

  // Whoever signs in here may be someone else than before.
  onMount(forgetGoogleSignIn);

  type Problem = Exclude<SignInResult["kind"], "ok">;

  const PROBLEMS: Record<Problem, string> = {
    invalid: "That email address and password don't match.",
    blocked:
      "Too many failed sign-ins for this address. Try again in 15 minutes, or ask the operator to set a new password.",
    passwords_off:
      "Password sign-in is off on this server. If this page shows no other way to sign in, ask the operator.",
    unavailable:
      "Sign-in didn't finish. Try again. If this repeats, check the server log.",
  };

  // The person proved who they are at the provider, so a refusal says that this
  // part worked. It gives no reason, which only the operator may learn.
  const NOTICES: Record<ProviderNotice, (name: string) => string> = {
    not_kept: (name) =>
      `You signed in at ${name}, but this browser didn't keep the sign-in. Allow cookies for this site, then try again.`,
    refused: (name) =>
      `You signed in at ${name}, but MailArkiv didn't accept it. Ask the operator, who can find the reason in the server log.`,
    unfinished: (name) =>
      `The sign-in at ${name} didn't finish. Try again. If this repeats, check the server log.`,
    unreachable: (name) =>
      `MailArkiv couldn't reach ${name}. Try again in a few minutes. If this repeats, check the server log.`,
    signed_out: (name) =>
      `You're signed out of MailArkiv. You may still be signed in at ${name}.`,
  };

  let email = $state("");
  let password = $state("");
  let busy = $state(false);
  let problem: Problem | null = $state(null);
  let heading: HTMLElement | undefined = $state();

  // Only a tab that had a signed-in page open sees this.
  const ended = $derived(showsSessionEnded(page.url));

  // The page can't say why. The operator finds the reason in the server log.
  const nobody = $derived(!provider && !passwords);

  // Mark both fields to avoid revealing which credential is wrong.
  const invalid = $derived(problem === "invalid");

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (busy) return;
    busy = true;
    // Clear first, so the same line is announced again after a second try.
    problem = null;
    const result = await signIn(email, password);
    if (result.kind === "ok") {
      // Back to the page the session ended on. Still busy until the page
      // opens, so a second press can't send the form again.
      const next = safeNext(page.url.searchParams.get("next"), page.url.origin);
      try {
        await goto(next, { replace: true });
      } finally {
        busy = false;
      }
      return;
    }
    busy = false;
    problem = result.kind;
    if (result.kind === "passwords_off") {
      // This page is older than the setting. What the server offers now takes
      // the form away, and the focus with it.
      await refreshAll();
      await focusRecoveredHeading(heading);
    }
  }
</script>

{#snippet notices()}
  {#if ended}
    <p class="notice">
      {nobody
        ? "Your session ended."
        : "Your session ended. Sign in again to continue."}
    </p>
  {/if}
  {#if nobody}
    <p class="notice problem">
      Nobody can sign in right now. The person who runs this server can change
      that.
    </p>
  {/if}
  {#if notice && provider}
    <p class={["notice", { problem: notice !== "signed_out" }]}>
      {NOTICES[notice](provider.name)}
    </p>
  {/if}
{/snippet}

<PublicPage
  title="Sign in"
  bind:heading
  notices={ended || nobody || notice ? notices : undefined}
>
  {#if provider}
    <!-- A link, because form-action 'self' blocks the redirect to the
         provider after a form. It reloads, or the app would look for a page
         of its own at that address. -->
    <a
      class="button large primary provider"
      href={provider.href}
      data-sveltekit-reload
    >
      Sign in with {provider.name}
    </a>
  {/if}

  {#if provider && passwords}
    <p class="or">or</p>
  {/if}

  {#if passwords}
    <form onsubmit={submit} novalidate>
      <label class="field">
        <span>Email address</span>
        <input
          type="email"
          name="email"
          autocomplete="username"
          spellcheck="false"
          aria-invalid={invalid}
          aria-describedby={invalid ? "sign-in-problem" : undefined}
          bind:value={email}
        />
      </label>
      <label class="field">
        <span>Password</span>
        <input
          type="password"
          name="password"
          autocomplete="current-password"
          aria-invalid={invalid}
          aria-describedby={invalid ? "sign-in-problem" : undefined}
          bind:value={password}
        />
      </label>
      <!-- aria-disabled, not disabled, so focus stays on the button. -->
      <button
        class={["button large", { primary: !provider }]}
        type="submit"
        aria-disabled={busy ? "true" : undefined}
      >
        {busy ? "Signing in…" : "Sign in"}
      </button>
    </form>
  {/if}

  <!-- Outside the form, because it also says why the form went away. -->
  <p id="sign-in-problem" class="problem result" role="status">
    {problem === null ? "" : PROBLEMS[problem]}
  </p>
</PublicPage>

<style>
  /* The operator picks the provider's name, so a long one breaks instead of
     widening the page. */
  .button.provider {
    height: auto;
    min-height: var(--control-height-large);
    padding-block: var(--space-4);
    overflow-wrap: anywhere;
    text-align: center;
    text-wrap: balance;
    white-space: normal;
  }

  @media (max-width: 720px) {
    .button.provider {
      min-height: var(--control-height-touch);
    }
  }

  .or {
    display: grid;
    grid-template-columns: 1fr auto 1fr;
    align-items: center;
    gap: var(--space-12);
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  .or::before,
  .or::after {
    border-top: 1px solid var(--line);
    content: "";
  }
</style>
