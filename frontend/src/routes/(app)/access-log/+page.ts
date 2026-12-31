import { redirect } from "@sveltejs/kit";

import { listAccessRecords } from "#lib/api.js";
import { pastTheEndHref } from "#lib/list/pages.js";
import { signInPath } from "#lib/session.js";

import type { PageLoad } from "./$types";

// ?page=N goes to the server as typed. One past the end moves to the last page.
export const load: PageLoad = async ({ fetch, url }) => {
  const log = await listAccessRecords(url.searchParams.get("page"), fetch);
  if (log.kind === "session_ended") redirect(307, signInPath(url));
  if (log.kind === "ok") {
    const href = pastTheEndHref(url, log.value);
    if (href !== null) redirect(307, href);
  }
  return { log };
};
