<script lang="ts">
  import { onDestroy, tick } from "svelte";

  import SearchIcon from "~icons/lucide/search";

  import { goto, refreshAll } from "$app/navigation";
  import { page } from "$app/state";

  import {
    searchMessages,
    type ApiResult,
    type MessagePage,
    type SearchResult,
  } from "#lib/api.js";
  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import HistoryDrawer from "#lib/components/HistoryDrawer.svelte";
  import ListHeader from "#lib/components/ListHeader.svelte";
  import MessageTable from "#lib/components/MessageTable.svelte";
  import { pastTheEndHref, wantedPage } from "#lib/list/pages.js";
  import { wordsSearch } from "#lib/search/form.js";
  import { searchOutcome } from "#lib/search/outcome.js";
  import { signInPath } from "#lib/session.js";

  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();

  let heading = $state<HTMLHeadingElement>();
  let mounted = true;
  onDestroy(() => {
    mounted = false;
  });

  // The latest list that arrived, with the page it is for. A refresh of the
  // same page keeps showing it, so the rows, and the focus in them, stay until
  // the new list replaces them.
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
      if (result.kind === "ok") await movePastTheEnd(result.value);
      // The history closed before its row arrived. Anything focused since
      // keeps focus.
      if (rowToFocus !== null) {
        const id = rowToFocus;
        rowToFocus = null;
        await tick();
        if (document.activeElement === document.body) focusRow(id);
      }
      // Try again went away with the failed-load block, so focus moves on
      // purpose instead of falling to the page.
      if (before === "unavailable" && result.kind === "ok") {
        await tick();
        if (document.activeElement === document.body) heading?.focus();
      }
    });
    return () => {
      current = false;
    };
  });

  // A search shows in place of the list. It lives only in this page's state,
  // never in its address, so the words stay out of the browser's history and
  // any proxy's log.
  let words = $state("");
  type Search = { result: SearchResult | null };
  let search = $state<Search | null>(null);
  /** Counts searches, so only the last one's answer shows. */
  let searches = 0;

  const searching = $derived(search !== null && search.result === null);
  /**
   * Results replace the list while a search runs and once it has an
   * answer. A search that failed, or had nothing to search for, leaves the
   * list and its pager in place under its line.
   */
  const showingResults = $derived(
    search !== null &&
      (search.result === null ||
        (search.result.kind === "ok" && !search.result.value.fullList)),
  );

  async function runSearch(event: SubmitEvent) {
    event.preventDefault();
    if (searching) return;
    const run = ++searches;
    const wanted = words.trim();
    if (wanted === "") {
      search = null;
      return;
    }
    search = { result: null };
    const result = await searchMessages(wordsSearch(wanted));
    if (run !== searches || !mounted) return;
    if (result.kind === "session_ended") {
      await goto(signInPath(page.url));
      return;
    }
    search = { result };
  }

  function clearSearch() {
    searches++;
    words = "";
    search = null;
  }

  /** The line that says how the search went, read out as it changes. */
  // Worked out when the answer arrives, so "now" is the answer's time.
  const outcome = $derived(
    search ? searchOutcome(search.result, new Date()) : "",
  );

  // The list streams, so the load settles before the list arrives. Try again
  // waits for the list too, or a second press would send a second request.
  async function retryList() {
    await refreshAll();
    await data.messages;
  }

  async function movePastTheEnd(value: MessagePage) {
    const href = pastTheEndHref(page.url, value);
    if (href !== null) await goto(href, { replace: true });
  }

  const wanted = $derived(wantedPage(data.pageParam));

  // SvelteKit announces the title after each navigation, and only when it
  // changes, so the page number makes Previous and Next heard. It comes from
  // the address, because the list may still be loading when the title is read.
  const title = $derived(
    wanted !== null && wanted > 1
      ? `Messages, page ${data.pageParam}`
      : "Messages",
  );

  // While another page loads, the pager shows it at once, from the address
  // and the last total. The turn shows where it went before the rows arrive,
  // and on a slow archive the arrows stay put for the next one. A page past
  // the end has no range, and moves back once its answer arrives.
  const pager = $derived.by(() => {
    if (
      showingResults ||
      data.session.kind !== "ok" ||
      settled?.result.kind !== "ok"
    ) {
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

  /** A message whose row gets focus once the list arrives. */
  let rowToFocus: string | null = null;

  function focusRow(id: string): boolean {
    const row = document.getElementById(`history-${id}`);
    row?.focus();
    return row !== null;
  }

  // The dialog has closed, by Escape, Close, Back, or a click on the scrim.
  async function closeHistory() {
    const url = new URL(page.url.href);
    const id = url.searchParams.get("message");
    // Back has already left this message's address.
    if (id === null) return;
    // The dialog gives focus back by itself, unless nothing had focus when it
    // opened: after a direct address, or a click in a browser that doesn't
    // focus links. A direct address streams the list, so the row may not be
    // there yet, and gets focus when it arrives.
    if (document.activeElement === document.body && !focusRow(id)) {
      rowToFocus = id;
    }
    url.searchParams.delete("message");
    await goto(url.pathname + url.search, { reset: false });
  }
</script>

<svelte:head>
  <title>{title} · MailArkiv</title>
</svelte:head>

<main>
  <ListHeader title="Messages" {pager} bind:heading />

  <div class="body">
    <!-- The input has no name, so a submit before the page has loaded its
         script sends no words in the address. -->
    <form class="search" role="search" onsubmit={runSearch}>
      <!-- The icon and the Search button say what the field is for, so its
           name is only heard. -->
      <label class="field words">
        <span class="visually-hidden">Search messages</span>
        <SearchIcon />
        <input
          type="search"
          bind:value={words}
          maxlength="1000"
          placeholder="Search messages"
          aria-describedby="words-hint"
        />
      </label>
      <!-- Off, not disabled, while busy, so a focused button keeps its
           focus. -->
      <button
        class="button large submit"
        type="submit"
        aria-disabled={searching ? "true" : undefined}
        ><span class:unused={searching}>Search</span><span
          class:unused={!searching}>Searching…</span
        ></button
      >
      <!-- Always there, and off until there is something to clear, so Search
           never moves between two clicks. -->
      <button
        class="button large ghost"
        type="button"
        disabled={search === null && words === ""}
        onclick={clearSearch}>Clear</button
      >
      <p id="words-hint" class="hint">
        Searches subject, sender, recipients, text, and attachment names.
        Capital letters don't matter; accents do.
      </p>
    </form>

    {#if search !== null}
      <p
        class="outcome"
        class:problem={search.result !== null && search.result.kind !== "ok"}
        role="status"
      >
        {outcome}
      </p>
    {/if}
    {#if showingResults}
      {#if !search?.result}
        <MessageTable items={null} label="Search results" />
      {:else if search.result.kind === "ok" && search.result.value.items.length > 0}
        <MessageTable
          items={search.result.value.items}
          label="Search results"
        />
      {/if}
    {:else if data.session.kind !== "ok" || list?.kind === "unavailable"}
      <FailedLoad retry={retryList} />
    {:else if list?.kind === "ok" && list.value.total === 0}
      <p class="empty">
        No mail yet. <a href="/sources">Add a source</a> or
        <a href="/import">import a file</a>.
      </p>
    {:else}
      <MessageTable
        items={list?.kind === "ok" && list.value.items.length > 0
          ? list.value.items
          : null}
        label="Messages"
      />
    {/if}
  </div>
</main>

<HistoryDrawer history={data.history} onclose={closeHistory} />

<style>
  /* The list's four columns need more room than the other views give: at
     880 px a sender had 240 px at 1440 px wide. The header follows, because
     --header-inset reads this width. */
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

  .empty,
  .outcome {
    color: var(--text-3);
  }

  .outcome.problem {
    color: var(--state-bad-text);
  }

  /* The buttons sit level with the input, and the hint takes the whole row
     below them. Under the input alone it wrapped to six lines at 360 px. */
  .search {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto auto;
    align-items: end;
    gap: var(--space-4) var(--space-8);
  }

  .hint {
    grid-column: 1 / -1;
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  /* Both labels share one cell and the unused one is hidden, so the button
     is always as wide as "Searching…" and Clear, which stops a search,
     doesn't move while one runs. */
  .submit {
    display: inline-grid;
    place-items: center;
  }

  .submit > span {
    grid-area: 1 / 1;
  }

  .submit > .unused {
    visibility: hidden;
  }

  /* The icon sits inside the input's start, over padding kept for it. */
  .words {
    position: relative;
  }

  .words > :global(.icon) {
    position: absolute;
    top: 50%;
    left: var(--space-10);
    color: var(--text-3);
    pointer-events: none;
    translate: 0 -50%;
  }

  /* An input keeps its default width unless told otherwise, which pushed
     Clear off a 360 px screen. */
  .words > input {
    min-width: 0;
    padding-inline-start: calc(
      var(--space-10) + var(--icon-size) + var(--space-8)
    );
  }

  .words > input::placeholder {
    color: var(--text-3);
    opacity: 1;
  }

  @media (max-width: 720px) {
    .body {
      padding: var(--space-16);
    }
  }
</style>
