import { redirect } from "@sveltejs/kit";

import { listSources, readImapSource } from "#lib/api.js";
import { signInPath } from "#lib/session.js";
import { SOURCES_DATA } from "#lib/sources/describe.js";

import type { PageLoad } from "./$types";

export const load: PageLoad = async ({ depends, fetch, params, url }) => {
  depends(SOURCES_DATA);
  const source = await readImapSource(params.id, fetch);
  if (source.kind === "session_ended") redirect(307, signInPath(url));
  // Only the list says whether the server has its key, and only a password that
  // can't be read makes it matter here.
  let hasKey = true;
  if (
    source.kind === "ok" &&
    source.value.failure?.category === "password_unreadable"
  ) {
    const sources = await listSources(fetch);
    if (sources.kind === "session_ended") redirect(307, signInPath(url));
    hasKey = sources.kind !== "ok" || sources.value.collection !== "no_key";
  }
  return { source, hasKey };
};
