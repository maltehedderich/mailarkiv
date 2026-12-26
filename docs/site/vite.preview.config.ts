import { defineConfig } from "vite";

// For docs:preview. Kit's own preview serves the files from before the search
// index was added, so this one serves the finished site as plain files.
export default defineConfig({
  appType: "mpa",
  build: { outDir: "build" },
});
