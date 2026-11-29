import type { SearchResult } from "#lib/api.js";
import { CATEGORIES } from "#lib/status/categories.js";

const counts = new Intl.NumberFormat("en-US");

function plural(count: number, one: string, many: string): string {
  return `${counts.format(count)} ${count === 1 ? one : many}`;
}

/** The line that says how a search went. Null is a search still running. */
export function searchOutcome(result: SearchResult | null): string {
  if (result === null) return "Searching…";
  switch (result.kind) {
    case "ok": {
      const { total, notIncluded, fullList } = result.value;
      const found = fullList
        ? "These words have nothing to search for, so this is the whole list."
        : total === 0
          ? "No messages match."
          : `${plural(total, "message matches", "messages match")}.`;
      if (notIncluded === 0) return found;
      return `${found} ${plural(notIncluded, "message isn't", "messages aren't")} included yet, because processing or indexing hasn't reached them.`;
    }
    case "search_took_too_long":
      return "This search took too long. Add words or filters.";
    case "search_unavailable":
      return `Search is unavailable: ${CATEGORIES[result.cause].name}. The list and downloads still work.`;
    case "search_did_not_answer":
      return "Search didn't answer. Try again.";
    case "invalid_fields":
      return "Search words can be at most 1,000 characters.";
    default:
      return "Search didn't finish. Try again.";
  }
}
