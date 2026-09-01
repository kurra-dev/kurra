import { defineConfig, mergeConfig } from "vitest/config";
import viteConfig from "./vite.config";

export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: "jsdom",
      globals: true,
      setupFiles: "./src/test/setup.ts",
      // e2e/ is Playwright's own suite (playwright.config.ts), not
      // Vitest's — exclude it, or vitest's default glob picks up
      // *.spec.ts there too and fails on test.describe() outside a
      // Playwright runner.
      exclude: ["**/node_modules/**", "e2e/**"],
    },
  }),
);
