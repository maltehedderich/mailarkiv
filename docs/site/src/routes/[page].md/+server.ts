import { error } from "@sveltejs/kit";
import { pages, readMarkdown } from "#lib/guide.server.js";
import type { EntryGenerator, RequestHandler } from "./$types";

export const prerender = true;

export const entries: EntryGenerator = () => pages.map((page) => ({ page }));

export const GET: RequestHandler = ({ params }) => {
  const markdown = readMarkdown(params.page);
  if (markdown === undefined) {
    error(404, `docs/operator/ has no page for /${params.page}.md`);
  }
  return new Response(markdown, {
    headers: { "content-type": "text/markdown; charset=utf-8" },
  });
};
