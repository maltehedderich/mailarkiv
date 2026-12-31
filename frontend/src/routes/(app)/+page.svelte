<script lang="ts">
  import { onDestroy, untrack } from "svelte";

  import {
    afterNavigate,
    goto,
    snapshot,
    type NavigationType,
  } from "$app/navigation";
  import { page } from "$app/state";

  import {
    SEARCH_MAX_PAGE,
    searchMessages,
    type SearchPage,
    type SearchQuery,
    type SearchResult,
  } from "#lib/api.js";
  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import HistoryDrawer from "#lib/components/HistoryDrawer.svelte";
  import ListHeader from "#lib/components/ListHeader.svelte";
  import MessageSheet from "#lib/components/MessageSheet.svelte";
  import MessageTable from "#lib/components/MessageTable.svelte";
  import SearchForm from "#lib/components/SearchForm.svelte";
  import SelectAll from "#lib/components/SelectAll.svelte";
  import SelectionBar from "#lib/components/SelectionBar.svelte";
  import { ListPage } from "#lib/list/page.svelte.js";
  import { sheetHref } from "#lib/list/pages.js";
  import {
    emptyForm,
    isEmpty,
    readForm,
    refusedFields,
    type SearchForm as Form,
  } from "#lib/search/form.js";
  import { reachNote, searchOutcome, WHOLE_LIST } from "#lib/search/outcome.js";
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
  /** Whether that only closed the sheet over this page, set as early. */
  let closedSheet = false;
  afterNavigate(({ from, to, type }) => {
    arrival = type;
    // A tab's first navigation can have a `from` whose url is null.
    const left = from?.url as URL | null | undefined;
    closedSheet =
      !!left?.searchParams.has("open") &&
      to !== null &&
      sheetHref(left, null) === to.url.pathname + to.url.search;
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
      // The page stayed under the sheet, so it holds this search already, and
      // maybe words typed or a search started since the sheet closed.
      if (closedSheet) return;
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

  const listPage = new ListPage({
    data: () => data,
    heading: () => heading,
    override: {
      active: () => showingResults,
      rows: () => {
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
      },
      turnTo: (to) => {
        turnSearch(to);
        return sheetHref(page.url, null);
      },
    },
  });

  /** Whether the list or the results show, even as skeleton rows. */
  const tableShown = $derived(
    showingResults
      ? !search?.result ||
          (search.result.kind === "ok" && search.result.value.items.length > 0)
      : listPage.tableShown,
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
    return selectAllOffer({ kind: "list", total: listPage.settledTotal });
  });

  // SvelteKit announces the title after each navigation, and only when it
  // changes, so the page number makes Previous and Next heard. It comes from
  // the address, because the list may still be loading when the title is read.
  const title = $derived.by(() => {
    if (showingResults && search !== null) {
      return search.query.page > 1
        ? `Search results, page ${search.query.page}`
        : "Search results";
    }
    return listPage.title("Messages");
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
  // Worked out when the search answer arrives, so "now" is the answer's time.
  const searchStatus = $derived.by(() => {
    if (search === null && !nothingToSearch) return null;
    const result = search?.result ?? null;
    const outcome = nothingToSearch
      ? WHOLE_LIST
      : searchOutcome(result, new Date(), {
          reach: search?.shown ? SEARCH_MAX_PAGE * search.shown.pageSize : null,
          query: search?.query ?? null,
        });
    const note = offer.kind === "narrow" ? NARROW_NOTE : null;
    return {
      what: outcome.what,
      next: [outcome.next, note]
        .filter((part) => part !== "" && part !== null)
        .join(" "),
      problem: !nothingToSearch && result !== null && result.kind !== "ok",
    };
  });
</script>

<svelte:head>
  <title>{title} · MailArkiv</title>
</svelte:head>

<main>
  <ListHeader
    title="Messages"
    pager={showingResults ? searchPager : listPage.pager}
    bind:heading
  >
    {#snippet actions()}
      {#if offer.kind === "offered"}<SelectAll {offer} />{/if}
    {/snippet}
  </ListHeader>

  <div class="view-body body">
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

    {#if searchStatus !== null}
      <p class="outcome" role="status">
        <span class={["what", { problem: searchStatus.problem }]}>
          {searchStatus.what}
        </span>
        {#if searchStatus.next !== ""}<span class="next">
            {searchStatus.next}
          </span>{/if}
      </p>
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
    {:else if data.session.kind !== "ok" || listPage.list?.kind === "unavailable"}
      <FailedLoad retry={listPage.retry} />
    {:else if listPage.list?.kind === "ok" && listPage.list.value.total === 0}
      <p class="empty">
        No mail yet. <a href="/sources">Add a mailbox or a mail server</a>, or
        <a href="/import">import a file</a>.
      </p>
    {:else}
      <MessageTable
        items={listPage.list?.kind === "ok" &&
        listPage.list.value.items.length > 0
          ? listPage.list.value.items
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
  id={listPage.sheet.openId}
  row={listPage.sheet.row}
  position={listPage.sheet.position}
  canPrevious={listPage.sheet.can.previous}
  canNext={listPage.sheet.can.next}
  nextStop={listPage.sheet.reach === null
    ? null
    : reachNote(listPage.sheet.reach)}
  turning={listPage.sheet.turning}
  onstep={(direction) => listPage.sheet.step(direction)}
  onhistory={(id) => listPage.sheet.openHistory(id)}
  onclose={listPage.closeSheet}
/>
<HistoryDrawer history={data.history} onclose={listPage.closeHistory} />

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
  }

  .empty {
    color: var(--text-3);
  }

  .outcome .what {
    color: var(--text-2);
  }

  .outcome .what.problem {
    color: var(--state-bad-text);
  }

  .outcome .next {
    color: var(--text-3);
  }
</style>
