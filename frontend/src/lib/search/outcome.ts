import type { SearchResult } from "#lib/api.js";
import { formatTimeToday } from "#lib/format/time.js";
import { CATEGORIES } from "#lib/status/categories.js";

const counts = new Intl.NumberFormat("en-US");

function plural(count: number, one: string, many: string): string {
  return `${counts.format(count)} ${count === 1 ? one : many}`;
}

/**
 * The line that says how a search went. Null is a search still running.
 * `now` decides whether a next start today shows its date.
 */
export function searchOutcome(result: SearchResult | null, now: Date): string {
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
      const left =
        notIncluded === 1
          ? "1 message can't be searched yet, because processing or indexing hasn't reached it."
          : `${counts.format(notIncluded)} messages can't be searched yet, because processing or indexing hasn't reached them.`;
      return `${found} ${left}`;
    }
    case "search_took_too_long":
      return "This search took too long. Add words or filters.";
    case "search_unavailable": {
      // Null means a start is already under way.
      const next =
        result.nextStartAt === null
          ? "Search is starting again now."
          : `Search starts again at ${formatTimeToday(result.nextStartAt, now)}.`;
      return `Search is unavailable. ${CATEGORIES[result.cause].meaning} ${next} The list below still works.`;
    }
    case "search_did_not_answer":
      return "Search didn't answer. Try again. If this repeats, check Status.";
    case "invalid_fields":
      return "Search words can be at most 1,000 characters.";
    default:
      return "Search didn't finish. Try again. If this repeats, check Status.";
  }
}
