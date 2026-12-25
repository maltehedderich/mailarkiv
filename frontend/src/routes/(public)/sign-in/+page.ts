import { redirect } from "@sveltejs/kit";

import { getSignInState } from "#lib/api.js";
import { planSignIn } from "#lib/session.js";

import type { PageLoad } from "./$types";

// Read before the page shows, so no way to sign in appears or goes away under
// the pointer.
export const load: PageLoad = async ({ fetch, url }) => {
  const plan = planSignIn(url, await getSignInState(fetch));
  if (plan.kind === "open") redirect(307, plan.path);
  return { plan };
};
