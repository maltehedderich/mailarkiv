<script lang="ts">
  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import { formatCount } from "#lib/format/count.js";
  import { selectAll, type SelectAllOffer } from "#lib/selection/select-all.js";
  import { selection } from "#lib/selection/selection.svelte.js";
  import { signInPath } from "#lib/session.js";

  // Selects every message of the list or the search on screen, from one
  // answer. It sits beside the pager, whose total it takes.

  let { offer }: { offer: Extract<SelectAllOffer, { kind: "offered" }> } =
    $props();

  let selecting = $state(false);

  // The visible label starts the name, so voice control finds it by sight.
  const name = $derived.by(() => {
    const { total, scope } = offer;
    const what = scope.kind === "search" ? "result" : "message";
    return `Select all ${formatCount(total)} ${what}${total === 1 ? "" : "s"}`;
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
  class="button ghost swap"
  type="button"
  aria-label={name}
  aria-disabled={selecting ? "true" : undefined}
  onclick={run}
>
  <span class={{ unused: selecting }}>Select all</span><span
    class={{ unused: !selecting }}
  >
    Selecting…
  </span>
</button>

<style>
  button {
    flex: none;
  }
</style>
