<script lang="ts">
  import { tick, untrack } from "svelte";

  import { goto, refreshAll } from "$app/navigation";
  import { page } from "$app/state";

  import type { ApiResult, MessagePage } from "#lib/api.js";
  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import HistoryDrawer from "#lib/components/HistoryDrawer.svelte";
  import ListHeader from "#lib/components/ListHeader.svelte";
  import MessageSheet from "#lib/components/MessageSheet.svelte";
  import MessageTable from "#lib/components/MessageTable.svelte";
  import SelectAll from "#lib/components/SelectAll.svelte";
  import SelectionBar from "#lib/components/SelectionBar.svelte";
  import { deletionText } from "#lib/deletion/words.js";
  import { DeletionFocus } from "#lib/list/deletion-focus.svelte.js";
  import { pageHref, pastTheEndHref, wantedPage } from "#lib/list/pages.js";
  import { ListSheet } from "#lib/list/sheet.svelte.js";
  import { selectAllOffer } from "#lib/selection/select-all.js";
  import {
    PROBLEMS_SCOPE,
    selection,
  } from "#lib/selection/selection.svelte.js";
  import { problems, startOperation } from "#lib/problems.svelte.js";
  import { signInPath } from "#lib/session.js";

  import type { PageProps } from "./$types";

  // The messages processing read only in part or couldn't read. It is the
  // message list without search, so it selects, exports, pages, refreshes,
  // and opens messages and histories the same way.

  let { data }: PageProps = $props();

  let heading = $state<HTMLHeadingElement>();

  type Settled = { pageParam: string | null; result: ApiResult<MessagePage> };
  let settled = $state<Settled | null>(null);

  const list = $derived(
    settled !== null && settled.pageParam === data.pageParam
      ? settled.result
      : null,
  );

  $effect(() => {
    const { pageParam, messages } = data;
    let current = true;
    void messages.then(async (result) => {
      if (!current) return;
      const before = settled?.result.kind;
      settled = { pageParam, result };
      if (result.kind === "session_ended") {
        await goto(signInPath(page.url));
        return;
      }
      if (result.kind === "ok") {
        const href = pastTheEndHref(page.url, result.value);
        if (href !== null) await goto(href, { replace: true });
      }
      if (rowToFocus !== null) {
        const id = rowToFocus;
        rowToFocus = null;
        await tick();
        if (document.activeElement === document.body && !focusRow(id)) {
          heading?.focus();
        }
      }
      if (before === "unavailable" && result.kind === "ok") {
        await tick();
        if (document.activeElement === document.body) heading?.focus();
      }
      await deletionFocus.arrived();
    });
    return () => {
      current = false;
    };
  });

  async function retryList() {
    await refreshAll();
    await data.messages;
  }

  /** Whether the list shows, even as skeleton rows. */
  const tableShown = $derived(
    data.session.kind === "ok" &&
      list?.kind !== "unavailable" &&
      !(list?.kind === "ok" && list.value.total === 0),
  );

  // The selection reads as empty under another list or search than its own,
  // and stays stored.
  $effect.pre(() => {
    untrack(() => selection.show(PROBLEMS_SCOPE));
  });

  // Select all takes the total the pager shows.
  const offer = $derived(
    selectAllOffer({
      kind: "problems",
      total:
        tableShown && settled?.result.kind === "ok"
          ? settled.result.value.total
          : null,
    }),
  );

  const wanted = $derived(wantedPage(data.pageParam));

  const title = $derived(
    wanted !== null && wanted > 1
      ? `Processing problems, page ${data.pageParam}`
      : "Processing problems",
  );

  const pager = $derived.by(() => {
    if (data.session.kind !== "ok" || settled?.result.kind !== "ok") {
      return null;
    }
    if (list?.kind === "ok") {
      return list.value.items.length > 0 ? list.value : null;
    }
    if (list !== null || wanted === null) return null;
    const { pageSize, total } = settled.result.value;
    return (wanted - 1) * pageSize < total
      ? { page: wanted, pageSize, total }
      : null;
  });

  // The session is read again at each step, and a failed read doesn't
  // change the rows the sheet steps through.
  const sheet = new ListSheet({
    rows: () => {
      const source = "list";
      if (list === null) return { source, kind: "loading" };
      if (list.kind !== "ok") return { source, kind: "failed" };
      return { source, kind: "rows", ...list.value };
    },
    turnTo: (to) => pageHref(page.url, to),
  });

  let rowToFocus: string | null = null;

  function focusRow(id: string): boolean {
    const row = document.getElementById(`history-${id}`);
    if (row === null) return false;
    row.focus({ preventScroll: true });
    row.closest("li")?.scrollIntoView({ block: "nearest" });
    return true;
  }

  // As on Messages: focus goes back to the row the sheet showed last, or
  // after a deletion to the row that takes the deleted one's place.
  async function closeSheet(last: string | null, deleted: boolean) {
    await sheet.close();
    if (deleted) {
      deletionFocus.closed(last);
      return;
    }
    if (last === null || focusRow(last)) return;
    if (list === null) rowToFocus = last;
    else heading?.focus();
  }

  const deletionFocus = new DeletionFocus({
    rows: () =>
      list === null ? undefined : list.kind === "ok" ? list.value : null,
    openId: () => sheet.openId,
    focusRow,
    heading: () => heading,
  });

  async function closeHistory() {
    if (sheet.closeHistory()) return;
    const url = new URL(page.url.href);
    const id = url.searchParams.get("message");
    if (id === null) return;
    if (document.activeElement === document.body && !focusRow(id)) {
      rowToFocus = id;
    }
    url.searchParams.delete("message");
    await goto(url.pathname + url.search, { reset: false });
  }
  $effect.pre(() => {
    if (
      selection.count === 0 &&
      document.activeElement?.closest(".selection-bar")
    ) {
      void tick().then(() => {
        if (document.activeElement === document.body) heading?.focus();
      });
    }
  });
  let dialog: HTMLDialogElement;
  let cancel: HTMLButtonElement;
  let typed = $state("");
  let chosen = $state.raw<number[]>([]);
  let notice = $state("");
  let sending = $state(false);
  function confirmDelete() {
    chosen = selection.ids;
    typed = "";
    notice = "";
    dialog.showModal();
    cancel.focus();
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
    if (dialog?.open) dialog.close();
    await tick();
    if (document.activeElement === document.body) heading?.focus();
  }
