import { readMenu } from "#lib/guide.server.js";
import type { LayoutServerLoad } from "./$types";

export const prerender = true;

export const load: LayoutServerLoad = () => ({ menu: readMenu() });
