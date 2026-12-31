import type { AccessQuery } from "#lib/api.js";
import { dayRange } from "#lib/search/dates.js";

// The access log's filter lives in the address, so Back, a reload, and a link
// show the same records. It holds IDs, an action, and days, and no addresses
// or names.

/** Each part as the address has it, or empty. */
export interface AccessFilter {
  accountId: string;
  messageId: string;
  action: string;
  /** `2026-03-29`, in this browser's time zone, and both days included. */
  firstDay: string;
  lastDay: string;
}

const PARAMS: Record<keyof AccessFilter, string> = {
  accountId: "account_id",
  messageId: "message_id",
  action: "action",
  firstDay: "first_day",
  lastDay: "last_day",
};

export function readFilter(url: Pick<URL, "searchParams">): AccessFilter {
  const read = (key: keyof AccessFilter) =>
    url.searchParams.get(PARAMS[key]) ?? "";
  return {
    accountId: read("accountId"),
    messageId: read("messageId"),
    action: read("action"),
    firstDay: read("firstDay"),
    lastDay: read("lastDay"),
  };
}

export function isFiltered(filter: AccessFilter): boolean {
  return Object.values(filter).some((value) => value !== "");
}

/** The log's address with a changed filter, back at its first page. */
export function filterHref(
  current: Pick<URL, "href">,
  changes: Partial<AccessFilter>,
): string {
  const url = new URL(current.href);
  url.searchParams.delete("page");
  for (const [key, value] of Object.entries(changes)) {
    const param = PARAMS[key as keyof AccessFilter];
    if (value === "") url.searchParams.delete(param);
    else url.searchParams.set(param, value);
  }
  return url.pathname + url.search;
}

/** The log's address with all that was done with one message. */
export function messageRecordsHref(id: number): string {
  return `/access-log?${PARAMS.messageId}=${id}`;
}

/**
 * What the server is asked for. A day that isn't one goes to it as typed, and
 * is refused there like any other part that is wrong.
 */
export function accessQuery(filter: AccessFilter): AccessQuery {
  const { accountId, messageId, action, firstDay, lastDay } = filter;
  const { listDateFrom, listDateBefore } = dayRange(firstDay, lastDay);
  const query: AccessQuery = {
    account_id: accountId,
    message_id: messageId,
    action,
    from: listDateFrom ?? firstDay,
    before: listDateBefore ?? lastDay,
  };
  return Object.fromEntries(
    Object.entries(query).filter(([, value]) => value !== ""),
  );
}

/** Under a message number that can't be one, before any request. */
export const MESSAGE_PROBLEM = "Type the message's number, such as 1284.";

/** A typed message number, or null for anything else. Empty stays empty. */
export function readMessageNumber(typed: string): string | null {
  const text = typed.trim();
  return /^([1-9]\d{0,14})?$/.test(text) ? text : null;
}