</script>

<svelte:head>
  <title>{title} · MailArkiv</title>
</svelte:head>

<main>
  <ListHeader title="Processing problems" {pager} bind:heading>
    {#snippet actions()}
      {#if offer.kind === "offered"}<SelectAll {offer} />{/if}
    {/snippet}
  </ListHeader>

  <div class="body">
    <p class="intro">
      Messages that processing read only in part, or couldn't read. Each
      original is kept as it arrived and downloads unchanged.
    </p>

    {#if tableShown}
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
    {#if data.session.kind !== "ok" || list?.kind === "unavailable"}
      <FailedLoad retry={retryList} />
    {:else if list?.kind === "ok" && list.value.total === 0}
      <p class="empty">No problems in the messages processed so far.</p>
    {:else}
      <MessageTable
        items={list?.kind === "ok" && list.value.items.length > 0
          ? list.value.items
          : null}
        label="Processing problems"
        selectable
      />
    {/if}
  </div>
</main>

<dialog
  bind:this={dialog}
  aria-labelledby="delete-title"
  aria-describedby="delete-text"
  oncancel={(event) => {
    if (sending) event.preventDefault();
  }}
>
  <h2 id="delete-title">
    Permanently delete {chosen.length}
    {chosen.length === 1 ? "message" : "messages"}?
  </h2>
  <!-- The message sheet's confirmation says the same. -->
  <div id="delete-text">
    {#each deletionText(chosen.length, "export") as paragraph, index (index)}
      <p>{paragraph}</p>
    {/each}
  </div>
  {#if chosen.length > 1}
    <label class="field">
      <span>Type <strong>{chosen.length}</strong> to confirm.</span>
      <input
        inputmode="numeric"
        autocomplete="off"
        bind:value={typed}
        disabled={sending}
      />
    </label>
  {/if}
  <div class="buttons">
    <button
      class="button large"
      bind:this={cancel}
      onclick={() => dialog.close()}
      disabled={sending}
    >
      Cancel
    </button>
    <button
      class="button large primary"
      disabled={sending ||
        (chosen.length > 1 && typed !== String(chosen.length))}
      onclick={() => submit("delete")}
    >
      {sending ? "Deleting…" : "Permanently delete"}
    </button>
  </div>
</dialog>
<MessageSheet
  id={sheet.openId}
  row={sheet.row}
  position={sheet.position}
  canPrevious={sheet.can.previous}
  canNext={sheet.can.next}
  turning={sheet.turning}
  onstep={(direction) => sheet.step(direction)}
  onhistory={(id) => sheet.openHistory(id)}
  onclose={closeSheet}
/>
<HistoryDrawer history={data.history} onclose={closeHistory} />

<style>
  dialog {
    width: min(var(--dialog-width), calc(100% - 2 * var(--space-16)));
    margin: auto;
    padding: var(--space-20);
    background: var(--raised);
    color: var(--text-1);
    border: 1px solid transparent;
    border-radius: var(--radius-large);
    box-shadow: var(--shadow-pop);
  }
  dialog::backdrop {
    background: var(--scrim);
  }
  dialog[open],
  #delete-text {
    display: grid;
    gap: var(--space-12);
  }
  dialog input {
    display: block;
    width: 100%;
  }
  dialog h2 {
    font-size: var(--size-section);
    font-weight: var(--weight-strong);
  }
  #delete-text p {
    text-wrap: pretty;
  }
  .buttons {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: var(--space-8);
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
    max-width: var(--content-width);
    margin: 0 auto;
    padding: var(--space-24);
  }

  .intro,
  .empty {
    color: var(--text-3);
  }

  .intro {
    text-wrap: pretty;
  }

  @media (max-width: 720px) {
    .body {
      padding: var(--space-16);
    }
  }
</style>
