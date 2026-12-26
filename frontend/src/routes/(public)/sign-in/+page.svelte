<script lang="ts">
  import { goto, refreshAll } from "$app/navigation";
  import { page } from "$app/state";

  import { signIn, type SignInResult } from "#lib/api.js";
  import Logo from "#lib/components/Logo.svelte";
  import {
    type ProviderNotice,
    safeNext,
    showsSessionEnded,
  } from "#lib/session.js";
  import { focusRecoveredHeading } from "#lib/ui/focus.svelte.js";

  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
  const { passwords, provider, notice } = $derived(data.plan);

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

  // The session cookie is Secure, so a browser on plain HTTP drops it without
  // saying so. localhost counts as secure.
  const secure = window.isSecureContext;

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

<svelte:head>
  <title>Sign in · MailArkiv</title>
</svelte:head>

<main>
  <div class="column">
    <div class="head">
      <Logo stacked />
      <!-- The logo heads the page. Shown under it, the title read as a
           tagline, so it's for screen readers. -->
      <h1 bind:this={heading} class="visually-hidden" tabindex="-1">Sign in</h1>
    </div>

    {#if ended || notice || nobody || !secure}
      <div class="notices">
        {#if ended}
          <p class="notice">
            {nobody
              ? "Your session ended."
              : "Your session ended. Sign in again to continue."}
          </p>
        {/if}
        {#if nobody}
          <p class="notice problem">
            Nobody can sign in right now. The person who runs this server can
            change that.
          </p>
        {/if}
        {#if notice && provider}
          <p class="notice" class:problem={notice !== "signed_out"}>
            {NOTICES[notice](provider.name)}
          </p>
        {/if}
        {#if !secure}
          <p class="notice problem">
            This address uses plain HTTP, so the browser won't keep the sign-in.
            Open MailArkiv over HTTPS, or on this machine at localhost.
          </p>
        {/if}
      </div>
    {/if}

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
          class="button large"
          class:primary={!provider}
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
  </div>
</main>

<style>
  /* Centred across and set a fifth of the way down, not centred vertically,
     so a line added below, such as an error, doesn't move the fields. */
  main {
    display: grid;
    justify-items: center;
    align-content: start;
    min-height: 100dvh;
    padding: max(var(--space-32), 20vh) var(--space-16) var(--space-32);
    background: var(--panel);
  }

  /* The same, on whole pixels, so the logo's tile and grip stay sharp at 1x.
     Centring by justify-items put the column at x.5 in a window of odd
     width, and 20vh put it at y.59 in one 803 px tall. */
  @supports (width: round(1.5px, 1px)) {
    main {
      justify-items: stretch;
      padding-top: max(var(--space-32), round(20vh, 1px));
      padding-inline: max(
        var(--space-16),
        round(down, (100% - var(--form-width)) / 2, 1px)
      );
    }
  }

  .column {
    display: grid;
    gap: var(--space-20);
    width: 100%;
    max-width: var(--form-width);
  }

  /* The logo sits centred over the column, 32 px above the content. The
     content keeps its left edge, so labels and fields line up. */
  .head {
    display: grid;
    justify-items: center;
    margin-bottom: var(--space-12);
  }

  .notices {
    display: grid;
    gap: var(--space-8);
  }

  /* The operator picks the provider's name, so here and on its button a long
     one breaks instead of widening the page. */
  .notice {
    padding: var(--space-8) var(--space-12);
    overflow-wrap: anywhere;
    text-wrap: pretty;
  }

  form {
    display: grid;
    gap: var(--space-12);
  }

  form .button {
    width: 100%;
    margin-top: var(--space-4);
  }

  /* As close to the button above it as the form's own rows are. */
  .result {
    margin-top: calc(var(--space-12) - var(--space-20));
  }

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
