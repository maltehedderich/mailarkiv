import { redirect } from "@sveltejs/kit";

import { getStatus } from "#lib/api.js";
import { signInPath } from "#lib/session.js";
import { STATUS_DATA } from "#lib/status/integrity.js";

import type { PageLoad } from "./$types";

export const load: PageLoad = async ({ depends, fetch, url }) => {
  depends(STATUS_DATA);
  const status = await getStatus(fetch);
  if (status.kind === "session_ended") redirect(307, signInPath(url));
  return { status };
};
