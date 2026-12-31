<script lang="ts">
  import type { CollectionCategory, SignInKind } from "#lib/api.js";
  import { categoryWords } from "#lib/sources/words.js";

  // A category's three rows for a Facts list: what happened, what MailArkiv
  // does, and the next step.

  let {
    category,
    signIn = "password",
    reply = null,
  }: {
    category: CollectionCategory;
    /** Only a failed sign-in reads differently. */
    signIn?: SignInKind;
    /** The server's reply, which tells what Google refused. */
    reply?: string | null;
  } = $props();

  const words = $derived(categoryWords(category, signIn, reply));
</script>

<div>
  <dt>What happened</dt>
  <dd>{words.whatHappened}</dd>
</div>
<div>
  <dt>What MailArkiv does</dt>
  <dd>{words.whatMailArkivDoes}</dd>
</div>
<div>
  <dt>Next step</dt>
  <dd>{words.nextStep}</dd>
</div>
