import { error } from "@sveltejs/kit";
import { readPage } from "#lib/guide.server.js";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  // index.md is the page at /, so /index isn't an address.
  const page =
    params.page === "index" ? undefined : readPage(params.page ?? "index");
  if (!page) error(404, `docs/operator/ has no page for /${params.page}`);
  return page;
};
