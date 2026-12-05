import { redirect } from "@sveltejs/kit";

import type { PageLoad } from "./$types";

// A message opens in the sheet over the message list. Old links to the full
// page, and to its history at ?history, open the sheet and its history there.
// The redirect takes this address's place in the tab's history.
export const load: PageLoad = ({ params, url }) => {
  const sheet = new URLSearchParams({ open: params.id });
  if (url.searchParams.has("history")) sheet.set("message", params.id);
  redirect(307, `/?${sheet}`);
};
