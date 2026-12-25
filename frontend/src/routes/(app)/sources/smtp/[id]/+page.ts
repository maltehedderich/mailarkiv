import { redirect } from "@sveltejs/kit";

import { listSources, readSmtpSource } from "#lib/api.js";
import { signInPath } from "#lib/session.js";
import { SOURCES_DATA } from "#lib/sources/describe.js";

import type { PageLoad } from "./$types";

export const load: PageLoad = async ({ depends, fetch, params, url }) => {
  depends(SOURCES_DATA);
  // Only the list says whether SMTP intake is on.
  const [source, sources] = await Promise.all([
    readSmtpSource(params.id, fetch),
    listSources(fetch),
  ]);
  if (source.kind === "session_ended" || sources.kind === "session_ended") {
    redirect(307, signInPath(url));
  }
  return { source, sources };
};
