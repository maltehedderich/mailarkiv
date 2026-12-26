import { readLlmsTxt } from "#lib/guide.server.js";
import type { RequestHandler } from "./$types";

export const prerender = true;

export const GET: RequestHandler = () =>
  new Response(readLlmsTxt(), {
    headers: { "content-type": "text/plain; charset=utf-8" },
  });
