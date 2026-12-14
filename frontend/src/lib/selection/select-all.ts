import {
  selectAllMessages,
  selectAllProcessingProblems,
  selectAllResults,
  type Fetch,
  type SearchResult,
  type SearchSelection,
} from "#lib/api.js";

import {
  LIMIT_REASON,
  LIST_SCOPE,
  MAX_SELECTED,
  PROBLEMS_SCOPE,
  searchScope,
  type Scope,
  type ScopeQuery,
} from "./rules.js";
import type { Selection } from "./selection.svelte.js";

// Select all takes every message of the list or a search at once, up to one
// export's 10,000, including pages not opened.

/** Said after Select all when the results leave messages out. */
export const NOT_INCLUDED_REASON =
  "Messages not included in the results yet aren't selected.";

/** Said when a search grew past 10,000 results before Select all answered. */
export const NARROW_REASON = "Narrow the search to 10,000 results or fewer.";

/** Said under a search whose results are too many to select at once. */
export const NARROW_NOTE =
  "To select all, narrow the search to 10,000 results or fewer.";

const FAILED_REASON = "Select all didn't finish. Try again.";

/**
 * What the page shows: a list with its total, null while it loads, or a
 * search with its answer. A search that failed or had nothing to search for
 * shows the list.
 */
export type View =
  | { kind: "list"; total: number | null }
  | { kind: "problems"; total: number | null }
  | { kind: "search"; query: ScopeQuery; result: SearchResult | null };

export type SelectAllOffer =
  | { kind: "offered"; scope: Scope; total: number }
  /** A search past 10,000 results, which the page asks to narrow. */
  | { kind: "narrow" }
  | { kind: "none" };

export function selectAllOffer(view: View): SelectAllOffer {
  if (view.kind !== "search") {
    const { total } = view;
    const scope = view.kind === "list" ? LIST_SCOPE : PROBLEMS_SCOPE;
    return total !== null && total > 0 && total <= MAX_SELECTED
      ? { kind: "offered", scope, total }
      : { kind: "none" };
  }
  if (view.result?.kind !== "ok") return { kind: "none" };
  const { total } = view.result.value;
  if (total > MAX_SELECTED) return { kind: "narrow" };
  return total > 0
    ? { kind: "offered", scope: searchScope(view.query), total }
    : { kind: "none" };
}

/**
 * Asks for every message of scope and selects them, or says on the
 * selection why it didn't.
 */
export async function selectAll(
  selection: Selection,
  scope: Scope,
  fetch: Fetch = globalThis.fetch,
): Promise<"done" | "session_ended"> {
  const result = await ask(scope, fetch);
  switch (result.kind) {
    case "ok": {
      const { messages, notIncluded } = result.value;
      selection.selectAll(
        scope,
        messages,
        notIncluded > 0 ? NOT_INCLUDED_REASON : null,
      );
      return "done";
    }
    case "too_many":
      selection.refuseAll(
        scope,
        scope.kind === "search" ? NARROW_REASON : LIMIT_REASON,
      );
      return "done";
    case "session_ended":
      return "session_ended";
    default:
      selection.refuseAll(scope, FAILED_REASON);
      return "done";
  }
}

/** Either list answers as a search with nothing to search for would. */
async function ask(scope: Scope, fetch: Fetch): Promise<SearchSelection> {
  if (scope.kind === "search") return selectAllResults(scope.query, fetch);
  const result =
    scope.kind === "problems"
      ? await selectAllProcessingProblems(fetch)
      : await selectAllMessages(fetch);
  return result.kind === "ok"
    ? {
        kind: "ok",
        value: { messages: result.value, notIncluded: 0, fullList: true },
      }
    : result;
}
