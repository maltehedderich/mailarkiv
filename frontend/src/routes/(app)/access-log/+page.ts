import { redirect } from "@sveltejs/kit";

import { accessQuery, readFilter } from "#lib/access-log/filter.js";
import { listAccessRecords } from "#lib/api.js";
import { pastTheEndHref } from "#lib/list/pages.js";
import { signInPath } from "#lib/session.js";

import type { PageLoad } from "./$types";

// The page and the filter go to the server as typed. A page past the end moves
// to the last one.
export const load: PageLoad = async ({ fetch, url }) => {
  const filter = readFilter(url);
  const query = accessQuery(filter);
  const log = await listAccessRecords(
    url.searchParams.get("page"),
    query,
    fetch,
  );
  if (log.kind === "session_ended") redirect(307, signInPath(url));
  if (log.kind === "ok") {
    const href = pastTheEndHref(url, log.value);
    if (href !== null) redirect(307, href);
  }
  return { log, filter, query };
};
