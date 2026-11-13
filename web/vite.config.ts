import path from "node:path";
import { fileURLToPath } from "node:url";

import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { lingui } from "@lingui/vite-plugin";
import tailwindcss from "@tailwindcss/vite";

// The Lingui macros (`t`, `<Trans>`, ...) compile away in the plugin's native transform. `descriptorFields: "message"`
// keeps the English source in production bundles: with no catalog loaded, a message renders its own English instead
// of an opaque id.
const linguiMacro = { macro: { descriptorFields: "message" as const } };

// Components are router- and data-agnostic: no router plugin, no API proxy,
// no dev TLS, no base path. This app is the component gallery and visual
// harness (src/gallery); the components themselves live in src/components.
const root = path.dirname(fileURLToPath(import.meta.url));

// Several agents can run dev servers side by side: pick a port per agent.
const port = Number(process.env.KURRA_WEBNEW_PORT ?? 5180);

export default defineConfig({
  plugins: [react(), lingui({ macroTransform: linguiMacro }), tailwindcss()],
  resolve: { tsconfigPaths: true },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    rolldownOptions: {
      input: {
        index: path.join(root, "index.html"),
      },
    },
  },
  server: {
    host: "127.0.0.1",
    port,
    strictPort: true,
  },
  preview: { host: "127.0.0.1", port, strictPort: true },
});
