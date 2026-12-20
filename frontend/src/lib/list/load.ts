import { redirect } from "@sveltejs/kit";

import {
  getMessage,
  type ApiResult,
  type Fetch,
  type MessageHistory,
  type MessagePage,
} from "#lib/api.js";
import { signInPath } from "#lib/session.js";

export interface ListPageData {
  pageParam: string | null;
  messages: Promise<ApiResult<MessagePage>>;
  history: ApiResult<MessageHistory> | null;
}

/**
 * Shared SvelteKit load for paged message lists. Streams the list promise so
 * the page keeps previous rows or shows skeletons while a page loads, and
 * awaits ?message=N so the history drawer opens with its data.
 */
export async function loadMessageList(
  list: (page: string | null, fetch: Fetch) => Promise<ApiResult<MessagePage>>,
  { fetch, url }: { fetch: Fetch; url: URL },
): Promise<ListPageData> {
  const pageParam = url.searchParams.get("page");
  const messages = list(pageParam, fetch);
  const messageId = url.searchParams.get("message");
  const history =
    messageId === null ? null : await getMessage(messageId, fetch);
  if (history?.kind === "session_ended") redirect(307, signInPath(url));
  return { pageParam, messages, history };
}
