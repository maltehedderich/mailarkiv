<script lang="ts">
  import type { SignInKind } from "#lib/api.js";
  import { KEY_GUIDE_URL } from "#lib/sources/describe.js";
  import type { FormOutcome } from "#lib/sources/form.js";
  import { attemptWords, categoryWords } from "#lib/sources/words.js";

  import DocsLink from "./DocsLink.svelte";
  import Facts from "./Facts.svelte";
  import UntrustedText from "./UntrustedText.svelte";

  // What an attempt that didn't succeed ended in, below the button that made
  // it. The status is always there, so a new outcome is announced.

  let {
    outcome,
    action,
    ending,
    signIn = "password",
    stored = false,
  }: {
    outcome: FormOutcome | null;
    /** The button's name, such as Connect. */
    action: string;
    /**
     * What the attempt left as it was, such as "Nothing was saved." Empty
     * when the administrator didn't start it, so there was nothing to keep.
     */
    ending: string;
    /** How the mailbox signs in, which changes what a refusal means. */
    signIn?: SignInKind;
    /**
     * Whether the attempt signed in with what a saved source has stored, so a
     * refusal is about that source and not about what was just entered.
     */
    stored?: boolean;
  } = $props();

  const words = $derived(stored ? categoryWords : attemptWords);
</script>

<div class="outcome" role="status">
  {#if outcome?.kind === "check_failed"}
    {const { label, whatHappened, nextStep } = $derived(
      words(outcome.category, signIn, outcome.reply),
    )}
    <p class="label"><span class="dot"></span>{label}</p>
    <Facts>
      <div>
        <dt>What happened</dt>
        <dd>{whatHappened}</dd>
      </div>
      <div>
        <dt>Next step</dt>
        <dd>{nextStep}</dd>
      </div>
      {#if outcome.reply !== null}
        <div>
          <dt>Server's reply</dt>
          <dd class="reply"><UntrustedText value={outcome.reply} full /></dd>
        </div>
      {/if}
    </Facts>
    {#if ending !== ""}
      <p class="ending">{ending}</p>
    {/if}
  {:else if outcome?.kind === "source_exists"}
    <p class="what">A source for this server and user name already exists.</p>
    <p><a href="/sources/{outcome.sourceId}">Open the existing source</a></p>
  {:else if outcome?.kind === "no_key"}
    <p class="what">
      Collection needs the server's key, and the server started without one.
      {ending}
    </p>
    <p class="next">
      Start the server with its key file, as the documentation's
      <DocsLink href={KEY_GUIDE_URL}>section on the key</DocsLink> explains.
    </p>
  {:else if outcome?.kind === "no_oauth_client"}
    <p class="what">
      No Google client is set up, or its secret can't be decrypted with the
      server's key. {ending}
    </p>
    <p class="next">Press Change client and enter it.</p>
  {:else if outcome?.kind === "sign_in_over"}
    <p class="what">
      This sign-in at Google is over. It took longer than 15 minutes, was used
      already, or started in another session. {ending}
    </p>
    <p class="next">Start the sign-in at Google again.</p>
  {:else if outcome?.kind === "access_denied"}
    <p class="what">
      Google sent you back without access to a mailbox. {ending}
    </p>
    <p class="next">
      Start the sign-in at Google again, and allow the access it asks for.
    </p>
  {:else if outcome?.kind === "no_mail_access"}
    <p class="what">
      The sign-in at Google worked, but gave no access to the mailbox. {ending}
    </p>
    <p class="next">
      Start the sign-in again, and allow everything that Google's page lists.
    </p>
  {:else if outcome?.kind === "other_account"}
    <p class="what">
      <UntrustedText value={outcome.userName} /> signed in at Google, but this source
      collects from another account. {ending}
    </p>
    <p class="next">
      Start the sign-in again, and choose the source's own account at Google.
    </p>
  {:else if outcome?.kind === "timed_out"}
    <p class="problem">
      {action} didn't finish within 150 seconds. {ending} Try again. If this repeats,
      check the server log.
    </p>
  {:else if outcome?.kind === "unavailable"}
    <p class="problem">
      {action} didn't finish. {ending} Try again. If this repeats, check the server
      log.
    </p>
  {/if}
</div>

<style>
  /* Shown in a form's column, so the facts take the narrow label column. */
  .outcome {
    --facts-label: 96px;
    display: grid;
    gap: var(--space-4);
  }

  .label {
    display: flex;
    align-items: center;
    gap: var(--space-8);
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  .dot {
    flex: none;
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
    background: var(--state-bad);
  }

  /* Evidence an administrator reads in full, so it keeps the body colour.
     Mono marks it as the mail server's words, not MailArkiv's. */
  .reply {
    color: var(--text-1);
    font-family: var(--font-mono);
    font-variant-ligatures: none;
  }

  .what,
  .ending {
    color: var(--text-2);
  }

  .next {
    color: var(--text-3);
  }
</style>
