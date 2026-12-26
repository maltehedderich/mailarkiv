import adapter from "@sveltejs/adapter-static";
import { sveltekit } from "@sveltejs/kit/vite";
import { defineConfig } from "vite";

export default defineConfig({
  // Kit's defaults for prerendering stay as they are: they stop the build at a
  // link to a page or a heading that doesn't exist.
  plugins: [sveltekit({ adapter: adapter() })],
});
