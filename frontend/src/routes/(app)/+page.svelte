<script lang="ts">
  import { onDestroy, tick, untrack } from "svelte";

  import {
    afterNavigate,
    goto,
    refreshAll,
    snapshot,
    type NavigationType,
  } from "$app/navigation";
  import { page } from "$app/state";

  import {
    SEARCH_MAX_PAGE,
    searchMessages,
    type ApiResult,
    type MessagePage,
    type SearchPage,
    type SearchQuery,
    type SearchResult,
  } from "#lib/api.js";
  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import HistoryDrawer from "#lib/components/HistoryDrawer.svelte";
  import ListHeader from "#lib/components/ListHeader.svelte";
  import MessageSheet from "#lib/components/MessageSheet.svelte";
  import MessageTable from "#lib/components/MessageTable.svelte";
  import ResultsHeader from "#lib/components/ResultsHeader.svelte";
  import SearchForm from "#lib/components/SearchForm.svelte";
  import SelectAll from "#lib/components/SelectAll.svelte";
  import SelectionBar from "#lib/components/SelectionBar.svelte";
  import { DeletionFocus } from "#lib/list/deletion-focus.svelte.js";
  import {
    pageHref,
    pastTheEndHref,
    sheetHref,
    wantedPage,
  } from "#lib/list/pages.js";
  import { ListSheet } from "#lib/list/sheet.svelte.js";
  import {
    emptyForm,
    isEmpty,
    readForm,
    refusedFields,
    type SearchForm as Form,
  } from "#lib/search/form.js";
  import { reachNote } from "#lib/search/outcome.js";
  import { NARROW_NOTE, selectAllOffer } from "#lib/selection/select-all.js";
  import {
    LIST_SCOPE,
    searchScope,
    selection,
  } from "#lib/selection/selection.svelte.js";
  import { problems } from "#lib/problems.svelte.js";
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
      // The history or the sheet closed before its row arrived. Anything
      // focused since keeps focus. A row the page doesn't hold leaves focus
      // on the heading.
      if (rowToFocus !== null) {
        const id = rowToFocus;
        rowToFocus = null;
        await tick();
        if (document.activeElement === document.body && !focusRow(id)) {
          heading?.focus();
        }
      }
      // Try again went away with the failed-load block, so focus moves on
      // purpose instead of falling to the page.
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

  // A search shows in place of the list. It lives only in this page's state,
  // never in its address, so the words stay out of the browser's history and
  // any proxy's log.
  let form = $state<Form>(emptyForm());
  let searchForm: SearchForm | undefined = $state();
  /** Why the days can't be searched, from the last submit. */
  let dayProblem = $state<string | null>(null);
  /** The last submit held nothing to search for, so it shows the list. */
  let nothingToSearch = $state(false);
  type Search = {
    /** What was submitted, at the page asked for. */
    query: SearchQuery;
    /** The answer for that page, or null while it loads. */
    result: SearchResult | null;
    /** The last page this search answered, kept while another loads. */
    shown: SearchPage | null;
  };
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

  async function runSearch(query: SearchQuery, shown: SearchPage | null) {
    const run = ++searches;
    search = { query, result: null, shown };
    const focused = document.activeElement;
    const result = await searchMessages(query);
    if (run !== searches || !mounted) return;
    if (result.kind === "session_ended") {
      await goto(signInPath(page.url));
      return;
    }
    search = {
      query,
      result,
      shown: result.kind === "ok" ? result.value : shown,
    };
    // Focus moves to the first field to change, unless something else was
    // focused while the search ran.
    const moved = ![focused, document.body].includes(document.activeElement);
    if (result.kind === "invalid_fields" && !moved) {
      searchForm?.showFields(refusedFields(result.fields));
    }
  }

  function submitSearch() {
    const reading = readForm(form);
    dayProblem = reading.kind === "invalid" ? reading.problem : null;
    if (reading.kind === "invalid") {
      searchForm?.showFields(["lastDay"]);
      return;
    }
    nothingToSearch = reading.kind === "list";
    // New words or filters, or the list again, start a new selection. The
    // same search again keeps it.
    if (reading.kind !== "search") {
      selection.switchTo(LIST_SCOPE);
      searches++;
      search = null;
      return;
    }
    selection.switchTo(searchScope(reading.query));
    void runSearch(reading.query, null);
  }

  // A turn keeps what was submitted, not what the form holds now.
  function turnSearch(to: number) {
    if (search === null) return;
    window.scrollTo({ top: 0 });
    void runSearch({ ...search.query, page: to }, search.shown);
  }

  function clearSearch() {
    selection.switchTo(LIST_SCOPE);
    searches++;
    form = emptyForm();
    dayProblem = null;
    nothingToSearch = false;
    search = null;
  }

  /** The fields the last search refused, in form order. */
  const refused = $derived(
    search?.result?.kind === "invalid_fields"
      ? refusedFields(search.result.fields)
      : [],
  );

  const canClear = $derived(
    search !== null || nothingToSearch || dayProblem !== null || !isEmpty(form),
  );

  /** How the page was last reached, set before a snapshot is restored. */
  let arrival: NavigationType | null = null;
  afterNavigate(({ type }) => {
    arrival = type;
  });

  /** Whether the browser loaded this document by Back or Forward. */
  function loadedByBack(): boolean {
    const [entry] = performance.getEntriesByType("navigation");
    return (
      entry instanceof PerformanceNavigationTiming &&
      entry.type === "back_forward"
    );
  }

  let revision = problems.revision;
  $effect(() => {
    const next = problems.revision;
    if (next === revision) return;
    revision = next;
    untrack(() => {
      if (search) void runSearch(search.query, null);
    });
  });
  // Back to this page, from another page or a message's history, shows the
  // same search without asking again. SvelteKit keeps this in the tab's
  // session storage, so a reload restores it too.
  snapshot({
    capture: () => ({
      revision: problems.revision,
      form: $state.snapshot(form),
      nothingToSearch,
      search: $state.snapshot(search),
    }),
    restore: (value) => {
      searches++;
      form = value.form;
      dayProblem = null;
      nothingToSearch = value.nothingToSearch;
      if (value.search && value.revision !== problems.revision) {
        void runSearch(value.search.query, null);
        return;
      }
      search = value.search;
      // A reload, or in Chromium opening the same address again, enters the
      // page with an answer that may be old, so the search runs again. Back
      // and Forward, even from another site, show it as it was. The last
      // page shown stays, so the pager holds still while the search runs.
      const reloaded = arrival === "enter" && !loadedByBack();
      // Left before the answer came, or reloaded, so ask again.
      if (value.search !== null && (value.search.result === null || reloaded)) {
        void runSearch(value.search.query, value.search.shown);
      }
    },
  });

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

  /** Whether the list or the results show, even as skeleton rows. */
  const tableShown = $derived(
    showingResults
      ? !search?.result ||
          (search.result.kind === "ok" && search.result.value.items.length > 0)
      : data.session.kind === "ok" &&
          list?.kind !== "unavailable" &&
          !(list?.kind === "ok" && list.value.total === 0),
  );

  // The selection reads as empty under another list or search than its own,
  // and stays stored. A reload or Back shows the list before the snapshot
  // restores the search, so only a submitted search or Clear empties it.
  const shownScope = $derived(
    showingResults && search !== null ? searchScope(search.query) : LIST_SCOPE,
  );
  $effect(() => {
    const scope = shownScope;
    untrack(() => selection.show(scope));
  });

  // Select all takes the total the pager shows. While a search turns its
  // page, the last page answered keeps it in place.
  const offer = $derived.by(() => {
    if (!tableShown) return selectAllOffer({ kind: "list", total: null });
    if (showingResults && search !== null) {
      const { query, result, shown } = search;
      return selectAllOffer({
        kind: "search",
        query,
        result:
          result === null && shown !== null
            ? { kind: "ok", value: shown }
            : result,
      });
    }
    return selectAllOffer({
      kind: "list",
      total: settled?.result.kind === "ok" ? settled.result.value.total : null,
    });
  });

  const wanted = $derived(wantedPage(data.pageParam));

  // SvelteKit announces the title after each navigation, and only when it
  // changes, so the page number makes Previous and Next heard. It comes from
  // the address, because the list may still be loading when the title is read.
  const title = $derived.by(() => {
    if (showingResults && search !== null) {
      return search.query.page > 1
        ? `Search results, page ${search.query.page}`
        : "Search results";
    }
    return wanted !== null && wanted > 1
      ? `Messages, page ${data.pageParam}`
      : "Messages";
  });

  // A search pages in this page's state, so its page stays out of the
  // address. The range shows the page asked for at once, from the last total.
  const searchPager = $derived.by(() => {
    if (search === null || search.shown === null) return null;
    const { pageSize, total } = search.shown;
    if (total === 0) return null;
    return {
      page: search.query.page,
      pageSize,
      total,
      label: "Search results",
      maxPage: SEARCH_MAX_PAGE,
      onturn: turnSearch,
    };
  });

  // While another page loads, the pager shows it at once, from the address
  // and the last total. The turn shows where it went before the rows arrive,
  // and on a slow archive the arrows stay put for the next one. A page past
  // the end has no range, and moves back once its answer arrives.
  const pager = $derived.by(() => {
    if (data.session.kind !== "ok" || settled?.result.kind !== "ok") {
      return null;
    }
    if (list?.kind === "ok") {
      const { page, pageSize, total, items } = list.value;
      return items.length > 0 ? { page, pageSize, total } : null;
    }
    if (list !== null || wanted === null) return null;
    const { pageSize, total } = settled.result.value;
    return (wanted - 1) * pageSize < total
      ? { page: wanted, pageSize, total }
      : null;
  });

  // A message opens in a sheet over the list or the search results, and
  // steps through the rows they show. A step past a page's edge turns the
  // list's page in the address, or the search's in this page's state. A
  // search whose page fails shows the list again, so the rows say which
  // they are. The session is read again at each step, and a failed read
  // doesn't change the rows.
  const sheet = new ListSheet({
    rows: () => {
      if (showingResults) {
        const source = "search";
        const result = search?.result ?? null;
        if (result === null) return { source, kind: "loading" };
        if (result.kind !== "ok") return { source, kind: "failed" };
        const { items, page, pageSize, total } = result.value;
        return {
          source,
          kind: "rows",
          items,
          page,
          pageSize,
          total,
          maxPage: SEARCH_MAX_PAGE,
        };
      }
      const source = "list";
      if (list === null) return { source, kind: "loading" };
      if (list.kind !== "ok") return { source, kind: "failed" };
      return { source, kind: "rows", ...list.value };
    },
    turnTo: (to) => {
      if (!showingResults) return pageHref(page.url, to);
      turnSearch(to);
      return sheetHref(page.url, null);
    },
  });

  /** A message whose row gets focus once the list arrives. */
  let rowToFocus: string | null = null;

  function focusRow(id: string): boolean {
    const row = document.getElementById(`history-${id}`);
    if (row === null) return false;
    row.focus({ preventScroll: true });
    row.closest("li")?.scrollIntoView({ block: "nearest" });
    return true;
  }

  // Focus goes back to the row of the message the sheet showed last, which
  // after a step isn't the one that opened it. A reload streams the list, so
  // the row may not be there yet, and gets focus when it arrives. A page
  // turn can leave the row on no page shown, so the heading takes focus.
  // After a deletion, the row that takes the deleted one's place does.
  async function closeSheet(last: string | null, deleted: boolean) {
    await sheet.close();
    if (deleted) {
      deletionFocus.closed(last);
      return;
    }
    if (last === null || focusRow(last)) return;
    if (!showingResults && list === null) rowToFocus = last;
    else heading?.focus();
  }

  // Search results refresh from scratch, so there the heading takes focus.
  const deletionFocus = new DeletionFocus({
    rows: () =>
      showingResults
        ? null
        : list === null
          ? undefined
          : list.kind === "ok"
            ? list.value
            : null,
    openId: () => sheet.openId,
    focusRow,
    heading: () => heading,
  });

  // The dialog has closed, by Escape, Close, Back, or a click on the scrim.
  async function closeHistory() {
    if (sheet.closeHistory()) return;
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
  <ListHeader
    title="Messages"
    pager={showingResults ? searchPager : pager}
    bind:heading
  >
    {#snippet actions()}
      {#if offer.kind === "offered"}<SelectAll {offer} />{/if}
    {/snippet}
  </ListHeader>

  <div class="body">
    <SearchForm
      bind:this={searchForm}
      bind:form
      {searching}
      {dayProblem}
      {refused}
      {canClear}
      onsearch={submitSearch}
      onclear={clearSearch}
    />

    {#if search !== null || nothingToSearch}
      <ResultsHeader
        result={search?.result ?? null}
        query={search?.query ?? null}
        {nothingToSearch}
        reach={search?.shown ? SEARCH_MAX_PAGE * search.shown.pageSize : null}
        note={offer.kind === "narrow" ? NARROW_NOTE : null}
      />
    {/if}
    {#if tableShown}
      <SelectionBar oncleared={() => heading?.focus()} />
    {/if}
    {#if showingResults}
      {#if !search?.result}
        <MessageTable items={null} label="Search results" selectable />
      {:else if search.result.kind === "ok" && search.result.value.items.length > 0}
        <MessageTable
          items={search.result.value.items}
          label="Search results"
          selectable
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
        selectable
      />
    {/if}
  </div>
</main>

<!-- Before the history, so on an address that opens both, the history opens
     second, on top. -->
<MessageSheet
  id={sheet.openId}
  row={sheet.row}
  position={sheet.position}
  canPrevious={sheet.can.previous}
  canNext={sheet.can.next}
  nextStop={sheet.reach === null ? null : reachNote(sheet.reach)}
  turning={sheet.turning}
  onstep={(direction) => sheet.step(direction)}
  onhistory={(id) => sheet.openHistory(id)}
  onclose={closeSheet}
/>
<HistoryDrawer history={data.history} onclose={closeHistory} />

<style>
  /* The list's five columns need more room than the other views give: at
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

  .empty {
    color: var(--text-3);
  }

  @media (max-width: 720px) {
    .body {
      padding: var(--space-16);
    }
  }
</style>
