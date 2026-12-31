import {
  SEARCH_FIELDS,
  type SearchField,
  type SearchQuery,
  type SearchResult,
} from "#lib/api.js";
import { formatCount } from "#lib/format/count.js";
import { formatLocalTime } from "#lib/format/time.js";
import { CATEGORIES } from "#lib/status/categories.js";

import { hasTerms } from "./form.js";

const lists = new Intl.ListFormat("en-US", { type: "conjunction" });

function plural(count: number, one: string, many: string): string {
  return `${formatCount(count)} ${count === 1 ? one : many}`;
}

/** How a search went: what happened, then any notes and next steps. */
export interface SearchOutcome {
  what: string;
  /** Empty when there is nothing to add. */
  next: string;
}

/** What a search with no words or filters to look for says. */
export const WHOLE_LIST: SearchOutcome = {
  what: "These words have nothing to search for, so this is the whole list.",
  next: "",
};

const DID_NOT_FINISH: SearchOutcome = {
  what: "Search didn't finish.",
  next: "Try again. If this repeats, check Status.",
};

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

/** The filters a submitted search used, as the form names them. */
function filtersUsed(query: SearchQuery): string[] {
  const used: [SearchField, boolean][] = [
    ["from", hasTerms(query.from)],
    ["to", hasTerms(query.to)],
    ["subject", hasTerms(query.subject)],
    ["attachment", hasTerms(query.attachment)],
    ["list_date_from", query.listDateFrom !== null],
    ["list_date_before", query.listDateBefore !== null],
    ["has_attachments", query.hasAttachments],
  ];
  return used.filter(([, inUse]) => inUse).map(([field]) => LABELS[field]);
}

/**
 * Says that the results go on past the pages a search can show. The message
 * sheet's Next says the same where it stops.
 */
export function reachNote(reach: number): string {
  return `Only the first ${formatCount(reach)} can be shown. Add words or filters to narrow the search.`;
}

/**
 * Says how a search went. A null result is a search still running. `now`
 * decides whether a next start today shows its date. `reach` is how many
 * results the pages can show, or null when no page has answered yet.
 * `query` is what was submitted, so an empty answer can name its filters.
 */
export function searchOutcome(
  result: SearchResult | null,
  now: Date,
  {
    reach = null,
    query = null,
  }: { reach?: number | null; query?: SearchQuery | null } = {},
): SearchOutcome {
  if (result === null) return { what: "Searching…", next: "" };
  switch (result.kind) {
    case "ok": {
      const { total, notIncluded, fullList } = result.value;
      if (fullList) return WHOLE_LIST;
      const notes: string[] = [];
      const filters = total === 0 && query !== null ? filtersUsed(query) : [];
      if (filters.length > 0) {
        notes.push(`Filters in use: ${lists.format(filters)}.`);
      }
      if (notIncluded > 0) {
        notes.push(
          notIncluded === 1
            ? "1 message can't be searched yet, because processing or indexing hasn't reached it."
            : `${formatCount(notIncluded)} messages can't be searched yet, because processing or indexing hasn't reached them.`,
        );
      }
      if (reach !== null && total > reach) notes.push(reachNote(reach));
      return {
        what:
          total === 0
            ? "No messages match."
            : `${plural(total, "message matches", "messages match")}.`,
        next: notes.join(" "),
      };
    }
    case "search_took_too_long":
      return {
        what: "This search took too long.",
        next: "Add words or filters.",
      };
    case "search_unavailable": {
      // Null means a start is already under way.
      const next =
        result.nextStartAt === null
          ? "Search is starting again now."
          : `Search starts again at ${formatLocalTime(result.nextStartAt, { now })}.`;
      return {
        what: `Search is unavailable. ${CATEGORIES[result.cause].meaning}`,
        next: `${next} The list below still works.`,
      };
    }
    case "deletion_pending":
      return {
        what: "Search is removing deleted messages.",
        next: "Try again after cleanup. Check Status if this continues.",
      };
    case "access_not_recorded":
      return {
        what: "MailArkiv couldn't record this search in the access log, so it didn't run.",
        next: "Try again. If this repeats, check the server log.",
      };
    case "search_did_not_answer":
      return {
        what: "Search didn't answer.",
        next: "Try again. If this repeats, check Status.",
      };
    case "invalid_fields": {
      if (result.fields.every((field) => field === "words")) {
        return {
          what: "Search words can be at most 1,000 characters.",
          next: "",
        };
      }
      // In form order, as focus goes to the first.
      const names = SEARCH_FIELDS.filter((field) =>
        result.fields.includes(field),
      ).map((field) => LABELS[field]);
      return {
        what: `Search couldn't use ${lists.format(names)}.`,
        next: `Change ${names.length === 1 ? "it" : "them"} and search again.`,
      };
    }
    case "page_too_deep":
      return reach === null
        ? DID_NOT_FINISH
        : {
            what: `Search shows at most the first ${formatCount(reach)} results.`,
            next: "Add words or filters.",
          };
    default:
      return DID_NOT_FINISH;
  }
}
