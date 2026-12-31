<script lang="ts">
  import { onDestroy, onMount } from "svelte";

  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import { finishOAuthSignIn } from "#lib/api.js";
  import FormOutcome from "#lib/components/FormOutcome.svelte";
  import { signInPath } from "#lib/session.js";
  import type { FormOutcome as Outcome } from "#lib/sources/form.js";
  import {
    keepMailbox,
    rememberedSource,
  } from "#lib/sources/google-sign-in.js";
  import { clientRefused } from "#lib/sources/words.js";

  // Google sends the browser here after a sign-in. This page finishes it and
  // goes on, to the folders of a new mailbox or to the source that was connected
  // again, and stays only to say why it can't and where to try again.

  let outcome = $state<Outcome | null>(null);

  /** The source that the sign-in was to connect again, or null for a new one. */
  const source = rememberedSource();

  const badClient = $derived(
    outcome?.kind === "check_failed" && clientRefused(outcome.reply),
  );
  /** Neither a mailbox that is a source already nor a missing key goes away. */
  const canTryAgain = $derived(
    outcome !== null &&
      outcome.kind !== "source_exists" &&
      outcome.kind !== "no_key",
  );

  let gone = false;
  onDestroy(() => {
    gone = true;
  });

  onMount(async () => {
    const { searchParams } = page.url;
    const state = searchParams.get("state");
    const code = searchParams.get("code");
    if (state === null || code === null) {
      // Google's own words for why aren't shown: anyone can write an address.
      if (searchParams.has("error")) outcome = { kind: "access_denied" };
      else await goto("/sources", { replace: true });
      return;
    }

    const result = await finishOAuthSignIn(state, code);
    if (gone) return;
    switch (result.kind) {
      // Both replace this address, whose code works only once.
      case "ok":
        if (result.value.mailbox !== null) {
          const { mailbox } = result.value;
          // The history would bring the mailbox back with Back, also once it
          // was saved or discarded. So it holds one only where the tab can't.
          await goto("/sources?add=google", {
            replace: true,
            state: keepMailbox(mailbox) ? {} : { oauthMailbox: mailbox },
          });
        } else {
          await goto(`/sources/${result.value.reconnected.id}`, {
            replace: true,
            state: { news: "Mailbox connected again." },
          });
        }
        return;
      case "session_ended":
        await goto(signInPath(page.url));
        return;
      case "invalid_fields":
        outcome = { kind: "unavailable" };
        return;
      default:
        outcome = result;
    }
  });
</script>

<svelte:head>
  <title>Google sign-in · MailArkiv</title>
</svelte:head>

<main>
  <header class="view-header">
    <h1>Google sign-in</h1>
  </header>
  <div class="view-body">
    <p class="waiting" role="status">
      {outcome === null ? "Finishing the sign-in at Google…" : ""}
    </p>
    <FormOutcome
      {outcome}
      action="The sign-in at Google"
      ending={source === null ? "Nothing was saved." : "Nothing was changed."}
      signIn="google"
    />
    {#if outcome !== null}
      <div class="ways">
        {#if badClient}
          <a class="button primary" href="/sources?add=google-client">
            Change Google client
          </a>
        {/if}
        {#if canTryAgain && source !== null}
          <a
            class={["button", { primary: !badClient }]}
            href="/sources/{source}"
          >
            Back to the source
          </a>
        {:else}
          {#if canTryAgain}
            <a
              class={["button", { primary: !badClient }]}
              href="/sources?add=google"
            >
              Try again
            </a>
          {/if}
          <a class="button" href="/sources">Back to Sources</a>
        {/if}
      </div>
    {/if}
  </div>
</main>

<style>
  .waiting {
    color: var(--text-3);
  }

  .ways {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-8);
    margin-top: var(--space-16);
  }
</style>
