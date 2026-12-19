import type { Message } from "#lib/api.js";

// Where the message sheet's Previous and Next go. The sheet steps through the
// list's rows as they show, and past either end of a page it turns the page.

/** One page of a list, as the sheet steps through it. */
export interface RowsPage {
  items: readonly Message[];
  page: number;
  pageSize: number;
  total: number;
  /** The last page the list can show, when it stops before its total. */
  maxPage?: number;
}

/**
 * What a list shows under the message sheet. `source` says where the rows
 * come from, such as the list itself or a search's results, which a page
 * can show in turn.
 */
export type ListRows = { source: string } & (
  { kind: "loading" } | { kind: "failed" } | ({ kind: "rows" } & RowsPage)
);

export type Step =
  /** Another row on this page. */
  | { kind: "row"; id: number; number: number }
  /** The first row of the next page, or the last row of the one before. */
  | { kind: "turn"; page: number; edge: "first" | "last"; number: number };

/** A page turn as the sheet asked for it, from the rows it stepped in. */
export interface PageTurn {
  source: string;
  page: number;
  edge: "first" | "last";
}

export type TurnEnd =
  /** The page asked for is still on its way. */
  | { kind: "loading" }
  /** The page arrived: the sheet opens its first or last row. */
  | { kind: "row"; id: number }
  /** The page failed or came back empty, so the sheet stays where it was. */
  | { kind: "stay" };

/**
 * How a page turn ends, from the rows the list shows now. Rows from another
 * source mean the page asked for failed: a search whose next page fails
 * shows the list again, and its rows aren't the results stepped through.
 */
export function turnEnd(rows: ListRows, turn: PageTurn): TurnEnd {
  if (rows.source !== turn.source) return { kind: "stay" };
  if (rows.kind === "loading") return { kind: "loading" };
  if (rows.kind === "failed" || rows.page !== turn.page) {
    return { kind: "stay" };
  }
  const row = turn.edge === "first" ? rows.items[0] : rows.items.at(-1);
  return row === undefined ? { kind: "stay" } : { kind: "row", id: row.id };
}

function indexOf(rows: RowsPage, id: string): number {
  return rows.items.findIndex((message) => String(message.id) === id);
}

/**
 * The message's place in the whole list or result set, counted from 1, or
 * null when it isn't on this page.
 */
export function placeOf(rows: RowsPage, id: string): number | null {
  const index = indexOf(rows, id);
  return index === -1 ? null : (rows.page - 1) * rows.pageSize + index + 1;
}

/**
 * Where a step from the message goes: 1 is the row below, -1 the row above.
 * Null at either end of the whole list, or when the message isn't on this
 * page.
 */
export function stepFrom(
  rows: RowsPage,
  id: string,
  direction: 1 | -1,
): Step | null {
  const index = indexOf(rows, id);
  if (index === -1) return null;
  const number = (rows.page - 1) * rows.pageSize + index + direction + 1;
  const neighbour = rows.items[index + direction];
  if (neighbour !== undefined) {
    return { kind: "row", id: neighbour.id, number };
  }
  if (direction === -1) {
    return rows.page > 1
      ? { kind: "turn", page: rows.page - 1, edge: "last", number }
      : null;
  }
  const lastPage = Math.min(
    Math.ceil(rows.total / rows.pageSize),
    rows.maxPage ?? Infinity,
  );
  return rows.page < lastPage
    ? { kind: "turn", page: rows.page + 1, edge: "first", number }
    : null;
}

/**
 * How many messages the list can show, when the message is the last of them
 * and the list goes on past it, so Next stops early. Null otherwise.
 */
export function stopsShort(rows: RowsPage, id: string): number | null {
  if (rows.maxPage === undefined) return null;
  const reach = rows.maxPage * rows.pageSize;
  return placeOf(rows, id) === reach && rows.total > reach ? reach : null;
}

const numbers = new Intl.NumberFormat("en-US");

/**
 * The sheet's position in two parts, such as "12" and "of 1,284", so a
 * narrow toolbar can show the number alone.
 */
export function positionParts(
  number: number,
  total: number,
): { number: string; of: string } {
  return { number: numbers.format(number), of: `of ${numbers.format(total)}` };
}

/** The sheet's position, such as "12 of 1,284". */
export function positionWords(number: number, total: number): string {
  const parts = positionParts(number, total);
  return `${parts.number} ${parts.of}`;
}

/**
 * Where focus goes after the message sheet's message was deleted, from the
 * rows the list shows and the message's place in the whole list, counted
 * from 1.
 */
export type FocusAfterDeletion =
  /**
   * The rows still hold the message, or the page it emptied is moving back.
   * `hold` keeps focus near its place meanwhile: the row below it, or above
   * it at the page's end, or null for the list's heading.
   */
  | { kind: "waiting"; hold: number | null }
  /** The row now at its place, or the new last row when it was the last. */
  | { kind: "row"; id: number }
  /** No row on this page takes its place, so the list's heading does. */
  | { kind: "heading" };

export function focusAfterDeletion(
  rows: RowsPage,
  id: string,
  place: number,
): FocusAfterDeletion {
  const index = indexOf(rows, id);
  if (index !== -1) {
    const neighbour = rows.items[index + 1] ?? rows.items[index - 1];
    return { kind: "waiting", hold: neighbour?.id ?? null };
  }
  if (rows.items.length === 0 && rows.total > 0) {
    return { kind: "waiting", hold: null };
  }
  const wanted = Math.min(place, rows.total);
  const row = rows.items[wanted - 1 - (rows.page - 1) * rows.pageSize];
  return row === undefined ? { kind: "heading" } : { kind: "row", id: row.id };
}
