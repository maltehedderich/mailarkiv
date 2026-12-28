import adapter from "@sveltejs/adapter-static";
import { sveltekit } from "@sveltejs/kit/vite";
import { defineConfig } from "vite";

export default defineConfig({
  // The policy below refuses images and fonts written into the CSS or HTML.
  build: { assetsInlineLimit: 0 },
  // For the dev server. The logo, the icons, and the colours aren't copied.
  server: { fs: { allow: ["../brand", "../../frontend/src/lib/styles"] } },
  // Kit's defaults for prerendering stay as they are: they stop the build at a
  // link to a page or a heading that doesn't exist.
  plugins: [
    sveltekit({
      adapter: adapter(),
      // The 404 page is one file for every missing address. With relative
      // paths, it would find no styles at an address such as /a/b.
      paths: { relative: false },
      csp: {
        mode: "hash",
        directives: {
          "default-src": ["self"],
          // The search runs as WebAssembly.
          "script-src": ["self", "wasm-unsafe-eval"],
          "style-src": ["self"],
          // Kit hides the title it announces to screen readers this way.
          "style-src-attr": ["unsafe-inline"],
          "object-src": ["none"],
          "base-uri": ["none"],
          "form-action": ["none"],
        },
      },
    }),
  ],
});
