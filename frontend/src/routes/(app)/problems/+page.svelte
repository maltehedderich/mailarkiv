<script lang="ts">
  import { untrack } from "svelte";

  import ConfirmDialog from "#lib/components/ConfirmDialog.svelte";
  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import HistoryDrawer from "#lib/components/HistoryDrawer.svelte";
  import ListHeader from "#lib/components/ListHeader.svelte";
  import MessageSheet from "#lib/components/MessageSheet.svelte";
  import MessageTable from "#lib/components/MessageTable.svelte";
  import SelectAll from "#lib/components/SelectAll.svelte";
  import SelectionBar from "#lib/components/SelectionBar.svelte";
  import { deletionText } from "#lib/deletion/words.js";
  import { ListPage } from "#lib/list/page.svelte.js";
  import { problems, startOperation } from "#lib/problems.svelte.js";
  import { selectAllOffer } from "#lib/selection/select-all.js";
  import {
    PROBLEMS_SCOPE,
    selection,
  } from "#lib/selection/selection.svelte.js";
  import { focusRecoveredHeading } from "#lib/ui/focus.svelte.js";

  import type { PageProps } from "./$types";

  // The messages processing read only in part or couldn't read. It is the
  // message list without search, so it selects, exports, pages, refreshes,
  // and opens messages and histories the same way.

  let { data }: PageProps = $props();

  let heading = $state<HTMLHeadingElement>();
  const listPage = new ListPage({
    data: () => data,
    heading: () => heading,
  });

  // The selection reads as empty under another list or search than its own,
  // and stays stored.
  $effect.pre(() => {
    untrack(() => selection.show(PROBLEMS_SCOPE));
  });

  // Select all takes the total the pager shows.
  const offer = $derived(
    selectAllOffer({
      kind: "problems",
      total: listPage.tableShown ? listPage.settledTotal : null,
    }),
  );

  const title = $derived(listPage.title("Processing problems"));

  $effect.pre(() => {
    if (
      selection.count === 0 &&
      document.activeElement?.closest(".selection-bar")
    ) {
      void focusRecoveredHeading(heading);
    }
  });
  const dom = $props.id();
  let confirmDialog: ConfirmDialog;
  let typed = $state("");
  let chosen = $state.raw<number[]>([]);
  let notice = $state("");
  let sending = $state(false);
  function confirmDelete() {
    chosen = selection.ids;
    typed = "";
    notice = "";
    confirmDialog.open();
  }
  async function submit(action: "delete" | "retry") {
    if (sending || problems.busy) return;
    if (
      action === "delete" &&
      (chosen.length === 0 ||
        (chosen.length > 1 && typed !== String(chosen.length)))
    )
      return;
    sending = true;
    notice = await startOperation(
      action,
      action === "delete" ? chosen : selection.ids,
    );
    sending = false;
    confirmDialog.close({ restoreFocus: false });
    await focusRecoveredHeading(heading);
  }
</script>

<svelte:head>
  <title>{title} · MailArkiv</title>
</svelte:head>

<main>
  <ListHeader title="Processing problems" pager={listPage.pager} bind:heading>
    {#snippet actions()}
      {#if offer.kind === "offered"}<SelectAll {offer} />{/if}
    {/snippet}
  </ListHeader>

  <div class="view-body body">
    <p class="intro">
      Messages that processing read only in part, or couldn't read. Each
      original is kept as it arrived and downloads unchanged.
    </p>

    {#if listPage.tableShown}
      <SelectionBar oncleared={() => heading?.focus()}>
        {#snippet actions()}
          <button
            class="button"
            disabled={!selection.count}
            aria-disabled={problems.busy}
            onclick={() => submit("retry")}
          >
            Retry processing
          </button>
          <button
            class="button"
            disabled={!selection.count}
            aria-disabled={problems.busy}
            onclick={() => {
              if (!problems.busy) confirmDelete();
            }}
          >
            Delete
          </button>
        {/snippet}
      </SelectionBar>
    {/if}
    <p role="status">{notice}</p>
    {#if data.session.kind !== "ok" || listPage.list?.kind === "unavailable"}
      <FailedLoad retry={listPage.retry} />
    {:else if listPage.list?.kind === "ok" && listPage.list.value.total === 0}
      <p class="empty">No problems in the messages processed so far.</p>
    {:else}
      <MessageTable
        items={listPage.list?.kind === "ok" &&
        listPage.list.value.items.length > 0
          ? listPage.list.value.items
          : null}
        label="Processing problems"
        selectable
      />
    {/if}
  </div>
</main>

<ConfirmDialog
  bind:this={confirmDialog}
  busy={sending}
  describedBy="{dom}-delete-text"
>
  {#snippet title()}
    Permanently delete {chosen.length}
    {chosen.length === 1 ? "message" : "messages"}?
  {/snippet}
  <!-- The message sheet's confirmation says the same. -->
  <div id="{dom}-delete-text" class="delete-text">
    {#each deletionText(chosen.length, "export") as paragraph, index (index)}
      <p>{paragraph}</p>
    {/each}
  </div>
  {#if chosen.length > 1}
    <label class="field confirm-count">
      <span>Type <strong>{chosen.length}</strong> to confirm.</span>
      <input
        inputmode="numeric"
        autocomplete="off"
        bind:value={typed}
        disabled={sending}
      />
    </label>
  {/if}
  {#snippet action()}
    <button
      class="button large primary swap"
      type="button"
      disabled={!sending &&
        chosen.length > 1 &&
        typed !== String(chosen.length)}
      aria-disabled={sending ? "true" : undefined}
      onclick={() => submit("delete")}
    >
      <span class={{ unused: sending }}>Permanently delete</span>
      <span class={{ unused: !sending }} aria-hidden={!sending}>Deleting…</span>
    </button>
  {/snippet}
</ConfirmDialog>
<MessageSheet
  id={listPage.sheet.openId}
  row={listPage.sheet.row}
  position={listPage.sheet.position}
  canPrevious={listPage.sheet.can.previous}
  canNext={listPage.sheet.can.next}
  turning={listPage.sheet.turning}
  onstep={(direction) => listPage.sheet.step(direction)}
  onhistory={(id) => listPage.sheet.openHistory(id)}
  onclose={listPage.closeSheet}
/>
<HistoryDrawer history={data.history} onclose={listPage.closeHistory} />

<style>
  .delete-text {
    display: grid;
    gap: var(--space-12);
  }
  .delete-text p {
    text-wrap: pretty;
  }
  .confirm-count input {
    display: block;
    width: 100%;
  }
  p[role="status"]:empty {
    display: none;
  }

  /* The same five columns as Messages, so the same width. The header
     follows, because --header-inset reads this width. */
  main {
    --content-width: var(--list-width);
  }

  .body {
    display: grid;
    gap: var(--space-16);
  }

  .intro,
  .empty {
    color: var(--text-3);
  }

  .intro {
    text-wrap: pretty;
  }
</style>
