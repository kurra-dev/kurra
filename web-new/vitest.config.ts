import { defineConfig, mergeConfig } from "vitest/config";
import viteConfig from "./vite.config";

export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: "jsdom",
      globals: true,
      setupFiles: "./src/test/setup.ts",
      // e2e/ is Playwright's own suite (playwright.config.ts), not Vitest's.
      exclude: ["**/node_modules/**", "e2e/**", ".visual/**"],
    },
  }),
);
