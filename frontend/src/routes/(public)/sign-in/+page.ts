import { redirect } from "@sveltejs/kit";

import { getSignInState } from "#lib/api.js";
import { planSignIn } from "#lib/session.js";

import type { PageLoad } from "./$types";

// Read before the page shows, so no way to sign in appears or goes away under
// the pointer.
export const load: PageLoad = async ({ fetch, url }) => {
  const plan = planSignIn(url, await getSignInState(fetch));
  if (plan.kind === "open") redirect(307, plan.path);
  if (plan.kind === "leave") {
    // In this page's place, so Back doesn't return here and leave again.
    location.replace(plan.address);
    // Never settles, so no way to sign in shows while the browser leaves.
    return new Promise<never>(() => {});
  }
  return { plan };
};
