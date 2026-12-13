<script lang="ts">
  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import { selectAll, type SelectAllOffer } from "#lib/selection/select-all.js";
  import { selection } from "#lib/selection/selection.svelte.js";
  import { signInPath } from "#lib/session.js";

  // Selects every message of the list or the search on screen, from one
  // answer. It sits beside the pager, whose total it takes.

  let { offer }: { offer: Extract<SelectAllOffer, { kind: "offered" }> } =
    $props();

  const numbers = new Intl.NumberFormat("en-US");
  let selecting = $state(false);

  // The visible label starts the name, so voice control finds it by sight.
  const name = $derived.by(() => {
    const { total, scope } = offer;
    const what = scope.kind === "search" ? "result" : "message";
    return `Select all ${numbers.format(total)} ${what}${total === 1 ? "" : "s"}`;
  });

  // Off while MailArkiv answers, not disabled, so focus stays on it.
  async function run() {
    if (selecting) return;
    selecting = true;
    const outcome = await selectAll(selection, offer.scope);
    selecting = false;
    if (outcome === "session_ended") await goto(signInPath(page.url));
  }
</script>

<button
  class="button ghost"
  type="button"
  aria-label={name}
  aria-disabled={selecting ? "true" : undefined}
  onclick={run}
>
  <span class:unused={selecting}>Select all</span><span
    class:unused={!selecting}
  >
    Selecting…
  </span>
</button>

<style>
  /* Both labels share one cell and the unused one is hidden, so the button
     is as wide as "Selecting…" and the pager never moves. */
  button {
    display: inline-grid;
    flex: none;
    place-items: center;
  }

  span {
    grid-area: 1 / 1;
  }

  .unused {
    visibility: hidden;
  }
</style>
