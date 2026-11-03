import os from "node:os";

import { defineConfig, mergeConfig } from "vitest/config";
import viteConfig from "./vite.config";

export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: "jsdom",
      globals: true,
      setupFiles: "./src/test/setup.ts",
      // The default 5 s is what the slowest screen cases take on a loaded
      // two-core CI runner; see setup.ts for the matching testing-library wait.
      testTimeout: 20_000,
      // A loaded CI runner lets a timer-driven case fire outside act once
      // in a while; one retry there, none locally so a flake stays visible.
      retry: process.env.CI ? 1 : 0,
      // e2e/ is Playwright's own suite (playwright.config.ts), not Vitest's.
      exclude: ["**/node_modules/**", "e2e/**", ".visual/**"],
      // One worker per core starved the timer-driven cases (tooltip and menu delays, the 300 ms loading flag racing a
      // slow axe run): they failed one or two per run, never the same twice. Half the cores runs the suite in the
      // same wall time, 0 flakes over repeated runs.
      poolOptions: {
        forks: {
          minForks: 1,
          maxForks: Math.max(2, Math.floor(os.cpus().length / 2)),
        },
      },
    },
  }),
);
