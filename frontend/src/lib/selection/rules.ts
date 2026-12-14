import type { SearchQuery } from "#lib/api.js";

// What a selection belongs to, its limit, and how a tab stores it. Plain
// functions, so the end-to-end tests can write a stored selection too.

/** One export holds at most this many messages. */
export const MAX_SELECTED = 10_000;

/** Said when an addition would pass the limit. */
export const LIMIT_REASON = "One export holds at most 10,000 messages.";

/** The selection's key in this tab's sessionStorage. */
export const SELECTION_KEY = "mailarkiv:selection";

/** A search's words and filters, as the search form sends them, without the page. */
export type ScopeQuery = Omit<SearchQuery, "page">;

/** The list or search a selection belongs to. */
export type Scope =
  | { kind: "list" }
  | { kind: "problems" }
  | { kind: "search"; query: ScopeQuery };

export const LIST_SCOPE: Scope = { kind: "list" };
export const PROBLEMS_SCOPE: Scope = { kind: "problems" };

/** A selection as stored: its scope and each message's size by ID. */
export interface Stored {
  scope: Scope;
  sizes: ReadonlyMap<number, number>;
}

const QUERY_FIELDS = [
  "words",
  "from",
  "to",
  "subject",
  "attachment",
  "listDateFrom",
  "listDateBefore",
  "hasAttachments",
] as const satisfies readonly (keyof ScopeQuery)[];

/** The scope of a search, whatever its page. */
export function searchScope(query: ScopeQuery): Scope {
  return {
    kind: "search",
    query: {
      words: query.words,
      from: query.from,
      to: query.to,
      subject: query.subject,
      attachment: query.attachment,
      listDateFrom: query.listDateFrom,
      listDateBefore: query.listDateBefore,
      hasAttachments: query.hasAttachments,
    },
  };
}

/** Fields in a fixed order, so the order an object was built in can't matter. */
function scopeKey(scope: Scope): string {
  if (scope.kind === "list" || scope.kind === "problems") {
    return JSON.stringify([scope.kind]);
  }
  return JSON.stringify(["search", ...QUERY_FIELDS.map((f) => scope.query[f])]);
}

export function sameScope(a: Scope, b: Scope): boolean {
  return scopeKey(a) === scopeKey(b);
}

/** The stored form: `{"scope":…,"messages":[[id,size],…]}`. */
export function encodeSelection({ scope, sizes }: Stored): string {
  return JSON.stringify({ scope, messages: [...sizes] });
}

/** Reads a stored selection, or null for anything it doesn't hold exactly. */
export function decodeSelection(text: string): Stored | null {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return null;
  }
  if (!isRecord(value)) return null;
  const scope = readScope(value.scope);
  const { messages } = value;
  if (scope === null || !Array.isArray(messages)) return null;
  if (messages.length > MAX_SELECTED) return null;
  const sizes = new Map<number, number>();
  for (const entry of messages) {
    if (!Array.isArray(entry) || entry.length !== 2) return null;
    const [id, size] = entry as unknown[];
    if (!isCount(id) || id === 0 || !isCount(size) || sizes.has(id)) {
      return null;
    }
    sizes.set(id, size);
  }
  return { scope, sizes };
}

function readScope(value: unknown): Scope | null {
  if (!isRecord(value)) return null;
  if (value.kind === "list") return LIST_SCOPE;
  if (value.kind === "problems") return PROBLEMS_SCOPE;
  if (value.kind !== "search" || !isRecord(value.query)) return null;
  const { query } = value;
  const texts = [
    query.words,
    query.from,
    query.to,
    query.subject,
    query.attachment,
  ];
  const days = [query.listDateFrom, query.listDateBefore];
  if (
    !texts.every((text) => typeof text === "string") ||
    !days.every((day) => day === null || typeof day === "string") ||
    typeof query.hasAttachments !== "boolean"
  ) {
    return null;
  }
  return searchScope(query as unknown as ScopeQuery);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isCount(value: unknown): value is number {
  return Number.isSafeInteger(value) && (value as number) >= 0;
}
