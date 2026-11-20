import type { SearchField, SearchResult } from "#lib/api.js";
import { formatTimeToday } from "#lib/format/time.js";
import { CATEGORIES } from "#lib/status/categories.js";

const counts = new Intl.NumberFormat("en-US");

function plural(count: number, one: string, many: string): string {
  return `${counts.format(count)} ${count === 1 ? one : many}`;
}

/** What a search with no words or filters to look for says. */
export const WHOLE_LIST =
  "These words have nothing to search for, so this is the whole list.";

const DID_NOT_FINISH =
  "Search didn't finish. Try again. If this repeats, check Status.";

/** Each field as the form names it. */
const LABELS: Record<SearchField, string> = {
  words: "Search messages",
  from: "From",
  to: "To",
  subject: "Subject",
  attachment: "Attachment name",
  list_date_from: "First day",
  list_date_before: "Last day",
  has_attachments: "Has attachments",
  page: "Page",
};

/**
 * The line that says how a search went. Null is a search still running.
 * `now` decides whether a next start today shows its date. `reach` is how
 * many results the pages can show, or null when no page has answered yet.
 */
export function searchOutcome(
  result: SearchResult | null,
  now: Date,
  reach: number | null = null,
): string {
  if (result === null) return "Searching…";
  switch (result.kind) {
    case "ok": {
      const { total, notIncluded, fullList } = result.value;
      if (fullList) return WHOLE_LIST;
      const lines = [
        total === 0
          ? "No messages match."
          : `${plural(total, "message matches", "messages match")}.`,
      ];
      if (notIncluded > 0) {
        lines.push(
          notIncluded === 1
            ? "1 message can't be searched yet, because processing or indexing hasn't reached it."
            : `${counts.format(notIncluded)} messages can't be searched yet, because processing or indexing hasn't reached them.`,
        );
      }
      if (reach !== null && total > reach) {
        lines.push(
          `Only the first ${counts.format(reach)} can be shown. Add words or filters to narrow the search.`,
        );
      }
      return lines.join(" ");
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
      if (result.fields.every((field) => field === "words")) {
        return "Search words can be at most 1,000 characters.";
      }
      return `Search couldn't use ${result.fields.map((field) => LABELS[field]).join(", ")}. Change ${result.fields.length === 1 ? "it" : "them"} and search again.`;
    case "page_too_deep":
      return reach === null
        ? DID_NOT_FINISH
        : `Search shows at most the first ${counts.format(reach)} results. Add words or filters.`;
    default:
      return DID_NOT_FINISH;
  }
}
