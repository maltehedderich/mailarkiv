import { redirect } from "@sveltejs/kit";

import { getSignInState } from "#lib/api.js";
import { planSignIn } from "#lib/session.js";
import { forgetGoogleSignIn } from "#lib/sources/google-sign-in.js";

import type { PageLoad } from "./$types";

// Read before the page shows, so no way to sign in appears or goes away under
// the pointer.
export const load: PageLoad = async ({ fetch, url }) => {
  const state = await getSignInState(fetch);
  const plan = planSignIn(url, state);
  // Whoever signs in next may be someone else, and after a trip to the provider
  // they already have. The page does the same whenever it shows, but someone
  // who is sent on to the provider or from there never sees it.
  if (
    state.kind === "no_session" ||
    state.kind === "setup" ||
    url.searchParams.get("show") === "returned"
  ) {
    forgetGoogleSignIn();
  }
  if (plan.kind === "open") redirect(307, plan.path);
  if (plan.kind === "leave") {
    // In this page's place, so Back doesn't return here and leave again.
    location.replace(plan.address);
    // Never settles, so no way to sign in shows while the browser leaves.
    return new Promise<never>(() => {});
  }
  return { plan };
};
