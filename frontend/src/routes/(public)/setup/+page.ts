import { redirect } from "@sveltejs/kit";

import { getSignInState } from "#lib/api.js";

import type { PageLoad } from "./$types";

// Only a server that says setup is open gets this page. For anything else,
// also no answer, the sign-in page knows what to show.
export const load: PageLoad = async ({ fetch }) => {
  const state = await getSignInState(fetch);
  if (state.kind !== "setup") redirect(307, "/sign-in");
  return { needsCode: state.needsCode };
};
